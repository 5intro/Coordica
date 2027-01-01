import importlib.util
from pathlib import Path
import sys
import re
import string
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location("ci_run_impact", Path(__file__).with_name("ci-run-impact.py"))
runner = importlib.util.module_from_spec(spec)
spec.loader.exec_module(runner)


class CIRunImpactTests(unittest.TestCase):
    def test_invalid_plans_go_full(self):
        for value in (None, {}, {"mode": "scoped", "frontend": False, "go_packages": []},
                      {"mode": "scoped", "frontend": False, "go_packages": ["-run=never"]},
                      {"mode": "scoped", "frontend": False, "go_packages": ["./../../unsafe"]},
                      {"mode": "scoped", "frontend": False, "go_packages": ["./internal/agent;echo"]}):
            self.assertEqual(runner.batch_command("af", value)[-1], "./...")

    def test_argv_and_nonzero_batch_propagation(self):
        plan = {"mode": "scoped", "frontend": False, "go_packages": ["./internal/agent", "./internal/runner"]}
        with patch.object(runner, "load_plan", return_value=plan), \
                patch.object(sys, "argv", ["ci-run-impact.py", "other"]), \
                patch.object(runner, "run_guard", return_value=27) as run:
            self.assertEqual(runner.main(), 27)
            self.assertEqual(run.call_args.args[0], [
                sys.executable, str(runner.ROOT / "scripts/test-go.py"), "--", "-race", "-timeout=15m", "-count=1",
                "-skip", "^Test[A-S]", "./internal/agent", "./internal/runner"])
            self.assertEqual(run.call_args.kwargs, {})

    def test_windows_partition_retains_every_original_test(self):
        original = ("af", "gm", "ns", "other")
        shards = ("ac", "de", "f", "gi", "jm", "np", "qs", "other")
        def count(name, batches):
            return sum(
                bool(re.search(runner.BATCHES[b][1], name)) == (runner.BATCHES[b][0] == "-run")
                for b in batches
            )
        names = (["Test" + c + "Fixture" for c in string.ascii_letters + string.digits + "_"]
                 + ["Test", "ExampleDemo", "FuzzFixture", "BenchmarkFixture"])
        for name in names:
            with self.subTest(name=name):
                self.assertEqual(count(name, original), 1)
                self.assertEqual(count(name, shards), 1)
        workflow = (runner.ROOT / ".github/workflows/ci.yml").read_text()
        self.assertIn("batch: [" + ", ".join(shards) + "]", workflow)
        self.assertIn("push:\n    branches: [main]\n  pull_request:", workflow)
        self.assertIn("name: verify (windows-latest)", workflow)
        self.assertIn("needs: [windows_build, windows_go]", workflow)
        self.assertIn('test "$BUILD_RESULT" = success', workflow)
        self.assertIn('test "$GO_RESULT" = success', workflow)

    def test_recipe_scope_runs_only_maintenance_tests_once_per_partition(self):
        plan = {"mode": "scoped", "frontend": False, "go_packages": ["./internal/selfupdate"],
                "go_test_scope": "maintenance_recipe"}
        for partition in (("af", "gm", "ns", "other"), ("ac", "de", "f", "gi", "jm", "np", "qs", "other")):
            commands = [runner.batch_command(batch, plan) for batch in partition]
            self.assertEqual(sum(cmd[7] == "^TestMaintenance" for cmd in commands), 1)
            self.assertTrue(all(cmd[7] in ("^TestMaintenance", "^$") for cmd in commands))
            self.assertTrue(all(cmd[-1] == "./internal/selfupdate" for cmd in commands))
        invalid = {**plan, "go_packages": ["./internal/app"]}
        self.assertEqual(runner.batch_command("af", invalid)[-1], "./...")

    def test_planner_import_failure_is_full(self):
        with patch.dict(runner.os.environ, {"CI_FULL": "false"}), \
                patch.object(runner.importlib.util, "module_from_spec", side_effect=ImportError):
            self.assertEqual(runner.load_plan()["go_packages"], ["./..."])


if __name__ == "__main__":
    unittest.main()
