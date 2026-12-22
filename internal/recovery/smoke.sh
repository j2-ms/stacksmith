#!/usr/bin/env bash
# Exercise a disposable service on a fresh hosted runner after tests/adoption.sh.
set -euo pipefail
[[ "${GITHUB_ACTIONS:-}" == true && "${RUNNER_ENVIRONMENT:-}" == github-hosted ]]
[[ ! -e /etc/stacksmith/recovery && ! -e /var/lib/stacksmith-fixture ]]
docker inspect ss-smoke >/dev/null
work="$(mktemp -d)"
private=/etc/stacksmith/recovery
data=/var/lib/stacksmith-fixture
state=/var/lib/stacksmith/recovery/fixture
ss() { sudo ./stacksmith "$@" --json; }
approve() {
  local plan
  plan="$(ss plan "$@" | jq -er .id)"
  ss apply --plan "$plan" | jq -e '.status == "applied"'
}

# A catalogue with a bind directory and a password. Never emit the handoff.
mkdir "$work/fixture"
printf '%s\n' 'FIXTURE_PASSWORD=' 'FIXTURE_DATA_DIR=' >"$work/fixture/.env.example"
cat >"$work/fixture/stacksmith.yml" <<'YAML'
schemaVersion: 1
name: Fixture
access: private
backup: export
secrets:
  - variable: FIXTURE_PASSWORD
    bytes: 32
directories:
  - name: data
    variable: FIXTURE_DATA_DIR
    uid: 10001
    gid: 10001
YAML
cat >"$work/fixture/docker-compose.yml" <<'YAML'
services:
  fixture:
    image: nginx:alpine
    environment:
      FIXTURE_PASSWORD: ${FIXTURE_PASSWORD:?required}
    volumes:
      - ${FIXTURE_DATA_DIR:?required}:/data
YAML
approve prepare fixture --catalog "$work"
service=/var/lib/stacksmith/services/fixture
[[ "$(sudo stat -c '%a %u %g' "$service/data")" == '700 10001 10001' ]]
[[ "$(sudo stat -c '%a %u' "$service/secrets.env")" == '600 0' ]]
ss plan prepare fixture --catalog "$work" | jq -e '.impact.changes == []'

# Stage a private export. Keep the repository credential out of shell arguments.
sudo install -d -m 0700 "$private" "$data"
openssl rand -hex 32 | sudo install -m 0600 /dev/stdin "$private/fixture.password"
sudo restic --repo "$data/repository" --password-file "$private/fixture.password" init
sudo chmod 0600 "$data/repository/config"
sudo install -m 0600 /dev/stdin "$private/fixture.json" <<EOF
{"repository":"$data/repository","container":"ss-smoke","version":"ci","export":"$data/private.tar.gz"}
EOF
printf 'fixture\n' >"$work/payload"
tar -C "$work" -czf "$work/private.tar.gz" payload
sudo install -m 0600 "$work/private.tar.gz" "$data/private.tar.gz"
approve backup fixture
snapshot="$(sudo jq -er '.Snapshot' "$state/latest.json")"
# A pending server migration must allow isolated staging while blocking writes.
journal=/var/lib/stacksmith-maintenance
sudo mkdir -m 0700 "$journal"
printf '%s' '{"pending":{"phase":"failed"}}' | sudo install -m 0600 /dev/stdin "$journal/portainer.json"
if ss plan backup fixture; then echo 'pending journal ignored'; exit 1; fi
approve restore fixture
approve recover "fixture@$snapshot"
sudo rm "$journal/portainer.json"
sudo rmdir "$journal"
docker stop ss-smoke
if ss plan backup fixture; then echo 'stopped application accepted'; exit 1; fi
docker start ss-smoke
sudo find "$state" -name VERIFIED.json | grep -c VERIFIED.json | grep -x 2
sudo find "$state" -name fixture.tar.gz -exec cmp '{}' "$work/private.tar.gz" ';' -print | grep -c fixture.tar.gz | grep -x 2
sudo touch -d '2 days ago' "$data/private.tar.gz"
if ss plan backup fixture; then echo 'stale application export accepted'; exit 1; fi
