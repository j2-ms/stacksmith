package base

import (
	"context"
	"errors"
	"os"
	"runtime"
	"strings"

	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/state"
	"go.yaml.in/yaml/v3"
)

var ErrServerInputs = errors.New("missing Server inputs. Use init server --setup in a local terminal or supply the private bootstrap file and Cloudflare token")

const (
	SetupDir  = root
	SetupFile = bootstrapPath
	TokenFile = root + "/cloudflare-token"
)

// ServerSetup holds answers in memory only. No credential or credential
// source path goes into the request, the review or the plan.
type ServerSetup struct {
	Host, Address string
	Config        Config
	saved         existingInputs
	token         string
}

type existingInputs struct {
	directory     bool
	config, token string
}

func (s *ServerSetup) HasConfig() bool    { return s.saved.config != "" }
func (s *ServerSetup) HasToken() bool     { return s.saved.token != "" }
func (s *ServerSetup) HasDirectory() bool { return s.saved.directory }

// Guided setup has fixed destinations. Existing inputs must meet the same
// exact mode contract as the files we create. Never repair or replace them.
func setupFile(path string) (string, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if fi.Mode() != 0600 {
		return "", errors.New("expected a root-owned regular file with mode 0600")
	}
	b, err := state.Read(path)
	if err != nil {
		return "", err
	}
	if len(b) == 0 {
		return "", errors.New("existing input is empty")
	}
	return string(b), nil
}

func inspectInputs() (existingInputs, error) {
	var files existingInputs
	if err := state.CheckPath("/etc", false); err != nil {
		return files, err
	}
	fi, err := os.Lstat(root)
	if errors.Is(err, os.ErrNotExist) {
		return files, nil
	}
	if err != nil || fi.Mode() != os.ModeDir|0700 || state.CheckPrivateDir(root) != nil {
		return files, errors.New("check /etc/stacksmith. Use a real root-owned directory with mode 0700")
	}
	files.directory = true
	for _, file := range []struct {
		path string
		data *string
	}{{SetupFile, &files.config}, {TokenFile, &files.token}} {
		value, err := setupFile(file.path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return files, errors.New("preserve and check " + file.path + ". Expected a nonempty root-owned regular file with mode 0600")
		}
		*file.data = value
	}
	return files, nil
}

func ReadServerSetup(ctx context.Context) (*ServerSetup, error) {
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		return nil, errors.New("guided Server setup requires authorized Linux root access on this host")
	}
	r, err := CheckServer(ctx)
	if err != nil {
		return nil, err
	}
	if err = r.Err(); err != nil {
		return nil, err
	}
	if err = planFilter(ctx, &Change{}); err != nil {
		return nil, err
	}
	files, err := inspectInputs()
	if err != nil {
		return nil, err
	}
	s := &ServerSetup{Host: r.Host, Address: r.Address, saved: files}
	if s.HasConfig() {
		if s.Config, err = parse([]byte(files.config), "server"); err != nil {
			return nil, err
		}
		if err = s.CheckName(ctx, s.Config.Server); err != nil {
			return nil, err
		}
		if s.Config.AdminAccess == Loopback {
			if err = CheckLoopback(ctx); err != nil {
				return nil, err
			}
		}
	}
	if s.HasToken() && !validToken(strings.TrimSpace(files.token)) {
		return nil, errors.New("existing Cloudflare token is invalid. Check the protected file privately")
	}
	return s, nil
}

func (s *ServerSetup) CheckName(ctx context.Context, host string) error {
	if !ValidServer(host) {
		return errors.New("use a real lowercase management hostname including the domain, without https:// or a port")
	}
	progress.Report(ctx, "Checking management DNS for this Server")
	_, err := resolveServer(ctx, host, s.Address, false)
	return err
}

// SetToken treats the entire answer as private, including any source path.
func (s *ServerSetup) SetToken(answer string) error {
	if s.HasToken() {
		return errors.New("an existing credential cannot be replaced during setup")
	}
	if strings.HasPrefix(answer, "/") {
		data, err := setupFile(answer)
		if err != nil {
			return errors.New("use a protected absolute path to a root-owned regular file with mode 0600 and safe parents")
		}
		answer = strings.TrimSpace(data)
	}
	if !validToken(answer) {
		return errors.New("expected a dedicated token of 32–256 letters, digits, underscores or hyphens")
	}
	s.token = answer
	return nil
}

// Save is called only after a redacted review. Recheck under the host lock
// after an arbitrary think time. Each complete file is published once, so an
// interruption after the first file needs only the remaining answer.
func (s *ServerSetup) Save(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	unlock, err := state.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	current, err := ReadServerSetup(ctx)
	if err != nil {
		return err
	}
	if current.Host != s.Host || current.Address != s.Address || current.saved != s.saved {
		return errors.New("Server or private inputs changed during review. Start setup again")
	}
	var config []byte
	if !s.HasConfig() {
		config, err = yaml.Marshal(s.Config)
		if err != nil {
			return errors.New("cannot prepare Server settings")
		}
		if _, err = parse(config, "server"); err != nil {
			return err
		}
		if err = s.CheckName(ctx, s.Config.Server); err != nil {
			return err
		}
		if s.Config.AdminAccess == Loopback {
			if err = CheckLoopback(ctx); err != nil {
				return err
			}
		}
	}
	if !s.HasToken() && !validToken(s.token) {
		return errors.New("missing or invalid Cloudflare token")
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if !s.HasDirectory() {
		if err = state.NewPrivateDir(root); err != nil {
			return errors.New("cannot create a new private /etc/stacksmith directory. Check for changes")
		}
	}
	if err = state.CheckPrivateDir(root); err != nil {
		return err
	}
	if !s.HasConfig() {
		if err = state.WriteNew(SetupFile, config); err != nil {
			return err
		}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if !s.HasToken() {
		if err = state.WriteNew(TokenFile, []byte(s.token+"\n")); err != nil {
			return err
		}
	}
	verified, err := inspectInputs()
	if err != nil {
		return err
	}
	want := s.saved
	want.directory = true
	if !s.HasConfig() {
		want.config = string(config)
	}
	if !s.HasToken() {
		want.token = s.token + "\n"
	}
	if verified != want {
		return errors.New("saved Server inputs could not be confirmed. Check the private files before planning")
	}
	return nil
}
