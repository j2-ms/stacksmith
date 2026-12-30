# Bring up a new host

For a new Server, [run `stacksmith setup`](#guided-server-setup) on the Linux host. It checks the host and shows the address to use for [DNS](#management-dns-and-credentials). You can review the installation without writing YAML or starting services. To check the host separately, use the [readiness check](#check-server-readiness). To connect a host to an existing Server, [join an Agent](#join-an-agent).

[Confirm that sudo selects the verified CLI](release.md#find-the-active-copy). Inspect existing installations with `sudo stacksmith status` and `sudo stacksmith doctor`. To keep managing one, [review adoption](operators.md#baseline-a-host). To repurpose a former Agent, [retire its legacy updater](../internal/maintenance/README.md#retire-a-legacy-updater) separately. Pausing or adopting it leaves the installation in place. Bootstrap never replaces it.

| Choose | Local Docker administration | HTTPS |
| --- | --- | --- |
| `init server` | Server has the Docker socket | Portainer and apps |
| `init combined` | A separate, version-matched Agent has the socket. Register `portainer_agent:9001` from the local Server over `stacksmith_management`. | Portainer and apps |
| `join` or `join <server>` | Standalone Agent for a remote Server, isolated on `stacksmith_agent` | Optional apps only |
| `init filter` | No management changes | Installs just the socket filter for an existing Traefik deployment |

## Before a plan

Use Linux with systemd, a [verified root-owned CLI](release.md#first-install) at `/usr/local/bin/stacksmith`, Docker Engine and Tailscale. Agent hosts need Engine 28 or later and standard storage at `/var/lib/docker`. Routing needs Compose v2 with `up --wait` and `systemd-analyze`.

### Check Server readiness

Before setting up DNS or credentials, run this on the intended Server with your usual account.

```sh
stacksmith init server --check
```

The check reads no bootstrap settings or credentials, saves no plan and starts or stops no service. It never requests administrator access. If your account cannot see a resource, it remains **unchecked**. An administrator can repeat the check. Planning repeats it before setup. Use `stacksmith doctor` for the health of an existing installation.

- Even with no containers, the volumes `stacksmith_traefik-certificates` and `stacksmith_portainer-data` or the network `stacksmith_management` may still exist. Preserve them and establish ownership before any migration.
- Traefik needs TCP 80 and 443 on the Server's Tailscale IPv4 and `127.0.0.2`, plus `127.0.0.2:8082` for health checks. Core briefly binds and releases each address without listening or connecting. A wildcard or dual-stack listener that occupies the address blocks setup. A listener on a different specific address can coexist.
- Core also checks Docker's published ports and Traefik labels, Tailscale Serve, maintenance and reserved paths. Docker wildcard publications are treated conservatively even when a host listener is absent. Planning checks any additional ports required by the selected role or access policy.

The report lists all **blocked** resources and **unchecked** evidence. Add `--verbose` to include clear checks. Exit 0 means local checks passed at that moment. Exit 2 means at least one check was blocked or unchecked. Exit 1 means the request failed. Planning and apply refuse conflicts or incomplete evidence with exit 1.

For automation, add `--json`. Read `schemaVersion: 1`, `host`, the detected `address` when available and `checks[]`. Each check has an `id`, `resource`, `status` (`clear`, `blocked` or `unchecked`) and an optional `message`. Keep host details private.

Apply checks again before making changes. No port stays reserved. If another listener appears later, [check for a partial installation](#filter-only-and-partial-failures) and identify its owner before acting. Never stop a service just to clear a check.

### Management DNS and credentials

Choose the full hostname you will use in the browser. A **DNS-only A** record at that name is the simplest option. A **DNS-only CNAME** pointing to a DNS-only host A works too. For example, with a Server at `100.64.0.1`, choose **one** of these configurations. Replace the example domain and addresses with your own.

| Choice | Management name | Host record |
| --- | --- | --- |
| Direct | `admin.example.net A 100.64.0.1` | No second record needed |
| Alias | `admin.example.net CNAME host.example.net` | `host.example.net A 100.64.0.1` |

Check from the Server, browser device and joining Agents. On Linux, run the following with the real management name.

```sh
getent ahostsv4 admin.example.net
```

The same address may appear on multiple lines. Expect just one distinct IPv4, here `100.64.0.1`. The planner checks the final IPv4 result. It must match this host for Server or Combined and a different host for join. Keep the [entire chain DNS-only](https://developers.cloudflare.com/dns/proxy-status/#cname-records). Check clients for conflicting IPv6 or split DNS answers separately.

In both cases enter **`admin.example.net`** for `server`, joining Agents, HTTPS and the certificate. Traefik requests that name via ACME DNS-01. The host record just supplies the address. Check whether publishing the hostname and address in DNS and the name in certificate transparency logs is appropriate for your environment.

Give each router its own [Cloudflare API token](https://go-acme.github.io/lego/dns/cloudflare/#api-tokens) with **Zone / Zone / Read** and **Zone / DNS / Edit** for only the zones it manages. Keep it out of command arguments, Git, history, recordings and support transcripts. Core checks the input format locally. The token's permissions and certificate issuance remain unverified until deployment.

## Guided Server setup

For your first host, run this from your usual login in a private Linux terminal.

```sh
stacksmith setup
```

This sets up Portainer Server with direct access to Docker and uses Traefik for HTTPS. The current installer supports Cloudflare DNS validation. Have a [hostname, a Cloudflare token](#management-dns-and-credentials) and a certificate contact email ready. Other Traefik certificate methods are outside this release.

Stacksmith checks the host before asking for private settings. It can request administrator access through sudo if needed. Signing in with sudo never approves a change. If you see a conflict, preserve the existing resources. To see every check separately, run `stacksmith init server --check --verbose`.

1. Check the displayed host and Tailscale IPv4. Setup checks local readiness, the installed filter prerequisites and any local Agent requirements. Use the management hostname without a scheme, path or port. The email is for the ACME account.
2. Enter the individual Tailscale IPv4 addresses of your **browser devices**, separated by commas. The Server already has status access. For [local Portainer backups](../internal/recovery/README.md#operation-and-verification), you can also explicitly authorize processes on the Server to reach login and the API. Add `local` to the list, for example `100.64.0.2, local`. Portainer still requires authentication. If you operate a restricted forward, read [separate management access](#separate-management-access) before choosing `loopback`.
3. Wait for **(hidden)**. Enter the token or the absolute path of a protected root-owned file containing it. Neither is shown as you type. Existing valid inputs at the default paths are reused. Use **b** to go back or **q** to leave.
4. Review the access list, certificate contact and each **Create** or **Keep** path. When creating new settings, type `peers` to give [joining Agents](#join-an-agent) status access only. Other devices have no status access by default. Type a field name to correct just that answer. Enter cancels. Type **save** to write the missing files. Services stay stopped. If both files already exist, setup checks them and skips this write decision.
5. Review the proposed installation. If you see **Type install to continue**, press Enter to decide later or type **install** to start the installation now. Use **install** only when you are authorized. Saving settings and starting services are two decisions.

Setup uses a root-owned `/etc/stacksmith` (0700) and root-owned `bootstrap.yml` and `cloudflare-token` (0600). It refuses unsafe ownership, links or modes and never overwrites an input. Before **save** nothing is written. A failed or interrupted save can leave complete files on disk. Check them privately and preserve anything unexpected for administrator review. If no installation started, run guided setup again to keep valid files and supply only missing answers. If you deferred an installation, run `stacksmith resume` on this host. After possible service changes, [check the journal and local resources](#filter-only-and-partial-failures) first.

Redirected input or output, `--json`, remote targets and custom paths cannot start guided setup. Use [private files](#server-or-combined) for automation.

### Other roles

Run `stacksmith init` for a host check and a choice of roles. **Server** is the same role as `stacksmith setup`. **Combined** adds a separate local Agent for Docker access. **Filter** installs just the [Traefik socket filter](#filter-only-and-partial-failures). The filter does not take a settings file. You can also go straight to `stacksmith init combined --setup`. The explicit `stacksmith init server --setup` form remains available.

### Earlier versions

If `stacksmith setup` is missing, check `stacksmith --version`. On v0.4.0, [check sudo’s search path](release.md#find-the-active-copy) and run `sudo stacksmith init server --setup`. That version stops after saving the plan. Review it and use the printed command to start the installation. For other versions, follow the guide linked from the [installed release](https://github.com/j2-ms/stacksmith/releases).

## Server or combined

For file-based setup, use a secret manager or trusted editor. Create the root-owned directory and files with the modes above. Keep their parent directories root-owned and protected against group or other writes. To select a different protected YAML file, pass `--config` with its absolute path to `stacksmith init` or the plan command. This keeps the token in its usual place. Stacksmith checks the selected file and never searches for a replacement.

By default, Traefik restricts Portainer's login page and API at `https://admin.example.net` to individual Tailscale IPv4 addresses in `adminIPs`. The list is required unless you explicitly isolate the management listener. Networks are refused. Existing explicit lists still work. Reaching login permits a sign-in attempt. Portainer still requires authentication to administer Docker.

Save the following as `/etc/stacksmith/bootstrap.yml`. Optional `agentIPs` adds peers to the Server's version check. On the management hostname at TCP 443 they can only **GET** `/api/status` without authentication. Administrators on the default list can also make this request.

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

Core puts Portainer's login and API on a dedicated [Traefik entry point](https://doc.traefik.io/traefik/reference/install-configuration/entrypoints/#asdefault) at `127.0.0.1:9443` and [allows only the loopback source](https://doc.traefik.io/traefik/reference/routing-configuration/http/middlewares/ipallowlist/). Local processes can reach it. **Check every existing local proxy, tunnel and forward before approval.** The shared app listener at TCP 443 carries only the restricted Portainer status route for the Server and any `agentIPs`. Apps keep their own routes.

For remote login, your own policy must restrict a private TCP forward from the Server's Tailscale IPv4 on **9443** to `127.0.0.1:9443`. Pass TLS through unchanged. Use `https://admin.example.net:9443` for the browser and any authorized rollout coordinator. Leave public forwarding off. Without a forward there is no remote management path through Core. Anyone allowed through a forward can reach login and the API. Core neither provisions the forward nor reads, verifies or edits your external policy. No identity tags, policy credentials or admin device list are needed.

These restrictions protect the routes Core creates. Trust and isolate the host and its Docker administrators. Keep unrelated containers off `stacksmith_management`. A container on that bridge can reach the backend directly.

Both modes apply only to new installations. Editing bootstrap inputs, adopting or replacing the CLI does not reconfigure live routes. Preserve existing routes and plan any migration separately.

### Plan and verify

Replace placeholder domains before planning. For the file-based path, save the raw token in `/etc/stacksmith/cloudflare-token`. Choose the role in the plan command and review the proposed access.

```sh
sudo stacksmith init server --plan
```

Use the displayed apply command only after approval on this host. It starts the systemd socket filter, Traefik and Portainer. It verifies Docker discovery, Traefik's private ping and HTTPS listener, container metadata and the Server version through trusted HTTPS.

Test access with fresh connections before relying on the installation. Avoid printing response bodies, tokens, headers or private policy. Record only the test role and pass or fail.

| Test client | Expected result |
| --- | --- |
| Permitted administrator | Trusted HTTPS reaches login on the chosen endpoint. A protected operation still requires authentication. |
| Another device allowed to use an app | The app still works. The device cannot reach the Portainer login or API, including through the app listener. |
| Status-only peer | GET `https://admin.example.net/api/status` works. The login page, other API paths and POST to the status path stay denied. |
| Revoked administrator | After withdrawing access in your policy and closing existing connections, try again. Login and management API access must fail. Verify unrelated app access again. No Core list changes are needed in loopback mode. |

New Server and combined installations display the [Stacksmith logo](../assets/brand/README.md) on Portainer's login screen and sidebar. Portainer serves it from the same private HTTPS address using [its custom logo setting](https://docs.portainer.io/advanced/cli#using-your-own-logo). Keep the read-only source file `/etc/stacksmith/core/stacksmith.svg` with the Compose configuration. Adoption and CLI updates leave existing branding alone.

Keep [Portainer's initial password file](https://docs.portainer.io/advanced/cli) at `/etc/stacksmith/core/admin-password` private. Log in from an authorized device, rotate the password and require MFA through your identity provider. Keep the bootstrap file in place for container restarts. Protect the generated `core/.env` and backups as credentials. Transfer just its `AGENT_SECRET` value to each approved Agent through a secret manager. Docker administrators can inspect container environment variables.

Combined hosts also start a loopback-only Agent and check its version. To complete setup, add a Docker Standalone Agent environment at `portainer_agent:9001` in Portainer. Confirm the environment is connected and lists the intended host before deploying apps.

## Join an Agent

Before sharing a secret, check that the joining host can read `GET https://admin.example.net/api/status` over trusted HTTPS without credentials. Use the reviewed Server name on TCP 443, even with a separate management listener. A new Server can allow the joining host's Tailscale IPv4 through `peers` in setup or `agentIPs` in [private settings](#server-or-combined). This grants only the status request. Keep the Agent out of `adminIPs`. If an existing Server denies the check, review the live status route with its administrator. Editing bootstrap settings alone leaves installed routes unchanged.

The Server must already use `AGENT_SECRET`. Adding or rotating one on existing infrastructure requires a coordinated change across the Server and all Agents. Leave live credentials untouched during discovery. Save the shared raw value in `/etc/stacksmith/agent-secret` on the joining host. Accepted tokens contain 32 to 256 letters, digits, underscores or hyphens. Prefer the generated random value.

In `/etc/stacksmith/bootstrap.yml`, only `server` is required. Use a lowercase, fully qualified name without a scheme or port. Both files should be owned by root with mode 0600 and protected parent directories. Replace the example name with the real one.

```yaml
server: admin.example.net
```

Run the following in a private terminal on the host you want to connect.

```sh
stacksmith join
```

1. Check the displayed settings path and Server name. Stacksmith reads the selected protected settings locally. Press Enter to leave the Server untouched or **y** to check its name and request its HTTPS status without credentials. This can save a plan. It grants no Docker access.
2. Review the Agent version, host and permissions. The Agent lets the selected Server administer Docker. Press Enter to defer or type **join** to install. The name, selected settings, credentials and Server version must still match. A different destination needs a new review.
3. The Agent listens on `127.0.0.1:9001`. Arrange a private connection restricted to this Server before registration. Test that unrelated peers cannot connect. Keep Funnel off.
4. Sign in to the reviewed Server and add a Docker Standalone Agent environment at the joining host's private Tailscale address on port 9001. Verify that the environment connects and lists the expected containers. Local health and status checks cannot confirm authenticated access.

For local HTTPS apps, set `routing: true`, provide `email` and the Cloudflare token as above and point app DNS at this host's Tailscale address. Omit routing and email to run only the Agent. Use `stacksmith upgrade` for a one-time review of the managed Agent and any local router.

Bare `join` leaves forwarding alone and refuses `forwardAgent: true`. If you intend to use Tailscale Serve, first restrict tailnet TCP 9001 to the management Server and verify other peers have no access. Then select `forwardAgent: true` in the Agent settings and review an explicit named preview. Stacksmith checks Serve metadata and cannot verify the tailnet access policy.

Scripts and explicit previews require the full Server name. The following command compares the name with the selected settings before DNS or HTTPS. A mismatch stops the check without contacting either Server.

```sh
sudo stacksmith join admin.example.net --plan
```

Review the proposed access and any forwarding. When authorized and ready, use the printed apply command. It starts the installation immediately. The Agent image matches the Server version reported over trusted HTTPS. A credential-free loopback probe checks the Agent's self-signed HTTPS endpoint for its version. It cannot authenticate the peer. Finish registration and the independent access checks above.

## Filter only and partial failures

Use `sudo stacksmith init filter --plan` and review before applying the returned plan. The socket is `/run/stacksmith/docker.sock`. Mount the dedicated parent directory read-only into Traefik, remove its raw Docker socket mount and point the provider at `unix:///run/stacksmith/docker.sock`. Filter installation leaves running containers untouched.

On failure, preserve the plan ID, inspect the local services and use `sudo stacksmith status` again. Check the [operation journal and saved work](work.md) before trying another change. A late port conflict, DNS, certificate, permission or connectivity failure can leave new units, private files or containers in place. Avoid repeated provisioning and volume deletion. Resolve the underlying problem, verify the deployment manually and review adoption. Bootstrap leaves existing services and timer ownership in place.
