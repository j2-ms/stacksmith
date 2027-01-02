# Bring up a new host

Run [`stacksmith setup`](#guided-server-setup) on the Docker host. Choose to run Portainer here or [connect this host](#join-an-agent) to an existing Server. After a disconnect or CLI reinstall, use the same command to [find earlier work](#continue-setup).

For a new Server, you can [check prerequisites separately](#check-server-readiness). To inspect an existing host, start with `stacksmith status` and `stacksmith doctor` as your usual user. If private checks are incomplete, [confirm that sudo selects the verified CLI](release.md#find-the-active-copy) before repeating them with sudo. You can [record a baseline](operators.md#baseline-a-host) without changing who manages the services.

To repurpose a former Agent, [retire its legacy updater](../internal/maintenance/README.md#retire-a-legacy-updater) separately. Pausing it or recording a baseline leaves the installation in place. Setup never replaces it.

| Choose | Local Docker administration | HTTPS |
| --- | --- | --- |
| `init server` | Server has the Docker socket | Portainer and apps |
| `init combined` | A separate, version-matched Agent has the socket. Register `portainer_agent:9001` from the local Server over `stacksmith_management`. | Portainer and apps |
| `join` or `join <server>` | Standalone Agent for a remote Server, isolated on `stacksmith_agent` | Optional apps only |
| `init filter` | No management changes | Installs just the socket filter for an existing Traefik deployment |

## Before a plan

Use Linux with systemd, a [verified root-owned CLI](release.md#first-install) at `/usr/local/bin/stacksmith`, Docker Engine and Tailscale. Agent hosts need Engine 28 or later and standard storage at `/var/lib/docker`. Routing needs Compose v2 with `up --wait` and `systemd-analyze`.

### Check Server readiness

Setup checks the host for you. To see a separate report before choosing a role, run this from your usual login.

```sh
stacksmith init server --check
```

The check reads no bootstrap settings or credentials, saves no plan and starts or stops no service. It never requests administrator access. If your account cannot see a resource, it remains **unchecked**. An administrator can repeat the check. Planning repeats it before setup. Use `stacksmith doctor` for the health of an existing installation.

- Even with no containers, the volumes `stacksmith_traefik-certificates` and `stacksmith_portainer-data` or the network `stacksmith_management` may still exist. Preserve them and establish ownership before any migration.
- Traefik needs TCP 80 and 443 on the Server's Tailscale IPv4 and `127.0.0.2`, plus `127.0.0.2:8082` for health checks. Stacksmith briefly binds and releases each address without listening or connecting. A wildcard or dual-stack listener that occupies the address blocks setup. A listener on a different specific address can coexist.
- Stacksmith also checks Docker's published ports and Traefik labels, Tailscale Serve, maintenance and reserved paths. Docker wildcard publications are treated conservatively even when a host listener is absent. Planning checks any additional ports required by the selected role or access policy.

The report lists all **blocked** resources and **unchecked** evidence. Add `--verbose` to include clear checks. Exit 0 means local checks passed at that moment. Exit 2 means at least one check was blocked or unchecked. Exit 1 means the request failed. Planning and apply refuse conflicts or incomplete evidence with exit 1.

For automation, add `--json`. Read `schemaVersion: 1`, `host`, the detected `address` when available and `checks[]`. Each check has an `id`, `resource`, `status` (`clear`, `blocked` or `unchecked`) and an optional `message`. Keep host details private.

Apply checks again before making changes. No port stays reserved. If another listener appears later, [check for a partial installation](#filter-only-and-partial-failures) and identify its owner before acting. Never stop a service just to clear a check.

### Management DNS and credentials

Choose the **Portainer hostname**, the full DNS name you will enter at setup. Use an A record pointing to the Server’s Tailscale IPv4 or a CNAME pointing to a hostname that resolves to it. A working alias can stay in place. Set the Cloudflare proxy status to **DNS only** for each record. For a Server at `100.64.0.1`, choose one of the following. Replace the example domain and addresses with your own.

| Choice | Portainer hostname | Host record |
| --- | --- | --- |
| Direct | `admin.example.net A 100.64.0.1` | No second record needed |
| Alias | `admin.example.net CNAME host.example.net` | `host.example.net A 100.64.0.1` |

Check from the Server, browser device and joining Agents. On Linux, run the following with the real Portainer hostname.

```sh
getent ahostsv4 admin.example.net
```

The same address may appear on multiple lines. Expect just one distinct IPv4, here `100.64.0.1`. The planner checks the final IPv4 result. It must match this host for Server or Combined and a different host for join. Disable proxying for the [entire chain](https://developers.cloudflare.com/dns/proxy-status/#cname-records). Check clients for conflicting IPv6 or split DNS answers separately.

In both cases enter **`admin.example.net`** for `server`, joining Agents, HTTPS and the certificate. Traefik requests that name via ACME DNS-01. The host record just supplies the address. Check whether publishing the hostname and address in DNS and the name in certificate transparency logs is appropriate for your environment.

Give each router its own [Cloudflare API token](https://go-acme.github.io/lego/dns/cloudflare/#api-tokens) with **Zone / Zone / Read** and **Zone / DNS / Edit** for only the zones it manages. Keep it out of command arguments, Git, history, recordings and support transcripts. Stacksmith checks the input format locally. The token's permissions and certificate issuance remain unverified until deployment.

## Guided Server setup

For your first host, run this from your usual login in a private Linux terminal.

```sh
stacksmith setup
```

Choose **1** to run Portainer here. Portainer controls this Docker host through its socket. Traefik handles HTTPS with Cloudflare DNS validation. Choose **2** to [connect to a Server elsewhere](#join-an-agent). Enter quits. Use **b** to go back or **q** to leave before saving.

Setup can ask for sudo to finish checking the host. Signing in with sudo never approves a change. Preserve any conflicting resources. The separate `stacksmith init server --check --verbose` report lists all checks.

1. Verify the host and [Portainer hostname](#management-dns-and-credentials). Omit the scheme, path and port. If DNS is still changing, press Enter at the retry prompt. The email is the contact for certificate issuance.
2. Choose browser devices by Tailscale name or number, separated by commas. For example, enter `fern,kite`. In a list of several devices, replace a rejected entry or type `-` to remove it. For a device missing from the list, independently verify and enter its individual Tailscale IPv4. A manual IP has no identity check. If you operate a restricted forward, read [separate management access](#separate-management-access) before entering `loopback`.
3. In device mode, decide separately whether local processes can reach sign-in and the API for [backups and Server upgrades](../internal/recovery/README.md#operation-and-verification). Enter keeps access limited to status. Portainer requires authentication for administration.
4. Wait for **(hidden)**. Enter a [Cloudflare token](#management-dns-and-credentials) or the absolute path of a protected root-owned file containing it. Existing valid inputs at the default paths are reused.
5. Review the access list and certificate contact. Type a listed field to correct one answer. When creating new settings, type `peers` to grant joining Agents status access only. Type `details` for the file paths and permissions. **y** saves the private settings without starting services. Enter cancels. If all settings are present and current, setup skips this decision.
6. Check the installation and access list. Type `details` for the full plan. **y** approves installation. Enter keeps the plan for later.
7. Generate a unique temporary password in your password manager. Use 20 to 64 printable ASCII characters without spaces, with at least eight different characters. Wait for **Temporary password for admin (hidden)**. Submitting it starts the final checks and installation. Enter with no password cancels before the plan is consumed.

After installation, [sign in, change the password and verify your Docker host](#complete-sign-in).

### Continue setup

After a pause or [CLI reinstall](release.md#verify-removal-and-reinstall), run `stacksmith setup` on the same host. If it finds saved work, Stacksmith uses sudo to check the private records and local services. That check grants no access to Portainer and starts no services.

- **Portainer or an Agent is already running.** Check the Server name. Answer **y** for one HTTPS status check without credentials. Enter skips contact. Services, ownership and settings stay in place either way. Sign in with your existing account and check the environment on **Home**. If you disconnected before [first sign-in](#complete-sign-in) or [Agent registration](#register-the-agent), finish that step.
- **Settings without a recorded role.** Server and Combined share the same file. Choose **Server** for direct Docker access or **Combined** for access through a local Agent. Enter keeps the settings and quits. You still review the installation separately. If only a Cloudflare token remains and it was for apps on a standalone Agent, quit and restore the [Agent settings](#join-an-agent) first.
- **A saved plan.** Setup rechecks the latest plan for the same role and default settings. For another settings file, check its path before allowing a recheck. Use `stacksmith resume` to choose a specific plan and `--verbose` for older records.
- **An older expired review or a changed host.** Review the task again. New reviews have no decision deadline. If you used `--config`, use the same role and protected file again. Check [saved work](work.md) if you are unsure which file you selected.

**How device names work.** Setup asks the local Tailscale client for online peers. It requires one unambiguous name, stable device identity and Tailscale IPv4 per selection. No extra Tailscale credentials are required. It saves the selected devices in `browserDevices` and the Server address in `accessHost`. It rechecks both before installation. If a device went to sleep, wake it and run `stacksmith setup` again to keep its identity check. A changed device requires a fresh review. Existing `adminIPs` lists remain valid. After installation, Traefik allows the **saved IPs**. Names, tags and device replacements do not update this list. [Revoke access before replacing a device](#change-or-revoke-device-access).

**Private files.** Setup uses a root-owned `/etc/stacksmith` (0700) and root-owned `bootstrap.yml` and `cloudflare-token` (0600). It rejects unsafe owners, links or modes. It never replaces a saved credential. If a named device changed before installation, you may explicitly replace the device list in a generated settings file. Preserve and review custom YAML separately. An interrupted save can leave complete files on disk. Check them privately and run setup again for missing answers. After possible service changes, [inspect the journal and local resources](#filter-only-and-partial-failures) first.

Redirected input or output, `--json`, remote targets and custom paths cannot start guided setup. Use [private files](#server-or-combined) for automation.

### Other roles

Run `stacksmith init` for a host check and a choice of roles. If the summary omits findings, type `details` to read them without repeating the check. Enter leaves without selecting a role.

- **Server** (`s`) gives Portainer direct Docker access. This is the first option in `stacksmith setup`. To go there directly, run `stacksmith init server --setup`.
- **Combined** (`c`) adds a local Agent for Docker access. To go there directly, run `stacksmith init combined --setup`. [Register the Agent](#register-the-agent) once at `portainer_agent:9001`. Skip forwarding on this host.
- **Filter** (`f`) installs just the [Traefik socket filter](#filter-only-and-partial-failures). It takes no settings file.

### Earlier versions

On v0.5.0, `setup` is Server-only. It expects IPs, then the words `save` and `install` at separate reviews. It generates the initial password. [Read it privately and complete sign-in](#complete-sign-in). Use `stacksmith join` for an existing Server.

If `stacksmith setup` is missing, check `stacksmith --version`. On v0.4.0, [check sudo’s search path](release.md#find-the-active-copy) and run `sudo stacksmith init server --setup`. That version stops after saving the plan. Review it and use the printed command to start the installation. For other versions, follow the guide linked from the [installed release](https://github.com/j2-ms/stacksmith/releases).

## Server or combined

For file-based setup, use a secret manager or trusted editor. Create the root-owned directory and files with the modes above. Keep their parent directories root-owned and protected against group or other writes. To select a different protected YAML file, pass `--config` with its absolute path to `stacksmith init` or the plan command. This keeps the token in its usual place. Stacksmith checks the selected file and never searches for a replacement.

By default, Traefik restricts Portainer's login page and API at `https://admin.example.net` to individual Tailscale IPv4 addresses in `adminIPs`. The list is required unless you explicitly isolate the management listener. Networks are refused. Existing explicit lists still work. Reaching login permits a sign-in attempt. Portainer still requires authentication to administer Docker.

Save the following as `/etc/stacksmith/bootstrap.yml`. Optional `agentIPs` adds peers to the Server's version check. On the Portainer hostname at TCP 443 they can only **GET** `/api/status` without authentication. Administrators on the default list can also make this request.

```yaml
server: admin.example.net
email: ops@example.net
adminIPs: [100.64.0.2]
agentIPs: [100.64.0.3, 100.64.0.4]
```

For a [Portainer backup](../internal/recovery/README.md#operation-and-verification) before a Server upgrade, the Server itself needs an authorized route to the administration API. In device mode the example above grants the Server status access only. To permit local backups when setting up this example, explicitly add the Server's Tailscale IPv4 to the list, giving `adminIPs: [100.64.0.2, 100.64.0.1]`. This lets local processes reach login and the API. If that access is unsuitable, review the separate management listener below. A successful status check alone cannot confirm backup access.

### Separate management access

When you already control who can connect, you can keep that decision in your own policy. A network rule on a shared IP and TCP port cannot separate the management UI from another app at that endpoint. A second DNS name alone does not help. Use the default route restriction above or choose a **separately controlled endpoint**.

For a new Server or Combined host, replace `adminIPs` with the single explicit setting below. Omitting both or combining the two is an error.

```yaml
server: admin.example.net
email: ops@example.net
adminAccess: loopback
```

Stacksmith puts Portainer's login and API on a dedicated [Traefik entry point](https://doc.traefik.io/traefik/reference/install-configuration/entrypoints/#asdefault) at `127.0.0.1:9443` and [allows only the loopback source](https://doc.traefik.io/traefik/reference/routing-configuration/http/middlewares/ipallowlist/). Local processes can reach it. **Check every existing local proxy, tunnel and forward before approval.** The shared app listener at TCP 443 carries only the restricted Portainer status route for the Server and any `agentIPs`. Apps keep their own routes.

For remote login, your own policy must restrict a private TCP forward from the Server's Tailscale IPv4 on **9443** to `127.0.0.1:9443`. Pass TLS through unchanged. Use `https://admin.example.net:9443` for the browser and any authorized rollout coordinator. Leave public forwarding off. Without a forward there is no remote management path through Stacksmith. Anyone allowed through a forward can reach login and the API. Stacksmith neither provisions the forward nor reads, verifies or edits your external policy. No identity tags, policy credentials or admin device list are needed.

These restrictions protect the routes Stacksmith creates. Trust and isolate the host and its Docker administrators. Keep unrelated containers off `stacksmith_management`. A container on that bridge can reach the backend directly.

Both modes apply only to new installations. Editing bootstrap inputs, adopting or replacing the CLI does not reconfigure live routes. Preserve existing routes and plan any migration separately.

### Plan and verify

Replace placeholder domains before planning. For the file-based path, save the raw token in `/etc/stacksmith/cloudflare-token`. Choose the role in the plan command and review the proposed access.

```sh
sudo stacksmith init server --plan
```

Use the displayed apply command only after approval on this host. It starts the systemd socket filter, Traefik and Portainer. It verifies Docker discovery, Traefik's private ping and HTTPS listener, container metadata and the Server version through trusted HTTPS.

### Check access from another device

The CLI checks Portainer’s HTTPS status from the Server. It cannot tell whether another device can sign in. Before deploying, test from the devices below. Close existing connections and open a private browser window on each. Replace the hostname in these read-only checks. Use the actual sign-in port for the first two paths if you [chose loopback](#separate-management-access). Status stays on 443.

```sh
curl -q --noproxy '*' -sS -o /dev/null -w '%{http_code}\n' https://admin.example.net/
curl -q --noproxy '*' -sS -o /dev/null -w '%{http_code}\n' https://admin.example.net/api/users/me
curl -q --noproxy '*' -sS -o /dev/null -w '%{http_code}\n' https://admin.example.net/api/status
```

In device mode, expect HTTP 200 for the allowed sign-in page and status, and an authentication error for the protected API without a login. Expect 403 from Traefik for denied routes. A separate network policy can block the connection earlier. A failed lookup or invalid certificate proves nothing about access. Keep TLS verification on. Record only the test role and result.

| Test client | Expected result |
| --- | --- |
| Permitted administrator | Trusted HTTPS reaches login on the chosen endpoint. A protected operation still requires authentication. |
| Another device allowed to use an app | The app still works. The device cannot reach the Portainer login or API, including through the app listener. |
| Status-only peer | GET `https://admin.example.net/api/status` works. The login page, other API paths and POST to the status path stay denied. |
| Revoked administrator | After withdrawing access in your policy and closing existing connections, try again. Login and management API access must fail. Verify unrelated app access again. In loopback mode, you don't need to update an access list in Stacksmith. |

### Change or revoke device access

**For an isolated management listener**, revoke the device in the policy controlling the private forward. Test again with a new connection. Keep local access restricted separately.

**For the default IP list**, contain access in your tailnet policy first, especially before releasing an IP to another device. A rule on a shared port can affect other apps too. Keep another administrator route available. Changing `bootstrap.yml` or reinstalling the CLI leaves existing routes in place.

On a managed installation, changing the active list is a separate maintenance operation. Plan a brief Portainer interruption, verify a restorable backup and suspend concurrent maintenance. With the installation owner, use the following procedure.

1. Confirm the active project, mounted data volume and running image digest. Keep the current image pinned for recreation. If the local tag now points to different bytes, resolve that first.
2. Edit `/etc/stacksmith/core/.env` privately. Set `PORTAINER_ADMIN_RANGES` to the remaining comma-separated individual IPv4s. In `PORTAINER_STATUS_RANGES`, keep this Server, the approved administrators and any approved status-only peers. Remove a revoked device from both lists. Preserve the other fields, root ownership and mode 0600. Keep the credential-bearing file out of logs.
3. Validate the installed project with [Compose](https://docs.docker.com/reference/cli/docker/compose/up/) using `config --quiet`. Recreate only the `portainer` service from the reviewed configuration and existing image, retaining its data volume and bootstrap mount. A restart alone leaves the old labels. Never run `down -v`.
4. Confirm the same Server identity, data and access for the remaining devices. Repeat [the connection checks](#check-access-from-another-device) from the removed device. If the result is uncertain, keep the independent restriction in place. Rotate exposed credentials and revoke sessions separately if necessary.

### Complete sign-in

New Server and combined installations display the [Stacksmith logo](../assets/brand/README.md) on Portainer's login screen and sidebar. Portainer serves it from the same private HTTPS address using [its custom logo setting](https://docs.portainer.io/advanced/cli#using-your-own-logo). Keep the read-only source file `/etc/stacksmith/core/stacksmith.svg` with the Compose configuration. Adoption and CLI updates leave existing branding alone.

**The CLI checked HTTPS from the Server.** Sign-in and [access from other devices](#check-access-from-another-device) still need testing. The labels below follow Portainer CE 2.45.6. They can vary with the installed version.

1. In your browser on an allowed device, open the printed HTTPS address. Returning to a working installation? Use your existing account and go to step 4. Check the hostname and certificate. Sign in as `admin` with the temporary password. This [file-based initialization](https://github.com/portainer/portainer/blob/1036679ff41d5899c7ea7bbb86ec2c2fbbb901a9/api/cmd/portainer/main.go#L516-L566) fixes the first username. If Portainer instead asks you to create the first administrator, stop and check the installation.
2. For a Server with local Docker access, if Portainer shows the [Environment Wizard](https://github.com/portainer/portainer/blob/1036679ff41d5899c7ea7bbb86ec2c2fbbb901a9/app/react/portainer/environments/wizard/HomeView/HomeView.tsx), wait for Docker to connect and choose **Get Started**. Skip this step if **Home** is already open. On a combined installation, check **Home** for the existing environment. Only if missing, [register its local Agent](#register-the-agent) at `portainer_agent:9001`. A combined Server has no Docker socket.
3. Open **My account → Change user password**. Enter the temporary password as the current one. Generate a different permanent password, confirm it and choose **Update password**. Sign in again. Act even if there is no reminder. The temporary password remains usable until changed.
4. On **Home**, open **local** or the Agent environment you registered. In **Host → Details**, compare [Hostname](https://github.com/portainer/portainer/blob/1036679ff41d5899c7ea7bbb86ec2c2fbbb901a9/app/react/docker/host/HostDetailsPanel/HostDetailsPanel.tsx#L47-L53) with the intended Docker host. Check **Containers** for the expected workloads. A display name alone cannot establish identity. For Swarm, check the intended node under **Swarm**.

**If the environment is missing or the hostname differs, stop before deploying.** Check `stacksmith doctor`, the selected Server and the Docker connection with the host owner. Preserve the existing data.

**Why keep the file?** Portainer reads [the bootstrap mount](https://docs.portainer.io/advanced/cli) on each start. Stacksmith creates `/etc/stacksmith/core/admin-password` privately before starting Portainer. Keep that file in place with mode 0600. Rotation changes the account in Portainer's data volume. The file now contains the old password. A restart with the same data leaves the changed password intact. Never put the permanent password in the file or delete the data volume to start over.

With explicit `apply --plan`, automation or v0.5.0, Stacksmith generates the initial password. If needed before rotation, read the file through an approved private administrator session with recording disabled. Never copy it into a command, report or shared terminal. After rotation, use the existing account. An interrupted installation with an uncertain outcome needs [inspection](#filter-only-and-partial-failures) first.

Protect the generated `core/.env` and backups as credentials. Transfer just the `AGENT_SECRET` value to each approved Agent through a secret manager. Docker administrators can inspect container environment variables. Require MFA through your identity provider.

## Join an Agent

Use Docker Engine 28 or later with storage at `/var/lib/docker` on the joining host.

Before sharing a secret, arrange a private route from the Server to this Agent on TCP 9001. Confirm who will register the Agent in Portainer. Separately, check that the joining host can read `GET https://admin.example.net/api/status` over trusted HTTPS without credentials. Use the reviewed Server name on TCP 443, even with a separate management listener. A new Server can allow the joining host's Tailscale IPv4 through `peers` in setup or `agentIPs` in [private settings](#server-or-combined). This grants only the status request. Keep the Agent out of `adminIPs`. If an existing Server denies the check, review the live status route with its administrator. Editing bootstrap settings alone leaves installed routes unchanged.

Choose **2** in `stacksmith setup` or run `stacksmith join` directly. The Server must already use `AGENT_SECRET`. Obtain that value privately from its administrator. Adding or rotating a secret on existing infrastructure requires a coordinated change across the Server and all Agents.

If the default files are missing, enter the Portainer hostname and wait for the hidden prompt before entering the shared secret or a protected file path. Review and save the missing settings. This step contacts no Server. A standalone Agent needs no Cloudflare token.

If setup finds only the Agent secret, it keeps it and asks for the missing hostname. If both the Agent secret and a Cloudflare token remain without a settings file or an active plan, setup cannot tell whether to include local routing. Preserve both files. Restore your protected settings or check the original `--config` path in [saved work](work.md).

For file-based setup, save the shared raw value in `/etc/stacksmith/agent-secret`. Accepted tokens contain 32 to 256 letters, digits, underscores or hyphens. Prefer the generated random value.

In `/etc/stacksmith/bootstrap.yml`, only `server` is required. Use a lowercase, fully qualified name without a scheme or port. Both files should be owned by root with mode 0600 and protected parent directories. Replace the example name with the real one.

```yaml
server: admin.example.net
```

If you prepared those files yourself, run the following in a private terminal on the host you want to connect. Guided setup goes directly to the review below.

```sh
stacksmith join
```

1. Check the Portainer hostname and any explicitly selected settings path. Stacksmith reads the selected protected settings locally. Press Enter to leave the Server untouched or **y** to check its name and request its HTTPS status without credentials. This can save a plan. It grants no Docker access.
2. Review the Agent version, host and permissions. The Agent lets the selected Server administer Docker. Press Enter to defer or type **join** to install. The name, selected settings, credentials and Server version must still match. A different destination needs a new review.
3. The Agent listens on `127.0.0.1:9001`. Arrange a private connection restricted to this Server before registration. Test that unrelated peers cannot connect. Keep Funnel off.
4. [Register the Agent](#register-the-agent) on the reviewed Server. Local health and status checks cannot confirm authenticated access.

For local HTTPS apps, set `routing: true`, provide `email` and the Cloudflare token as above and point app DNS at this host's Tailscale address. Omit routing and email to run only the Agent. Use `stacksmith upgrade` for a one-time review of the managed Agent and any local router.

Bare `join` leaves forwarding alone and refuses `forwardAgent: true`. If you intend to use Tailscale Serve, first restrict tailnet TCP 9001 to the management Server and verify other peers have no access. Then select `forwardAgent: true` in the Agent settings and review an explicit named preview. Stacksmith checks Serve metadata and cannot verify the tailnet access policy.

Scripts and explicit previews require the full Server name. The following command compares the name with the selected settings before DNS or HTTPS. A mismatch stops the check without contacting either Server.

```sh
sudo stacksmith join admin.example.net --plan
```

Review the proposed access and any forwarding. When authorized and ready, use the printed apply command. It starts the installation immediately. The Agent image matches the Server version reported over trusted HTTPS. A credential-free loopback probe checks the Agent's self-signed HTTPS endpoint for its version. It cannot authenticate the peer. Finish registration and the independent access checks above.

### Register the Agent

If you disconnected, first check the existing environments on the reviewed Server. Open the matching entry if present. If an expected environment is missing or ambiguous, stop and investigate. Continue only if you know this Agent was never registered. Leave the running Agent in place.

**Remote Server only.** The Agent accepts local connections on `127.0.0.1:9001`. If you use [Tailscale Serve](https://tailscale.com/docs/reference/tailscale-cli/serve), first confirm with the tailnet administrator that only the approved Server can reach this host on TCP 9001. Check for conflicting Serve or Funnel rules. Without that restriction, leave forwarding off.

For a new standalone Agent without an existing forward, the separate, authorized change on the Agent host is a raw TCP forward. It keeps the Agent's HTTPS connection intact.

```sh
sudo tailscale serve --bg --tcp=9001 tcp://127.0.0.1:9001
tailscale serve status
```

Verify that other devices cannot connect on 9001. For a combined installation on one host, skip forwarding entirely.

In Portainer, choose **Add Environments → Docker Standalone → Start Wizard → More options → Agent**. Skip the deployment commands. Stacksmith has already started the Agent. Set **Name** to the Docker hostname. Use the printed [Environment URL](https://docs.portainer.io/admin/environments/add/docker/agent), such as `100.64.0.8:9001` for a remote host or `portainer_agent:9001` for a combined installation. Omit the scheme. Choose **Connect**, then **Close**. Open the environment on Home and [verify the hostname and workloads](#complete-sign-in).

## Filter only and partial failures

Run `stacksmith init filter` to review installation. For a preview only, use `sudo stacksmith init filter --plan`. Installation enables the systemd socket now and at boot. If already installed, the interactive command asks before testing the socket because that can start the filter service. Running containers keep their existing mounts.

The socket is `/run/stacksmith/docker.sock`. During a separate handoff, mount the dedicated parent directory read-only into Traefik, remove its raw Docker socket mount and point the provider at `unix:///run/stacksmith/docker.sock`.

On failure, preserve the plan ID, inspect the local services and use `sudo stacksmith status` again. Check the [operation journal and saved work](work.md) before trying another change. A late port conflict, DNS, certificate, permission or connectivity failure can leave new units, private files or containers in place. Avoid repeated provisioning and volume deletion. Resolve the underlying problem, verify the deployment manually and review adoption. Bootstrap leaves existing services and timer ownership in place.

To start over after a failed setup, [check who installed the filter](uninstall.md#check-who-installed-the-filter) before removing anything. A baseline does not grant permission to remove services.
