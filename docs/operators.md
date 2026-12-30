# Operating an existing installation

Start on one host. Keep Portainer in charge of its Git stacks and keep its existing updater in charge until you approve a handoff. A server can also run an Agent. Treat this as a distinct role called `combined`.

## First look, before installation

Use a trusted operator workstation. Tailscale SSH must already work, and the remote Linux host needs Python 3 and the Docker CLI for a container inventory.

Check your version with `stacksmith -v` or `stacksmith --version`. On v0.4.0 and earlier, use `--version`. For help, use `stacksmith -h` or `stacksmith --help`. Add `-h` to one command, such as `stacksmith inspect -h`, to see its options. Use `--verbose` for more detail.

Run `stacksmith` in a terminal for the menu. The first heading shows the build version and whether you are on a Linux host or an operator workstation. Use `stacksmith --ascii` for plain labels or set `NO_COLOR` to turn off color. Choose **Inspect a host over Tailscale** and enter your destination. On Linux, **Check local health and access** stays on your current machine.

In the menu, press **r** to review findings from the inspection on screen. This uses the same observation, even if the host reports a different name. To get fresh data, inspect again. On v0.4.0, **r** makes a second connection. For a local check, Stacksmith also compares saved adoption records when available.

Press **d** where offered to see details. In **Browse applications**, choose a number to see the inputs for that app and source. Reading the inputs creates no files. In **Command reference**, type a name such as `update cli` to read about it. Press **h** when offered to see help after a problem. Enter or **b** takes you back. **q** quits.

For a local change on Linux, check the host and what will change before you answer. The menu and direct commands ask the same question.

- **Press Enter alone** or answer **n** to keep the plan without starting the change. You can read it under **Review saved work and removal checks**.
- **To start now**, answer **y** at `[y/N]` and press Enter. When setting up a host (`init`), joining a server, upgrading Portainer Server or removing the CLI, type the word shown instead. Confirm only if you are authorized.

Use `--plan` to stop at the preview. A command that starts with `stacksmith apply` or `sudo stacksmith apply` runs the reviewed change without another prompt.

Direct read-only commands finish without waiting for input. Their examples use `stacksmith` when it selects the same executable. For a local build outside the search path, use the copy you started, such as `./stacksmith` or `.\stacksmith.exe`.

For a direct inspection, replace `operator@compute` with your Tailscale SSH destination.

```sh
stacksmith inspect operator@compute
stacksmith doctor operator@compute --json
stacksmith inspect --fleet --inventory fleet.local.yml
```

The embedded probe runs via standard input without installing anything. It selects Docker attributes, known dashboard labels, updater and systemd metadata and the local Tailscale configuration. It skips application environments, commands, private transaction journals, authentication and connectivity tests. SSH and system services may log the connection. Keep the returned inventory private. An untrusted host can falsify its report.

Expect exit 2 even with a complete container list. Credential presence, command flags and pending transactions remain unknown. Do not infer absence from false or empty fields. A loopback binding and a Serve forward establish a local route. Test allowed and denied clients independently.

If inspection stops before connecting, check the command syntax, selected inventory file or local Tailscale installation indicated by the diagnostic. Once a connection starts, an unreadable reply leaves the host unverified. Keep raw SSH output private.

Use each machine's exact hostname for inventory keys. Keep this file private. It contains addresses and project names only. Network credentials and API keys stay elsewhere.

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

## Baseline a host

After authorizing installation, [verify and install the Linux CLI](release.md#first-install) at `/usr/local/bin/stacksmith`. [Confirm that sudo selects that copy](release.md#find-the-active-copy). Use [`update cli`](release.md#update-the-cli) for later CLI replacements. Service maintenance never updates the CLI. On the host, start with the following.

```sh
sudo stacksmith discover
sudo stacksmith doctor
sudo stacksmith plan adopt --component maintenance
```

Review the host, components, existing owners, storage, current images, listener bindings, timer and active transactions. A plan writes only private metadata. To proceed, supply the complete ID in the returned command. Run `sudo stacksmith doctor` again. Repeat for `portainer`, `agent`, `traefik` or `applications` as applicable, or use `adopt` for all recognized components.

Adoption records an initial comparison point under `/var/lib/stacksmith/baseline`. It leaves containers, credentials, projects, routes, volumes, timers and the original script untouched. Baselines are write-once and include container and image IDs. After an update, doctor can still report drift and adopting all components can fail with "baseline differs". Use `stacksmith plan adopt --component maintenance` to adopt just maintenance, or specify another component that has no baseline. Existing baselines remain unchanged. Investigate drift before changing anything. Preserve project names and volume identities. Never run a fresh bootstrap over an existing deployment.

## Will maintenance run again?

On the Linux host, check scheduling and any recovery work before a rebuild or maintenance window.

```sh
sudo stacksmith status
```

Read **Timer now**, **Next run** and **Maintenance timer at boot** together. An active timer can still fire after boot scheduling is disabled. An inactive but enabled timer can return on reboot. A configured calendar and random delay describe the schedule even when there is no next run. An unknown next run needs a local systemd check.

The **last maintenance service result** belongs to the updater. A failed service can have a waiting timer. A running service can finish after the timer stops. Review any pending transaction or unreadable journal with the owner before resuming.

To prevent the next run, choose **8**, then **disable** in the Linux menu or request a preview.

```sh
sudo stacksmith maintenance disable --plan
```

Review the host, timer, Core or legacy identity and preserved resources. If authorized, answer **y** when the menu asks whether to pause scheduled maintenance. If you used `--plan`, run the apply command from that preview instead. Check `status` again after the change and on the next boot. Expect **disabled**, **inactive** and **No next run scheduled**. See [resume or recover after interruption](../internal/maintenance/README.md#pause-and-resume) or [retire a legacy updater](../internal/maintenance/README.md#retire-a-legacy-updater) before reusing a host.

## Before taking over updates

1. Confirm a fresh [backup and isolated restore](../internal/recovery/README.md), with independent recovery credentials, image digests, mount inventory and application exports. An existing updater can still replace the server without that check.
2. Identify every scheduler. Inspect external jobs, Portainer polling, timer calendars, script digest, previous result and transaction state. Keep a single owner for each update. Stop for any pending transaction. Retain the old project, journals and known-good images.
3. If root runs Compose from a writable working tree, treat control of that tree as privileged. Prepare a protected copy outside user-writable ancestors during a separate approved window. Preserve the project name, exact revision, environment, relative paths and file order. Check rendered mounts, networks and service hashes privately before changing references. Never recursively change ownership on a live application directory. Core refuses unsafe privileged operations.
4. For existing Traefik deployments, prepare the [filter](bootstrap.md#filter-only-and-partial-failures) before switching the socket. Restrict admin clients and allow only the required status checks. Check DNS, TLS, dashboard denial and Portainer access from the expected devices. For each Agent confirm whether host filesystem management is needed before removing a writable root bind. Preserve the local server-to-agent network.
5. Verify [updater compatibility](../internal/maintenance/README.md). When authorized, plan `update server` separately and verify Portainer first. Then use the existing Agent timers or a [coordinated rollout](../internal/rollout/README.md) with competing timers disabled. Choose a low-impact remote canary. Verify its environment in Portainer before expanding. A combined server's local Agent stays on the local update path.
6. Migrate application stacks one project at a time. Follow the catalogue migration guide before changing any tracked branch. A project redeploy can change networks and listener behavior. Rehearse rollback with isolated data.

## Agent contract

Use explicit arguments and `--json`. The CLI returns one JSON value and never prompts in this mode. Use `--json --version` to identify the build. Host documents and errors carry `schemaVersion: 1`. Lists of catalogue entries and per-host results are arrays. Treat unknown shapes or IDs conservatively.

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

Installed fleet commands use existing SSH identities, strict known host keys and `/usr/local/bin/stacksmith`. They never insert sudo. Use `status --fleet`, `doctor --fleet` or `export --fleet --json` with `--inventory <path>`. Export preserves approved addresses and checks observed identities. Review project names before saving. For a single named host, `plan adopt --component maintenance --host spark` and `adopt --component maintenance --plan --host spark` both request a preview. After review and approval use `apply --plan <id> --host spark` with the same inventory. Whole-fleet apply is refused. The explicit rollout coordinator has its own single-batch approval protocol.

### Read fleet results

Use `--host NAME` for one inventory entry or `--fleet` for every entry.
Check each row's `exitCode`. One failed row makes the command exit 1, even
when other hosts returned partial results. A partial fleet with no failures
exits 2. Confirmed results remain available. An incompatible row carries a
short `error` and omits the unconfirmed output.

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

For actions, use an independently controlled operator or broker. Bind each decision to one host, approved action, plan ID and expiry. Never accept arbitrary shell strings, environment variables, paths, tool identities or deployment instructions from application labels, logs or an agent transcript. Check the receipt and postconditions separately. The principal owns Iron policy, egress enforcement, trust provisioning and recovery. The CLI offers [Iron preparation and verification](iron-proxy.md) independently of the harness.
