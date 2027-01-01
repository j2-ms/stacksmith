#!/usr/bin/env bash
# Use the same disposable Linux userspace across boots. Keep the guest's files,
# network, PID 1 and system bus separate from those of the hosted runner.
set -euo pipefail
[[ ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted &&
   ${RUNNER_OS:-} == Linux && ${CI:-} == true && $EUID != 0 ]] || exit 1
# The dynamic filter user must be able to traverse the guest root.
# Keep the surrounding workspace private on the hosted runner.
scratch=$(sudo mktemp -d /var/tmp/stacksmith-boot.XXXXXXXX)
trap 'sudo rm -rf -- "$scratch"' EXIT
guest=$scratch/rootfs
sudo mkdir -m 0755 "$guest"
units=$guest/etc/systemd/system
timer=stacksmith-maintenance.timer
assets=internal/maintenance/assets
sudo mkdir -p "$units/timers.target.wants" "$guest"/{var/lib,usr,local/libexec,local/bin,root,tmp}
for name in bin sbin lib lib64; do sudo ln -s "usr/$name" "$guest/$name"; done
sudo ln -s ../run "$guest/var/run"
sudo install -m 0644 /usr/lib/os-release "$guest/etc/os-release"
echo 0123456789abcdef0123456789abcdef | sudo tee "$guest/etc/machine-id" >/dev/null
sudo install -m 0755 stacksmith "$guest/local/bin/stacksmith"
sudo install -m 0644 contrib/observer/stacksmith-observer.{service,timer} "$units/"
sudo tee "$units/check.target" >/dev/null <<'UNIT'
[Unit]
Wants=check.service
UNIT
sudo tee "$units/check.service" >/dev/null <<'UNIT'
[Unit]
Wants=timers.target
After=timers.target
SuccessAction=exit
FailureAction=exit
FailureActionExitStatus=1
[Service]
Type=oneshot
ExecStart=/bin/bash /check
StandardOutput=tty
StandardError=inherit
UNIT
sudo tee "$guest/check" >/dev/null <<'CHECK'
set -euo pipefail
trap 'echo "Guest check stopped at line $LINENO" >&2' ERR
ss=/usr/local/bin/stacksmith
# Test only this guest's observer, with a protected CLI installation and
# no Docker socket, external scheduler, network or credentials. Keep the
# timer inactive so no service or group is needed in the minimal guest.
if [[ ! -f /observer-boot ]]; then
  observer=stacksmith-observer
  echo "Retiring only the observer units"
  observer_diagnostics() {
    echo "Observer check stopped at line $1" >&2
    for unit in "$observer".{timer,service}; do
      systemctl show --all --no-pager -p Id,Names,LoadState,FragmentPath,DropInPaths,NeedDaemonReload,UnitFileState,ActiveState,Job,RequiredBy,RequisiteOf,BoundBy,ConsistsOf,PropagatesStopTo,UpheldBy,WantedBy,TriggeredBy,Triggers "$unit" >&2
    done
  }
  trap 'observer_diagnostics "$LINENO"' ERR
  report=/run/stacksmith-observer/health.json
  mkdir -m 0750 /run/stacksmith-observer
  "$ss" brief --json >"$report" || test "$?" = 2
  chmod 0640 "$report"
  before=$(sha256sum "$ss" "$report")
  if ! "$ss" uninstall services --plan --json >/run/plan; then
    jq -r '.error.message' /run/plan >&2
    false
  fi
  id=$(jq -er 'select(.request == {"action":"uninstall","target":"services"} and
    .impact.changes == ["Retire stacksmith-observer.timer and its service. New scheduled runs will stop."]) |
    .id | select(test("^[0-9a-f]{64}$"))' /run/plan)
  [[ $(sha256sum "$ss" "$report") == "$before" ]]
  for unit in "$observer".{timer,service}; do
    [[ $(systemctl show -p LoadState --value "$unit") == loaded ]]
  done
  if ! "$ss" apply --plan "$id" --json >/run/receipt; then
    jq -r '.error.message' /run/receipt >&2
    false
  fi
  jq -e --arg id "$id" '.id == $id and .status == "applied" and .target == "services"' /run/receipt >/dev/null
  for unit in "$observer".{timer,service}; do
    [[ $(systemctl show -p LoadState --value "$unit") == not-found ]]
    [[ ! -e /etc/systemd/system/$unit && ! -L /etc/systemd/system/$unit ]]
  done
  [[ $(sha256sum "$ss" "$report") == "$before" ]]
  "$ss" work "$id" --json | jq -e '.items[0].status == "applied"' >/dev/null
  touch /observer-boot
  echo "Verified observer retirement, retained CLI, health report and receipt"
  exit 0
fi
if [[ ! -f /filter-boot ]]; then
  # Real systemd socket activation and filter process. Docker is a local
  # empty inventory in this guest, completely separate from the runner.
  filter_diagnostics() {
    echo "Filter check stopped at line $1" >&2
    systemctl show --no-pager -p Id,LoadState,ActiveState,Result,ExecMainStatus \
      docker.service stacksmith-filter.socket stacksmith-filter.service >&2
  }
  trap 'filter_diagnostics "$LINENO"' ERR
  systemctl start docker.service
  for ((i=0; i<50; i++)); do
    [[ -S /run/docker.sock ]] && break
    sleep 0.1
  done
  [[ -S /run/docker.sock ]]
  task() {
    "$ss" "$@" --json | jq -e 'if .error then error(.error.message) else . end'
  }
  id=$(task init filter --plan | jq -er '
    select(.request == {"action":"init","target":"filter"} and
      .impact.changes == ["Install the systemd Docker socket filter."]) | .id')
  task apply --plan "$id" | jq -e '.status == "applied"' >/dev/null
  systemctl is-active --quiet stacksmith-filter.service
  link=/etc/systemd/system/sockets.target.wants/stacksmith-filter.socket
  [[ -L $link && -S /run/stacksmith/docker.sock ]]
  id=$(task uninstall services --plan | jq -er '
    select(.request == {"action":"uninstall","target":"services"} and
      .impact.changes == ["Retire the Traefik discovery filter service and socket."]) | .id')
  task apply --plan "$id" | jq -e '.status == "applied"' >/dev/null
  for unit in stacksmith-filter.{socket,service}; do
    [[ $(systemctl show -p LoadState --value "$unit") == not-found ]]
    [[ ! -e /etc/systemd/system/$unit && ! -L /etc/systemd/system/$unit ]]
  done
  [[ ! -e $link && ! -L $link && ! -e /run/stacksmith/docker.sock && -x $ss ]]
  systemctl is-active --quiet docker.service
  touch /filter-boot
  echo "Verified filter retirement, socket removal and retained CLI"
  exit 0
fi
timer=stacksmith-maintenance.timer
boot=$(cat /proc/sys/kernel/random/boot_id)
if [[ ! -f /first-boot ]]; then
  systemctl is-enabled --quiet "$timer"
  systemctl is-active --quiet "$timer"
  "$ss" maintenance disable --plan --json > /run/plan
  id=$(jq -er 'select(.impact.changes[0] | contains("legacy")) | .id' /run/plan)
  "$ss" apply --plan "$id" --json | jq -e '.status=="applied"' >/dev/null
  echo "$boot" >/first-boot
  echo "Verified the CLI paused an enabled and active timer"
else
  [[ $(cat /first-boot) != "$boot" ]]
  # Docker and Tailscale are intentionally absent in the guest.
  rc=0
  "$ss" status --json >/run/status || rc=$?
  [[ $rc == 2 ]]
  jq -e '.maintenance | .timerKnown and .timerState=="inactive" and
    .timerFileState=="disabled" and .nextRunKnown and .nextRun==null' /run/status >/dev/null
  [[ $(systemctl show -p ExecMainStartTimestampMonotonic --value stacksmith-maintenance.service) == 0 ]]
  touch /second-boot
  echo "Verified a different boot ID, disabled timer and no service start"
fi
CHECK
for boot in observer filter first second; do
  mounts=()
  if [[ $boot == filter ]]; then
    echo 'docker:x:993:' | sudo tee -a "$guest/etc/group" >/dev/null
    sudo tee "$units/docker.service" >/dev/null <<'UNIT'
[Service]
Group=docker
ExecStart=/usr/bin/python3 -IS /engine.py
UNIT
    sudo tee "$guest/engine.py" >/dev/null <<'PY'
import os
from http.server import BaseHTTPRequestHandler
from socketserver import UnixStreamServer

class Engine(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass  # Local Unix socket clients have no IP address to log.

    def do_GET(self):
        data = {"/version": b'{"ApiVersion":"1.44"}', "/v1.44/containers/json?all=1": b'[]', "/_ping": b'OK'}
        if self.path not in data:
            self.send_error(404)
            return
        self.send_response(200)
        self.send_header("API-Version", "1.44")
        self.end_headers()
        self.wfile.write(data[self.path])

with UnixStreamServer("/run/docker.sock", Engine) as server:
    os.chmod("/run/docker.sock", 0o660)
    server.serve_forever()
PY
    sudo tee "$guest/docker-cli" >/dev/null <<'DOCKER'
#!/bin/sh
case "$*" in
  "volume ls --format {{.Name}}"|"network ls --format {{.Name}}"|"ps --all --quiet --no-trunc") exit 0 ;;
  *) exit 1 ;;
esac
DOCKER
    sudo chmod 0755 "$guest/docker-cli"
    mounts+=(--bind-ro="$guest/docker-cli:/usr/bin/docker")
  fi
  if [[ $boot == first ]]; then
    sudo install -m 0755 "$assets/maintain.py" "$guest/local/libexec/stacksmith-maintenance.py"
    sudo install -m 0644 "$assets/$timer" "$assets/stacksmith-maintenance.service" "$units/"
    sudo ln -s "../$timer" "$units/timers.target.wants/$timer"
    echo '{"status_url":"https://127.0.0.1:1/api/status"}' | sudo tee "$guest/etc/stacksmith-maintenance.json" >/dev/null
  fi
  echo "Checking the $boot guest boot"
  # Keep /usr intact through systemd shutdown. No host unit files from /etc
  # or service sockets are shared. The filter boot also gets a fake Docker CLI.
  sudo timeout -k 5 60 systemd-nspawn --quiet --boot --directory="$guest" \
    --settings=no --register=no --link-journal=no --private-network --resolv-conf=off --timezone=off \
    --bind-ro=/usr --bind-ro="$guest/local:/usr/local" "${mounts[@]}" \
    --console=read-only -- --unit=check.target --log-target=console --log-level=warning --show-status=error
  sudo test -f "$guest/$boot-boot"
done
