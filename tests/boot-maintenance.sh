#!/usr/bin/env bash
# Boot the same disposable Linux userspace twice. Keep the guest's files,
# network, PID 1 and system bus separate from those of the hosted runner.
set -euo pipefail
[[ ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted &&
   ${RUNNER_OS:-} == Linux && ${CI:-} == true && $EUID != 0 ]] || exit 1
guest=$(sudo mktemp -d /var/tmp/stacksmith-boot.XXXXXXXX)
trap 'sudo rm -rf -- "$guest"' EXIT
units=$guest/etc/systemd/system
timer=stacksmith-maintenance.timer
assets=internal/maintenance/assets
sudo mkdir -p "$units/timers.target.wants" "$guest"/{var/lib,usr,local/libexec,local/bin,root,tmp}
for name in bin sbin lib lib64; do sudo ln -s "usr/$name" "$guest/$name"; done
sudo install -m 0644 /usr/lib/os-release "$guest/etc/os-release"
echo 0123456789abcdef0123456789abcdef | sudo tee "$guest/etc/machine-id" >/dev/null
sudo install -m 0755 stacksmith "$guest/local/bin/stacksmith"
sudo install -m 0755 "$assets/maintain.py" "$guest/local/libexec/stacksmith-maintenance.py"
sudo install -m 0644 "$assets/$timer" "$assets/stacksmith-maintenance.service" "$units/"
sudo ln -s "../$timer" "$units/timers.target.wants/$timer"
echo '{"status_url":"https://127.0.0.1:1/api/status"}' | sudo tee "$guest/etc/stacksmith-maintenance.json" >/dev/null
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
for boot in first second; do
  echo "Checking the $boot guest boot"
  # Keep /usr intact through systemd shutdown. Only /usr/local is supplied
  # by the fixture. No host unit files from /etc or service sockets are shared.
  sudo timeout -k 5 60 systemd-nspawn --quiet --boot --directory="$guest" \
    --settings=no --register=no --link-journal=no --private-network --resolv-conf=off --timezone=off \
    --bind-ro=/usr --bind-ro="$guest/local:/usr/local" \
    --console=read-only -- --unit=check.target --log-target=console --log-level=warning --show-status=error
  sudo test -f "$guest/$boot-boot"
done
