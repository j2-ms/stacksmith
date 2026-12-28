# Iron Proxy

Core can prepare the catalogue's Iron Proxy for a fresh installation. Your policy and deployment remain yours. Neither operation changes running workloads, distributes trust, attaches clients or decides which operator may administer the proxy.

## Prepare once

On a Linux Docker host, reserve a dedicated non-login account and private group. Verify no other account is a member of that group. On Ubuntu, create the account only if both are absent.

```sh
sudo useradd --system --user-group --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin stacksmith-iron
```

Plan the private resources and review paths and permissions before approving the displayed apply command.

```sh
sudo /usr/local/bin/stacksmith egress init --plan
```

The initial plan generates no secret. Its approved apply creates `/srv/iron-proxy` under a trusted root-owned `/srv`, a private CA, a public certificate, `proxy.yaml` and `probes.json`. Files are root-owned, group `stacksmith-iron`, mode 0440 in a 0750 directory. The proxy gets read access through the group. Keep the entire directory in an encrypted restricted backup. Rerunning with intact files preserves the existing CA and policy. Incomplete or foreign installations stop for review. Never delete an existing directory to force initialization.

For an existing catalogue install, retain its exact CA, trust relationships, network and policy. The CLI targets only the canonical directory and ownership above. Converting a custom setup requires a separate maintenance window. Preserve backups first, prepare the account, explicitly map the stored files and approved probes to that layout, reconcile Docker user mapping and verify existing clients. Do not initialize a replacement CA.

## Deploy and verify

Deploy the reviewed `iron-proxy/docker-compose.yml` revision via Portainer. Set `IRON_PROXY_CONFIG_DIR=/srv/iron-proxy` and `IRON_PROXY_UID` and `IRON_PROXY_GID` from the plan or `id -u stacksmith-iron` and `id -g stacksmith-iron`. Check user namespace mapping before deploying. Keep other workloads off the egress bridge. Once healthy, plan the checks and review the destinations before approving the displayed apply command.

```sh
sudo /usr/local/bin/stacksmith egress verify --plan
```

The verifier checks Docker-reported health, observed network membership, an internal client bridge with a private IPv4 address, CA validity and matching private key. From the Linux host it makes two explicit HTTPS GET requests via that bridge's proxy address, trusting only the dedicated CA. The included smoke policy allows `https://example.com/` (200) and denies `https://example.com/blocked` (403). The approved probes send traffic and can create proxy or upstream log entries. No response bodies are emitted.

Before real use, replace the smoke-test rules with approved destinations and update `probes.json`. Use a harmless, public, non-redirecting, credential-free endpoint you control and choose a denied path known to return 200 without the policy. A 403 from the origin can otherwise look like a proxy denial. A probe file can use the following format.

```json
{"host":"example.com","allowed":"/","denied":"/blocked"}
```

Keep the explicit tunnel handshake rule and restrict methods and paths inside the tunnel. Keep file ownership and modes, restart through the existing deployment owner, and re-plan. The tests cover just the selected sample requests and observed topology. Independently test each intended client, including direct connection failure when the proxy is unavailable. Configure only those clients to trust a copy of `ca.crt`. Never grant them access to the configuration directory, signing key, Docker socket, host networking or another outbound network. Use separate trust groups for different policies.
