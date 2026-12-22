# Backup and isolated restore

Stacksmith streams a native [Portainer Server archive](https://github.com/portainer/portainer/blob/develop/api/http/handler/backup/backup.go) or an application-consistent export to an existing [restic](https://restic.readthedocs.io/en/stable/) repository. Backup reads back the **exact snapshot**, compares the SHA-256 checksum and checks the gzip trailer, tar headers and payload. Portainer backups must include a nonempty `portainer.db`. This establishes archive integrity. Prove application recovery separately with an isolated rehearsal.

## Provision once

Install `/usr/bin/restic` and `/usr/bin/docker` on the Docker host. Use a private, independently retained repository on a mounted backup device. Use a dedicated repository and a different password for each target. Keep the recovery password independently in a password manager. Never put a password or API key in an argument, a catalogue, or fleet exports.

Create `/etc/stacksmith/recovery` as root with mode 0700. The directory and all ancestor directories of recovery inputs must be root-owned, without symlinks or group/world write access. Create files below with mode 0600. Replace example paths with canonical absolute paths. Reuse existing repositories and passwords when recovering an existing machine.

For Portainer, place these files in that directory.

| File | Contents |
| --- | --- |
| `portainer.json` | `{"repository":"/mnt/backup/portainer","server":"https://mgmt.example.com"}` |
| `portainer.password` | One line containing an independently generated strong restic password, at least 16 bytes |
| `portainer.api-key` | Portainer administrator API key used only for `POST /api/backup` |

The HTTPS origin must identify the **local** Portainer server. Verify its identity independently. If configured, the maintenance status URL must match. The client checks the HTTPS certificate, ignores proxy environment variables and refuses redirects. Native backups involve an administrative API request and may briefly delay writes. The server may create temporary archive files on its own storage. Protect the admin credential as host-level access. The isolated restore step needs only the repository and its password.

For a **new** repository, first ensure the intended backup device is mounted. In a private root shell with `umask 077`, initialize it once.

```sh
restic --repo /mnt/backup/portainer \
  --password-file /etc/stacksmith/recovery/portainer.password init
```

For another application, stage a **complete, application-consistent** gzip-compressed tar archive of its official export or quiesced data using the service runbook. Only regular files and directories are accepted. Include required database dumps, attachments and recovery metadata. Supply the running application version and primary container name. Never point this at live database files. For example, create `paperless.password` and `paperless.json` with settings like these.

```json
{
  "repository": "/mnt/backup/paperless",
  "container": "stacksmith_paperless",
  "version": "2.18.0",
  "export": "/srv/private-backups/paperless-export.tar.gz"
}
```

The export must be a root-private file less than 24 hours old. Refresh both the export and version before each backup. Stacksmith checks the local Docker image ID, records a registry digest, and relies on the operator-provided application version for external exports. An image without a registry digest requires a separate recovery procedure. Preserve any required images, bind mounts, environment files, certificate keys and secondary service versions separately. A Portainer archive covers Portainer's own state, not deployed workloads.

## Operation and verification

Use the CLI plan/apply workflow with `backup portainer` or `backup paperless`. Verify the destination before approving. After success, preserve a copy of `/var/lib/stacksmith/recovery/<target>/<snapshot>.json` and the independently stored password. `latest.json` is the local receipt for the last verified snapshot. A failed capture can leave an unverified restic snapshot. Avoid selecting by timestamp alone. Keep an off-site or immutable copy beyond the source host's deletion authority. Retention, replication and pruning remain operator-controlled.

The explicit Core Portainer update gate re-reads the encrypted snapshot. It requires matching host, running container ID, image, origin and a receipt under 24 hours old. Coordinate maintenance in a write-quiescent window. This gate does not change an already installed legacy scheduler. Do not run independent updaters concurrently.

For local staging use `restore portainer`. On a replacement Linux Docker host with the repository mounted and private credentials restored, use `recover portainer@<full-64-character-snapshot-id>`. For a different application, replace the service name. Both commands only stage a private compressed archive under `/var/lib/stacksmith/recovery/<target>/restore-<short-id>-*/`. A verified generation has a sibling `VERIFIED.json`. Discard incomplete attempts after review. Restore stages plaintext, so use protected storage and remove it after the rehearsal.

1. Compare the snapshot ID and SHA-256 digest with the off-host receipt.
2. Prepare an isolated Docker environment with fresh storage and the recorded compatible image. Block access to real agents, automation, scanner inputs and live data.
3. Import the staged Portainer archive through the fresh server's restore flow or follow the service's native importer runbook. Avoid extracting archives as root.
4. Verify login, representative data and permissions. Record the generation and rehearsal result. Require a separate cutover decision. Never start an older image against migrated production data.

For a disposable integration test, run `go test -count=1 -run TestRestic ./internal/recovery` with restic installed. It initializes a temporary repository, exercises encrypted backup and exact readback, and checks rejection of invalid payloads and passwords.
