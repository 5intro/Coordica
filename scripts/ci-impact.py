#!/usr/bin/env python3
"""Plan targeted regression tests; unknown/change-to-planner cases require full CI.

This planner does not itself mark any check successful or change protection.
Run on each existing verify OS against the exact checked-out merge/push commit.
Build, provenance, schema regeneration, quality and release-signing gates
remain independent of this plan. A full plan retains all four current batches.
"""
import argparse
from collections import defaultdict, deque
import json
from pathlib import Path, PurePosixPath
import re
import subprocess


ROOT = Path(__file__).resolve().parent.parent
SHA = re.compile(r"^[0-9a-f]{40}$")
# Shared authorization/identity, transport, persistence, process supervision,
# updater/signing, release/build/test tooling should not narrow regression.
FULL_PREFIXES = (
    ".github/", "api/", "third_party/", "examples/", "scripts/",
    "internal/domain/", "internal/app/", "internal/store/",
    "internal/httpapi/", "internal/apiclient/", "internal/process/",
    "internal/localfile/", "internal/filelock/", "internal/mcp/",
    "internal/mcpconfig/", "internal/relay/", "internal/selfupdate/",
    "internal/gitops/", "internal/github/", "internal/nodedelivery/",
    "cmd/contractgen/", "cmd/coordica-updater/", "cmd/coordica-release-manifest/",
    "cmd/coordica-relay/",
)
# Go import metadata cannot express tests that build another command from
# the checked-out source. console_build_test.go builds the exact current
# cmd/coordica and cmd/coordica-updater, then exercises real binary lifecycle.
DYNAMIC_TEST_DEPENDENTS = {
    "coordica/cmd/coordica": {"coordica/internal/selfupdate"},
    "coordica/cmd/coordica-updater": {"coordica/internal/selfupdate"},
}

FULL_PATHS = {
    "go.mod", "go.sum", "go.work", "go.work.sum", "Makefile",
    "web/package.json", "web/package-lock.json", "web/assets.go",
    "web/tsconfig.json", "web/vite.config.ts", "web/src/api.generated.ts",
}


def full(reason):
    return {"mode": "full", "reason": reason, "go_packages": ["./..."],
            "frontend": True, "python": True, "example": True}


def parse_objects(text):
    decoder = json.JSONDecoder()
    offset = 0
    while offset < len(text):
        offset += len(text[offset:]) - len(text[offset:].lstrip())
        if offset == len(text):
            break
        value, offset = decoder.raw_decode(text, offset)
        yield value


def inventory(records, root):
    packages, directories, reverse = set(), {}, defaultdict(set)
    for row in records:
        if row.get("Error") or row.get("DepsErrors") or row.get("Incomplete"):
            raise ValueError("incomplete Go package inventory")
        name = row["ImportPath"]
        rel = Path(row["Dir"]).resolve().relative_to(root).as_posix()
        if not name.startswith("coordica/") or rel in directories:
            raise ValueError("unexpected or ambiguous package identity")
        packages.add(name)
        directories[rel] = name
        for dependency in row.get("Imports", []) + row.get("TestImports", []) + row.get("XTestImports", []):
            reverse[dependency].add(name)
    if not packages:
        raise ValueError("empty Go package inventory")
    return packages, directories, reverse


def plan(paths, records, root=ROOT):
    try:
        packages, dirs, reverse = inventory(records, root.resolve())
        roots, closure = set(), set()
        frontend = False
        if not paths:
            return full("empty/ambiguous diff")
        for path in paths:
            # Only normalized repository-relative Git paths are expected.
            p = PurePosixPath(path)
            if not path or p.is_absolute() or ".." in p.parts or "\\" in path or p.as_posix() != path:
                return full("invalid changed path")
            # Pure Go test-file edits select the entire owning test package,
            # including all its unchanged tests. Production edits to these
            # shared packages still fall back to all packages.
            pure_go_test = path.endswith("_test.go") and path.startswith("internal/") and p.parent.as_posix() in dirs
            if path in FULL_PATHS or path.startswith(FULL_PREFIXES) and not pure_go_test:
                return full("shared or build/release/test input")
            if path.startswith(("web/src/", "web/public/")) or path in ("web/index.html",):
                frontend = True
                if "web" not in dirs:
                    return full("embedded web package unavailable")
                closure.add(dirs["web"])
            elif path.endswith(".go") and path.startswith(("internal/", "cmd/")):
                name = dirs.get(p.parent.as_posix())
                if not name:
                    return full("changed/deleted package not in inventory")
                if path.endswith("_test.go"):
                    roots.add(name)
                else:
                    closure.add(name)
            else:
                return full("unmapped file or fixture")
        # Include reverse dependencies through BOTH regular and testing imports;
        # this includes integration packages and tests with external package names.
        # Include the repository's explicit non-import test dependencies too.
        queue = deque(closure)
        while queue:
            name = queue.popleft()
            explicit = DYNAMIC_TEST_DEPENDENTS.get(name, set())
            if not explicit.issubset(packages):
                return full("non-import integration test dependency missing")
            # This edge changes only the consuming package's *test* input,
            # not its library implementation. Do not widen every importer
            # of selfupdate solely because its binary lifecycle test runs.
            roots.update(explicit)
            for dependent in reverse[name] - closure:
                closure.add(dependent)
                queue.append(dependent)
        selected = roots | closure
        if not selected or selected == packages:
            return full("empty or repository-wide package closure")
        return {"mode": "scoped", "reason": "known paths and Go reverse test-import closure",
                "go_packages": sorted("./" + d for d, n in dirs.items() if n in selected),
                "frontend": frontend, "python": True, "example": True}
    except (ValueError, KeyError, TypeError, OSError):
        return full("invalid or incomplete package inventory")


def command(*args):
    return subprocess.run(args, cwd=ROOT, check=True, timeout=120, stdout=subprocess.PIPE,
                          stderr=subprocess.PIPE).stdout


def from_git(base, head):
    if not (SHA.fullmatch(base) and SHA.fullmatch(head)) or set(base) == {"0"}:
        return full("missing exact base/head")
    try:
        if command("git", "rev-parse", "HEAD").decode("ascii").strip() != head:
            return full("checked-out commit differs from requested head")
        command("git", "merge-base", "--is-ancestor", base, head)
        # Treat renames as delete/add so both package identities are considered.
        raw = command("git", "diff", "--name-only", "-z", "--no-renames", base, head, "--")
        paths = raw.decode("utf-8").split("\0")
        if paths[-1] != "":
            return full("incomplete changed path list")
        return plan(paths[:-1], parse_objects(command("go", "list", "-json", "./...").decode("utf-8")))
    except (subprocess.SubprocessError, OSError, UnicodeError, ValueError):
        return full("cannot establish exact diff or Go dependency inventory")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base", default="")
    parser.add_argument("--head", default="")
    parser.add_argument("--full", action="store_true")
    args = parser.parse_args()
    print(json.dumps(full("explicit full verification") if args.full else from_git(args.base, args.head)))


if __name__ == "__main__":
    main()
