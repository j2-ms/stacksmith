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
  rm -f "$tmp"/{before,after,config,doctor,inventory,plan,logo.go,stacksmith.svg}
  rmdir "$tmp"
  exit "$rc"
}
trap cleanup EXIT

# Serve the actual bootstrap asset from Portainer's own origin.
cat >"$tmp/logo.go" <<'GO'
package main
import (
    "os"
    "github.com/j2-ms/stacksmith"
)
func main() {
    if err := os.WriteFile(os.Args[1], stacksmith.PortainerLogo(), 0600); err != nil { panic(err) }
}
GO
go run "$tmp/logo.go" "$tmp/stacksmith.svg"
logo=https://management.example.invalid/stacksmith.svg

# No Docker socket, host ports, remote host, credentials or administrator login.
volume=$(docker volume create)
server=$(docker run --detach --name stacksmith_portainer --network none \
  --mount "type=volume,source=$volume,target=/data" \
  --label com.docker.compose.project=legacy --label com.docker.compose.service=portainer \
  --mount "type=bind,source=$tmp/stacksmith.svg,target=/public/stacksmith.svg,readonly" \
  portainer/portainer-ce:latest --http-enabled --logo "$logo")
# Check the login page's public setting and the exact file served. Share
# only the isolated loopback network, as a browser behind the proxy would.
docker run --rm -i --network "container:$server" --security-opt no-new-privileges --read-only \
  python:3.13-slim@sha256:8ecf205d1da0963036b80808e1d91b2a92c6eb305ecf9e663b5b4934e33d0f1f \
  python3 -ISB - "$logo" "$(sha256sum "$tmp/stacksmith.svg" | cut -d' ' -f1)" <<'PY'
import hashlib, json, sys, time
from urllib.request import urlopen
origin = "http://127.0.0.1:9000"
for attempt in range(30):
    try:
        with urlopen(origin + "/api/settings/public", timeout=2) as response:
            assert json.load(response)["LogoURL"] == sys.argv[1]
        break
    except OSError:
        if attempt == 29:
            raise
        time.sleep(0.5)
with urlopen(origin + "/stacksmith.svg", timeout=3) as response:
    assert response.headers.get_content_type() == "image/svg+xml"
    assert hashlib.sha256(response.read()).hexdigest() == sys.argv[2]
print("Portainer reports the local logo and serves the embedded Stacksmith SVG")
PY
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

# Exercise CLI reinstall, update and offline recovery while this Server runs.
# Only the runner sees Docker and the disposable data volume.
(
  fixture=$(mktemp -d "$RUNNER_TEMP/retention.XXXXXXXX")
  trap 'rm -rf -- "$fixture"' EXIT
  cp README.md docs/release.md scripts/start tests/{cli-release,terminal,rediscovery}.py "$fixture/"
  for tag in v1.2.3 v1.2.4; do
    mkdir "$fixture/$tag"
    cp LICENSE NOTICE "$fixture/$tag/"
    bash scripts/build-installer > "$fixture/$tag/install.sh"
    for arch in amd64 arm64; do
      CGO_ENABLED=0 GOARCH="$arch" GOTOOLCHAIN=local GOPROXY=off go build -mod=readonly -trimpath \
        -buildvcs=false -ldflags "-buildid= -X main.version=$tag" \
        -o "$fixture/$tag/stacksmith-linux-$arch" ./cmd/stacksmith
    done
  done
  printf 'disposable application data\n' >"$fixture/sample"
  docker cp "$fixture/sample" "$server:/data/.retention-test"
  docker run --rm --pull=never --network "container:$server" --security-opt no-new-privileges \
    --mount "type=bind,src=$fixture,dst=/fixture,readonly" \
    python:3.13-slim@sha256:8ecf205d1da0963036b80808e1d91b2a92c6eb305ecf9e663b5b4934e33d0f1f \
    python3 -IS /fixture/rediscovery.py
  docker cp "$server:/data/.retention-test" "$fixture/retained"
  cmp -s "$fixture/sample" "$fixture/retained" || { echo "Portainer volume data changed" >&2; exit 1; }
)
echo "Portainer kept serving the same instance and retained its data across CLI reinstall, update and offline recovery"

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
if ss maintenance disable --plan >/dev/null 2>&1; then
  echo "Timer with a local override was accepted for changes" >&2
  exit 1
fi
evidence >"$tmp/after"
cmp -s "$tmp/before" "$tmp/after" || { echo "Fixture identity, startup or timer state changed" >&2; exit 1; }
sudo test ! -e "$journal"
echo "Portainer identity, startup time, volume, legacy files and inactive timer preserved"
