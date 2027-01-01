#!/usr/bin/env bash
set -euo pipefail
[[ "${GITHUB_ACTIONS:-}" == true && "${RUNNER_ENVIRONMENT:-}" == github-hosted &&
   "${RUNNER_OS:-}" == Linux && "${CI:-}" == true && $EUID != 0 ]]
sudo test ! -e /usr/local/bin/stacksmith
sudo test ! -L /usr/local/bin/stacksmith
sudo test ! -e /run/stacksmith-observer
for unit in stacksmith-observer.{service,timer}; do
  [[ $(systemctl show -p LoadState --value "$unit") == not-found ]]
  [[ ! -e /etc/systemd/system/$unit && ! -L /etc/systemd/system/$unit ]]
done
sudo groupadd --system stacksmith-observers
sudo install -m 0755 stacksmith /usr/local/bin/stacksmith
sudo install -m 0644 contrib/observer/stacksmith-observer.{service,timer} /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemd-analyze verify stacksmith-observer.service stacksmith-observer.timer
sudo systemctl start stacksmith-observer.service
f=/run/stacksmith-observer/health.json
[[ $(sudo stat -c '%U:%G:%a' "$f") == root:stacksmith-observers:640 ]]
# Exercise an explicit unprivileged UID and single GID with no supplementary
# groups. The hosted runner's sudo policy does not support selecting a GID.
reader() {
  sudo /usr/bin/setpriv --reuid=nobody --regid="$1" --clear-groups --no-new-privs "${@:2}"
}
reader stacksmith-observers jq -e '
 .schemaVersion==1 and .completeDockerInventory and .checks.passed["inventory.docker"]==1 and
 (keys==["checks","completeDockerInventory","containers","observedAt","role","schemaVersion"])
' "$f" >/dev/null
if reader stacksmith-observers test -w "$f" || reader stacksmith-observers test -w /run/stacksmith-observer || reader nogroup test -r "$f"; then
  echo "Unexpected observer permissions"
  exit 1
fi

# The inactive timer still owns a service that calls the CLI. Exercise
# the real manager's reverse dependencies and reload.
echo "Retiring only the observer units on the disposable runner"
ss=/usr/local/bin/stacksmith
before=$(sudo sha256sum "$ss" "$f")
preview=$(sudo "$ss" uninstall services --plan --json) || {
  jq -r '.error.message' <<<"$preview" >&2
  exit 1
}
id=$(jq -er 'select(.request == {"action":"uninstall","target":"services"} and
  .impact.changes == ["Retire stacksmith-observer.timer and its service. New scheduled runs will stop."]) |
  .id | select(test("^[0-9a-f]{64}$"))' <<<"$preview")
[[ $(sudo sha256sum "$ss" "$f") == "$before" ]]
result=$(sudo "$ss" apply --plan "$id" --json) || {
  jq -r '.error.message' <<<"$result" >&2
  exit 1
}
jq -e --arg id "$id" '.id == $id and .status == "applied" and .target == "services"' <<<"$result" >/dev/null
for unit in stacksmith-observer.{service,timer}; do
  [[ $(systemctl show -p LoadState --value "$unit") == not-found ]]
  [[ ! -e /etc/systemd/system/$unit && ! -L /etc/systemd/system/$unit ]]
done
[[ $(sudo sha256sum "$ss" "$f") == "$before" ]]
sudo "$ss" work "$id" --json | jq -e '.items[0].status == "applied"' >/dev/null
