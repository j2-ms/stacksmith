#!/usr/bin/env bash
# Disposable, hosted CI only. No inventory or secrets from a production system.
set -euo pipefail
[[ "${GITHUB_ACTIONS:-}" == true && "${RUNNER_ENVIRONMENT:-}" == github-hosted ]]
[[ ! -e /var/lib/stacksmith && ! -e /etc/stacksmith-maintenance.json ]]
work="$(mktemp -d)"
docker run -d --name ss-smoke --env SENTINEL=not-for-snapshots --label arbitrary=not-for-snapshots nginx:alpine
ss() { sudo ./stacksmith "$@" --json; }
snapshot() {
  local rc=0
  ss discover >"$1" || rc=$?
  [[ $rc == 0 || $rc == 2 ]]
  jq -e '.docker and any(.containers[]; .name == "ss-smoke")' "$1" >/dev/null
  ! grep -q not-for-snapshots "$1" || exit 1
}
snapshot "$work/before"
[[ ! -e /var/lib/stacksmith ]]
plan="$(ss plan adopt --component applications | jq -er .id)"
docker network create ss-new-network
docker network connect ss-new-network ss-smoke
if ss apply --plan "$plan"; then echo 'stale approval accepted'; exit 1; fi
[[ ! -e /var/lib/stacksmith/baseline ]]
plan="$(ss adopt applications --plan | jq -er .id)"
ss apply --plan "$plan" | jq -e '.status == "applied"'
if ss apply --plan "$plan"; then echo 'approval replay accepted'; exit 1; fi
ss adopt applications | jq -e '.impact.changes == []'
sudo test -f /var/lib/stacksmith/baseline/applications.json
snapshot "$work/after"
diff <(jq '.containers[]|select(.name=="ss-smoke")|.id' "$work/before") <(jq '.containers[]|select(.name=="ss-smoke")|.id' "$work/after")
# Validate real templates with CI-only values.
export PORTAINER_HOSTNAME=admin.test.invalid AGENT_SECRET=ci-synthetic
export PORTAINER_ADMIN_AUTHORITY=$PORTAINER_HOSTNAME PORTAINER_ADMIN_ENTRYPOINT=websecure-tailscale
export TRAEFIK_TAILSCALE_IP=100.64.0.1 TRAEFIK_SECONDARY_IP=127.0.0.2
export PORTAINER_ADMIN_RANGES=100.64.0.10 PORTAINER_STATUS_RANGES=100.64.0.1
export TRAEFIK_DYNAMIC_CONFIG_DIR=/etc/stacksmith/core/dynamic TRAEFIK_CERTS_DIR=/etc/stacksmith/core/certs
export ACME_EMAIL=ops@test.invalid CLOUDFLARE_DNS_API_TOKEN=ci-synthetic
docker compose -f internal/base/assets/docker-compose.yml -f internal/base/assets/traefik.yml config --quiet
