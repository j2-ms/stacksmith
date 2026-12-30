# Backup and isolated restore

Stacksmith streams a native [Portainer Server archive](https://github.com/portainer/portainer/blob/develop/api/http/handler/backup/backup.go) or an application-consistent export to an existing [restic](https://restic.readthedocs.io/en/stable/) repository. Backup reads back the **exact snapshot**, compares the SHA-256 checksum and checks the gzip trailer, tar headers and payload. Portainer backups must include a nonempty `portainer.db`. This establishes archive integrity. Prove application recovery separately with an isolated rehearsal.

## Provision once

Install `/usr/bin/restic` and `/usr/bin/docker` on the Docker host. Use a private, independently retained repository on a mounted backup device. Use a dedicated repository and a different password for each target. Keep the recovery password independently in a password manager. Never put a password or API key in an argument, a catalogue, or fleet exports.

Create `/etc/stacksmith/recovery` as root with mode 0700. The directory and all ancestor directories of recovery inputs must be root-owned, without symlinks or group/world write access. Create files below with mode 0600. Replace example paths with canonical absolute paths. Reuse existing repositories and passwords when recovering an existing machine.

For Portainer, place these files in that directory.

| File | Contents |
| --- | --- |
| `portainer.json` | `{"repository":"/mnt/backup/portainer","server":"https://mgmt.example.com"}` with the administration origin below |
| `portainer.password` | One line containing an independently generated strong restic password, at least 16 bytes |
| `portainer.api-key` | Portainer administrator API key used only for `POST /api/backup` |

Choose the **local** Server's administration origin to match its [installed access mode](../../docs/bootstrap.md#separate-management-access).

| Mode | `server` example | Required access from this host |
| --- | --- | --- |
| Administrator devices | `https://mgmt.example.com` | This Server's own Tailscale IPv4 address must already be approved for administration. Status access alone is insufficient. |
| Loopback | `https://mgmt.example.com:9443` | Stacksmith connects directly to `127.0.0.1:9443`. Keep the DNS name for HTTPS, even locally. |

Both modes use `https://mgmt.example.com/api/status` for the separate status check on port 443. Keep the installed status URL and any updater configuration consistent. The name must resolve to this Server's Tailscale IPv4 address. Stacksmith pins each connection to the expected address, checks the certificate, ignores proxy settings and refuses redirects. It compares the running version and Server instance on both the status route and `GET /api/system/status` through the administration route. Neither check receives a key. An approved backup sends the key only to `POST /api/backup` on the verified administration route. If verification fails, check the installed policy with its owner. Stacksmith leaves access unchanged.

Native backups may briefly delay writes. The Server may create temporary archive files on its own storage. Protect the admin credential as host-level access. The isolated restore step needs only the repository and its password.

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

For a [local upgrade](../maintenance/README.md#upgrade-this-host), only a Portainer Server replacement requires a backup. Stacksmith compares `latest.json` with the saved snapshot receipt, verifies the host, container ID, image, administration origin and running version, then reads back that exact encrypted snapshot. The backup must be **less than 24 hours old** at replacement. The separate `update server` action also requires this check. Coordinate a window without competing writes or updates. A legacy scheduler retains its existing policy.

If the first backup is missing or the matching backup has expired, interactive `stacksmith upgrade` can offer a separate backup review. Confirm the destination and approve that backup first. After verification, review the proposed upgrade again. Withholding either approval leaves services running. With `--plan`, preview `sudo stacksmith backup portainer --plan` separately, then request a fresh upgrade plan after the approved backup completes.

If a receipt is unreadable, mismatched or damaged, stop and preserve the evidence. Check the Server identity, host clock, mounted repository, password and archive against an independently retained copy. For an intentional Server change, review a new backup separately after reconciling the previous generation. Never clear evidence to bypass the check.

Portainer receipts now record the Server instance ID. A database restore can change that ID even when the same container and image are running. Keep older receipts for recovery. A v0.4.0 receipt without the instance ID cannot establish upgrade eligibility. Confirm the Server and review a separate `sudo stacksmith backup portainer --plan` before replacing it. Keep a v0.5.0 reader for new receipts because v0.4.0 rejects unknown fields.

For local staging use `restore portainer`. On a replacement Linux Docker host with the repository mounted and private credentials restored, use `recover portainer@<full-64-character-snapshot-id>`. For a different application, replace the service name. Both commands only stage a private compressed archive under `/var/lib/stacksmith/recovery/<target>/restore-<short-id>-*/`. A verified generation has a sibling `VERIFIED.json`. Discard incomplete attempts after review. Restore stages plaintext, so use protected storage and remove it after the rehearsal.

1. Compare the snapshot ID and SHA-256 digest with the off-host receipt.
2. Prepare an isolated Docker environment with fresh storage and the recorded compatible image. Block access to real agents, automation, scanner inputs and live data.
3. Import the staged Portainer archive through the fresh server's restore flow or follow the service's native importer runbook. Avoid extracting archives as root.
4. Verify login, representative data and permissions. Record the generation and rehearsal result. Require a separate cutover decision. Never start an older image against migrated production data.
