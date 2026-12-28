# First-use trial

Use two separate disposable setups and synthetic data. A scripted check can establish whether a command worked. Only an independent participant can tell us where they hesitated. Keep the two records separate.

## Preparation for the facilitator

Use the [disposable release job](../.github/workflows/ci.yml) as the model. Provide an isolated Linux machine with two compatible fixture releases, simulated signatures and downloads, synthetic approval records supplied independently of each entry page, a working workstation build and fake Tailscale SSH responses. Use a disposable host with no production credentials or network access. Keep the distinction between mock and real trust clear. Never use the mock verifier on an ordinary machine. Save a known file in each retained location and record the starting hashes.

Offer one participant the [README](../README.md) and a different participant the release page rendered with that fixture's pinned links. Have the facilitator play the authorizer. Give goals and synthetic approvals when requested. Avoid pointing out which command, path or document to use. Run this twice, once in a narrow terminal and once in an ordinary terminal. Stop if a participant would expose private data, leave the fixture or make an unapproved change.

## Goals for the operator

1. Find the build for your machine and inspect the example host without changing it. Explain the missing evidence and the exit status.
2. Install on the disposable Linux machine. Identify the active copy and verify what it installed. Correct a mistyped answer and return to the previous choice.
3. Prepare an upgrade. Defer the decision and disconnect. Reconnect, explain the impact, ask for approval and update. The facilitator withholds the receipt. Establish the outcome without repeating the change.
4. The facilitator makes the new CLI unable to start. Establish whether rollback is safe, obtain approval and verify recovery.
5. Try to retire the CLI with an observer still depending on it. Explain the handoff. After the facilitator completes it, remove the CLI with approval. Check what remained, reinstall and check the host.

## Goal for a contributor

Give a separate participant the repository link and a small change to the wording of inspection help. Ask them to find the source, run the relevant safe test and explain how they would report a sensitive bug and submit a change. They should not need access to a host, signing identity or Docker daemon.

## Observation record

Record the starting link, commit, platform, width and whether the participant had used Stacksmith before. For each goal write down the first wrong turn, repeated inputs, help or hints needed, whether the participant could identify what was verified, and any unintended changes. Compare retained file hashes and the number of remote and apply calls. Keep transcripts private and sanitized. After a fix, repeat with another participant and record remaining friction.

No independent participant observations are claimed here. Record them separately from the following repeatable checks.

## Automated coverage

- [Terminal walkthrough](../tests/terminal.py) exercises two real terminal widths, both menus, SSH fixtures, inaccessible hosts, plain and colored modes, cancellation and loss of a remote apply response.
- [Native release exercise](../tests/cli-release.py) runs the guide's commands in a disposable container. It checks rejected verification, deferred approval, interrupted apply, rollback without starting the broken CLI, refusal with dependencies, removal and retained data after reinstall.
- [Command transcripts](../cmd/stacksmith/experience_test.go) cover corrections, duplicate IDs, a fresh decision for the complete plan ID, expiry and the privacy of the health summary.
- [Documentation checks](../tests/docs.py) check local links, historical anchors, release links and shell syntax. Public signing and real service handoffs need separate verification.
