# CLI review for [#92](https://github.com/j2-ms/stacksmith/issues/92)

[Complete terminal runs](cli-sessions.md) · [Operator trials](#operator-trials) · [How to repeat the checks](../CONTRIBUTING.md#safe-tests)

For each line we asked what the operator could decide, check, correct
or recover with it, including after a disconnect. For each question we
asked what changes with the answer. The same test applies to `--verbose`.
Private records keep the evidence that a routine result can omit.

## Starting sketch

These were the intended interactions before implementation, condensed by
task. Compare them with the [recorded runs](cli-sessions.md).

- Install a verified release. Show the version, location and where to begin.
  If already installed, use the path for the installed version.
- Open with common tasks. For a mistake, offer help for the intended task
  and keep safe selections. Never act on a guessed correction.
- Choose Server or Agent. Check prerequisites before secrets. Correct one
  device or name. Save settings, then decide about installation. On return,
  keep the settings and find the sign-in or registration step.
- For a check, show the host, observations and gaps. Stop when healthy.
  For a fleet, retain each host even after losing a reply.
- Pick a checkout and app, see requirements, correct the path, decide
  about private files. Keep deployment separate. On return, check the same source.
- Name services that restart and what stays up. Resolve a missing backup
  separately and review the new proposal. Check the last maintenance result
  before pausing or resuming. Verify a pending Agent before advancing.
- Open unfinished work by number. Inspect the original evidence on request.
  Do not retry stale, failed or uncertain work.
- For a routine update show “Updating Stacksmith from v1.2.3 to v1.2.4.
  Services stay up.” Then “Stacksmith v1.2.4 installed.” Explain sudo when
  needed. Ask only for changed risk or scope. Stop on drift. After loss,
  check both files and the recorded outcome offline before any restore.
- Name the backup or staging destination. Stop on a wrong snapshot.
  Check the matching receipt after reconnect. Identify real Iron Proxy tests.
- For removal separate what stops, losses, survivors and what to save.
  Put the exact evidence within reach before the decision. Stop on a wrong
  host. Show meaningful phases and one result. After loss, establish the
  last confirmed effect independently.

## Coverage and decisions

| Task and entry points | Work removed | Decision or evidence kept and why | Checks and limits |
| --- | --- | --- | --- |
| No arguments, `help`, `-h`, `--help`, `version`, `-v`, `--version`, `licenses` | No inspection at startup, unrelated command dumps or retyping a valid selection to fix one typo | Local examples respect the shell, installed copy and host. Explicit license requests still return the legal texts. | [Index and widths](../cmd/stacksmith/terminal_test.go), [selection matrix](../cmd/stacksmith/command_help_test.go), [license bytes](../tests/verify-licenses.py) |
| `--start` with optional `--save` and `--strict`, `--install`, verify, `--verify-all`, `--download`, `--download-all` | Drop per-asset narration and duplicate success in the new signed installer. An existing path links to instructions by installed version. | Release, strict selection, install, save destination, offline restore or helper replacement each change trust, files or scope. The published launcher remains pinned. | [Installer and versions](../tests/cli-release.py), [signature checks](../tests/verify-release.sh). The pinned launcher still gives generic `update cli` advice for an existing path. Older signed installers keep their own text. |
| `setup`, `init`, `init server`, `init combined`, `--check`, `--setup`, `--config FILE` | No credentials for readiness. Edit one answer. A typo repeats the question, and file details omit the unchanged device list. | Role selects Docker access. DNS and allowed devices select reachability. Saving private settings, starting services and rechecking an existing Server have different effects. | [Setup](../tests/setup.py), [readiness](../tests/readiness.py), [reconnect and reinstall](../tests/rediscovery.py) |
| `join [SERVER]`, `init filter`, `socket-filter` | Reuse saved host, routing and credentials. Catch missing local prerequisites before collecting a secret. | Consent to contact the Server, grant Docker control or change the socket boundary. systemd owns the filter service. | [Agent checks](../cmd/stacksmith/connect_test.go), [filter](../tests/live-filter.sh). No real user network. |
| `adopt`, `adopt COMPONENT`, `--component` | Skip empty choices, unnecessary selection for one complete match and repeat approval for unchanged baselines | Component or extra access determines coverage. Recording a baseline leaves ownership in place. | [Adoption](../tests/adoption.sh), [existing deployment](../tests/live-adoption.sh) |
| `status`, `discover`, `doctor`, host `verify`, `brief`, retired `inspect` and `doctor TARGET` | Show failures and blind spots first. Omit healthy repetitions and private subject names in a brief. | A partial check must be recognizable. Verbose identifies evidence, a private follow-up retains the host, and a retired command cannot silently contact anything. | [Reports](../cmd/stacksmith/report_sessions_test.go), [privacy](../cmd/stacksmith/brief_test.go), [observer](../tests/observer.sh) |
| `export`, `--coverage`, `inventory check`, `--inventory` | No UI around a reusable document. Correct aliases and preserve the selected file. | Choose a separate destination. Missing hosts or projects make a partial export unsafe to treat as complete. | [Inventory](../cmd/stacksmith/inventory_test.go), [export](../cmd/stacksmith/observations_test.go) |
| `--host`, `--fleet`, SSH reads, previews and single-host apply | No raw transport chatter, stale permission or second attempt after a lost reply | Keep which hosts answered, were unconfirmed or were never contacted. Bind each preview to the original host. | [Remote approvals](../cmd/stacksmith/remote_plan_test.go), [terminal and interruption](../tests/terminal.py). Synthetic SSH peers. |
| `catalog`, `list`, `search TERM`, repeated `--catalog PATH`, `*`, `?`, `secrets list APP` | Stay on the selected checkout and list. Recognize an app folder and keep the search in the correction. Replace an empty checkout by entering a new path. Show names without values. | Duplicate app IDs require one source. A changed checkout requires a new selection. Compare the app files across computers in verbose output. | [Browse](../cmd/stacksmith/browse_apps_test.go), [paths, inputs and quoting](../cmd/stacksmith/application_test.go) |
| `prepare APP` and `verify APP` | No approval for an already verified setup or one needing no files | File creation is a separate decision. Keep private handoff, owner, migration warning and limits of verification. Portainer deployment and runtime checks remain with the operator. | [Preparation](../internal/catalog), [return to original source](../cmd/stacksmith/return_task_test.go) |
| `maintenance`, `install`, `enable`, `disable` | Separate current job, last result, schedule and boot state. Skip unavailable or redundant choices. | Installing, pausing and resuming change different things. A running job can finish and a missed run can start immediately. | [Service decisions](../cmd/stacksmith/services_test.go), [timers](../tests/live-maintenance.sh), [next boot](../tests/boot-maintenance.sh) |
| `upgrade`, `maintenance update`, `plan update`, `update server`, `maintenance update-server` | No CLI and service ambiguity, repeated baseline lists or generic completion after a partial change | Approve only actual changes and interruptions. A missing backup needs its own decision and a fresh check of the service change. Preserve each component result. | [Changes and partial results](../cmd/stacksmith/services_test.go), [maintenance](../internal/maintenance) |
| `rollout start:HOST`, `status`, `next`, `approve:ID`, `resume`, `discard:ID` | No copying every plan ID before stopping, replaying a lost dispatch or approving an obsolete batch | First Agent limits impact. Batch approval starts replacements. Stop keeps prior changes. Pending work needs verification. Match unused reviews to the coordinator journal. | [Coordinator](../internal/rollout/rollout_test.go), [screens](../cmd/stacksmith/rollout_test.go). Simulated Agents. |
| `plan CHANGE`, `CHANGE --plan`, `apply --plan ID`, guided review, `details` | No empty sections, internal bookkeeping or second question on an exact apply | Preview saves only. Enter defers. A positive choice commits the displayed effects. The apply command starts immediately. Preserve binding, original evidence, expiry, progress and refusal after drift. | [Decision boundary](../cmd/stacksmith/decision_test.go), [sudo](../tests/operator-session.py), [control](../internal/control) |
| `work [ID]`, `resume`, `view NUMBER`, `work discard ID` | No copying an ID into the picker, repeated replay warnings or suggested changes during uncertainty | View is read-only. Recheck can contact a service. A saved change needs fresh consent. Discard closes only one unused review. Show failures, foreign hosts and missing evidence. | [Real saved files and receipts](../tests/work.py), [mixed records](../cmd/stacksmith/return_task_test.go) |
| `update`, `update cli`, `--tag` with `--commit`, `--candidate` | Routine interactive verified stable request is the decision. No second question, hashes, long backup path or routine version homework. | Confirm helper changes, affected work, strict selection, downgrade or trial. Pin identity and recheck publication, scope, terminal and bytes. Verify the staged version before activation and the identity after replacement. | [Updater](../internal/cliupdate), [sessions](cli-sessions.md). Published v0.7.0 and v0.7.1 retain their own prompts. |
| `stacksmith-recover`, help, `prepare` (stable, `--candidate TAG` on v0.6.0, or `--tag TAG --commit SHA`), `export`, `history ID`, `restore` | Read the saved review without launching the uncertain CLI or retyping the evidence. | Match host, ID, files and receipt. Preparation on v0.5.0 and v0.6.0 needs a separate export. Restore replaces files and requires separate consent. | [Offline fixture](../tests/offline-recovery.py), [lost terminal and restore](cli-sessions.md) |
| `install.sh --offline`, `--check-installed TAG COMMIT` | Report a single verified outcome. Distinguish an unused or discarded review from an interrupted operation. | Offline inspection asks for the independent ID and digests. It cannot check signatures. The online comparison downloads and verifies a specific release. | [File comparisons](release.md#check-the-installed-file), [interruption tests](../tests/cli-release.py) |
| `backup APP`, `restore APP[@SNAPSHOT]`, `recover APP@SNAPSHOT` | No suggestion that a prepared archive is a live import. No guessing a replacement host’s snapshot. | Backup writes encrypted data. Staging writes private plaintext. Keep exact snapshot, path, checksum, mismatch and incomplete-file handling. | [Evidence](../cmd/stacksmith/protection_test.go), [isolated rehearsal](../internal/recovery/smoke.sh) |
| `egress init`, `egress verify` | Omit internal setup steps and avoid claiming clients are configured | Private CA creation and real network probes have separate consequences. Identify destinations and what remains untested. | [Review](../cmd/stacksmith/protection_test.go), [Iron checks](../internal/egress). No production egress. |
| `work removal`, `uninstall`, `cli`, `services`, `all`, repeated `--reconciled` | Separate shared blockers from CLI-only dependencies. No repeated removal result or blanket replay advice. | Scope controls what stops. Hand off callers. Reconcile only exact interrupted operations. CLI removal and service retirement keep data. | [Blockers](../cmd/stacksmith/uninstall_test.go), [dependency checks](../tests/work.py), [removal](../tests/uninstall.py) |
| `uninstall all --purge --plan`, guided erasure, `apply --plan ID --erase HOST` | Group losses and survivors, replace the path dump with a private inventory, report waits in phases, print one receipt | Read the full inventory before deciding. Save independent evidence. Exact erasure phrase or host-bound immediate command. A missing or partial receipt requires inspection outside the CLI. | [Preview, apply, loss and partial effects](cli-sessions.md), [file and scope checks](../tests/uninstall.py) |

### What changed about permission

[The operator contract](../VISION.md) now recognizes an explicit local,
interactive, unpinned request for the verified stable CLI when nothing
else needs deciding. The [decision code](../cmd/stacksmith/decision.go)
does not feed an answer to a prompt. Authentication only grants access.
Any changed selection or lost decision channel stops the attempt.
Redirected input, `--json`, a saved review and remote requests cannot
use this path. No new bypass flag was added.

### Output modes

The [offline matrix](../cmd/stacksmith/command_help_test.go) runs 57 topics
against 22 selections, including incompatible flags and private identifiers.
For each of 318 answers and 936 rejections it compares `help`, `--help`
and `-h --json`. This is routing coverage. It does not execute 1,254
operations.

A second check launched [the Windows build](https://github.com/j2-ms/stacksmith/commit/3bb8352957a7a66e9c904263cefd7f1505facc81) with an empty `PATH`
456 times. Each topic ran in concise and verbose modes with `help TOPIC`,
`TOPIC --help`, `-h TOPIC --ascii` and `TOPIC -h --json`. All three human
forms agreed. JSON contained one string and stderr stayed empty.
The longest concise help in the pipe was 23 lines. Setup came down
from 25 to 22 and its verbose form gives the DNS instruction once.

I also compared the same 56 successful `TOPIC --help` requests on
Windows before and after the change. The older build did not give a
comparable answer for `maintenance update-server`. With the checkout as
the working directory, the piped output total fell from 851 lines to 523
and from 931 to 613 with `--verbose`. This counts blank lines and does
not estimate terminal wrapping. Some topics need more context. For
example, `verify` now shows how host checks differ from app-file checks
and how to protect credentials when files are missing.

[Screen checks](../cmd/stacksmith/work_rows_test.go) and
[terminal sessions](../tests/terminal.py) exercise short and verbose
output, `--ascii`, color, plain text, 20/44/80 columns, redirected streams,
interrupts and machine output. Machine reports keep their own schema,
exit status and single value on stdout, with empty stderr for handled
errors. Program text, legal notices and reusable data stay out of the
interactive renderer. The launcher's `--resolve` and the [recovery
tool](../scripts/recover)'s self-test, probe, arming and reviewed-install
options serve other programs. The [lifecycle tests](../tests/cli-release.py)
exercise them through the installer and updater.

## Operator trials

These were **simulations by separate agents with fresh contexts**.
No human operators were observed. Each agent received a goal, a starting state,
ordinary help and guides, plus safety limits. They did not receive the
desired commands or the list of defects. Early tasks used a build from
[the original revision](https://github.com/j2-ms/stacksmith/tree/3254538145824e240c89efe9ff2003c73d18cbdf).
Later tasks used the working build in new sessions. Windows trials stopped
at Linux-only work. Some follow-ups used anonymized terminal results from
disposable Linux systems. Agents reported their own lookups and scrolling.
The trials were untimed. Different tasks had different scopes.
Row estimates for captured Windows output count wrapped text and exclude
the shell prompt. The Linux terminal tests also check the last visible rows.

| Goal | Initial attempt | Follow-up and retest |
| --- | --- | --- |
| Set up a host and take over maintenance | Needed expanded setup help and the guide for credentials. Unclear whether status needed sudo. Scrolled the full index for service updates and missed a preview in upgrade help. | Eight lookups plus guide sections led to DNS, first sign-in and verification. A returning operator found maintenance but expanded help for scope. A later one tried `maintenance status` and wondered who provided DNS. Added a correction, setup prerequisites and last-result guidance. |
| Date a run and report fleet health | An additional handover exercise took 15 help calls and three guides. The operator guessed `work` and needed the installation guide to find the service journal. | With expanded help, another operator found the journal but only after backtracking. Both correctly withheld inventory names. Moved the dated lookup into short maintenance help and shortened local Windows paths. A focused retest found it in the third topic and used six help calls and one guide overall. Each topic fit 24 lines. No actual date was available without a host. |
| Find Page Scanner and protect an existing deployment | Nine commands, four topic lookups and three guide reads. Retried a relative checkout as an absolute path and used JSON. Avoided preparing over existing credentials. | A later trial guessed `work`, then `view --help`. Put `resume` before the in-prompt command. The next operator followed a quoted suggestion without a retry. Added Linux checks and file comparison. A picker trial used `?` then three return topics and two guides. Comparing the inputs needed scrollback. The picker now keeps inputs with the checks. Two direct trials used one search, a suggestion and `--verbose`. The second found the fingerprint beside the commands but would scroll for names at 44 columns. Moved earlier-work guidance ahead of the names and tested the final 24 rows. Both distinguished file comparison from a deployed version. |
| Correct the supplied Page Scanner folder | The operator searched inside the app, got a spelling hint and needed `catalog list` to infer the parent. Nine calls, including four help lookups. | A fresh operator with the same path followed the corrected search immediately. Eight calls, two guides, no repeated decision. At 44 columns the captured verbose report took an estimated 36 rows. Its opening guidance still needs scrollback. The names, fingerprint and Linux checks occupied the final 23 rows. |
| Recover an interrupted CLI update | Scanned the guide and guessed `work` or `resume` before locating offline recovery. | After reordering, an operator chose offline inspection in two lookups. Further trials recognized applied receipts and a separate helper install. Both found the saved review in the guide. Put the export before the startup check and named the automatic save. The next operator correctly avoided replay and restore, but still checked the guide for how to match a record. Redacted IDs prevent a real match in the exercise. |
| Decommission a host | Found purge on the third help lookup. Mistook the dependency check for a receipt lookup and scrolled for the inventory and backup credentials. | An operator guessed a menu after losing a receipt. Another needed the guide for the inventory filename and spotted mismatched roles in a sample. Added matching previews and named both files. A fresh trial used one help topic and recognized Server success. The Agent case prompted a separate scope check and a guide lookup for registration. They identified the confirmed stop, unconfirmed removal and no-replay rule. The preview now names the Portainer administrator. A later handoff exposed a gap in the guide for erasure blocked by a new cron job. After clarification, a fresh operator used three guide lookups to identify lost data, remaining history, the cron handoff and the no-ID journal check without suggesting replay. |

The trials cannot establish real-world completion time, usability with a
screen reader, successful browser sign-in, network access, trusted host
ownership, recovery of an operator’s real data or the behavior of a future
published binary. Linux tests independently check effects, interruptions
and refusals on disposable installations. No production host or user
credentials were involved.
