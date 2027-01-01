#!/usr/bin/env python3
"""Deterministic Codex protocol peer for the synthetic acceptance project."""

import json
import os
from pathlib import Path, PurePosixPath
import sys


MODEL = "fixture-codex-model"
EFFORT = "high"
MAX_PROMPT_BYTES = 8 << 20
MAX_FILE_BYTES = 1 << 20

GREETING = r"""export function greeting(name = '') {
  if (typeof name !== 'string') throw new TypeError('name must be a string');
  const normalized = name.replace(/[\p{White_Space}\uFEFF]+/gu, ' ').trim();
  return `Hello, ${normalized || 'guest'}!`;
}
"""

REGRESSION_TESTS = r"""
test('trims and collapses Unicode whitespace while preserving letters', () => {
  assert.equal(greeting(' \tAda\u0085\u3000Lovelace\n'), 'Hello, Ada Lovelace!');
  assert.equal(greeting('\t李\u3000小龙\n'), 'Hello, 李 小龙!');
  assert.equal(greeting('\u0085\u3000\t'), 'Hello, guest!');
});

test('rejects non-string names', () => {
  for (const input of [null, 42, {}, []]) {
    assert.throws(() => greeting(input), TypeError);
  }
});
"""


def emit(value):
    print(json.dumps(value), flush=True)


def catalog():
    for method in ("initialize", "initialized", "model/list"):
        line = sys.stdin.buffer.readline(MAX_FILE_BYTES + 1)
        if not line or len(line) > MAX_FILE_BYTES:
            raise ValueError("expected bounded catalog request")
        message = json.loads(line)
        if not isinstance(message, dict) or message.get("method") != method:
            raise ValueError("unexpected catalog request")
        if method == "initialized":
            if "id" in message:
                raise ValueError("expected initialized notification")
            continue
        if type(message.get("id")) is not int:
            raise ValueError("expected catalog request ID")
        if method == "initialize":
            result = {"userAgent": "coordica-codex-fixture"}
        else:
            result = {"data": [{
                "model": MODEL,
                "displayName": "Acceptance fixture",
                "defaultReasoningEffort": EFFORT,
                "supportedReasoningEfforts": [{"reasoningEffort": EFFORT}],
            }]}
        emit({"id": message["id"], "result": result})


def project_file(directory, relative):
    name = PurePosixPath(relative)
    if name.is_absolute() or not name.parts or ".." in name.parts or name.as_posix() != relative:
        raise ValueError("expected canonical project-relative path")
    path = directory / name
    if path.resolve(strict=True) != path or not path.is_file():
        raise ValueError("expected a regular project file without symlinks")
    return path


def read_file(path):
    with path.open("rb") as source:
        data = source.read(MAX_FILE_BYTES + 1)
    if len(data) > MAX_FILE_BYTES:
        raise ValueError("fixture input file exceeds its size limit")
    return data.decode("utf-8")


def initialize(cwd, prompt):
    _, marker, trailing = prompt.partition('{"Initialization":')
    if not marker:
        raise ValueError("missing initialization input")
    data = json.loads(marker + trailing)
    bound = data["Initialization"]
    if data["Manifest"] != "source-manifest.json":
        raise ValueError("unexpected initialization manifest")
    manifest = json.loads(read_file(project_file(cwd, data["Manifest"])))
    if manifest["sha"] != bound["source_sha"]:
        raise ValueError("initialization source does not match the manifest")
    paths = manifest["paths"]
    if not isinstance(paths, list) or not paths:
        raise ValueError("initialization snapshot has no files")
    facts = []
    for relative in paths:
        content = read_file(project_file(cwd, "source/" + relative))
        facts.append({"path": relative, "fact": f"Read {len(content.encode('utf-8'))} bytes in this snapshot file."})
    return {
        "generation": bound["operation_generation"],
        "initialization_version": bound["version"],
        "operation_id": bound["operation_id"],
        "source_sha": bound["source_sha"],
        "ready": True,
        "inspected_paths": paths,
        "facts": facts,
        "suggestions": [],
        "questions": [],
        "baseline": {
            "requirements": "Normalize greeting names and preserve the guest fallback.",
            "acceptance": "The greeting regression tests and Owner verifier pass.",
            "architecture": "The Node.js example exports one greeting function.",
            "modules": "The implementation is in src and tests are in test.",
            "conventions": "Preserve the exported greeting function and use Unicode-aware normalization.",
            "testing": "Use the configured Node.js test and immutable Owner verification checks.",
            "functionality": "The baseline returns a greeting and uses guest for an omitted or empty name.",
            "risks": "Analysis is limited to the pinned fixture snapshot. No checks were run during initialization.",
            "allowed_roots": ["src", "test"],
            "protected_paths": data["ActiveProtected"],
            "checks": data["ActiveChecks"],
        },
    }


def plan():
    return {
        "reply": "The greeting normalization goal is ready for an explicitly authorized task.",
        "ready": True,
        "missing_items": [],
        "clarifications": [],
        "tasks": [],
        "scopes": [],
        "major_decisions": [],
    }


def implement(cwd):
    source = project_file(cwd, "src/greeting.mjs")
    tests = project_file(cwd, "test/greeting.test.mjs")
    original_tests = read_file(tests)
    if "name || 'guest'" not in read_file(source) or REGRESSION_TESTS.strip() in original_tests:
        raise ValueError("expected the unmodified synthetic greeting project")
    source.write_text(GREETING, encoding="utf-8")
    tests.write_text(original_tests.rstrip() + "\n" + REGRESSION_TESTS, encoding="utf-8")
    return {
        "version": 1,
        "status": "completed",
        "requested_paths": [],
        "reason": "",
        "summary": "Normalized greeting whitespace and added Unicode and type regression tests.",
    }


def option(args, flag):
    if args.count(flag) != 1 or args.index(flag) + 1 >= len(args):
        raise ValueError(f"expected one {flag} value")
    return args[args.index(flag) + 1]


def execute(root, cwd, args):
    model = option(args, "--model")
    sandbox = option(args, "--sandbox")
    if (model != MODEL or option(args, "--config") != f'model_reasoning_effort="{EFFORT}"'
            or option(args, "--ask-for-approval") != "never" or "--ignore-user-config" not in args):
        raise ValueError("unexpected execution selection or configuration")
    schema = Path(option(args, "--output-schema"))
    if not schema.resolve(strict=True).is_relative_to(root) or not schema.is_file():
        raise ValueError("execution lacks an isolated output schema")
    data = sys.stdin.buffer.read(MAX_PROMPT_BYTES + 1)
    if not data or len(data) > MAX_PROMPT_BYTES:
        raise ValueError("expected a bounded execution prompt")
    prompt = data.decode("utf-8")
    if sandbox == "read-only" and prompt.startswith("COORDICA_INITIALIZATION_V1\n"):
        stage, result = "initialization", initialize(cwd, prompt)
    elif sandbox == "read-only":
        stage, result = "planning", plan()
    elif sandbox == "workspace-write":
        stage, result = "implement", implement(cwd)
        # Current Runner negotiates a business-delivery report independently
        # of process exit. Keep the old fixed-trial fixture schema compatible.
        properties = json.loads(schema.read_text(encoding="utf-8")).get("properties", {})
        if "delivery_outcome" in properties:
            result["delivery_outcome"] = {
                "outcome": "delivered", "remaining_items": [], "diagnostic_code": "none",
            }
    else:
        raise ValueError("unexpected execution sandbox")

    journal = root / "fixture-journal.jsonl"
    flags = os.O_WRONLY | os.O_APPEND | os.O_CREAT | getattr(os, "O_NOFOLLOW", 0)
    with os.fdopen(os.open(journal, flags, 0o600), "a", encoding="utf-8") as output:
        output.write(json.dumps({"stage": stage, "cwd": str(cwd), "model": model}) + "\n")
    emit({"type": "thread.started", "thread_id": f"fixture-{stage}"})
    emit({"type": "item.completed", "item": {"type": "agent_message", "text": json.dumps(result)}})
    emit({"type": "turn.completed"})


def main(args):
    root = Path(__file__).resolve().parent
    cwd = Path.cwd().resolve()
    if not cwd.is_relative_to(root):
        raise ValueError("fixture working directory is outside its isolated root")
    if args == ["--version"]:
        print("codex-fixture 1.0.0")
    elif args == ["app-server", "--listen", "stdio://"]:
        catalog()
    elif "exec" in args and "--json" in args:
        execute(root, cwd, args)
    else:
        raise ValueError("unsupported fixture invocation")


if __name__ == "__main__":
    try:
        main(sys.argv[1:])
    except (KeyError, OSError, TypeError, ValueError) as exc:
        print(f"codex fixture: {exc}", file=sys.stderr)
        raise SystemExit(2)
