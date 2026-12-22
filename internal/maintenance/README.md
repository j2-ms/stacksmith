# Maintenance ownership

The original Python implementation, service and timer from catalogue commit
`1bb1153` are embedded as source in `assets/`. Core inserts a policy extension
before Python's main entry point. It uses the original lock, transaction
journal, per-container identity checks, health checks and scoped rollback.
A script checksum distinguishes Core installations from the original.
The script and unit files on existing hosts are never rewritten.

## Actions

- `install` requires the bootstrap endpoint in the private file
  `/etc/stacksmith/status-url`. It refuses existing jobs, files or journals
  at canonical paths. It writes an isolated Python updater, systemd service,
  disabled timer and protected configuration. It runs preflight and never
  pulls or replaces an image. Failed installation may leave files for
  inspection. Resolve any partially installed files before retrying.
- `enable` is separate approval for the exact Core service and timer.
  It runs preflight before enabling the daily 04:00 UTC timer with up to
  15 minutes jitter. A missed persistent run may start immediately.
  Disable it with `sudo systemctl disable --now stacksmith-maintenance.timer`.
  This does not interrupt a running service or reverse completed work.
- `update` checks the configured core Traefik project and/or standalone
  Portainer Agent. The agent follows the running server's stable numeric
  version. A server-only installation needs no local agent. The operation
  preserves Portainer Server even when an existing legacy timer allows
  automatic server upgrades. Legacy timers retain their independent policy.
- `update-server` is a separate one-shot operation. It requires a matching
  verified backup from the recovery package. The plan binds to the receipt
  and running image. The updater rechecks the image before replacement.
  No timer installed here can take that branch. A failed or interrupted
  server migration requires manual recovery. Never just remove the journal
  or downgrade a possibly migrated database. While a transaction is pending,
  restore and recover can still stage archives for isolated verification.
  Neither action clears the journal or replaces live data.

Bootstrap uses the moving `portainer/portainer-ce:latest` and `traefik:latest`
tags expected by the updater and Traefik rollback. A fresh install can pull
a different major version. Record the image digests and check compatibility
before bootstrap. Pinned Compose projects require manual image management.

Use the normal CLI plan and approval controls for all actions. Before
installing, check for custom schedulers under other names. Core cannot
identify arbitrary automation by intent. It does not synchronize unrelated
jobs or run a fleet rollout. A successful local agent health check is not
proof of an authenticated Portainer connection.

## Prerequisites

Linux with systemd, root, Docker CLI and Engine, Python 3.10 or later and
a trusted nonredirecting HTTPS Portainer status endpoint. Agent updates
require the running standalone container named `portainer_agent`, a
`portainer/agent:X.Y.Z` image, bind mounts only, and TCP 9001 on IPv4
loopback. Preserve Tailscale forwarding and the same-host management network.
Core updates require a protected, root-owned Compose project, private
`.env`, matching service hashes and only Portainer and Traefik in that
project. An unrecognized or unsafe legacy installation remains observable
but cannot be mutated through this adapter.

Inspect service outcomes with `systemctl status stacksmith-maintenance.service`
and `journalctl -u stacksmith-maintenance.service`. For pending transactions,
retain `/var/lib/stacksmith-maintenance`, original images and stopped recovery
containers. Follow the installed updater's established recovery procedure.
The plan refuses to start new maintenance while a journal is pending.

## Tests

Run `go test ./internal/maintenance` and, on Linux,
`python3 -m unittest discover -s internal/maintenance/assets -v`.
Fixtures exercise the legacy transaction logic and the generated policy.
Live timers, actual Docker replacements and topology-specific route checks
need separate verification in an isolated environment.
