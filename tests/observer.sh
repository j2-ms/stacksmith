#!/usr/bin/env bash
set -euo pipefail
[[ "${GITHUB_ACTIONS:-}" == true && "${RUNNER_ENVIRONMENT:-}" == github-hosted ]]
sudo test ! -e /usr/local/bin/stacksmith
sudo test ! -e /run/stacksmith-observer
sudo groupadd --system stacksmith-observers
sudo install -m 0755 stacksmith /usr/local/bin/stacksmith
sudo install -m 0644 contrib/observer/stacksmith-observer.{service,timer} /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemd-analyze verify stacksmith-observer.service stacksmith-observer.timer
sudo systemctl start stacksmith-observer.service
f=/run/stacksmith-observer/health.json
[[ $(sudo stat -c '%U:%G:%a' "$f") == root:stacksmith-observers:640 ]]
sudo -u nobody -g stacksmith-observers jq -e '
 .schemaVersion==1 and .completeDockerInventory and .checks.passed["inventory.docker"]==1 and
 (keys==["checks","completeDockerInventory","containers","observedAt","role","schemaVersion"])
' "$f" >/dev/null
if sudo -u nobody -g stacksmith-observers test -w "$f" || sudo -u nobody test -r "$f"; then
  echo "Unexpected observer permissions"
  exit 1
fi
