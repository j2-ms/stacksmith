package base

import (
	"context"
	"errors"
	"os"
	"runtime"
	"slices"
	"strings"

	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/state"
	"go.yaml.in/yaml/v3"
)

var ErrServerInputs = errors.New("Some Server settings are missing. Use guided setup on this host or supply the private bootstrap file and Cloudflare token.")
var ErrAgentForwarding = errors.New("The selected settings request Tailscale forwarding. No Server contacted. Remove forwardAgent to manage the private connection yourself. To enable forwarding, restrict TCP 9001 to the Server, supply both private files and use the Server hostname with join and --plan.")
var ErrMixedCredentials = errors.New("Found both an Agent secret and a Cloudflare token without " + SetupFile + ". I can't tell whether the Agent needs local routing. Keep both credentials. Restore the intended settings or review the original --config path before continuing.")

const (
	SetupDir        = root
	SetupFile       = bootstrapPath
	TokenFile       = root + "/cloudflare-token"
	AgentSecretFile = root + "/agent-secret"
)

// Setup holds answers in memory only. No credential or credential
// source path goes into the request, the review or the plan.
type Setup struct {
	Host, Address string
	Config        Config
	role          string
	saved         existingInputs
	token         string
	reselect      bool
}

type existingInputs struct {
	directory     bool
	config, token string
	routingDigest string
}

func (s *Setup) HasConfig() bool    { return s.saved.config != "" }
func (s *Setup) HasToken() bool     { return s.saved.token != "" }
func (s *Setup) HasDirectory() bool { return s.saved.directory }
func (s *Setup) NeedsDevices() bool { return s.reselect }

func (s *Setup) CredentialPath() string {
	if s.role == "join" {
		return AgentSecretFile
	}
	return TokenFile
}

// Only an interactive join using the standard paths can fill missing
// inputs. An unreadable file or an explicit selection is never replaced.
func AgentInputsMissing() bool {
	return vacant(SetupFile) || vacant(AgentSecretFile)
}

// SetupFiles describes local hints only. The selected task still validates
// the settings, credentials and host before using them.
type SetupFiles struct {
	Role                            string
	Project, StatusOnly, SecretOnly bool
	MixedCredentials                bool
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
	// Maintenance can use a status URL without owning an installation.
	// Never infer a login destination from leftover bootstrap settings.
	if !absent(core) {
		return SetupFiles{Project: true}, nil
	}
	if !absent(root + "/status-url") {
		if absent(SetupFile) && absent(AgentSecretFile) && absent(TokenFile) {
			return SetupFiles{StatusOnly: true}, nil
		}
		return SetupFiles{Project: true}, nil
	}
	data, err := read(SetupFile)
	if errors.Is(err, os.ErrNotExist) {
		return credentialHints(absent), nil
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

// A routed Agent also uses a DNS token. Without the settings file, the
// credentials alone cannot tell us whether to include local routing.
func credentialHints(absent func(string) bool) SetupFiles {
	secret, token := !absent(AgentSecretFile), !absent(TokenFile)
	switch {
	case secret && token:
		return SetupFiles{MixedCredentials: true}
	case secret:
		return SetupFiles{Role: "agent", SecretOnly: true}
	case token:
		return SetupFiles{Role: "server", SecretOnly: true}
	default:
		return SetupFiles{}
	}
}

// Direct join and init --setup can skip rediscovery. Only guard creation
// of missing defaults. A restored file explicitly specifies routing.
func checkGuidedCredentials(absent func(string) bool) error {
	if absent(SetupFile) && credentialHints(absent).MixedCredentials {
		return ErrMixedCredentials
	}
	return nil
}

// Guided setup has fixed destinations. Existing inputs must meet the same
// exact mode contract as the files we create. Never repair permissions.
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

func optionalSetupFile(path string) (string, error) {
	value, err := setupFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", errors.New("Preserve and check " + path + ". Use a nonempty root-owned regular file with mode 0600.")
	}
	return value, nil
}

func inspectSettings() (existingInputs, error) {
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
	files.config, err = optionalSetupFile(SetupFile)
	return files, err
}

func (s *Setup) inspectInputs() (existingInputs, error) {
	files, err := inspectSettings()
	if err == nil {
		err = s.inspectCredentials(&files)
	}
	return files, err
}

func (s *Setup) inspectCredentials(files *existingInputs) error {
	if !files.directory {
		return nil
	}
	if s.role == "join" && s.Config.Routing {
		token, err := optionalSetupFile(TokenFile)
		if err != nil {
			return err
		}
		if token == "" {
			return errRoutingToken
		}
		if !validToken(strings.TrimSpace(token)) {
			return errors.New("Check the private credential in " + TokenFile + ".")
		}
		files.routingDigest = plan.Digest(token)
	}
	var err error
	files.token, err = optionalSetupFile(s.CredentialPath())
	return err
}

func (s *Setup) checkReadiness(ctx context.Context) error {
	c := Change{Target: s.role, ServerConfig: s.Config}
	r, err := checkRoleReadiness(ctx, c)
	if err != nil {
		return err
	}
	if err := r.Err(); err != nil {
		return err
	}
	s.Host, s.Address = r.Host, r.Address
	if c.routing() {
		return planFilter(ctx, &c)
	}
	return nil
}

func ReadSetup(ctx context.Context, role string) (*Setup, error) {
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		return nil, errors.New("Stacksmith needs administrator access on this Linux host to check and save the private settings.")
	}
	if role != "server" && role != "combined" && role != "join" {
		return nil, errors.New("Choose Server, Server with a local Agent or a standalone Agent.")
	}
	// Save repeats this under the host lock after the operator's review.
	if err := checkGuidedCredentials(vacant); err != nil {
		return nil, err
	}
	s := &Setup{role: role}
	// Only an Agent needs its settings to decide whether to check Traefik.
	// Check the selected role before reading or collecting its credential.
	if role != "join" {
		if err := s.checkReadiness(ctx); err != nil {
			return nil, err
		}
	}
	files, err := inspectSettings()
	if err != nil {
		return nil, err
	}
	s.saved = files
	if s.HasConfig() {
		if s.Config, err = parse([]byte(files.config), role); err != nil {
			return nil, err
		}
		if s.Config.Forward {
			return nil, ErrAgentForwarding
		}
	}
	if role == "join" {
		if err := s.checkReadiness(ctx); err != nil {
			return nil, err
		}
	}
	if err := s.inspectCredentials(&s.saved); err != nil {
		return nil, err
	}
	if s.HasConfig() && role != "join" {
		if err = s.CheckName(ctx, s.Config.Server); err != nil {
			return nil, err
		}
		if s.Config.AdminAccess == Loopback {
			if err = CheckLoopback(ctx); err != nil {
				return nil, err
			}
		}
		if err := s.Config.verifyDevices(ctx, s.Address); err != nil {
			if !errors.Is(err, ErrDevicesChanged) {
				return nil, err
			}
			s.reselect = true
		}
	}
	if s.HasToken() && !validToken(strings.TrimSpace(s.saved.token)) {
		return nil, errors.New("Check the private credential in " + s.CredentialPath() + ".")
	}
	return s, nil
}

func (s *Setup) CheckName(ctx context.Context, host string) error {
	if !ValidServer(host) {
		if placeholder(strings.ToLower(host)) {
			return errors.New("Replace the example with your real Portainer hostname.")
		}
		return errors.New("Use the full lowercase name without https://, a path or a port.")
	}
	if s.role == "join" {
		// A destination is not consent to resolve or contact it.
		return nil
	}
	progress.Report(ctx, "Checking DNS for the Portainer hostname")
	_, err := ResolveServer(ctx, host, s.Address, false)
	return err
}

// SetToken treats the entire answer as private, including any source path.
func (s *Setup) SetToken(answer string) error {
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
		return errors.New(tokenGuidance(s.role))
	}
	s.token = answer
	return nil
}

// Save is called only after a redacted review. Recheck under the host lock
// after an arbitrary think time. Each complete file is published once, so an
// interruption after the first file needs only the remaining answer.
func (s *Setup) Save(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	unlock, err := state.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	current, err := ReadSetup(ctx, s.role)
	if err != nil {
		return err
	}
	if current.Host != s.Host || current.Address != s.Address || current.saved != s.saved {
		return errors.New("The host or its private inputs changed during review. Check the settings and start setup again.")
	}
	var config []byte
	if !s.HasConfig() || s.reselect {
		if s.reselect {
			// Only replace a generated, uninstalled device selection. Keep
			// unrelated answers and refuse to rewrite custom YAML or comments.
			if err := s.checkCorrection(current.Config); err != nil {
				return err
			}
		}
		config, err = yaml.Marshal(s.Config)
		if err != nil {
			return errors.New("Could not prepare private settings. Check the answers.")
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
		return errors.New("The private credential is missing or invalid.")
	}
	if err := s.Config.verifyDevices(ctx, s.Address); err != nil {
		return err
	}
	if s.reselect {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := state.ReplaceReviewed(SetupFile, []byte(s.saved.config), config); err != nil {
			return errors.New("Could not confirm the revised browser devices. Check the private settings before continuing.")
		}
		s.saved.config, s.reselect = string(config), false
	}
	return s.publish(ctx, config, createInput, s.inspectInputs)
}

func (s *Setup) checkCorrection(old Config) error {
	b, err := yaml.Marshal(old)
	if err != nil || (len(old.Devices) == 0 && old.AccessHost == "") || string(b) != s.saved.config {
		return errors.New("Preserve the custom bootstrap file. Review browserDevices and adminIPs privately before trying again.")
	}
	if old.Server != s.Config.Server || old.Email != s.Config.Email || old.Routing != s.Config.Routing ||
		old.Forward != s.Config.Forward || !slices.Equal(old.AgentIPs, s.Config.AgentIPs) {
		return errors.New("Only the reviewed browser access may change. Check the saved settings before continuing.")
	}
	return nil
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
func (s *Setup) publish(ctx context.Context, config []byte, create func(string, []byte) error, inspect func() (existingInputs, error)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	progress.Report(ctx, "Saving and checking private setup files")
	write := func(path string, data []byte) error {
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
		if err := write(s.CredentialPath(), []byte(s.token+"\n")); err != nil {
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
