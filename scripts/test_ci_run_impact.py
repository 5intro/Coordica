import importlib.util
from pathlib import Path
import sys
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

    def test_planner_import_failure_is_full(self):
        with patch.dict(runner.os.environ, {"CI_FULL": "false"}), \
                patch.object(runner.importlib.util, "module_from_spec", side_effect=ImportError):
            self.assertEqual(runner.load_plan()["go_packages"], ["./..."])


if __name__ == "__main__":
    unittest.main()
