"""Exercise CI's complementary filters against the actual Go test runner."""
from collections import Counter
import importlib.util
import os
from pathlib import Path
import re
import shutil
import sys
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location("ci_batch_guard", Path(__file__).with_name("test-go.py"))
guard = importlib.util.module_from_spec(spec)
spec.loader.exec_module(guard)

FIXTURE = '''package fixture
import ("os"; "testing")
func record(name string) {
    f, err := os.OpenFile(os.Getenv("BATCH_RECORD"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
    if err != nil { panic(err) }; defer f.Close()
    if _, err = f.WriteString(name+"\\n"); err != nil { panic(err) }
}
func sample(t *testing.T) {
    record(t.Name())
    if os.Getenv("BATCH_FAILURE") == t.Name() { t.Fatal("intentional fixture failure") }
}
func TestAlpha(t *testing.T) { sample(t); t.Run("TestZulu", sample) }
func TestDelta(t *testing.T) { sample(t) }
func TestFable(t *testing.T) { sample(t) }
func TestGarden(t *testing.T) { sample(t) }
func TestMiddle(t *testing.T) { sample(t) }
func TestNovember(t *testing.T) { sample(t); t.Run("TestAlpha", sample) }
func TestQuartz(t *testing.T) { sample(t) }
func TestZulu(t *testing.T) { sample(t); t.Run("TestAlpha", sample) }
func Test_Extra(t *testing.T) { sample(t) }
func TestΩ(t *testing.T) { sample(t) }
func FuzzAlpha(f *testing.F) {
    f.Add("seed")
    f.Fuzz(func(t *testing.T, v string) { record(t.Name()) })
}
func Example() { record("Example"); // Output:
}
'''


class CIBatchTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.parent = Path(self.temp.name).resolve()
        self.module = self.parent / "fixture"
        self.module.mkdir()
        (self.module / "go.mod").write_text("module fixture\n\ngo 1.23\n")
        (self.module / "fixture_test.go").write_text(FIXTURE, encoding="utf-8")
        self.record = self.parent / "executed.txt"
        self.go = guard.REPO / ".tools/go/bin/go"
        if not self.go.exists():
            self.go = shutil.which("go")
        self.assertTrue(self.go, "Go is required to verify CI coverage")
        workflow = (guard.REPO / ".github/workflows/ci.yml").read_text()
        runner_spec = importlib.util.spec_from_file_location("ci_run_impact", guard.REPO / "scripts/ci-run-impact.py")
        runner = importlib.util.module_from_spec(runner_spec)
        runner_spec.loader.exec_module(runner)
        unix = re.findall(r"run: python scripts/ci-run-impact.py (af|gm|ns|other)$", workflow, re.MULTILINE)
        matrix = re.search(r"batch: \[([^\]]+)\]", workflow)
        self.assertIsNotNone(matrix, "Windows shard matrix is required")
        windows = [name.strip() for name in matrix.group(1).split(",")]
        self.assertEqual(unix, ["af", "gm", "ns", "other"])
        self.assertEqual(windows, ["ac", "de", "f", "gi", "jm", "np", "qs", "other"])
        self.assertEqual(set(unix + windows), set(runner.BATCHES))
        self.assertIn("CI_BATCH: ${{ matrix.batch }}", workflow)
        self.assertIn("run: python scripts/ci-run-impact.py $env:CI_BATCH", workflow)
        self.assertIn("needs: [windows_build, windows_go]", workflow)
        self.partitions = {}
        for platform, commands in (("unix", unix), ("windows", windows)):
            batches = []
            for name in commands:
                full_args = runner.batch_command(name, runner.FALLBACK)
                scoped_args = runner.batch_command(name, {"mode": "scoped", "frontend": False,
                                                            "go_packages": ["./internal/agent"]})
                self.assertEqual(full_args[:6], [sys.executable, str(guard.REPO / "scripts/test-go.py"),
                                                 "--", "-race", "-timeout=15m", "-count=1"])
                self.assertEqual(full_args[-1], "./...")
                self.assertEqual(scoped_args[:-1], full_args[:-1])
                self.assertEqual(scoped_args[-1], "./internal/agent")
                batches.append((full_args[6], full_args[7]))
            self.partitions[platform] = batches

    def batch(self, selection, failure=""):
        flag, pattern = selection
        with patch.dict(os.environ, BATCH_RECORD=str(self.record), BATCH_FAILURE=failure):
            code = guard.run([str(self.go), "-C", str(self.module), "test", "-race", "-count=1", "-timeout=30s",
                              flag, pattern, "./..."], self.parent, 120, 8 * guard.GIB, 4 * guard.GIB)
        self.assertEqual(list(self.parent.glob(guard.PREFIX + "*")), [])
        return code

    def test_union_runs_each_test_example_and_fuzz_seed_once(self):
        expected = ["TestAlpha", "TestAlpha/TestZulu", "TestDelta", "TestFable", "TestGarden",
                    "TestMiddle", "TestNovember", "TestNovember/TestAlpha", "TestQuartz",
                    "TestZulu", "TestZulu/TestAlpha", "Test_Extra", "TestΩ", "FuzzAlpha/seed#0", "Example"]
        for platform, batches in self.partitions.items():
            with self.subTest(platform=platform):
                self.record.unlink(missing_ok=True)
                for selection in batches:
                    self.assertEqual(self.batch(selection), 0)
                self.assertEqual(Counter(self.record.read_text(encoding="utf-8").splitlines()), Counter(expected))

    def test_failure_in_each_group_fails_its_batch(self):
        failures = {"unix": ("TestAlpha", "TestMiddle", "TestNovember", "TestZulu"),
                    "windows": ("TestAlpha", "TestDelta", "TestFable", "TestGarden",
                                "TestMiddle", "TestNovember", "TestQuartz", "TestZulu")}
        for platform, batches in self.partitions.items():
            self.assertEqual(len(batches), len(failures[platform]))
            for selection, failure in zip(batches, failures[platform]):
                with self.subTest(platform=platform, failure=failure):
                    self.assertEqual(self.batch(selection, failure), 1)


if __name__ == "__main__":
    unittest.main()
