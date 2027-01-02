# Operating an existing installation

Start on one host. Leave Git stacks with Portainer and updates with their existing owner until you approve a handoff. A Server that also runs an Agent has the role `combined`.

## First look, before installation

Sign in to the intended Linux host as usual, for example over ordinary
SSH. Confirm the hostname. If needed, [install the verified CLI](release.md#first-install)
there. Tailscale networking can provide private browser and Agent access
without enabling Tailscale SSH.

### Direct commands

Run `stacksmith` for the version and common tasks. It prints help without
checking the host. `stacksmith --help --verbose` lists all commands. On the
Linux host, start as your usual user.

```sh
stacksmith status
stacksmith doctor
stacksmith doctor --verbose
```

`status` shows what Stacksmith could observe. `doctor` names each check,
including passes. Verbose output includes the check IDs, scope and evidence.
Host-only `verify` checks health. `verify APP` checks the declared application
files instead. Only a complete inventory can establish zero containers.
Check browser sign-in, the expected Docker hostname and authenticated Agent
access separately. A running container cannot establish any of those.

For counts without resource names, use `stacksmith brief`. Add `--verbose`
for counts by check ID. Follow up privately with `doctor --verbose`. On
an installed fleet that opens another SSH connection to each selected host.
Substitute the same private inventory for `FILE`. Fleet output still names
the inventory hosts. Use `--ascii` for plain labels or `NO_COLOR` to disable color.

### Migrate pre-install scripts

The Tailscale SSH probe has retired. Each older invocation below fails
with exit 1 before reading an inventory, contacting a host, checking the
local machine or starting a change. With `--json`, expect one v1
`operation.failed` error on stdout and empty stderr. Offline topic help
still explains the migration.

| Former request | Replacement on an installed host |
| --- | --- |
| `inspect LOGIN` | Sign in as usual and run `stacksmith status` on that host. |
| `doctor LOGIN` | Run `stacksmith doctor` on that host. |
| `inspect --host NAME` | Use `stacksmith status --host NAME` from the workstation with the chosen inventory. |
| `inspect --fleet` | Use `stacksmith status --fleet` with the chosen inventory. |

For installed hosts, add `--inventory FILE` when needed. Use an inventory
name for `--host`. Put the login and address in the private file. Combining
a retired positional form with a host selection still fails. A workstation
build on Windows or macOS can run installed checks over ordinary SSH.

For a workstation script, use `stacksmith status --host NAME --inventory FILE --json`
or `stacksmith doctor` with the same options. Expect a [fleet result](#read-fleet-results)
array even for one host. Check the row's `exitCode` before reading `output`.

### Inspect a fleet

Create **`fleet.yml` in the current directory** on the workstation, or
choose another private file with `--inventory FILE`. Stacksmith never
searches for a replacement. Keep credentials elsewhere. Start with one
installed host. Substitute your own verified values for this example.

```yaml
schemaVersion: 1
hosts:
  compute:
    address: operator@compute.example
    role: agent
```

Use the exact Linux hostname as the key under `hosts`. In this example,
`--host compute` selects that key. The SSH login and destination belong in
`address`. Choose `agent`, `server` or `combined` based on the installed
Portainer services. Add other machines as separate entries with unique
addresses. Each entry can include an `applications` list of project names.

Check the path and file access with its owner. Fix any schema errors in
a separate copy. These commands validate the file locally, without
resolving addresses, starting SSH or changing anything.

```sh
stacksmith inventory check
stacksmith inventory check --inventory 'my fleet.yml' --verbose
```

Confirm each destination, known host key and role independently. The
SSH account needs access to the installed `/usr/local/bin/stacksmith`.
Start with a single host. Use `--fleet` only when you intend to check
every entry in the selected file. Each command opens new SSH connections.

```sh
stacksmith status --host compute --inventory 'my fleet.yml'
stacksmith doctor --fleet --inventory 'my fleet.yml'
```

Failures appear first. Use `--verbose` for details. If Docker is
unavailable, ask an administrator to check it on that host. A role of
`unknown` cannot confirm which services are installed. For a reported
hostname or known role mismatch, stop and verify the original destination.
Never redirect SSH using a value from an unconfirmed reply.

### Reuse an export

**Keep the input file.** Redirecting stdout to the same path would
truncate it before Stacksmith starts. Save the result separately and
compare it privately. Export never writes the inventory itself.

- `export --host compute` checks only `compute`. The v1 proposal keeps all
  unselected inventory entries unchanged.
- `export --fleet` selects every entry. Both forms preserve approved SSH
  addresses. A complete observation updates the reported projects. A
  partial one can add projects and keeps earlier names missing from the
  observation. Check them before making a removal decision.
- Plain `export` reports just the local host. Verify its hostname and set
  the intended SSH destination yourself before reuse. An empty Linux
  host can be completely observed and still lack a Portainer role.

Add `--coverage` to keep a report with the proposal. The report contains
`schemaVersion`, `inventory` and `coverage`. The coverage includes
`scope` (`local`, `host` or `fleet`), the `selected`, `partial` and
`unselected` names, and any `retainedApplications` from incomplete
observations. Only the nested **inventory** can be used as a fleet file.
If that field is null, `observation` preserves the local data and
`coverage.issue` explains why it cannot select destinations.

This Bash example uses `jq` to extract a complete proposal into a new
private directory. Replace the file and host before running. The final
comparison uses normalized v1 documents. No step replaces the original.

```bash
(
umask 077
review=$(mktemp -d) || exit 1
printf 'Private review directory  %s\n' "$review"
file='my fleet.yml'
stacksmith inventory check --inventory "$file" --json > "$review/before.json" || exit 1
stacksmith export --host compute --inventory "$file" --coverage --json > "$review/report.json" || exit $?
jq -e '.inventory // empty' "$review/report.json" > "$review/proposed.json" || exit 1
stacksmith inventory check --inventory "$review/proposed.json" --json > "$review/after.json" || exit 1
diff -u <(jq -S . "$review/before.json") <(jq -S . "$review/after.json")
)
```

Inspect `report.json` privately. Compare the selected and retained hosts,
roles, SSH addresses and projects. A difference makes `diff` exit 1.
If the original changed during review, start again with the current file.
Keep a backup and make only the changes you intend in your private
inventory. JSON normalization omits comments.

#### Export for scripts

`--json` emits one JSON value on stdout and leaves stderr empty. Without
`--json`, export writes a formatted document on success or partial
success and puts guidance on stderr. On failure, read the diagnostic
instead of treating any output as an inventory.

| Exit | What a script receives |
| --- | --- |
| 0 | Complete observations for the selection. By default the v1 document has `schemaVersion` and `hosts`. With `--coverage` it is inside the report. Check for a usable inventory before reuse. |
| 2 | Partial evidence without a failed request. The default shape is unchanged. Save `--coverage` to identify incomplete hosts, then recheck them before replacing anything. |
| 1 | No proposal. A failed SSH request or unconfirmed identity can return an array of individual host results. An invalid input file or interrupted request returns a v1 `operation.failed` error. Keep the existing inventory. |

For compatibility the default local v1 response can contain `role: unknown`
on exit 0 or 2. This is observation data only. Validate it with
`inventory check` before use or require a non-null `inventory` in
`--coverage` mode. A selected remote host whose identity or role cannot
be confirmed prevents a merged proposal.

## Review a local change

On Linux, [verify the installation](release.md#first-install) and [confirm that sudo selects it](release.md#find-the-active-copy). Sudo grants administrator access. It authorizes no change by itself. [Guided Server setup](bootstrap.md#guided-server-setup) asks separately before saving private settings and starting services.

With v0.8.0 or later installed, the **interactive request** `stacksmith update` or `stacksmith update cli` authorizes one routine, verified stable CLI replacement on this host. To preview only, use `stacksmith update cli --plan`. Stacksmith checks the same release, installation, recovery tool and scope again under the host lock. A different release or changed scope stops the update. Installing or replacing a recovery tool, affecting other saved work, pinning a release or trying a candidate requires a separate decision. Previews, resumed changes, pipes, remote commands and JSON requests never get this authorization. See [update the CLI](release.md#update-the-cli) before using an older installation.

When the requested state is verified, the interactive command can finish immediately. For example, an up-to-date service check shows the installed versions and exits. There is no approval or new work record. An incomplete check still needs attention.

When a decision is needed, review the host, proposed changes, downtime and recovery. Type `details` where offered for the full evidence, including paths and hashes. Use `--verbose` to see individual checks. Take as long as needed. Service timeouts and backup freshness are separate checks.

**Enter** or **n** postpones a reviewed change. To start now, answer **y** at `[y/N]` or type the exact word shown for a higher-impact change. For a saved preview even when everything is current, use `--plan`. **`apply --plan ID` starts the approved change without another prompt.**

Run `stacksmith resume` on the original host. A number opens the record read-only. For setup, use `stacksmith setup`. For other tasks, use `view NUMBER` to read the original evidence and return to the list, or select a number and allow a recheck before deciding. Check [saved work and receipts](work.md) after a disconnect. Never retry an uncertain operation.

`stacksmith uninstall cli` checks dependencies before offering to save a plan. Unused reviews require no waiting period. For services or both, see [uninstall](uninstall.md). Use `sudo stacksmith work removal` for the read-only check alone.

## Baseline a host

On the installed Linux host, inspect first and save a preview for one component.

```sh
sudo stacksmith discover
sudo stacksmith doctor
sudo stacksmith plan adopt --component maintenance
```

In a Linux terminal, `stacksmith adopt` checks detected components. A single complete match goes straight to review. Otherwise choose `portainer`, `agent`, `traefik`, `maintenance` or `applications` as applicable. When all checks are available, the default covers all recognized components. Check existing owners, storage, images, listeners and active work. Matching baselines need no approval.

If maintenance checks are incomplete, choose a single listed component or press Enter to cancel and check `sudo stacksmith status`. If your account cannot inspect Docker, Stacksmith offers to check again with sudo before reviewing all components. With no matching inventory it saves nothing.

Adoption saves a write-once reference under `/var/lib/stacksmith/baseline`. The current owner keeps control. Run `sudo stacksmith doctor` to compare the host against available baselines. Container and image IDs can differ after an update. Investigate drift before changing anything. Preserve project names, credentials and volume identities. Never run a fresh bootstrap over an existing deployment.

Run `stacksmith catalog` and select the app and source to inspect inputs. Reading inputs creates no files. For new deployments only, review file preparation separately. Portainer deploys the application.

## Will maintenance run again?

Run `stacksmith maintenance` on Linux to check, pause or resume the schedule. For a fuller check including private records, an administrator can run

```sh
sudo stacksmith status
```

Read pending recovery, failed services and unhealthy containers first. `status` describes what Stacksmith observed. Use `doctor` for health and access checks, including failed checks and coverage gaps. If private records or Docker are unavailable to your account, ask an administrator to check them locally.

- **Timer now** and **Maintenance timer at boot** are independent. A timer can still fire after boot scheduling is disabled. An inactive but enabled timer can return on reboot.
- **Next run** reports the next known event. The configured calendar and random delay alone cannot establish one. Check systemd if the next run is unknown.
- **Maintenance service now** describes current work. The **last maintenance service result** belongs to a previous attempt. A failed service can have a waiting timer. An active service can finish after the timer stops.

To date the last successful run, find the most recent successful completion in the service journal. Check for later failures. A successful check may have left all versions in place. If the journal is incomplete or inaccessible, ask the host owner before quoting a date.

```sh
journalctl -u stacksmith-maintenance.service --utc
```

Type **pause** when offered to review stopping future runs, or request a preview.

```sh
sudo stacksmith maintenance disable --plan
```

Verify the host and the label before `stacksmith-maintenance.timer` in the plan. `Core` means Stacksmith installed the timer. `legacy` identifies the original updater. Only its owner should re-enable it.

After an approved pause, check `status` again and on the next boot. Expect **disabled**, **inactive** and **No next run scheduled**.

Review any pending transaction or unreadable journal with the owner. **resume** requires a verified Stacksmith installation and separate approval. A missed run can start immediately. See [pause and resume](../internal/maintenance/README.md#pause-and-resume) or [retire a legacy updater](../internal/maintenance/README.md#retire-a-legacy-updater).

## Upgrade services once

Run `stacksmith upgrade` in a Linux terminal. [Review the managed services](../internal/maintenance/README.md#upgrade-this-host) on that host, including any local Agent and Traefik router. Check managed Compose file changes even when the image is current. Review image identities, restarts, downtime and recovery. This task needs no scheduler and leaves applications, schedules, the CLI and other hosts alone.

Replacing Portainer Server requires a verified backup under 24 hours old for the same host, Server, container and image. If a backup is missing or expired, you can review and approve a separate encrypted backup. After verification, review the fresh upgrade plan and decide again. If identity or integrity checks fail, preserve the evidence and [check recovery settings and receipts](../internal/recovery/README.md#operation-and-verification).

`stacksmith update` in a local Linux terminal selects the [CLI update](release.md#update-the-cli). Before replacing v0.4.0, [migrate service commands](release.md#migrate-service-commands-from-v040). A local `update` with redirection, `--json` or `--plan` requires an explicit target.

| Preview | Scope |
| --- | --- |
| `sudo stacksmith plan update` | Previous routine Traefik or Agent maintenance |
| `sudo stacksmith update server --plan` | Portainer Server alone |
| `sudo stacksmith upgrade --plan` | Managed services on this host |
| `sudo stacksmith update cli --plan` | Installed CLI alone |

## Before taking over updates

1. Confirm a fresh [backup and isolated restore](../internal/recovery/README.md), with independent recovery credentials, image digests, mount inventory and application exports. An existing updater can still replace the server without that check.
2. Identify every scheduler. Inspect external jobs, Portainer polling, timer calendars, script digest, previous result and transaction state. Keep a single owner for each update. Stop for any pending transaction. Retain the old project, journals and known-good images.
3. If root runs Compose from a writable working tree, treat control of that tree as privileged. Prepare a protected copy outside user-writable ancestors during a separate approved window. Preserve the project name, exact revision, environment, relative paths and file order. Check rendered mounts, networks and service hashes privately before changing references. Never recursively change ownership on a live application directory. Stacksmith refuses unsafe privileged operations.
4. For existing Traefik deployments, prepare the [filter](bootstrap.md#filter-only-and-partial-failures) before switching the socket. Restrict admin clients and allow only the required status checks. Check DNS, TLS, dashboard denial and Portainer access from the expected devices. For each Agent confirm whether host filesystem management is needed before removing a writable root bind. Preserve the local server-to-agent network.
5. Verify [updater compatibility](../internal/maintenance/README.md). Check the Server and any local Agent after the host upgrade. For other machines, use the existing Agent timers or a [coordinated rollout](../internal/rollout/README.md) with competing timers disabled. Verify a low-impact remote canary in Portainer before expanding.
6. Migrate application stacks one project at a time. Follow the catalogue migration guide before changing any tracked branch. A project redeploy can change networks and listener behavior. Rehearse rollback with isolated data.

## Agent contract

Use explicit arguments and `--json`. For host checks, run `stacksmith status --json`. The shorthand `stacksmith --json` still returns local status. With no command, `--host NAME` or `--fleet` selects installed remote status. Use exactly one scope. Settings and catalogue flags are invalid for status. Without arguments, `stacksmith` prints the version and help, including when piped. The CLI returns one JSON value and never prompts in this mode. Use `--json --version` to identify the build. Health reports, receipts and handled errors carry `schemaVersion: 1`. New change previews use [v2](work.md#scripts). Lists of catalogue entries and per-host results are arrays. Treat unknown shapes or IDs conservatively.

| Exit | Interpretation |
| --- | --- |
| 0 | Command succeeded. Always review recommendations, expected role and postconditions. |
| 1 | Request refused or failed. Preserve evidence, especially after an attempted apply. |
| 2 | Partial observation or failed or unverified check. Parse the result and resolve uncertainties before acting. |

For a new Server, [check local resources before DNS or credentials](bootstrap.md#check-server-readiness) with `sudo stacksmith init server --check --json`. Check every `checks[].status` for `blocked` or `unchecked` on exit 2. This read-only check saves no plan. Use `doctor` for current health.

In `status --json`, v1 retains `maintenance.timerKnown`, `enabled`, `active`, `schedule`, `randomDelay`, `serviceResult` and `pending`. Use these additional fields when present.

| Field under `maintenance` | Meaning |
| --- | --- |
| `timerFileState`, `timerState` | Boot enablement and current state. `enabled-runtime` lasts for this boot only, even though `enabled` is true. A missing unit reports `timerState: absent`. |
| `nextRunKnown`, `nextRun` | If known, a UTC RFC3339 timestamp gives the scheduled time. Known with no timestamp means none is currently scheduled. False or missing means unknown. |
| `serviceState`, `serviceResult` | Current service state and last observed result. A oneshot can be running while `activating`. An absent result does not establish success. |
| `history` | Component names with completed records. These records alone leave `installed` false. Check `pending` and `issues` separately. |

Treat missing fields from older installations as unknown. Check observations even on exit 0. An observed service failure or pending transaction is a failed `doctor` check (exit 2). Missing evidence such as `maintenance.journal-unreadable` also makes `status` partial (exit 2). A refused plan or unverified apply exits 1.

Approval distinguishes a scheduled run, no next run and unknown scheduling. A change between these states requires a fresh plan. The exact timestamp can move with randomized delay and is excluded from approval fingerprints and adoption baselines.

A host plan includes `id`, `host`, `request`, `created`, `expires`, `fingerprint` and `impact`. Review changes, preserved resources, restarts, downtime, backup requirements and recovery. A plan ID is a consistency check. Whoever has unrestricted root can produce and apply a plan. Keep authorization outside the agent.

On the Linux host, use the trusted installed copy. Only after approval run `sudo stacksmith apply --plan "$id" --json` with the full ID. Apply rechecks the current host, machine identity, binary, observed inventory and operation inputs. New v2 reviews use the zero timestamp for `expires` and have no decision deadline. Earlier v1 IDs keep their original 15-minute limit and require a new review here. After a lost connection, inspect the host and `/var/lib/stacksmith/operations.jsonl` before taking further action. A started record without a terminal receipt means the outcome is uncertain. Never auto-retry or silently replan. The private local audit is writable by root. Retain independent approval and audit records. [Reconcile interrupted work before removal](release.md#reconcile-interrupted-work-before-removal) only after independent verification on the host. Never automate that decision.

When local apply records a confirmed stop, `error.stoppedBefore` names the step it never attempted. See [saved work](work.md#scripts) for the values. The plan is still consumed.

For `upgrade`, `maintenance update` and `update server`, v1 adds an optional **`components`** array to the apply receipt or failure document, alongside `error` on failure. A detailed `work ID --json` can include `items[].components`. Read each `component` (`portainer`, `agent` or `traefik`) and its `status`. A missing result cannot establish success.

Compare `previousVersion` and `version` when present. The flags `imageChanged` and `definitionChanged` record confirmed changes. Check `restart` (`yes`, `no` or `unknown`) separately. A service can restart without changing versions, including during recovery. For manual updates, `no` covers the service's own step. A later change can still interrupt it. Treat absent fields as unknown.

| Component status | Meaning |
| --- | --- |
| `current`, `changed` | The service passed verification with its existing or replacement image. |
| `restored` | The previous Agent or router passed recovery checks. |
| `failed` | The updater failed and the original image was observed again. Check the service and the restart result. |
| `unconfirmed` | Inspect the service and preserve its recovery evidence. |
| `skipped` | The step did not run. Earlier changes can remain in place. |

Installed fleet commands use existing SSH identities, strict known host keys and `/usr/local/bin/stacksmith`. They never insert sudo. Use `status --fleet`, `doctor --fleet` or `export --fleet --json` with `--inventory <path>`. Export preserves approved addresses and checks observed identities. Review project names before saving. For a single named host, `plan adopt --component maintenance --host spark` and `adopt --component maintenance --plan --host spark` both request a preview. After review and approval use `apply --plan <id> --host spark` with the same inventory. Whole-fleet apply is refused. The explicit rollout coordinator has its own single-batch approval protocol.

### Read fleet results

For `export`, use the [export contract](#export-for-scripts). The other
installed checks return one result per selected host.

Use `--host NAME` for one inventory entry or `--fleet` for every entry. Check each row's `name`, `expectedRole` and `exitCode`. One failed row makes the command exit 1. A partial fleet with no failures exits 2. Confirmed results remain available. Installed CLI checks omit incompatible responses and return a short `error`.

| Command | What to check |
| --- | --- |
| `status`, `discover` | Reported host and observed role must match the inventory. A matching host with incomplete Docker evidence can return a partial snapshot with role `unknown`. |
| `brief` | The CLI checks the summary version, counters, Docker coverage and known role. A local summary omits resource names. **Fleet rows still identify inventory hosts.** Keep the whole result private. |
| `verify APP` | The reported app must match. If you pass `--catalog`, the selected source must be one of those paths on the remote host. Read [the file check scope](../internal/catalog/README.md#read-the-declarations) before drawing conclusions about deployment. |

For example, check the files on a single installed host using its local
catalogue and an SSH account authorized to read the private handoff.

```sh
stacksmith verify paperless --host compute --catalog /srv/catalogue --inventory fleet.local.yml --json
```

## Co-located automation

An AI harness on the management host can read a narrow [health feed](../contrib/observer/README.md) under its own identity. Keep administrative SSH, the Docker group and socket, root-owned Stacksmith inputs, Portainer admin keys and unrestricted sudo outside that account. [Docker documents the privileges of its group](https://docs.docker.com/engine/install/linux-postinstall/). Avoid shared writable checkouts or scripts used by a privileged job. A shared kernel still creates a common failure domain.

For actions, use an independently controlled operator or broker. Bind each decision to one host, approved action, exact review ID and the limits of that authorization. Never accept arbitrary shell strings, environment variables, paths, tool identities or deployment instructions from application labels, logs or an agent transcript. Check the receipt and postconditions separately. The principal owns Iron policy, egress enforcement, trust provisioning and recovery. The CLI offers [Iron preparation and verification](iron-proxy.md) independently of the harness.
