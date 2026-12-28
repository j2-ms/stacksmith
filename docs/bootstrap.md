# Bring up a new host

Run `sudo /usr/local/bin/stacksmith status` and `sudo /usr/local/bin/stacksmith doctor` first. If a host already runs Portainer, owns a maintenance timer, or has configuration to preserve, start with `sudo /usr/local/bin/stacksmith adopt --plan`. Keep the existing updater in charge until a separate maintenance handoff. Bootstrap refuses to replace existing resources.

| Choose | Local Docker administration | HTTPS |
| --- | --- | --- |
| `init server` | Server has the Docker socket | Portainer and apps |
| `init combined` | A separate, version-matched Agent has the socket. Register `portainer_agent:9001` from the local Server over `stacksmith_management`. | Portainer and apps |
| `join <server>` | Standalone Agent for a remote Server, isolated on `stacksmith_agent` | Optional apps only |
| `init filter` | No management changes | Installs just the socket filter for an existing Traefik deployment |

## Before a plan

Use Linux with systemd, a [verified root-owned CLI](release.md#first-install) at `/usr/local/bin/stacksmith`, Docker Engine and Tailscale. Agent hosts need Engine 28 or later and standard storage at `/var/lib/docker`. Routing needs Compose v2 with `up --wait` and `systemd-analyze`. Reserve TCP 80 and 443 on the host's Tailscale address and 127.0.0.2, plus 127.0.0.2 TCP 8082 for Traefik health. Review other host processes separately. Bootstrap checks published Docker ports, existing Serve listeners and containers with Traefik enable labels.

Set a DNS-only A record for the management FQDN to the Server's Tailscale IPv4 address. Ensure the FQDN resolves to exactly this address from every host. For each router, supply a dedicated Cloudflare token scoped to DNS editing and zone reading for its managed zones only. Keep all other DNS records and public proxying separate.

Create `/etc/stacksmith` if missing with owner root and mode 0700. Use a trusted editor or secret manager to create root-owned files with mode 0600. Stacksmith rejects symlinks, writable ancestors and exposed files. Never use command arguments, Git, shell history or agent transcripts to transport credentials. Only a trusted principal should authorize changes that grant Docker access.

## Server or combined

Save the following as `/etc/stacksmith/bootstrap.yml` with real addresses. Give each administrative device its own Tailscale IPv4 address in `adminIPs`. List additional hosts in `agentIPs` for GET access to `/api/status` only. The Server includes itself for local version checks. Restrict the same paths at the network level where possible, allowing management HTTPS from these devices only.

```yaml
server: admin.example.net
email: ops@example.net
adminIPs: [100.64.0.2]
agentIPs: [100.64.0.3, 100.64.0.4]
```

Replace placeholder domains before planning. Save the raw token in `/etc/stacksmith/cloudflare-token`. Choose the role in the plan command and review the proposed access.

```sh
sudo /usr/local/bin/stacksmith init server --plan
```

Use the displayed apply command only after approval on this host. It starts the systemd socket filter, Traefik and Portainer. It verifies Docker discovery, Traefik's private ping and HTTPS listener, container metadata and the Server version through trusted HTTPS.

New Server and combined installations display the [Stacksmith logo](../assets/brand/README.md) on Portainer's login screen and sidebar. Portainer serves it from the same private HTTPS address using [its custom logo setting](https://docs.portainer.io/advanced/cli#using-your-own-logo). Keep the read-only source file `/etc/stacksmith/core/stacksmith.svg` with the Compose configuration. Adoption and CLI updates leave existing branding alone.

Keep [Portainer's initial password file](https://docs.portainer.io/advanced/cli) at `/etc/stacksmith/core/admin-password` private. Log in from an authorized device, rotate the password and require MFA through your identity provider. Keep the bootstrap file in place for container restarts. Protect the generated `core/.env` and backups as credentials. Transfer just its `AGENT_SECRET` value to each approved Agent through a secret manager. Docker administrators can inspect container environment variables.

Combined hosts also start a loopback-only Agent and check its version. To complete setup, add a Docker Standalone Agent environment at `portainer_agent:9001` in Portainer. Confirm the environment is connected and lists the intended host before deploying apps.

## Join an Agent

The Server must already use `AGENT_SECRET`. Adding or rotating one on existing infrastructure requires a coordinated change across the Server and all Agents. Leave live credentials untouched during discovery. Save the shared raw value in `/etc/stacksmith/agent-secret` on the joining host. Accepted tokens contain 32–256 letters, digits, underscores or hyphens. Prefer the generated random value.

In `/etc/stacksmith/bootstrap.yml`, only `server` is required. The minimal configuration publishes the Agent on 127.0.0.1 TCP 9001, leaving a private forwarding path for the operator to arrange. For a remote Server, first restrict tailnet TCP 9001 to that Server alone and verify other peers have no access. Then opt in to Tailscale Serve with `forwardAgent: true`. Funnel must remain off. Stacksmith checks Serve metadata and cannot verify the tailnet ACL.

```yaml
server: admin.example.net
forwardAgent: true
routing: true
email: ops@example.net
```

For local HTTPS apps, set `routing: true`, provide the ACME email and Cloudflare token as above and point app DNS at this host's Tailscale address. Omit both routing and email to run only the Agent. Plan router updates separately on hosts with Agent-only maintenance.

```sh
sudo /usr/local/bin/stacksmith join admin.example.net --plan
```

Review the proposed permissions and forwarding. Only after approval use the displayed apply command. The Agent image matches the Server version reported over trusted HTTPS. A credential-free loopback probe checks the Agent's self-signed HTTPS endpoint for its version. It does not authenticate the peer. Register the host's private Tailscale address on port 9001 in Portainer once forwarding is in place. Confirm authenticated connectivity from the Server and verify an unrelated peer cannot reach it.

## Filter only and partial failures

Use `sudo /usr/local/bin/stacksmith init filter --plan` and review before applying the returned plan. The socket is `/run/stacksmith/docker.sock`. Mount the dedicated parent directory read-only into Traefik, remove its raw Docker socket mount and point the provider at `unix:///run/stacksmith/docker.sock`. Filter installation leaves running containers untouched.

On failure, preserve the plan ID, inspect the local services and use `sudo /usr/local/bin/stacksmith status` again. A late DNS, certificate, permission or connectivity failure can leave fresh resources running. Avoid repeated provisioning and volume deletion. Resolve the underlying problem, verify the deployment manually and review adoption. The bootstrap does not tear down services or transfer timer ownership.
