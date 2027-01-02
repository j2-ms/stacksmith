"""Pair recorded CLI exercises in a single CI job. Read saved logs offline.

Use one complete log per job. --index lists the original line numbers for
reading both streams. This checks labels, widths, counts and outcomes.
It cannot tell whether a message was useful or an unrecorded branch ran.
"""

import argparse
from collections import Counter, defaultdict
import json
from pathlib import Path
import re


# record_session labels describe the fixture as well as the invocation.
# The bootstrap and offline scripts have no separate verbose mode.
SCRIPT = ("README installer", "signed launcher", "interrupt the signed offline",
          "offline check ", "interrupt before approving restore", "restore ",
          "existing recovery tool", "defer replacement of", "reinstall,",
          "cancel first update preparation", "prepare a first update")
VERBOSE = re.compile(r"\s(?:--)?verbose(?=\s|,|$)")


def source(task):
    if task.startswith("published ") or " published v0.7.1 | " in task:
        return "earlier client"
    if task.startswith(("sudo child,", "--local-task")):
        return "internal handoff"
    if task.startswith(SCRIPT):
        return "script"
    return "CLI"


def check(path, index):
    pairs = defaultdict(lambda: ([], []))
    scripts = 0
    with path.open(encoding="utf-8-sig") as log:
        for number, line in enumerate(log, 1):
            _, marker, text = line.partition("Stacksmith session {")
            if not marker:
                continue
            session = json.loads("{" + text)
            task, mode = VERBOSE.subn("", session["task"])
            task = task.replace(" (no arguments)", "").strip()
            if mode > 1 or not (session["out"] + session["err"]).strip():
                raise SystemExit(f"{path}:{number} ambiguous mode or empty session")
            category = source(task)
            if category == "script" and not mode:
                scripts += 1
                continue
            key = category, task, str(session["width"]), session["exit"]
            pairs[key][mode].append(number)
    counts = Counter()
    for key, (plain, verbose) in sorted(pairs.items()):
        category, task, width, status = key
        if len(plain) != len(verbose):
            raise SystemExit(f"{path} unmatched {key!r} at lines {plain} and {verbose}")
        counts[category] += len(plain)
        if index:
            print(json.dumps(dict(log=path.name, source=category, task=task, width=width,
                                  exit=status, concise=plain, verbose=verbose)))
    if not counts["CLI"]:
        raise SystemExit(f"{path} has no recorded CLI pairs")
    if not index:
        totals = ", ".join(f"{k} {v}" for k, v in sorted(counts.items()))
        print(f"{path.name} matched pairs ({totals}), {scripts} script runs")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("logs", type=Path, nargs="+")
    parser.add_argument("--index", action="store_true", help="write JSON lines with source line numbers")
    args = parser.parse_args()
    for filename in args.logs:
        check(filename, args.index)
