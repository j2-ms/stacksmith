# Review and roll out Portainer Agent changes

Use this optional operator workflow **after** updating and verifying
Portainer Server separately. Existing host-local timers retain their own
policies. Choose either independent timer updates or coordinated changes
for an agent. Stacksmith refuses to coordinate hosts with active or enabled
maintenance timers. It never disables an existing job.

## Prepare one trusted coordinator

Use a separate Linux management machine or the server host. Run as a
trusted operator with root access and an approved SSH identity with
known host keys for each selected agent. Use a root SSH session on each agent.
Fleet commands invoke /usr/local/bin/stacksmith directly without sudo. Keep the SSH configuration, executable and inventory
under the operator's control. No credentials go into the inventory.

Each selected inventory name must be the exact hostname returned by
`stacksmith discover`, with role `agent`. Use distinct addresses. The
remote installation needs this Core CLI with version-specific rollout
support, a recognized standalone agent, and an inactive, disabled updater
configured for the same HTTPS server. The coordinator and agents need
synchronized clocks. A combined server and local agent stay outside this
workflow.

Create root-owned mode 0600 files under a protected `/etc/stacksmith`:

- `rollout-key` holds a single Portainer access token with access to the
  configured environments. Use a dedicated identity with the narrowest
  available privileges. Treat it as administrative. Keep this credential
  on the coordinator. It never travels over SSH or appears in plan data.
- `rollout.json` names the trusted HTTPS origin, the maximum number of
  hosts reviewed together (1 through 5), and the exact Portainer environment
  IDs to include. The endpoint map defines the scope. Other inventory entries
  are untouched.

```json
{
  "server": "https://mgmt.example.com",
  "batchSize": 2,
  "endpoints": {
    "spark": 3,
    "archive": 4,
    "media": 6
  }
}
```

Confirm each endpoint ID and identity independently in Portainer before
use. The coordinator requires a valid TLS certificate and does not follow
redirects. It reads server version via `/api/status`. To verify connectivity
it uses the authenticated [Portainer Docker API proxy](https://docs.portainer.io/api/examples)
to list running containers in just the selected environment. The container
ID, image ID, image reference and name must match independent host discovery.
Raw container lists are discarded. The result establishes that management
can read the correct environment. It does not validate application health.

## Run

Use a trusted inventory such as `/etc/stacksmith/fleet.yml`. Every step
uses that same inventory. The machine-readable interface adds `--json`.

```sh
stacksmith rollout start:spark --inventory /etc/stacksmith/fleet.yml
stacksmith rollout status --inventory /etc/stacksmith/fleet.yml
stacksmith rollout approve:"${BATCH_ID:?Set the reviewed batch ID}" --inventory /etc/stacksmith/fleet.yml
stacksmith rollout next --inventory /etc/stacksmith/fleet.yml
```

Substitute the full displayed approval ID before running the approval
command. The first batch contains the named canary alone. Choose an
agent still running an older release to exercise real replacement.
An already-current canary and all downgrades are refused. Review the
reported previous and target versions, endpoints and restart impact.
The agent connection may briefly drop. Verify the canary in Portainer
before requesting the next batch. Each subsequent batch is staged in
hostname order. Approve each batch separately. Hosts update serially.
No server, Traefik or application changes are permitted.

Approval binds the inventory, endpoint configuration and exact short-lived
remote plan IDs. The server version is checked again by the updater under
its transaction lock. Each host must pass an authenticated management check
before advancing. Prior successes are checked again. An expired unstarted
batch can be restaged with `rollout next`. That invalidates the old batch ID.

## Read saved progress

`rollout status` compares the selected inventory and protected
`/etc/stacksmith/rollout.json` with the original selection. It reads no
API key, contacts no hosts and leaves approvals, progress and journals
untouched. This is saved evidence. Check the actual hosts separately.

With `--json`, read `scope` and `next` together. The saved `status` describes
the last recorded step. Only a `matched` scope can offer an action. An
expired unstarted batch has `expired: true` and `next: "rollout next"`.
For `mismatch`, select the original inventory and check endpoint settings.
For `unknown`, check access to both files and their format. In either case
`next` is empty and `advice` explains the correction. Preserve any
`pending` host and check its journal first.

## Recovery

Inspect `rollout status` after an error. Check the individual host's local
journal before taking action. The coordinator writes the pending host
before remote apply. If the connection drops, `rollout resume` only checks
the observed host and records verified convergence. It never retries the
mutation. After a successful resume, stage any remaining hosts with
`rollout next` and review a fresh approval.

On unresolved rollback, identity drift or management failure, halt and
reconcile the host independently. Preserve the root-private
`/var/lib/stacksmith/rollout.json` and remote transaction journals.
A new rollout cannot overwrite an active one. If authorized recovery
requires abandoning a rollout, first verify all pending operations have
stopped, preserve the progress file separately under operator control,
then begin a fresh canary review. Existing remote plans remain subject to
their own expiry and single-use checks.
