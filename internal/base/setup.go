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

var ErrServerInputs = errors.New("Some Server settings are missing. Use guided setup on this host or supply the private bootstrap file and Cloudflare token.")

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
	role          string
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

// SetupFiles describes local hints only. The selected task still validates
// the settings, credentials and host before using them.
type SetupFiles struct {
	Role                            string
	Project, StatusOnly, SecretOnly bool
}

func SavedSetup() (SetupFiles, error) {
	if err := state.CheckPath(root, false); errors.Is(err, os.ErrNotExist) {
		return SetupFiles{}, nil
	} else if err != nil {
		return SetupFiles{}, errors.New("Cannot check /etc/stacksmith. Preserve the directory and check its owner and permissions.")
	}
	return savedSetup(vacant, state.Read)
}

func savedSetup(absent func(string) bool, read func(string) ([]byte, error)) (SetupFiles, error) {
	const secret = root + "/agent-secret"
	// Maintenance can use a status URL without owning an installation.
	// Never infer a login destination from leftover bootstrap settings.
	if !absent(core) {
		return SetupFiles{Project: true}, nil
	}
	if !absent(root + "/status-url") {
		if absent(SetupFile) && absent(secret) && absent(TokenFile) {
			return SetupFiles{StatusOnly: true}, nil
		}
		return SetupFiles{Project: true}, nil
	}
	data, err := read(SetupFile)
	if errors.Is(err, os.ErrNotExist) {
		switch {
		case !absent(secret):
			return SetupFiles{Role: "agent", SecretOnly: true}, nil
		case !absent(TokenFile):
			return SetupFiles{Role: "server"}, nil
		default:
			return SetupFiles{}, nil
		}
	}
	if err == nil {
		if _, err = parse(data, "server"); err == nil {
			return SetupFiles{Role: "server"}, nil
		}
		if _, err = parse(data, "join"); err == nil {
			return SetupFiles{Role: "agent"}, nil
		}
	}
	return SetupFiles{}, errors.New("Cannot reuse the protected bootstrap settings. Preserve /etc/stacksmith/bootstrap.yml and check its format, owner and permissions.")
}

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
		return files, errors.New("Check /etc/stacksmith. Use a root-owned directory with mode 0700 and no symbolic links.")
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
			return files, errors.New("Preserve and check " + file.path + ". Use a nonempty root-owned regular file with mode 0600.")
		}
		*file.data = value
	}
	return files, nil
}

func ReadServerSetup(ctx context.Context, role string) (*ServerSetup, error) {
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		return nil, errors.New("Stacksmith needs administrator access on this Linux host to check and save the private settings.")
	}
	if role != "server" && role != "combined" {
		return nil, errors.New("Choose Server or Server with a local Agent.")
	}
	r, err := checkRoleReadiness(ctx, role)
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
	s := &ServerSetup{Host: r.Host, Address: r.Address, role: role, saved: files}
	if s.HasConfig() {
		if s.Config, err = parse([]byte(files.config), role); err != nil {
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
		return nil, errors.New("The Cloudflare token is invalid. Check the protected file privately.")
	}
	return s, nil
}

func (s *ServerSetup) CheckName(ctx context.Context, host string) error {
	if !ValidServer(host) {
		return errors.New("Use the full lowercase management name, including the domain, without https:// or a port.")
	}
	progress.Report(ctx, "Checking management DNS for this Server")
	_, err := ResolveServer(ctx, host, s.Address, false)
	return err
}

// SetToken treats the entire answer as private, including any source path.
func (s *ServerSetup) SetToken(answer string) error {
	if s.HasToken() {
		return errors.New("Setup cannot replace an existing credential.")
	}
	if strings.HasPrefix(answer, "/") {
		data, err := setupFile(answer)
		if err != nil {
			return errors.New("Use an absolute path to a root-owned regular file with mode 0600 and protected parent directories.")
		}
		answer = strings.TrimSpace(data)
	}
	if !validToken(answer) {
		return errors.New("Use a dedicated token of 32 to 256 letters, digits, underscores or hyphens.")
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
	current, err := ReadServerSetup(ctx, s.role)
	if err != nil {
		return err
	}
	if current.Host != s.Host || current.Address != s.Address || current.saved != s.saved {
		return errors.New("The Server or its private inputs changed during review. Check the settings and start setup again.")
	}
	var config []byte
	if !s.HasConfig() {
		config, err = yaml.Marshal(s.Config)
		if err != nil {
			return errors.New("Could not prepare the Server settings. Check the answers.")
		}
		if _, err = parse(config, s.role); err != nil {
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
		return errors.New("The Cloudflare token is missing or invalid. Check the protected file privately.")
	}
	return s.publish(ctx, config, createInput, inspectInputs)
}

func createInput(path string, data []byte) error {
	if path == root {
		return state.NewPrivateDir(root)
	}
	if err := state.CheckPrivateDir(root); err != nil {
		return err
	}
	return state.WriteNew(path, data)
}

// Advance the recorded state only after each exclusive write and directory
// sync. A failed sync can leave a file on disk. Never retry it here.
func (s *ServerSetup) publish(ctx context.Context, config []byte, create func(string, []byte) error, inspect func() (existingInputs, error)) error {
	write := func(path string, data []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		progress.Report(ctx, "Saving "+path)
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := create(path, data); err != nil {
			return errors.New("Could not confirm the write to " + path + ". Keep any file there for review.")
		}
		return nil
	}
	if !s.HasDirectory() {
		if err := write(root, nil); err != nil {
			return err
		}
		s.saved.directory = true
	}
	if !s.HasConfig() {
		if err := write(SetupFile, config); err != nil {
			return err
		}
		s.saved.config = string(config)
	}
	if !s.HasToken() {
		if err := write(TokenFile, []byte(s.token+"\n")); err != nil {
			return err
		}
		s.saved.token = s.token + "\n"
	}
	verified, err := inspect()
	if err != nil {
		return err
	}
	if verified != s.saved {
		return errors.New("The saved settings differ from the review. Check the private files before planning.")
	}
	return ctx.Err()
}
