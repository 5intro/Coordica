#!/usr/bin/env python3
"""Exercise the legacy development path over real loopback HTTP."""
import argparse
import contextlib
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import signal
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request

EXAMPLE = Path(__file__).resolve().parents[1]
TOOL = "codex"
MODEL = "fixture-codex-model"
EFFORT = "high"
BRANCH = "fixture"
NODE = "Offline sample Runner"
OTHER_TOOLS = ("claude", "dsh", "cursor", "kimi", "pi")


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def wait_for(label, probe, *processes):
    deadline = time.monotonic() + 45
    while time.monotonic() < deadline:
        for process in processes:
            require(process.poll() is None, f"{label}: server exited with {process.returncode}")
        value = probe()
        if value:
            return value
        time.sleep(0.2)
    raise RuntimeError(f"timed out waiting for {label}")


def command(args, cwd, env, stdin=None, expected=0):
    result = subprocess.run(args, cwd=cwd, env=env, input=stdin, text=True,
                            stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=40, check=False)
    require(result.returncode == expected,
            f"{Path(args[0]).name} {args[1]} exited {result.returncode}; expected {expected}: {result.stderr[-1500:]}")
    return result.stdout.strip()


@contextlib.contextmanager
def process(args, cwd, env, log):
    with log.open("w", encoding="utf-8") as output:
        child = subprocess.Popen(args, cwd=cwd, env=env, start_new_session=True,
                                 stdin=subprocess.DEVNULL, stdout=output, stderr=output)
        try:
            yield child
        finally:
            if child.poll() is None:
                child.terminate()
            try:
                status = child.wait(timeout=15)
            except subprocess.TimeoutExpired:
                os.killpg(child.pid, signal.SIGKILL)
                child.wait(timeout=5)
                raise RuntimeError(f"{args[1]} required forced shutdown")
            require(status == 0, f"{args[1]} shutdown exited {status}")


class API:
    def __init__(self, origin, token):
        self.origin = origin
        self.token = token
        self.opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))

    def call(self, path, body=None, key=None):
        headers = {"Authorization": f"Bearer {self.token}"}
        data = None
        if body is not None:
            data = json.dumps(body).encode()
            headers.update({"Content-Type": "application/json", "Idempotency-Key": key or path})
        request = urllib.request.Request(f"{self.origin}/api/v1/{path}", data, headers)
        try:
            with self.opener.open(request, timeout=8) as response:
                return json.load(response)
        except urllib.error.HTTPError as error:
            raise RuntimeError(f"{request.method} {path}: HTTP {error.code} {error.read(2048).decode()}") from error

    def state(self):
        return self.call("state")


def by_id(state, collection, key):
    return next((item for item in state.get(collection) or [] if item["id"] == key), None)


def isolated_env(root):
    for name in ("bin", "home", "tmp", "codex-home", "catalog"):
        (root / name).mkdir()
    for name, source in (("git", shutil.which("git")), ("node", shutil.which("node")), ("python3", sys.executable)):
        require(source, f"{name} must be installed")
        (root / "bin" / name).symlink_to(Path(source).resolve())
    return {
        "PATH": str(root / "bin"), "HOME": str(root / "home"), "CODEX_HOME": str(root / "codex-home"),
        "XDG_CONFIG_HOME": str(root / "home"), "TMPDIR": str(root / "tmp"), "LANG": "C.UTF-8",
        "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": os.devnull, "GIT_TERMINAL_PROMPT": "0",
        "COORDICA_CATALOG_STATE_DIR": str(root / "catalog"),
    }


def initialize_sample(root, env):
    source, bare = root / "source", root / "sample.git"
    source.mkdir()
    for relative in (".gitignore", "README.md", "task.json", "src/greeting.mjs",
                     "test/greeting.test.mjs", "tools/verify-acceptance.mjs"):
        path = source / relative
        path.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(EXAMPLE / relative, path)
    command(["node", "--test", "test/greeting.test.mjs"], source, env)
    command(["node", "tools/verify-acceptance.mjs"], source, env, expected=1)
    command(["git", "init", "-q", "--initial-branch", BRANCH], source, env)
    command(["git", "add", "--all"], source, env)
    command(["git", "-c", "user.name=Local Fixture", "-c", "user.email=fixture@local.invalid",
             "commit", "-qm", "Acceptance sample baseline"], source, env)
    baseline = command(["git", "rev-parse", "HEAD"], source, env)
    command(["git", "clone", "-q", "--bare", "--", str(source), str(bare)], root, env)
    return source, bare, baseline


@contextlib.contextmanager
def center(binary, root, env, fake, log_name, pilot=False):
    args = [binary, "serve", "--data", str(root / "center"), "--listen", "127.0.0.1:0",
            "--console-listen", "127.0.0.1:0", "--local-runner-console", "off", "--leader-executable", str(fake)]
    if pilot:
        args.append("--codex-pilot-routing")
    for tool in OTHER_TOOLS:
        args.extend(["--leader-tool-executable", f"{tool}={root / 'missing-tool'}"])
    log = root / log_name
    with process(args, root, env, log) as child:
        address = wait_for("Center readiness", lambda: re.search(r"console=(http://127\.0\.0\.1:\d+)",
                                                                 log.read_text(errors="replace")), child)
        token = (root / "center/owner.token").read_text().strip()
        api = API(address[1], token)
        api.state()
        yield api, child


def confirm_baseline(api, child, source, bare, baseline):
    checks = [
        {"name": "greeting regression", "command": "node", "args": ["--test", "test/greeting.test.mjs"],
         "timeout_seconds": 20},
        {"name": "owner verifier", "command": "node", "args": ["tools/verify-acceptance.mjs"],
         "timeout_seconds": 20},
    ]
    api.call("project", {"name": "Offline acceptance sample", "repository_url": str(bare),
                         "source_repository": str(source), "target_branch": BRANCH, "checks": checks,
                         "protected_paths": ["tools/**"]})
    leader = api.call("leader/configuration")
    selection = {"tool": TOOL, "model": MODEL, "reasoning_effort": EFFORT}
    api.call("leader/configuration", {"expected_version": leader["version"], "selection": selection})
    api.call("initialization/analyze", {"expected_version": 0, "kind": "existing"})

    def analyzed():
        init = api.call("initialization")
        require(init["operation_state"] not in ("failed", "stopped"), f"baseline rejected: {init['detail']}")
        return init if init["status"] == "awaiting_owner" else None

    init = wait_for("baseline analysis", analyzed, child)
    require(init["source_sha"] == baseline, "analysis selected a different baseline")
    api.call("initialization/confirm", {"expected_version": init["version"], "digest": init["digest"]})
    state = api.state()
    require(state["project"]["paused"] and not state["automation"]["enabled"],
            "baseline confirmation enabled dispatch")
    return init["digest"]


def pair_runner(binary, root, env, api, fake):
    pair = api.call("pairings", {"name": NODE})
    args = [binary, "pair", "--data", str(root / "runner"), "--center", api.origin,
            "--name", NODE, "--capacity", "1", "--tool-executable", f"{TOOL}={fake}"]
    for tool in OTHER_TOOLS:
        args.extend(["--tool-executable", f"{tool}={root / 'missing-tool'}"])
    command(args, root, env, stdin=pair["code"])
    state = api.state()
    # Recent Centers have an embedded execution node by default. Exclude
    # it without weakening the exact-identity assertion for the remote node.
    peers = [node for node in state["nodes"] if not node.get("local_center") and not node.get("revoked")]
    require(len(peers) == 1 and peers[0]["name"] == NODE, "expected exactly one live paired remote node")
    node = peers[0]
    cap = next((item for item in node["capabilities"] if item["tool"] == TOOL), {})
    require(cap.get("available") and cap.get("structured") and cap.get("cancel"),
            "Runner did not discover the configured fixture")
    api.call(f"nodes/{node['id']}/configure", {
        "expected_version": node["version"], "name": NODE, "capacity": 1,
        "tools": [{"tool": TOOL, "enabled": True, "implement": True, "review": False,
                   "model": MODEL, "reasoning_effort": EFFORT}],
    })
    settings = state["automation"]
    api.call("system/automation", {"expected_version": settings["version"], "settings": {
        **settings, "development_tool": TOOL, "development_model": MODEL, "enabled": False,
        "planning_max_retries": 0,
    }})
    return node["id"]


def admit_goal(api, child):
    requirement = api.call("requirements", {"title": "Normalize greeting", "body": "Use the existing sample contract."})
    document = api.call("planning/save", {"expected_version": 0, "document": {
        "objective": "Normalize names in the sample greeting", "non_goals": "Tools and project policy",
        "acceptance": "Both configured Node checks pass", "architecture": "One ESM module",
        "directory_outline": "src holds code and test holds tests", "allowed_roots": ["src", "test"],
        "requirement_ids": [requirement["id"]],
    }})
    api.call("planning/authorize", {"expected_version": document["version"]})
    api.call("project/resume", {"expected_version": api.state()["project"]["version"]})
    evaluation = api.call("planning/evaluate", {"expected_version": document["version"], "text": ""})

    def admitted():
        state = api.state()
        run = by_id(state, "planning_runs", evaluation["id"])
        require(run and run["state"] not in ("failed", "blocked", "stale", "stopped"),
                f"goal evaluation failed: {run and run['detail']}")
        document = state["planning_document"]
        return document if document["status"] == "admitted" and run["state"] == "succeeded" else None

    goal = wait_for("explicit goal admission", admitted, child)
    return goal["version"], requirement["id"]


def run_one_task(api, center_child, runner_child, node_id, goal_version, requirement_id, baseline, pilot=False, directed=False):
    task = json.loads((EXAMPLE / "task.json").read_text())
    state = api.state()
    require(state["automation"]["development_tool"] == TOOL and state["automation"]["development_model"] == MODEL,
            "Center development selection differs from the fixture")
    task.update(tool=state["automation"]["development_tool"], requirement_ids=[requirement_id], max_repairs=0, max_retries=0)
    if pilot:
        require(state.get("codex_pilot_routing") is True, "Center did not enable explicit pilot routing")
        task["codex_pilot_node_id"] = node_id
    if directed:
        task["development_node_id"] = node_id
    draft = api.call("tasks", task)
    require(draft.get("codex_pilot_node_id") == (node_id if pilot else None), "draft pilot routing differs")
    if directed:
        require(draft.get("development_node_id") == node_id, "draft lost persistent directed node")
    task_id = draft["id"]
    require(draft["state"] == "draft" and draft["approved_version"] == 0 and not draft["current_run_id"],
            "task creation did not yield an unapproved draft")

    last_seen = by_id(api.state(), "nodes", node_id)["last_seen"]

    def still_draft():
        state = api.state()
        current = by_id(state, "tasks", task_id)
        require(current["state"] == "draft" and not current["current_run_id"]
                and not any(item["task_id"] == task_id for item in state["runs"] or []),
                "Runner obtained a task before approval")
        return by_id(state, "nodes", node_id)["last_seen"] != last_seen

    wait_for("a Runner presence update while the task remains a draft", still_draft, center_child, runner_child)
    approved = api.call(f"tasks/{task_id}/approve", {"expected_version": draft["version"]})
    require(approved["state"] == "ready" and approved["approved_version"] == approved["version"]
            and approved["goal_version"] == goal_version, "approval did not bind the goal and task version")
    generation = approved["generation"] + 1
    return wait_for("one quiescent implementation and fixed candidate checks",
                    lambda: completed_task(api.state(), task_id, node_id, baseline, generation),
                    center_child, runner_child)


def completed_task(state, task_id, node_id, baseline, generation):
    task = by_id(state, "tasks", task_id)
    runs = [item for item in state["runs"] or [] if item["task_id"] == task_id and item["kind"] == "implement"]
    require(all(item["node_id"] == node_id for item in runs), "an unexpected node claimed implementation")
    require(len(runs) <= 1, "Runner claimed the same task more than once")
    if not runs:
        return None
    run = runs[0]
    require(run["state"] not in ("failed", "lost", "stopped"), f"implementation {run['state']}: {run['detail']}")
    if run["state"] != "succeeded":
        return None
    require(run["kind"] == "implement" and run["tool"] == TOOL and run["model"] == MODEL
            and run["reasoning_effort"] == EFFORT and run["quiescent"] and run["base"] == baseline
            and run["generation"] == generation and run["authorization_version"] == task["authorization_version"]
            and run["goal_version"] == task["goal_version"] and run["baseline_digest"] == task["baseline_digest"]
            and run["session_id"] == "fixture-implement",
            "Runner result does not match the authorized task, effective selection or fixed baseline")
    candidate = by_id(state, "candidates", task["current_candidate_id"])
    if not candidate or not candidate["checks"]:
        return None
    require(candidate["source_run_id"] == run["id"] and candidate["task_id"] == task_id
            and candidate["head"] == run["head"] and re.fullmatch(r"[0-9a-f]{40}", candidate["commit"])
            and candidate["state"] == "reviewing" and candidate.get("review") is None
            and not candidate["approved_commit"] and not state["automation"]["enabled"],
            "candidate was not produced by the expected implementation")
    checks = {check["name"]: check["passed"] for check in candidate["checks"]}
    require(checks == {"greeting regression": True, "owner verifier": True}, f"candidate checks differ: {checks}")
    validations = [item for item in state["runs"] or [] if item["task_id"] == task_id and item["kind"] == "validation"]
    require(len(validations) == 1, "expected one Center validation Run")
    validation = validations[0]
    require(validation["node_id"] == "center" and validation["base"] == candidate["commit"]
            and validation["state"] == "succeeded" and validation["generation"] > generation,
            "Center did not validate the fixed candidate")
    return {"task_id": task_id, "run_id": run["id"], "node_id": node_id, "goal_version": run["goal_version"],
            "tool": run["tool"], "model": run["model"], "reasoning_effort": run["reasoning_effort"],
            "generation": run["generation"], "authorization_version": run["authorization_version"],
            "baseline_digest": run["baseline_digest"], "base": baseline, "head": run["head"],
            "candidate_id": candidate["id"], "candidate_commit": candidate["commit"], "candidate_state": candidate["state"],
            "validation_run_id": validation["id"], "validation_generation": validation["generation"], "checks": checks}


def verify_dispatch(root, evidence):
    run_id = evidence["run_id"]
    run_dir = root / "runner/runs" / hashlib.sha256(run_id.encode()).hexdigest()[:32]
    assignments = re.findall(r"runner run\.assigned run=(\S+) (\S+)", (root / "runner.log").read_text())
    require(assignments == [(run_id, f"implement/{TOOL}")], f"Runner assignments differ: {assignments}")
    events = [json.loads(line) for line in (run_dir / "events.jsonl").read_text().splitlines()]
    terminals = [item["data"] for item in events if item["type"] == "runner.result"]
    require(len(terminals) == 1 and terminals[0]["tree_stopped"] and terminals[0]["exit_code"] == 0,
            "missing supervised native process exit")
    journal = [json.loads(line) for line in (root / "fixture-journal.jsonl").read_text().splitlines()]
    require([item["stage"] for item in journal] == ["initialization", "planning", "implement"]
            and all(item["model"] == MODEL for item in journal)
            and Path(journal[-1]["cwd"]).parent == run_dir, "fixture launched beyond the accepted stages")
    return [item["stage"] for item in journal]


def acceptance(binary, root, pilot=False, directed=False, runner_binary=None):
    runner_binary = runner_binary or binary
    env = isolated_env(root)
    source, bare, baseline = initialize_sample(root, env)
    fake = root / "codex-fixture"
    shutil.copyfile(EXAMPLE / "tools/codex-fixture.py", fake)
    fake.chmod(0o700)
    with center(binary, root, env, fake, "center.log", pilot) as (api, center_child):
        baseline_digest = confirm_baseline(api, center_child, source, bare, baseline)
        node_id = pair_runner(runner_binary, root, env, api, fake)
        goal_version, requirement_id = admit_goal(api, center_child)
        with process([runner_binary, "runner", "--data", str(root / "runner"), "--console-listen", "off"],
                     root, env, root / "runner.log") as runner_child:
            evidence = run_one_task(api, center_child, runner_child, node_id, goal_version, requirement_id, baseline, pilot, directed)
            if runner_binary != binary:
                fixed = evidence["candidate_commit"]
                explorer = api.call("tests/source-index?commit="+fixed)
                test = next((item for item in explorer["entries"] if item["path"]=="test/greeting.test.mjs"), None)
                require(test and explorer["commit"]==fixed, "new Center could not discover actual old-Runner candidate tests")
                source = api.call("tests/source-file?commit="+fixed+"&path=test%2Fgreeting.test.mjs")
                require(source["commit"]==fixed and source["path"]=="test/greeting.test.mjs" and "test(" in source["text"],
                        "Explorer source did not match fixed candidate")
                require(not test.get("evidence"), "legacy command-only evidence falsely became a per-case result")
        require(evidence["baseline_digest"] == baseline_digest, "Run used an unconfirmed baseline")
        stages = verify_dispatch(root, evidence)
    with center(binary, root, env, fake, "center-reopened.log", pilot) as (api, _):
        require(completed_task(api.state(), evidence["task_id"], node_id, baseline, evidence["generation"]) == evidence,
                "Center could not read back the same persisted Task, Run and Candidate")
        snapshot = api.state()
        expected = "implement:codex; reason=owner_selected_runner" if pilot else "implement:codex"
        claims = [event for event in snapshot["events"] if event["kind"] == "run.claimed" and
                  event["object_id"] == evidence["run_id"]]
        require(len(claims) == 1 and claims[0]["detail"] == expected, "missing persisted exact claim reason")
        draft = by_id(snapshot, "tasks", evidence["task_id"])
        require(draft.get("codex_pilot_node_id") == (node_id if pilot else None), "reopened draft routing differs")
        if directed:
            require(draft.get("development_node_id") == node_id, "reopened task lost persistent directed node")
    require(command(["git", "--git-dir", str(bare), "rev-parse", f"refs/heads/{BRANCH}"], root, env) == baseline,
            "acceptance changed the target branch")
    return {**evidence, "path": "directed-development" if directed else ("codex-pilot-routing" if pilot else "legacy-development"), "reopened": True, "runner_claims": 1,
            "fixture_stages": stages, "target_branch_unchanged": True}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--coordica", type=Path, required=True, help="compiled local Coordica executable")
    parser.add_argument("--runner-coordica", type=Path, help="optional independently verified older Runner binary for compatibility testing")
    parser.add_argument("--keep", action="store_true", help="retain private temporary data and process logs")
    routing = parser.add_mutually_exclusive_group()
    routing.add_argument("--codex-pilot", action="store_true", help="explicitly pin the sample implementation using the fixed trial API")
    routing.add_argument("--directed", action="store_true", help="use the current persistent development-node route")
    args = parser.parse_args()
    require(sys.platform in ("linux", "darwin"), "this local process fixture requires POSIX Linux or macOS")
    binary = str(args.coordica.resolve(strict=True))
    root = Path(tempfile.mkdtemp(prefix="coordica-acceptance-")).resolve()
    try:
        print(json.dumps(acceptance(binary, root, args.codex_pilot, args.directed, str(args.runner_coordica.resolve(strict=True)) if args.runner_coordica else None), indent=2))
    finally:
        if args.keep:
            print(f"Private acceptance data: {root}", file=sys.stderr)
        else:
            shutil.rmtree(root)


if __name__ == "__main__":
    try:
        main()
    except (RuntimeError, subprocess.TimeoutExpired, OSError) as error:
        sys.exit(str(error))
