#!/usr/bin/env python3
"""Execute a selected full-or-scoped race batch through the existing supervisor."""
import argparse
import importlib.util
import json
import os
from pathlib import Path
import re
import sys

ROOT = Path(__file__).resolve().parent.parent
BATCHES = {
    # Linux/macOS retain the original partition. Windows runs complementary
    # smaller batches in parallel on independent runners, not reduced coverage.
    "af": ("-run", "^Test[A-F]"),
    "gm": ("-run", "^Test[G-M]"),
    "ns": ("-run", "^Test[N-S]"),
    "other": ("-skip", "^Test[A-S]"),
    "ac": ("-run", "^Test[A-C]"),
    "de": ("-run", "^Test[D-E]"),
    "f": ("-run", "^TestF"),
    "gi": ("-run", "^Test[G-I]"),
    "jm": ("-run", "^Test[J-M]"),
    "np": ("-run", "^Test[N-P]"),
    "qs": ("-run", "^Test[Q-S]"),
}
PACKAGE = re.compile(r"^\./(?:[A-Za-z0-9_-]+/)*[A-Za-z0-9_-]+$")
FALLBACK = {"mode": "full", "reason": "impact planner failed or requested full",
            "go_packages": ["./..."], "frontend": True, "python": True, "example": True}


def validated_plan(value):
    if not isinstance(value, dict):
        return FALLBACK.copy()
    paths = value.get("go_packages")
    mode = value.get("mode")
    if (not isinstance(paths, list) or not paths or not isinstance(value.get("frontend"), bool) or
            mode not in ("full", "scoped")):
        return FALLBACK.copy()
    if mode == "full":
        return {**FALLBACK, "reason": value.get("reason", FALLBACK["reason"])}
    scope = value.get("go_test_scope")
    if scope is not None and (scope != "maintenance_recipe" or paths != ["./internal/selfupdate"] or value.get("frontend") is not False):
        return FALLBACK.copy()
    if any(not isinstance(path, str) or not PACKAGE.fullmatch(path) for path in paths):
        return FALLBACK.copy()
    return value


def load_plan():
    if os.environ.get("CI_FULL") == "true":
        return FALLBACK.copy()
    try:
        spec = importlib.util.spec_from_file_location("ci_impact", ROOT / "scripts/ci-impact.py")
        impact = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(impact)
        return validated_plan(impact.from_git(os.environ.get("CI_BASE", ""), os.environ.get("CI_HEAD", "")))
    except Exception as error:
        print(f"CI impact analysis unavailable ({type(error).__name__}); running full tests", file=sys.stderr)
        return FALLBACK.copy()


def batch_command(batch, plan):
    checked = validated_plan(plan)
    flag, pattern = BATCHES[batch]
    if checked.get("go_test_scope") == "maintenance_recipe":
        # Only the M group contains TestMaintenance*. All other groups
        # explicitly compile the same package with zero selected tests.
        # This scope never applies to general updater/signing changes.
        flag, pattern = "-run", ("^TestMaintenance" if batch in ("gm", "jm") else "^$")
    # The build cache stays enabled. Test result caching cannot attest an
    # integration test that builds/runs a separately changed command from HEAD.
    return [sys.executable, str(ROOT / "scripts/test-go.py"), "--", "-race", "-timeout=15m", "-count=1",
            flag, pattern, *checked["go_packages"]]


def run_guard(command):
    # Same Python process as the original supervisor invocation. Its signal
    # handlers and owned child lifecycle receive cancellation directly; no
    # extra parent process can hide an interrupt.
    spec = importlib.util.spec_from_file_location("ci_test_go_guard", ROOT / "scripts/test-go.py")
    guard = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(guard)
    return guard.main(command[2:])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("batch", choices=["plan", *BATCHES])
    args = parser.parse_args()
    plan = load_plan()
    print(json.dumps(plan), flush=True)
    if args.batch == "plan":
        if os.environ.get("GITHUB_OUTPUT"):
            with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf-8", newline="\n") as output:
                output.write(f"frontend={'true' if plan['frontend'] else 'false'}\n")
        return 0
    return run_guard(batch_command(args.batch, plan))


if __name__ == "__main__":
    sys.exit(main())
