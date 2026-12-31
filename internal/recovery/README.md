# Backup and isolated restore

**Back up each service separately.** A Portainer backup covers Portainer's own state. To protect a deployed app, prepare its export first. To [rehearse a restore or recover on a replacement host](#stage-and-rehearse-a-restore), start with the backup receipt and the original repository password. To recover the Stacksmith CLI itself, use the [offline update check](../../docs/release.md#interruption-and-rollback).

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

The export must be a root-private file less than 24 hours old. Refresh both the export and version before each backup. Stacksmith checks the local Docker image ID, records a registry digest, and relies on the operator-provided application version for external exports. An image without a registry digest requires a separate recovery procedure. Preserve any required images, bind mounts, environment files, certificate keys and secondary service versions separately.

## Operation and verification

On the source Linux host, review the app, source and mounted destination. Substitute the app ID from your recovery settings for `portainer` to protect an export.

```sh
sudo stacksmith backup portainer
```

Press Enter to decide later or answer `y` to start. For a preview only, add `--plan`. After success, the local terminal shows the **snapshot ID** and exact receipt path. Keep a private off-host copy of `/var/lib/stacksmith/recovery/<target>/<snapshot>.json`. Retain the password separately. The ID in `--json` and `work` identifies the operation. Scripts must read the protected backup receipt and use its `Snapshot` field to select the backup.

After a disconnect, [check saved work](../../docs/work.md) and the private receipts before taking further action. `latest.json` can still point to an earlier verified backup. A failed capture can leave an unverified restic snapshot. Avoid selecting by timestamp alone. Keep an off-site or immutable copy beyond the source host's deletion authority. Retention, replication and pruning remain operator-controlled.

For a [local upgrade](../maintenance/README.md#upgrade-this-host), only a Portainer Server replacement requires a backup. Stacksmith compares `latest.json` with the saved snapshot receipt, verifies the host, container ID, image, administration origin and running version, then reads back that exact encrypted snapshot. The backup must be **less than 24 hours old** at replacement. The separate `update server` action also requires this check. Coordinate a window without competing writes or updates. A legacy scheduler retains its existing policy.

If the first backup is missing or the matching backup has expired, interactive `stacksmith upgrade` can offer a separate backup review. Confirm the destination and approve that backup first. After verification, review the proposed upgrade again. Withholding either approval leaves services running. With `--plan`, preview `sudo stacksmith backup portainer --plan` separately, then request a fresh upgrade plan after the approved backup completes.

If a receipt is unreadable, mismatched or damaged, stop and preserve the evidence. Check the Server identity, host clock, mounted repository, password and archive against an independently retained copy. For an intentional Server change, review a new backup separately after reconciling the previous generation. Never clear evidence to bypass the check.

Portainer receipts now record the Server instance ID. A database restore can change that ID even when the same container and image are running. Keep older receipts for recovery. A v0.4.0 receipt without the instance ID cannot establish upgrade eligibility. Confirm the Server and review a separate `sudo stacksmith backup portainer --plan` before replacing it. Keep a v0.5.0 reader for new receipts because v0.4.0 rejects unknown fields.

## Stage and rehearse a restore

Both commands below stage a private **plaintext** archive on the Linux Docker host. Choose protected storage and check available space. Live services and volumes stay in place. Use the app ID from the receipt in place of `portainer` for another service.

**On the original host**, review the snapshot selected from the latest local receipt. For a specific snapshot, use the `restore APP@SNAPSHOT` command shown after backup.

```sh
sudo stacksmith restore portainer --plan
```

**On a replacement host**, mount the original repository and restore the private settings and password. Staging needs no Portainer API key. In Bash, supply the full 64-character `Snapshot` value from the independently saved backup receipt.

```bash
read -r -p 'Snapshot ID from the backup receipt ' snapshot
sudo stacksmith recover "portainer@$snapshot" --plan
```

Older scripts can select the latest local receipt with bare `recover APP`. For a replacement host, always give the snapshot ID explicitly.

Check the preview and approve only the intended snapshot. The local result gives the archive and `VERIFIED.json` paths under `/var/lib/stacksmith/recovery/<target>/restore-<short-id>-*/`. The short ID is the first 12 characters of the snapshot ID.

If disconnected, check [saved work](../../docs/work.md), the operation journal and the staging directories for that snapshot. Each attempt gets a new directory. Preserve unfinished attempts for review. If you cannot identify the correct attempt or its matching verification file, stop before importing anything.

1. Compare `snapshot` and `sha256` in `VERIFIED.json` with `Snapshot` and `Checksum` in the off-host receipt. Stop on a mismatch.
2. Prepare an isolated Docker environment with fresh storage and the recorded compatible image. Block access to real agents, automation, scanner inputs and live data.
3. Import the staged Portainer archive through the fresh server's restore flow or follow the service's native importer runbook. Avoid extracting archives as root.
4. Verify login, representative data and permissions. Record the generation and rehearsal result. Remove the staged plaintext after the rehearsal. Require a separate cutover decision. Never start an older image against migrated production data.
