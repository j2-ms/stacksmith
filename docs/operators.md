# Operating an existing installation

Start on one host. Leave Git stacks with Portainer and updates with their existing owner until you approve a handoff. A Server that also runs an Agent has the role `combined`.

## First look, before installation

Use a trusted operator workstation. Tailscale SSH must already work, and the remote Linux host needs Python 3 and the Docker CLI for a container inventory.

Run `stacksmith` to see the version and common tasks. This prints help and exits without checking the host. Use `stacksmith --help --verbose` for all commands. Use `--ascii` for plain labels or set `NO_COLOR` to turn off color.

To see the inventory and findings together, ask for the full report. Replace `operator@compute` with your Tailscale SSH destination.

```sh
stacksmith inspect operator@compute --verbose
```

Stacksmith derives the findings from the same reply. A different reported hostname never redirects the check. Running another command starts a fresh inspection. On the Linux host, `stacksmith status` and `stacksmith doctor` check the current machine. Add `--verbose` to either for detail.

### Direct commands

Each command below opens its **own connection** and exits after printing its result. Replace `operator@compute` with your destination. For a local build, use the copy you started, such as `./stacksmith` or `.\stacksmith.exe`.

```sh
stacksmith inspect operator@compute
stacksmith doctor operator@compute --json
```

Use `stacksmith inspect -h` for help or add `--verbose` to a check for identifiers and full details. The embedded probe runs through `/usr/bin/python3` without installing anything. It reads selected Docker attributes, dashboard labels, updater and systemd metadata and local Tailscale configuration. It skips application environments, commands, private journals and authentication tests. SSH and system services may log the connection. Keep the inventory private. An untrusted host can falsify its report.

Expect **exit 2** even with a complete container list. Credential presence, command flags and pending transactions remain unknown. An unreadable Docker inventory leaves the total unknown. Only a complete, empty list confirms zero containers. A loopback binding and a Serve forward establish a local route. Test allowed and denied clients independently.

If inspection fails, check the reported step. Stacksmith withholds raw SSH errors and unreadable replies. The host remains unverified.

### Inspect a fleet

Fleet commands default to **`fleet.yml` in the current directory**. Use each machine's exact hostname as its key. Keep this file private and store credentials elsewhere.

```yaml
schemaVersion: 1
hosts:
  management:
    address: operator@management
    role: combined
  compute:
    address: operator@compute
    role: agent
```

Check the path and destinations. Choose one host with `--host NAME` or the whole file with `--fleet`. Correct a missing, invalid or changed file before connecting. Stacksmith never searches for a replacement.

Failures appear first. Add `--verbose` to get findings for the selected hosts from the same replies. A hostname or role mismatch requires an independent identity check.

For a direct check of another file, name it explicitly. Each example starts a new inspection.

```sh
stacksmith inspect --host compute --inventory 'my fleet.yml'
stacksmith inspect --fleet --inventory fleet.local.yml
```

## Review a local change

On Linux, [verify the installation](release.md#first-install) and [confirm that sudo selects it](release.md#find-the-active-copy). Interactive tasks can use system sudo to request administrator access. Signing in grants access. You decide separately whether to start a change. [Guided Server setup](bootstrap.md#guided-server-setup) also asks before saving private settings.

When the requested state is verified, the interactive command can finish immediately. For example, an up-to-date service check shows the installed versions and exits. There is no approval or new work record. An incomplete check still needs attention.

When a decision is needed, review the host, proposed changes, downtime and recovery. Type `details` at the question to see the full evidence, including paths, hashes and the exact ID. Use `--verbose` from the start for individual checks and full reviews. The time shown is measured when the question appears. Reading more or correcting an answer never adds time.

**Enter** or **n** postpones a reviewed change. To start now, answer **y** at `[y/N]` or type the exact word shown for a higher-impact change. For a saved preview even when everything is current, use `--plan`. **`apply --plan ID` starts the approved change without another prompt.**

Run `stacksmith resume` on the original host. A number opens the record read-only. For an eligible plan, you can request a recheck before making a fresh decision within the original 15 minutes. Check [saved work and receipts](work.md) after a disconnect. Never retry an uncertain operation.

`stacksmith uninstall cli` checks dependencies before offering to save a plan. A deferred removal can block a new one. Use `sudo stacksmith work removal` for the read-only check alone.

## Baseline a host

On the installed Linux host, inspect first and save a preview for one component.

```sh
sudo stacksmith discover
sudo stacksmith doctor
sudo stacksmith plan adopt --component maintenance
```

In a Linux terminal, `stacksmith adopt` lists detected components. Choose `portainer`, `agent`, `traefik`, `maintenance` or `applications` as applicable. When all checks are available, the default covers all recognized components. Check existing owners, storage, images, listeners and active work. Matching baselines need no approval.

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

Type **pause** when offered to review stopping future runs, or request a preview.

```sh
sudo stacksmith maintenance disable --plan
```

Verify the host, timer and owner. After an approved pause, check `status` again and on the next boot. Expect **disabled**, **inactive** and **No next run scheduled**.

Review any pending transaction or unreadable journal with the owner. **resume** requires a verified Core installation and separate approval. A missed run can start immediately. See [pause and resume](../internal/maintenance/README.md#pause-and-resume) or [retire a legacy updater](../internal/maintenance/README.md#retire-a-legacy-updater).

## Upgrade services once

Run `stacksmith upgrade` in a Linux terminal. [Review the managed services](../internal/maintenance/README.md#upgrade-this-host) on that host, including any local Agent and Traefik router. Check image identities, restarts, downtime and recovery. This task needs no scheduler and leaves applications, schedules, the CLI and other hosts alone.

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
3. If root runs Compose from a writable working tree, treat control of that tree as privileged. Prepare a protected copy outside user-writable ancestors during a separate approved window. Preserve the project name, exact revision, environment, relative paths and file order. Check rendered mounts, networks and service hashes privately before changing references. Never recursively change ownership on a live application directory. Core refuses unsafe privileged operations.
4. For existing Traefik deployments, prepare the [filter](bootstrap.md#filter-only-and-partial-failures) before switching the socket. Restrict admin clients and allow only the required status checks. Check DNS, TLS, dashboard denial and Portainer access from the expected devices. For each Agent confirm whether host filesystem management is needed before removing a writable root bind. Preserve the local server-to-agent network.
5. Verify [updater compatibility](../internal/maintenance/README.md). Check the Server and any local Agent after the host upgrade. For other machines, use the existing Agent timers or a [coordinated rollout](../internal/rollout/README.md) with competing timers disabled. Verify a low-impact remote canary in Portainer before expanding.
6. Migrate application stacks one project at a time. Follow the catalogue migration guide before changing any tracked branch. A project redeploy can change networks and listener behavior. Rehearse rollback with isolated data.

## Agent contract

Use explicit arguments and `--json`. For host checks, run `stacksmith status --json`. The shorthand `stacksmith --json` still returns status. Without arguments, `stacksmith` prints the version and help, including when piped. The CLI returns one JSON value and never prompts in this mode. Use `--json --version` to identify the build. Host documents and errors carry `schemaVersion: 1`. Lists of catalogue entries and per-host results are arrays. Treat unknown shapes or IDs conservatively.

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

On the Linux host, use the trusted installed copy. Only after approval run `sudo stacksmith apply --plan "$id" --json` with the full ID. Apply rechecks the current host, machine identity, binary, observed inventory and operation inputs. IDs expire after 15 minutes. After a lost connection, inspect the host and `/var/lib/stacksmith/operations.jsonl` before taking further action. A started record without a terminal receipt means the outcome is uncertain. Never auto-retry or silently replan. The private local audit is writable by root. Retain independent approval and audit records. [Reconcile interrupted work before removal](release.md#reconcile-interrupted-work-before-removal) only after independent verification on the host. Never automate that decision.

When local apply records a confirmed stop, `error.stoppedBefore` names the step it never attempted. See [saved work](work.md#scripts) for the values. The plan is still consumed.

For `upgrade`, v1 adds an optional **`components`** array to the apply receipt or failure document, alongside `error` on failure. A detailed `work ID --json` can include `items[].components`. Read each `component` (`portainer`, `agent` or `traefik`) and its `status`. A missing result cannot establish success.

| Component status | Meaning |
| --- | --- |
| `current`, `changed` | The service passed verification with its existing or replacement image. |
| `restored` | The previous Agent or router passed recovery checks. |
| `unconfirmed` | Inspect the service and preserve its recovery evidence. |
| `skipped` | The step did not run. Earlier changes can remain in place. |

Installed fleet commands use existing SSH identities, strict known host keys and `/usr/local/bin/stacksmith`. They never insert sudo. Use `status --fleet`, `doctor --fleet` or `export --fleet --json` with `--inventory <path>`. Export preserves approved addresses and checks observed identities. Review project names before saving. For a single named host, `plan adopt --component maintenance --host spark` and `adopt --component maintenance --plan --host spark` both request a preview. After review and approval use `apply --plan <id> --host spark` with the same inventory. Whole-fleet apply is refused. The explicit rollout coordinator has its own single-batch approval protocol.

### Read fleet results

Use `--host NAME` for one inventory entry or `--fleet` for every entry. Check each row's `name`, `expectedRole` and `exitCode`. One failed row makes the command exit 1. A partial fleet with no failures exits 2. Confirmed results remain available. Installed CLI checks omit incompatible responses and return a short `error`.

| Command | What to check |
| --- | --- |
| `inspect` | Uses the Tailscale SSH probe. A mismatched hostname or role can leave unconfirmed `output` alongside `error` and `exitCode: 1`. Check the original inventory address independently. |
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

For actions, use an independently controlled operator or broker. Bind each decision to one host, approved action, plan ID and expiry. Never accept arbitrary shell strings, environment variables, paths, tool identities or deployment instructions from application labels, logs or an agent transcript. Check the receipt and postconditions separately. The principal owns Iron policy, egress enforcement, trust provisioning and recovery. The CLI offers [Iron preparation and verification](iron-proxy.md) independently of the harness.
