# Iron Proxy

Stacksmith can prepare the catalogue's Iron Proxy for a fresh installation. Your policy and deployment remain yours. Neither operation changes running workloads, distributes trust, attaches clients or decides which operator may administer the proxy.

## Prepare once

On a Linux Docker host, reserve a dedicated non-login account and private group. Verify no other account is a member of that group. On Ubuntu, create the account only if both are absent.

```sh
sudo useradd --system --user-group --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin stacksmith-iron
```

Review the directory, permissions and group that will have access to the signing key. This preview stops before creating any keys.

```sh
sudo stacksmith egress init --plan
```

Approval creates `/srv/iron-proxy` under a trusted root-owned `/srv`, a private certificate authority (CA), a public certificate, `proxy.yaml` and `probes.json`. Files are root-owned, group `stacksmith-iron`, mode 0440 in a 0750 directory. The proxy gets read access through the group. Keep the entire directory in an encrypted restricted backup.

**Returning to this host?** In an interactive terminal, `sudo stacksmith egress init` checks intact files and shows the Portainer settings without asking to recreate them. If the files are absent, the command asks before creating a new CA. Incomplete or foreign installations stop for review. After an interruption, check [saved work](work.md) and preserve the directory and original signing key. Never delete an existing directory to force initialization.

For an existing catalogue install, retain its exact CA, trust relationships, network and policy. The CLI targets only the canonical directory and ownership above. Converting a custom setup requires a separate maintenance window. Preserve backups first, prepare the account, explicitly map the stored files and approved probes to that layout, reconcile Docker user mapping and verify existing clients. Do not initialize a replacement CA.

## Deploy and verify

Deploy the reviewed `iron-proxy/docker-compose.yml` revision via Portainer. Copy `IRON_PROXY_CONFIG_DIR`, `IRON_PROXY_UID` and `IRON_PROXY_GID` from the local result. Check user namespace mapping before deploying. Keep other workloads off the egress bridge. Once healthy, review the two test destinations.

```sh
sudo stacksmith egress verify --plan
```

The preview sends no test requests. After approval the verifier checks Docker-reported health, observed network membership, an internal client bridge with a private IPv4 address, CA validity and matching private key. From the Linux host it makes two HTTPS GET requests via that bridge's proxy address, trusting only the dedicated CA. The requests can create proxy or upstream log entries. No response bodies are emitted.

The local result shows both status codes and destinations. For the sample policy, expect HTTP 200 from `https://example.com/` and HTTP 403 from `https://example.com/blocked`. Verification stops at the first failed check. If interrupted, check saved work and logs before considering another test. A request may already have reached the destination.

Before real use, replace the smoke-test rules with approved destinations and update `probes.json`. Use a harmless, public, non-redirecting, credential-free endpoint you control and choose a denied path known to return 200 without the policy. A 403 from the origin can otherwise look like a proxy denial. A probe file can use the following format.

```json
{"host":"example.com","allowed":"/","denied":"/blocked"}
```

Keep the explicit tunnel handshake rule and restrict methods and paths inside the tunnel. Keep file ownership and modes, restart through the existing deployment owner, and re-plan. The tests cover just the selected sample requests and observed topology. Independently test each intended client, including direct connection failure when the proxy is unavailable. Configure only those clients to trust a copy of `ca.crt`. Never grant them access to the configuration directory, signing key, Docker socket, host networking or another outbound network. Use separate trust groups for different policies.
