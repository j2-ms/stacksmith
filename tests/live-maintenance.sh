#!/usr/bin/env bash
# Real systemd on a disposable runner. No network requests or updater work.
set -Eeuo pipefail
[[ ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted &&
   ${RUNNER_OS:-} == Linux && ${CI:-} == true && $EUID != 0 ]] || exit 1

unit=/etc/systemd/system
timer=stacksmith-maintenance.timer
service=stacksmith-maintenance.service
config=/etc/stacksmith-maintenance.json
script=/usr/local/libexec/stacksmith-maintenance.py
journal=/var/lib/stacksmith-maintenance
stamp=/var/lib/systemd/timers/stamp-$timer
assets=internal/maintenance/assets
for file in "$config" "$script" "$journal" "$stamp" "$unit/$timer" "$unit/$service" \
            "$unit/$timer.d" "$unit/$service.d" "$unit/timers.target.wants/$timer"; do
  sudo test ! -e "$file" && sudo test ! -L "$file" || exit 1
done
for name in "$timer" "$service"; do
  [[ $(systemctl show -p LoadState --value "$name") == not-found ]]
done
! docker inspect --type container portainer_agent >/dev/null 2>&1 || exit 1
tmp=$(mktemp -d)
archive=
release_reader() {
  # The real updater fails closed on a pending Portainer transaction.
  printf '{"pending":{"marker":"blocked-read"}}' | sudo timeout 5 tee "$journal/portainer.json" >/dev/null
}
cleanup() {
  local rc=$?
  set +e
  if (( rc != 0 )); then
    systemctl show -p ActiveState -p UnitFileState -p LoadState -p NeedDaemonReload "$timer" "$service" >&2
  fi
  sudo systemctl disable --now "$timer" >/dev/null 2>&1
  if sudo test -p "$journal/portainer.json"; then release_reader; fi
  sudo rm -f "$config" "$script" "$unit/$timer" "$unit/$service" "$stamp" \
    "$journal"/{lock,agent.json,agent.new,portainer.json}
  sudo rmdir "$journal"
  if [[ -n $archive ]]; then
    sudo rm -f "$archive"/{stacksmith-maintenance.json,stacksmith-maintenance.py} "$archive/$timer" "$archive/$service"
    sudo rmdir "$archive"
  fi
  sudo systemctl daemon-reload
  rm -f "$tmp"/{config,plan,status,refusal,before,after,core.py,core.service,record}
  rmdir "$tmp"
  exit "$rc"
}
trap cleanup EXIT
trap 'printf "Maintenance fixture stopped at line %s\n" "$LINENO" >&2' ERR

ss() { sudo ./stacksmith "$@" --json; }
status() {
  local rc=0
  ss status >"$tmp/status" || rc=$?
  [[ $rc == 0 || $rc == 2 ]]
}
paused() {
  status
  jq -e '.maintenance |
    .installed and .timerKnown and .timerFileState=="disabled" and .timerState=="inactive" and
    (.active|not) and (.enabled|not) and .nextRunKnown and (.nextRun==null) and
    (.schedule|contains("04:00:00"))' "$tmp/status" >/dev/null
  sudo test ! -L "$unit/timers.target.wants/$timer"
}
preview() {
  ss maintenance disable --plan >"$tmp/plan"
  jq -e --arg owner "$1" --arg timer "$timer" '
    .request == {"action":"maintenance","target":"disable"} and .impact.restarts == [] and
    (.impact.verification[0] | contains($owner + " " + $timer))' "$tmp/plan" >/dev/null
}
approve() {
  ss apply --plan "$(jq -er .id "$tmp/plan")" | jq -e '.status=="applied" and .target=="disable"' >/dev/null
  paused
}
evidence() {
  sudo sha256sum "$config" "$script" "$unit/$timer" "$unit/$service" "$journal"/{agent.json,lock}
  systemctl show -p Result -p ActiveState -p ExecMainStartTimestampMonotonic "$service"
}
# A new, unprivileged systemd computes the boot transaction from disk.
# Keep unrelated service metadata out of logs. No jobs execute in test mode.
boot() {
  env -i PATH=/usr/bin:/bin /usr/lib/systemd/systemd --system --test --unit=timers.target --no-pager 2>/dev/null |
    awk -v expected="$1" -v timer="$timer" '
      /By jobs:/ { jobs=1 }
      jobs && index($0, "timers.target") { target=1 }
      jobs && index($0, timer) { present=1 }
      END { exit (!target || (present+0 != expected)) }'
}

echo "Comparing the same legacy service failure before and after a timer-only pause"
printf '{\n  "status_url": "https://127.0.0.1:1/api/status"\n}' >"$tmp/config"
sudo install -D -m 0755 "$assets/maintain.py" "$script"
sudo install -m 0644 "$tmp/config" "$config"
sudo install -m 0644 "$assets/$timer" "$assets/$service" "$unit/"
sudo install -d -m 0700 "$journal"
sudo install -m 0600 /dev/null "$journal/lock"
printf '{"previous_image":"sha256:%064x","retired_images":[]}' 1 >"$tmp/record"
sudo install -m 0600 "$tmp/record" "$journal/agent.json"
sudo systemctl daemon-reload
# Holding the updater's real flock forces an exit before it reaches Docker.
if sudo flock -n "$journal/lock" systemctl start "$service" 2>/dev/null; then exit 1; fi
sudo systemctl enable --now "$timer"
status
jq -e '.maintenance | .enabled and .active and .nextRunKnown and (.nextRun|endswith("Z")) and
  .serviceResult=="exit-code" and .serviceState=="failed"' "$tmp/status" >/dev/null
boot 1
preview legacy
systemctl is-active --quiet "$timer"
systemctl is-enabled --quiet "$timer"
echo "# Local edit after review" | sudo tee -a "$unit/$service" >/dev/null
rc=0
ss apply --plan "$(jq -er .id "$tmp/plan")" >"$tmp/refusal" || rc=$?
[[ $rc == 1 ]]
jq -e '.error.message | contains("before dispatch")' "$tmp/refusal" >/dev/null
systemctl is-active --quiet "$timer"
sudo install -m 0644 "$assets/$service" "$unit/$service"
sudo systemctl daemon-reload
evidence >"$tmp/before"
preview legacy
approve
sudo systemctl daemon-reload
paused
boot 0
preview legacy
jq -e '.impact.changes == []' "$tmp/plan" >/dev/null
approve
evidence >"$tmp/after"
diff "$tmp/before" "$tmp/after"
jq -e '.maintenance.serviceResult=="exit-code"' "$tmp/status" >/dev/null

echo "Checking separately approved legacy retirement and retaining recovery history"
[[ $(sudo stat -c '%u:%a' "$journal/lock") == 0:600 ]]
archive=$(sudo mktemp -d /var/lib/stacksmith/retired-maintenance.XXXXXXXX)
sudo flock -n "$journal/lock" /usr/bin/mv -n -- "$unit/$timer" "$unit/$service" "$script" "$config" "$archive/"
sudo systemctl daemon-reload
status
jq -e '(.maintenance.installed|not) and .maintenance.history==["agent"] and
  (.issues | map(select(startswith("maintenance."))) == [])' "$tmp/status" >/dev/null
rc=0
# The caller owns the private output directory.
# shellcheck disable=SC2024
sudo flock -n "$journal/lock" ./stacksmith status --json >"$tmp/status" || rc=$?
[[ $rc == 2 ]]
jq -e '.issues | index("maintenance.lock-unavailable") != null' "$tmp/status" >/dev/null
sudo install -m 0600 /dev/null "$journal/agent.new"
status
jq -e '.issues | index("maintenance.journal-unreadable") != null' "$tmp/status" >/dev/null
sudo rm "$journal/agent.new"

echo "Pausing Core timers in mixed boot and runtime states, even during recovery"
python3 -ISB - "$assets" "$tmp" <<'PY'
from pathlib import Path
import sys
src, out = map(Path, sys.argv[1:])
legacy = (src / "maintain.py").read_text()
extension = (src / "core.py").read_text()
marker = 'if __name__ == "__main__":'
settings = 'WITH_AGENT = True\nBACKED_UP_IMAGE = ""\nBACKED_UP_CONTAINER = ""\n'
(out / "core.py").write_text(legacy.replace(marker, settings + extension + "\n\n" + marker, 1))
unit = (src / "stacksmith-maintenance.service").read_text()
(out / "core.service").write_text(unit.replace("/usr/bin/python3 ", "/usr/bin/python3 -I -B ", 1))
PY
sudo install -m 0600 "$tmp/config" "$config"
sudo install -m 0600 "$tmp/core.py" "$script"
sudo install -m 0600 "$tmp/core.service" "$unit/$service"
sudo install -m 0600 "$assets/$timer" "$unit/$timer"
sudo systemctl daemon-reload
sudo systemctl enable "$timer"
preview Core
approve
sudo systemctl start "$timer"
printf '{"pending":{"marker":"private-fixture"}}' >"$tmp/record"
sudo install -m 0600 "$tmp/record" "$journal/agent.json"
evidence >"$tmp/before"
preview Core
jq -e '.impact.preserves | any(contains("Pending recovery"))' "$tmp/plan" >/dev/null
approve
jq -e '.maintenance.pending == ["agent"]' "$tmp/status" >/dev/null
! grep -q private-fixture "$tmp/plan" "$tmp/status" || exit 1
evidence >"$tmp/after"
diff "$tmp/before" "$tmp/after"

echo "Pausing while the service is running and the recovery record cannot be read"
# Hold the unmodified service at its first recovery read, before Docker access.
# Discovery must reject the FIFO without opening it. Only the fixture releases
# the service, after checking the exact same process survived the timer pause.
sudo mkfifo -m 0600 "$journal/portainer.json"
sudo systemctl enable --now "$timer"
sudo systemctl start --no-block "$service"
# Observe the updater's nonblocking lock without competing for it.
running=
for _ in {1..100}; do
  pid=$(systemctl show -p MainPID --value "$service")
  if [[ $pid -gt 0 ]] && sudo lslocks --noheadings --notruncate --output PID,PATH |
    awk -v pid="$pid" -v path="$journal/lock" '$1==pid && $2==path { held=1 } END { exit !held }'; then
    running=$pid
    break
  fi
  sleep 0.1
done
[[ -n $running ]]
preview Core
jq -e '(.impact.preserves | any(contains("in-flight"))) and
  (.impact.preserves | any(contains("unreadable")))' "$tmp/plan" >/dev/null
approve
[[ $(systemctl show -p MainPID --value "$service") == "$running" ]]
jq -e '.maintenance.serviceState=="activating" and
  (.issues | index("maintenance.journal-unreadable") != null)' "$tmp/status" >/dev/null
release_reader
for _ in {1..100}; do
  if systemctl is-failed --quiet "$service"; then break; fi
  sleep 0.1
done
systemctl is-failed --quiet "$service"
sudo rm "$journal/portainer.json"
paused
