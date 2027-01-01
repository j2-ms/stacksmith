#!/usr/bin/env bash
# Disposable containers and a real socket-activated filter on a hosted runner only.
set -euo pipefail
[[ ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted &&
   ${RUNNER_OS:-} == Linux && ${CI:-} == true ]] || {
  echo "This integration suite requires a disposable GitHub-hosted Linux runner." >&2
  exit 1
}
unset DOCKER_CONTEXT DOCKER_TLS_VERIFY DOCKER_CERT_PATH
export DOCKER_HOST=unix:///var/run/docker.sock
[[ -x ./stacksmith ]]
units=/etc/systemd/system
socket=/run/stacksmith/docker.sock
activation=$units/sockets.target.wants/stacksmith-filter.socket
for path in /usr/local/bin/stacksmith /run/stacksmith "$activation" "$units"/stacksmith-filter.{socket,service}; do
  sudo test ! -e "$path" && sudo test ! -L "$path" || exit 1
done
docker info --format 'Engine {{.ServerVersion}}'
docker pull traefik:latest
docker pull nginx:alpine

backend_a=
backend_b=
proxy=
network="ss-filter-$GITHUB_RUN_ID-$GITHUB_RUN_ATTEMPT"
created_network=
cli_tree=
cleanup() {
  local result=$? id
  set +e
  if (( result != 0 )); then
    echo "Filter smoke failed. Local unit and disposable container states:" >&2
    sudo systemctl show stacksmith-filter.service stacksmith-filter.socket \
      -p ActiveState -p SubState -p Result -p ExecMainStatus >&2
    for id in "$proxy" "$backend_a" "$backend_b"; do
      if [[ -n $id ]]; then
        docker inspect -f '{{.Name}} {{.State.Status}} {{.State.ExitCode}}' "$id" >&2
      fi
    done
    # Report counts only. Provider logs can contain service configuration.
    if [[ -n $proxy ]]; then
      printf 'Traefik provider errors: ' >&2
      docker logs "$proxy" 2>&1 | grep -icE 'error|ERR ' >&2
    fi
  fi
  for id in "$proxy" "$backend_a" "$backend_b"; do
    if [[ -n $id ]]; then docker rm -fv "$id" >/dev/null; fi
  done
  if [[ -n $created_network ]]; then docker network rm "$created_network" >/dev/null; fi
  if sudo test -f "$units/stacksmith-filter.socket"; then
    sudo systemctl stop stacksmith-filter.socket stacksmith-filter.service
  fi
  sudo rm -f "$activation" "$units/stacksmith-filter.service" "$units/stacksmith-filter.socket" /usr/local/bin/stacksmith
  if [[ -n $cli_tree ]]; then
    sudo rm -f "$cli_tree/bin/stacksmith"
    sudo rmdir "$cli_tree/bin" "$cli_tree"
  fi
  sudo systemctl daemon-reload
  exit "$result"
}
trap cleanup EXIT

# The hosted tool directory can be writable by the runner. Give each CLI
# invocation a private, root-owned /usr/local without changing host permissions.
# Link the same executable at the path the socket service runs.
cli_tree=$(sudo mktemp -d /var/tmp/stacksmith-filter.XXXXXXXX)
sudo install -D -o root -g root -m 0755 ./stacksmith "$cli_tree/bin/stacksmith"
sudo ln "$cli_tree/bin/stacksmith" /usr/local/bin/stacksmith
ss() {
  sudo systemd-run --quiet --wait --pipe --collect --property="BindReadOnlyPaths=$cli_tree:/usr/local" \
    /usr/local/bin/stacksmith "$@" --json
}
echo "Installing the filter from a reviewed plan"
install_id=$(ss init filter --plan | jq -er '
  if .error then error(.error.message) else
    select(.request == {"action":"init","target":"filter"} and
      .impact.changes == ["Install the systemd Docker socket filter."]) | .id
  end')
ss apply --plan "$install_id" | jq -e 'if .error then error(.error.message) else .status == "applied" end'
sudo test -L "$activation"
filtered() {
  sudo curl -q --noproxy '*' --max-time 8 -sS --unix-socket "$socket" "$@"
}
ping=$(filtered -f http://localhost/_ping)
[[ $ping == OK ]]
api=$(docker version --format '{{.Server.APIVersion}}')
base="http://localhost/v$api"
echo "Checking read-only filter boundaries"
for item in "POST /containers/create" "DELETE /containers/not-a-container" \
            "GET /images/json" "GET /info" "GET /volumes"; do
  read -r method path <<< "$item"
  code=$(filtered -o /dev/null -w '%{http_code}' -X "$method" "$base$path")
  [[ $code == 403 ]] || { echo "Expected 403, got $code on $method $path" >&2; exit 1; }
done

created_network=$(docker network create --internal "$network")
start_backend() {
  local key=$1
  docker run --detach --network "$network" --env SENTINEL=synthetic-private \
    --label private.label=synthetic-private --label traefik.enable=true \
    --label "traefik.docker.network=$network" \
    --label "traefik.http.routers.$key.rule=Host(\`$key.example.invalid\`)" \
    --label "traefik.http.services.$key.loadbalancer.server.port=80" nginx:alpine
}
backend_a=$(start_backend alpha)
filtered -f "$base/containers/json" |
  jq -e --arg id "$backend_a" 'any(.[]; .Id == $id) and all(.[]; keys == ["Id"])' >/dev/null
filtered -f "$base/containers/$backend_a/json" |
  jq -e '.Config.Labels["traefik.enable"] == "true" and .Config.Env == null and
         .Mounts == null and (tostring | contains("synthetic-private") | not)' >/dev/null

proxy=$(docker run --detach --network host \
  --mount type=bind,source=/run/stacksmith,target=/run/stacksmith,readonly \
  traefik:latest --providers.docker=true --providers.docker.exposedbydefault=false \
  --providers.docker.endpoint=unix:///run/stacksmith/docker.sock \
  --entrypoints.test.address=127.0.0.1:18083 --log.format=json)
expect_route() {
  local name=$1 expected=$2 code=
  for ((attempt=1; attempt<=45; attempt++)); do
    code=$(curl -q --noproxy '*' --max-time 2 -s -o /dev/null -w '%{http_code}' \
      -H "Host: $name.example.invalid" http://127.0.0.1:18083/ || true)
    if [[ $code == "$expected" ]]; then
      echo "$name returned $code"
      return
    fi
    sleep 1
  done
  echo "$name expected $expected, got $code" >&2
  exit 1
}
echo "Checking startup discovery"
expect_route alpha 200
expect_route bravo 404
echo "Checking route addition and removal via the filtered Docker event stream"
backend_b=$(start_backend bravo)
expect_route bravo 200
docker stop -t 5 "$backend_b" >/dev/null
expect_route bravo 404
expect_route alpha 200

echo "Checking login, status-only access and revocation with real Portainer"
docker rm -fv "$proxy" >/dev/null
proxy=
docker pull portainer/portainer-ce:latest
STACKSMITH_ACCESS_NETWORK="$network" go test -count=1 -timeout 3m -v -run '^TestManagementRoutes$' ./internal/base

echo "Checking the published Server, matching Agent and Traefik images against local Docker metadata"
STACKSMITH_TEST_UPGRADE_IMAGES="$network" go test -count=1 -timeout 7m -v -run '^TestPublishedUpgradeTargets$' ./internal/maintenance

echo "Checking filter consumers and service removal on systemd"
if refusal=$(ss uninstall services --plan); then
  echo "Accepted filter removal with other routed workloads" >&2
  exit 1
fi
jq -e '.error.message | startswith("Another workload") or error(.)' <<<"$refusal"
docker rm -fv "$backend_a" "$backend_b" >/dev/null
backend_a=
backend_b=
remove_id=$(ss uninstall services --plan | jq -er '
  if .error then error(.error.message) else
    select(.request.target == "services" and
      .impact.changes == ["Retire the Traefik discovery filter service and socket."]) | .id
  end')
ss apply --plan "$remove_id" | jq -e 'if .error then error(.error.message) else .status == "applied" end'
for path in "$socket" "$activation" "$units"/stacksmith-filter.{socket,service}; do
  sudo test ! -e "$path" && sudo test ! -L "$path" || exit 1
done
for unit in stacksmith-filter.{socket,service}; do
  [[ $(systemctl show -p LoadState --value "$unit") == not-found ]]
done
sudo test -x /usr/local/bin/stacksmith
[[ $(docker inspect -f '{{.State.Running}}' ss-smoke) == true ]]
