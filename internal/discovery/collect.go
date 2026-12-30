package discovery

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"sort"
	"time"

	"github.com/j2-ms/stacksmith/internal/progress"
)

const MaxProbeBytes = 2 << 20

var identifier = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,254}$")

func LocalHostname() (string, error) {
	host, err := os.Hostname()
	if err != nil || !identifier.MatchString(host) {
		return "", errors.New("cannot establish a safe host name")
	}
	return host, nil
}

// Collect addresses the local Linux host only. An unavailable data source is
// represented as an issue and never treated as evidence of an empty host.
func Collect(ctx context.Context) (Snapshot, error) {
	host, err := LocalHostname()
	if err != nil {
		return Snapshot{}, err
	}
	return collect(ctx, Snapshot{Host: host, OS: runtime.GOOS, Arch: runtime.GOARCH}, localProbes())
}

// CollectMaintenance is enough to pause the timer. That should still be
// possible while Docker is stopped or the host is disconnected for a rebuild.
func CollectMaintenance(ctx context.Context) (Snapshot, error) {
	host, err := LocalHostname()
	if err != nil {
		return Snapshot{}, err
	}
	s := Snapshot{SchemaVersion: 1, Host: host, OS: runtime.GOOS, Arch: runtime.GOARCH}
	if s.OS != "linux" {
		return s, errors.New("maintenance requires a Linux host")
	}
	progress.Report(ctx, "Checking the maintenance timer and service on "+s.Host)
	observeMaintenance(ctx, &s, localProbes())
	sort.Strings(s.Issues)
	return s, ctx.Err()
}

type probes struct {
	docker           func(context.Context, string, any) error
	run              func(context.Context, string, ...string) ([]byte, error)
	read             func(string) ([]byte, error)
	maintenancePaths func(*Snapshot)
}

func localProbes() probes {
	return probes{docker: dockerReader(), run: command, read: readFile, maintenancePaths: checkMaintenancePaths}
}

func collect(ctx context.Context, s Snapshot, p probes) (Snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	s.SchemaVersion = 1
	s.Role = "unknown"
	s.Containers = []Container{}
	s.Issues = []string{}
	s.Maintenance.Pending = []string{}
	s.Tailscale.IPs = []string{}
	s.Tailscale.ServeTCP = []int{}
	if s.OS != "linux" {
		s.issue("host.unsupported")
	} else {
		progress.Report(ctx, "Checking Docker, maintenance and Tailscale on "+s.Host)
		observeDocker(ctx, &s, p)
		observeMaintenance(ctx, &s, p)
		observeTailscale(ctx, &s, p)
	}
	sort.Strings(s.Issues)
	return s, ctx.Err()
}

func (s *Snapshot) issue(id string) {
	for _, old := range s.Issues {
		if old == id {
			return
		}
	}
	s.Issues = append(s.Issues, id)
}

var errProbe = errors.New("local data source unavailable or invalid")

// Prevent unexpected binaries, shell profiles, PATH and configuration overrides.
// Both systemctl and tailscale run with fixed arguments and no user input.
func command(ctx context.Context, exe string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/"+exe, args...)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C", "TZ=UTC", "SYSTEMD_COLORS=0"}
	cmd.Dir = "/"
	cmd.WaitDelay = time.Second
	var out cappedBuffer
	cmd.Stdout = &out
	if cmd.Run() != nil {
		return nil, errProbe
	}
	return out.buf.Bytes(), nil
}

type cappedBuffer struct{ buf bytes.Buffer }

func (w *cappedBuffer) Write(b []byte) (int, error) {
	if w.buf.Len()+len(b) > MaxProbeBytes {
		return 0, errProbe
	}
	return w.buf.Write(b)
}

func limitedRead(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxProbeBytes+1))
	if err != nil || len(data) > MaxProbeBytes {
		return nil, errProbe
	}
	return data, nil
}

func readFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 || !rootOwned(info) {
		return nil, errProbe
	}
	f, err := openReadOnly(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info2, err := f.Stat()
	if err != nil || !os.SameFile(info, info2) {
		return nil, errProbe
	}
	return limitedRead(f)
}
