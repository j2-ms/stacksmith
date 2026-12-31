package base

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestSavedSetupDistinguishesMaintenanceAndPartialInputs(t *testing.T) {
	const status, secret = root + "/status-url", root + "/agent-secret"
	const agent = "server: admin.orchard.test\n"
	const server = agent + "email: mira@orchard.test\nadminIPs: [100.64.0.21]\n"
	for _, tc := range []struct {
		name      string
		paths     []string
		bootstrap string
		want      SetupFiles
		fail      bool
	}{
		{"empty", nil, "", SetupFiles{}, false},
		{"maintenance", []string{status}, "", SetupFiles{StatusOnly: true}, false},
		{"project", []string{core}, "", SetupFiles{Project: true}, false},
		{"project with URL", []string{core, status}, "", SetupFiles{Project: true}, false},
		{"Agent with URL", []string{secret, status}, "", SetupFiles{Project: true}, false},
		{"URL and token", []string{TokenFile, status}, "", SetupFiles{Project: true}, false},
		{"leftover bootstrap", []string{SetupFile, status}, "invalid", SetupFiles{Project: true}, false},
		{"secret alone", []string{secret}, "", SetupFiles{Role: "agent", SecretOnly: true}, false},
		{"token alone", []string{TokenFile}, "", SetupFiles{Role: "server", SecretOnly: true}, false},
		{"both credentials without settings", []string{secret, TokenFile}, "", SetupFiles{MixedCredentials: true}, false},
		{"Agent with routing", []string{SetupFile, secret, TokenFile}, agent + "routing: true\nemail: owner@orchard.test\n", SetupFiles{Role: "agent"}, false},
		{"Agent settings", []string{SetupFile}, agent, SetupFiles{Role: "agent"}, false},
		{"Server settings", []string{SetupFile}, server, SetupFiles{Role: "server"}, false},
		{"invalid", []string{SetupFile}, "invalid", SetupFiles{}, true},
		{"unreadable", []string{SetupFile, secret}, "", SetupFiles{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			absent := func(path string) bool { return !slices.Contains(tc.paths, path) }
			files, err := savedSetup(absent, func(path string) ([]byte, error) {
				if path != SetupFile || tc.want.Project || tc.want.StatusOnly {
					t.Fatal("unexpected read", path)
				}
				if absent(path) {
					return nil, os.ErrNotExist
				}
				if tc.bootstrap == "" {
					return nil, os.ErrPermission
				}
				return []byte(tc.bootstrap), nil
			})
			if files != tc.want || (err != nil) != tc.fail || err != nil && !strings.Contains(err.Error(), SetupFile) {
				t.Fatal(files, err)
			}
		})
	}
}

func TestJoinInputCorrectionsKeepCredentialsPrivate(t *testing.T) {
	s := Setup{role: "join"}
	if err := s.CheckName(t.Context(), "admin.example.net"); err == nil || !strings.Contains(err.Error(), "real Portainer hostname") {
		t.Fatal(err)
	}
	if err := s.CheckName(t.Context(), "admin.orchard.test"); err != nil {
		t.Fatal(err)
	}
	const invalid = "private-invalid-value"
	if err := s.SetToken(invalid); err == nil || strings.Contains(err.Error(), invalid) || !strings.Contains(err.Error(), "existing AGENT_SECRET") {
		t.Fatal("shared credential correction must be private and refer to the existing Server")
	}
}

func TestGuidedCredentialsRecheckedBeforeCreatingMissingSettings(t *testing.T) {
	for _, first := range []string{AgentSecretFile, TokenFile} {
		paths := []string{first}
		absent := func(path string) bool { return !slices.Contains(paths, path) }
		if err := checkGuidedCredentials(absent); err != nil {
			t.Fatal("a single saved credential must remain usable", err)
		}
		paths = []string{AgentSecretFile, TokenFile}
		if err := checkGuidedCredentials(absent); err != ErrMixedCredentials {
			t.Fatal("another credential appeared during review", err)
		}
		paths = append(paths, SetupFile)
		if err := checkGuidedCredentials(absent); err != nil {
			t.Fatal("restoring settings should allow normal validation", err)
		}
	}
}
