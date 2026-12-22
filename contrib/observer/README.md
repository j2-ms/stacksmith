# Give an agent a health report

This optional Linux systemd timer runs a fixed, local `stacksmith brief --json` every five minutes. It publishes counts by check ID and outcome plus a timestamp, role, container count and Docker completeness. The reader gets no Docker API, control socket or command channel. Hostnames, logs, paths, labels, app names, free-form messages and credentials stay outside the file.

Review the units before installing on an authorized host. Use the trusted root-owned executable at `/usr/local/bin/stacksmith`. Reserve the dedicated group and runtime directory for this use only. For a new installation with no conflicting group, path or units, from a trusted checkout run

```sh
sudo groupadd --system stacksmith-observers
sudo install -o root -g root -m 0644 contrib/observer/stacksmith-observer.{service,timer} /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl start stacksmith-observer.service
sudo systemctl enable --now stacksmith-observer.timer
```

Give the dedicated harness service only `SupplementaryGroups=stacksmith-observers` for this report. For containerized readers mount only `/run/stacksmith-observer` read-only, matching the group ID. The file is replaced on refresh. Ensure the directory exists before starting the reader. Avoid exposing other runtime directories.

Read `/run/stacksmith-observer/health.json`. Require schema 1, a sensible UTC `observedAt` within ten minutes, the expected role and a complete Docker inventory. Escalate failed or unverified checks and unexpected changes to the principal. Missing, stale or partial observations never authorize an action. An unsuccessful collection can leave the previous report in place. Review the systemd journal and timer health separately.

To stop publishing, disable and stop the timer, stop the service and revoke reader access. Treat reports as private operational metadata. The timer grants no permission to plan, apply or deploy.
