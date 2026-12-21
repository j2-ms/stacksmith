#!/usr/bin/env bash
# A disposable offline Portainer Server and a disabled legacy timer.
set -euo pipefail
[[ ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted &&
   ${RUNNER_OS:-} == Linux && ${CI:-} == true ]] || {
  echo "Disposable GitHub-hosted Linux runner required." >&2
  exit 1
}
unset DOCKER_CONTEXT DOCKER_TLS_VERIFY DOCKER_CERT_PATH
export DOCKER_HOST=unix:///var/run/docker.sock
units=/etc/systemd/system
cfg=/etc/stacksmith-maintenance.json
script=/usr/local/libexec/stacksmith-maintenance.py
timer="$units/stacksmith-maintenance.timer"
service="$units/stacksmith-maintenance.service"
baseline=/var/lib/stacksmith/baseline
journal=/var/lib/stacksmith-maintenance
assets=internal/maintenance/assets
for path in "$cfg" "$script" "$timer" "$service" "$journal" "$timer.d" \
            "$units/timers.target.wants/stacksmith-maintenance.timer" \
            "$baseline/portainer.json" "$baseline/maintenance.json"; do
  sudo test ! -e "$path" && sudo test ! -L "$path" || exit 1
done
for unit in stacksmith-maintenance.timer stacksmith-maintenance.service; do
  [[ $(systemctl show -p LoadState --value "$unit") == not-found ]]
done

docker pull portainer/portainer-ce:latest
tmp=$(mktemp -d)
server=
volume=
cleanup() {
  local rc=$?
  set +e
  if (( rc != 0 )); then
    echo 'Adoption smoke failed. Local fixture unit states:' >&2
    systemctl show -p ActiveState -p UnitFileState -p TimersCalendar stacksmith-maintenance.timer >&2
    if [[ -n $server ]]; then docker inspect -f '{{.State.Status}} {{.State.ExitCode}}' "$server" >&2; fi
  fi
  if [[ -n $server ]]; then docker rm -f "$server" >/dev/null; fi
  if [[ -n $volume ]]; then docker volume rm "$volume" >/dev/null; fi
  sudo rm -f "$cfg" "$script" "$timer" "$service" "$timer.d/ci.conf"
  sudo rmdir "$timer.d"
  sudo systemctl daemon-reload
  rm -f "$tmp"/{before,after,config,doctor,inventory,plan}
  rmdir "$tmp"
  exit "$rc"
}
trap cleanup EXIT

# No Docker socket, host ports, remote host, credentials or administrator login.
volume=$(docker volume create)
server=$(docker run --detach --name stacksmith_portainer --network none \
  --mount "type=volume,source=$volume,target=/data" \
  --label com.docker.compose.project=legacy --label com.docker.compose.service=portainer \
  portainer/portainer-ce:latest)
cat >"$tmp/config" <<'JSON'
{
  "status_url": "https://management.example.invalid/api/status",
  "core": {
    "project": "legacy",
    "directory": "/srv/stacksmith",
    "files": ["/srv/stacksmith/docker-compose.yml", "/srv/stacksmith/traefik/docker-compose.yml"],
    "portainer_without_backup": true
  }
}
JSON
sudo install -D -o root -g root -m 0755 "$assets/maintain.py" "$script"
sudo install -o root -g root -m 0644 "$tmp/config" "$cfg"
sudo install -o root -g root -m 0644 "$assets"/stacksmith-maintenance.{timer,service} "$units/"
sudo install -d -o root -g root -m 0755 "$timer.d"
sudo tee "$timer.d/ci.conf" >/dev/null <<'TIMER'
[Timer]
OnCalendar=
OnCalendar=2099-01-01 04:00:00 UTC
Persistent=false
TIMER
sudo systemctl daemon-reload
ss() { sudo ./stacksmith "$@" --json; }
observe() {
  local rc=0
  ss "$1" >"$2" || rc=$?
  [[ $rc == 0 || $rc == 2 ]]
}
evidence() {
  local fixtures=("$script" "$cfg" "$service" "$timer" "$timer.d/ci.conf")
  sudo sha256sum "${fixtures[@]}"
  sudo stat -c '%i %a %U %G %y %z' "${fixtures[@]}"
  systemctl show -p ActiveState -p UnitFileState -p TimersCalendar stacksmith-maintenance.timer
  systemctl show -p ActiveState -p ExecMainStartTimestampMonotonic stacksmith-maintenance.service
  docker inspect -f '{{.Id}} {{.State.Running}} {{.State.StartedAt}} {{.RestartCount}} {{.Image}}' "$server"
  docker volume inspect -f '{{.Name}} {{.CreatedAt}}' "$volume"
}

echo "Checking discovery against the local Linux Docker Engine"
docker version --format 'Engine API {{.Server.APIVersion}}'
evidence >"$tmp/before"
observe discover "$tmp/inventory"
sha=$(sha256sum "$assets/maintain.py" | cut -d' ' -f1)
jq -e --arg sha "$sha" --arg id "$server" --arg volume "$volume" '
  .docker and .role == "server" and
  any(.containers[]; .id == $id and .kind == "portainer" and .owner == "compose"
      and .state == "running" and .volumes == [$volume] and .dockerSocket == false and .ports == []) and
  (.maintenance | .installed and .configKnown and .timerKnown and .active == false and
     .enabled == false and .portainerAutoUpdate and .core and .project == "legacy" and
     .scriptSha256 == $sha and .statusUrl == "https://management.example.invalid/api/status" and
     (.schedule | contains("2099-01-01")) and .pending == [])
' "$tmp/inventory" >/dev/null

echo "Adopting independent Portainer and maintenance baselines"
sudo python3 -I -B internal/discovery/observe.py | jq -e --arg id "$server" '
  any(.containers[]; .Id==$id and (.Config|has("Env")|not) and (.Config|has("Cmd")|not)) and
  .config.core.directory=="/redacted" and .config.core.project=="legacy"
' >/dev/null
for component in portainer maintenance; do
  ss plan adopt --component "$component" >"$tmp/plan"
  jq -e '.impact.restarts == [] and (.impact.changes | length) == 1' "$tmp/plan" >/dev/null
  ss apply --plan "$(jq -er .id "$tmp/plan")" | jq -e '.status == "applied"' >/dev/null
  ss adopt "$component" | jq -e '.impact.changes == []' >/dev/null
  sudo test -f "$baseline/$component.json"
done
observe doctor "$tmp/doctor"
jq -e '
  any(.findings[]; .id=="maintenance.portainer-without-backup" and .status=="recommendation") and
  any(.findings[]; .id=="adoption.baseline" and .resource=="portainer" and .status=="passed") and
  any(.findings[]; .id=="adoption.baseline" and .resource=="maintenance" and .status=="passed")
' "$tmp/doctor" >/dev/null
if ss maintenance install --plan >/dev/null 2>&1; then
  echo "Unexpected second maintenance installation permitted" >&2
  exit 1
fi
evidence >"$tmp/after"
diff "$tmp/before" "$tmp/after"
sudo test ! -e "$journal"
echo "Portainer identity, startup time, volume, legacy files and inactive timer preserved"
