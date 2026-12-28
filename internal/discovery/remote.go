package discovery

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"os/exec"
	"regexp"
	"sort"
	"time"

	"github.com/j2-ms/stacksmith/internal/progress"
)

//go:embed observe.py
var remoteProbe []byte
var sshName = regexp.MustCompile(`^([a-z_][a-z0-9_-]*@)?[a-zA-Z0-9][a-zA-Z0-9.-]{0,252}$`)

func ValidDestination(host string) bool { return sshName.MatchString(host) }

// InspectionError contains a bounded explanation produced here. Never pass
// SSH diagnostics, the remote response or process environment to callers.
type InspectionError struct {
	message string
	cause   error
}

func (e *InspectionError) Error() string { return e.message }
func (e *InspectionError) Unwrap() error { return e.cause }

// Observe performs an explicitly requested pre-installation inspection only.
// Its output is never accepted as an input to a plan or local mutation.
func Observe(ctx context.Context, host string) (Snapshot, error) {
	if !ValidDestination(host) {
		return Snapshot{}, errors.New("expected a destination like operator@compute")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "tailscale", "ssh", host, "/usr/bin/python3 -I -B -")
	cmd.WaitDelay = time.Second
	cmd.Stdin = bytes.NewReader(remoteProbe)
	var out cappedBuffer
	cmd.Stdout = &out
	if cmd.Start() != nil {
		if err := ctx.Err(); err != nil {
			return Snapshot{}, &InspectionError{"Interrupted before Tailscale SSH started. No connection requested.", err}
		}
		return Snapshot{}, &InspectionError{"Could not start local tailscale. Check the Tailscale installation and PATH on this machine.", nil}
	}
	progress.Report(ctx, "Inspecting "+host+" over Tailscale SSH")
	if cmd.Wait() != nil {
		switch ctx.Err() {
		case context.Canceled:
			return Snapshot{}, &InspectionError{"Interrupted during Tailscale SSH inspection. No change requested.", ctx.Err()}
		case context.DeadlineExceeded:
			return Snapshot{}, &InspectionError{"Tailscale SSH inspection timed out. Check connectivity to the destination.", ctx.Err()}
		default:
			return Snapshot{}, &InspectionError{"Tailscale SSH inspection failed. Check access and /usr/bin/python3 on the destination.", nil}
		}
	}
	progress.Report(ctx, "Checking the remote observation")
	s, err := decodeObservation(ctx, out.buf.Bytes())
	if err != nil {
		return Snapshot{}, &InspectionError{"Could not read the remote observation. Check the destination and its Python support.", nil}
	}
	return s, nil
}
func decodeObservation(ctx context.Context, data []byte) (Snapshot, error) {
	var v struct {
		Host, Arch, OS, Script, Service, Timer string
		Config, Tailscale, Serve               json.RawMessage
		Absent, Protected                      bool
		Containers                             []inspect
	}
	if json.Unmarshal(data, &v) != nil || !identifier.MatchString(v.Host) || !identifier.MatchString(v.Arch) || v.OS != "linux" {
		return Snapshot{}, errors.New("invalid remote observation")
	}
	s := Snapshot{SchemaVersion: 1, Host: v.Host, Arch: v.Arch, OS: v.OS, Role: "unknown", Issues: []string{"remote.journals-unverified", "remote.credentials-unverified"}, Containers: []Container{}}
	s.Docker = v.Containers != nil
	ids := map[string]bool{}
	server, agent := false, false
	for _, raw := range v.Containers {
		c, ok := container(raw)
		if !ok || !fullID.MatchString(raw.ID) || ids[raw.ID] {
			s.Docker = false
			s.issue("docker.metadata-incomplete")
			continue
		}
		ids[raw.ID] = true
		s.Containers = append(s.Containers, c)
		if c.Name != "portainer_agent__stacksmith_previous" {
			server = server || c.Kind == "portainer"
			agent = agent || c.Kind == "agent"
		}
	}
	sort.Slice(s.Containers, func(i, j int) bool { return s.Containers[i].Name < s.Containers[j].Name })
	if !s.Docker {
		s.issue("docker.list-incomplete")
	} else if server && agent {
		s.Role = "combined"
	} else if agent {
		s.Role = "agent"
	} else if server {
		s.Role = "server"
	}
	m := &s.Maintenance
	if !parseTimer([]byte(v.Timer), m) {
		s.issue("maintenance.timer-unknown")
	}
	unit := properties([]byte(v.Service))
	if unit["LoadState"] == "loaded" && identifier.MatchString(unit["Result"]) {
		m.ServiceResult = unit["Result"]
		m.Installed = true
	} else if unit["LoadState"] != "not-found" {
		s.issue("maintenance.service-unknown")
	}
	if fullID.MatchString(v.Script) {
		m.ScriptSHA256 = v.Script
		m.Installed = true
	} else if v.Script != "absent" {
		s.issue("maintenance.script-unreadable")
	}
	if !v.Absent {
		if !parseConfig(v.Config, m) {
			s.issue("maintenance.config-unreadable")
		} else {
			m.Installed = true
		}
		if m.Core {
			m.ProjectAccess = "unverified"
			if v.Protected {
				m.ProjectAccess = "remote-metadata-only"
			}
		}
	}
	observeTailscale(ctx, &s, probes{run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[0] == "status" {
			return v.Tailscale, nil
		}
		return v.Serve, nil
	}})
	sort.Strings(s.Issues)
	return s, nil
}
