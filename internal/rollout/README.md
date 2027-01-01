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
Fleet commands invoke `/usr/local/bin/stacksmith` directly without sudo. Keep the SSH configuration, executable and inventory
under the operator's control. No credentials go into the inventory.

Each selected inventory name must be the exact hostname returned by
`stacksmith discover`, with role `agent`. Use distinct addresses. The
remote installation needs the Stacksmith CLI with version-specific rollout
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

On the trusted Linux coordinator, use the same protected inventory for
every step. Add `--json` for scripts. Choose one Agent running an older
release for the first batch. This Agent is the canary. Stacksmith refuses
an already-current canary and all downgrades.

```sh
sudo stacksmith rollout start:spark --inventory /etc/stacksmith/fleet.yml
```

Check [saved progress](#read-saved-progress) before approving. Compare
each hostname and previous image with the intended Portainer environment,
Server version and restart impact. The approval command starts the
replacements immediately. Closing the terminal leaves the decision open.

```sh
sudo stacksmith rollout status --inventory /etc/stacksmith/fleet.yml
```

Only after independent approval, enter the full batch ID in Bash.
The Agent connection may briefly drop.

```bash
read -r -p 'Approved batch ID ' id &&
  sudo stacksmith rollout approve:"$id" --inventory /etc/stacksmith/fleet.yml
```

Verify the canary in Portainer before staging the next batch.

```sh
sudo stacksmith rollout next --inventory /etc/stacksmith/fleet.yml
```

Approve each subsequent batch separately. Hosts update serially in
hostname order. Server, Traefik and application changes stay outside
this rollout.

Approval binds the coordinator executable, inventory, endpoint settings and
exact remote plan IDs. The server version is checked again by the updater under
its transaction lock. Each host must pass an authenticated management check
before advancing. Prior successes are checked again. New v2 reviews have no decision deadline. A legacy Agent can issue a
time-limited v1 review. An expired unstarted batch can be restaged with `rollout next`. That invalidates the old batch ID.

## Read saved progress

`rollout status` compares the selected inventory and protected
`/etc/stacksmith/rollout.json` with the original selection. It reads no
API key, contacts no hosts and leaves approvals, progress and journals
untouched. This is saved evidence. Check the actual hosts separately.

The report names the verified Agents. Add `--verbose` to compare container
IDs, individual host plan IDs and verification times with your records.
The coordinator only offers approval for the current batch. If a host
change is unconfirmed, [check that host first](#recovery).

Replacing a batch or stopping the rollout removes the old batch from
current progress. Unused reviews stay on the Agent hosts.
[Check them against the coordinator journal](#check-unused-reviews).

With `--json`, read `scope` and `next` together. The saved `status` describes
the last recorded step. Only a `matched` scope can offer an action. An
expired unstarted batch has `expired: true` and `next: "rollout next"`.
For `mismatch`, select the original inventory and check endpoint settings.
For `unknown`, check access to both files and their format. In either case
`next` is empty and `advice` explains the correction. Preserve any
`pending` host and check its journal first.

If the coordinator changed, `reviewChanged: true` directs you to a fresh
batch. When the status is `verified`, you can stage the next batch or
stop here. A pending host always needs [verification](#recovery) first.

## Stop a rollout

On the trusted coordinator, check the saved rollout with the same inventory.

```sh
sudo stacksmith rollout status --inventory /etc/stacksmith/fleet.yml
```

Use the full ID in the displayed `rollout discard` command. For an unused
batch this can be the batch ID. Between batches, after a legacy review
expires or after the coordinator changes, use the separate stop command
from status (the optional `discard` field in JSON). That ID cannot approve
an update. If another operator has advanced the rollout, check status again.

```bash
read -r -p 'Full ID from the discard command ' id &&
  sudo stacksmith rollout "discard:$id" --inventory /etc/stacksmith/fleet.yml
```

Stopping works even if the Server or an Agent is offline. It closes the
rollout on the coordinator and keeps verified progress. Agents already
updated stay in place. No host is contacted.

## Check unused reviews

Before replacing or removing the CLI on an Agent host, finish or stop
the rollout on the coordinator. Have the host owner run
`sudo stacksmith work --verbose` locally and inspect each candidate with
`sudo stacksmith work ID`.

Each successful save appends a `rollout` entry to the coordinator's
private journal at `/var/lib/stacksmith/operations.jsonl`. Find this
rollout's earlier batch, since the stop entry clears it. Match the
hostname and full host plan ID to the same `host` and `planId` pair in
`progress.batch`. An interrupted review or failed save can leave a host
review without a matching journal entry.

Withdraw only a confirmed unused review from this rollout with
`sudo stacksmith work discard ID` on the original Agent host. Leave
unmatched reviews alone. Never discard or repeat an unconfirmed attempt.

## Recovery

After a disconnect, run `rollout status` on the coordinator with the
original inventory. The coordinator records the pending host before
requesting a replacement. Sign in to that Agent host. Use the displayed
`sudo stacksmith work ID` with its full host plan ID, then check its
private journal and actual container. Never repeat the approval.

Once you have confirmed the outcome, use the displayed `rollout resume`
on the coordinator. It verifies the Agent through Portainer and records
the result without requesting another replacement. If saving that result
failed, check `rollout status` and the journals again. The coordinator
may already list that Agent as verified. Use `rollout resume` only if
the host is still pending. Use `rollout next` to review any remaining
hosts for separate approval.

On unresolved rollback, identity drift or management failure, halt and
reconcile the host independently. Preserve the root-private
`/var/lib/stacksmith/rollout.json` and remote transaction journals.
A new rollout cannot overwrite an active one. If authorized recovery
requires abandoning a rollout, first verify all pending operations have
stopped, preserve the progress file separately under operator control,
then begin a fresh canary review. Existing remote plans remain subject to
their own revalidation and single-use checks.
