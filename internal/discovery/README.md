# Host discovery

A local observation is never permission to adopt, delete or upgrade a service.
`Collect` makes no external network probes. It reads the hostname, selected
Docker Engine metadata, systemd properties, Stacksmith updater metadata, and
local Tailscale status on Linux. Missing sources become named issues. A timeout
or cancelled context is an error.

- Docker inventory uses HTTP GET via `/var/run/docker.sock`. It ignores remote
  Docker contexts, asks the engine for its API version, lists all containers
  including stopped ones, inspects exact IDs and checks the ID list again.
  Do not grant Docker access solely for inspection. Socket access itself is
  administrative. Rootless engines on other sockets are outside this scope.
- `docker: true` means both lists agree and all inspections succeeded. This
  cannot detect every in-place change. Apply operations need their own fresh
  checks. Role uses recognized Portainer images, including stopped containers.
  `combined` means server and agent on the same machine.
- `owner` means observed metadata. Compose project and service labels indicate
  Compose. The conventional `/data/compose/` working directory suggests
  Portainer. An explicit `io.stacksmith.managed=true` label indicates
  Stacksmith. Labels are forgeable. Unidentified ownership remains unknown.
- Only identifier-like names and selected operational fields are retained.
  Docker inspection can include sensitive strings in memory. Raw environments,
  commands, labels, paths, health logs, Tailscale users, peers and journal
  contents are never included. The summary still contains private metadata
  such as hostnames, IPs, image references and volume names. Keep it private.
- `maintenance` separates boot enablement, timer state, the actual UTC next
  run, calendar, service state and last result. [Read the status fields](../../docs/operators.md#will-maintenance-run-again).
  Local discovery distinguishes retained component history from a live
  installation, pending work and unreadable or interrupted journals. When
  only private state remains, it probes any existing updater lock without
  creating one. Neither discovery nor a timer pause runs the updater.
  Alternate timers, cron jobs and third-party automation require operator review.
- Tailscale reporting covers the default node's [Serve status](https://tailscale.com/docs/reference/tailscale-cli/serve).
  Other service identities and external access policies require separate
  verification. A loopback result describes published bindings only.

`Diagnose` distinguishes passed, failed, recommendation and unverified. It
does not claim to test reachability from another host or restore a backup.
