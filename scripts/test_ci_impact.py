"""Synthetic impact mapping tests; no network or real model execution."""
import importlib.util
from pathlib import Path
import unittest
from unittest.mock import patch
import subprocess
import tempfile

spec = importlib.util.spec_from_file_location("ci_impact", Path(__file__).with_name("ci-impact.py"))
impact = importlib.util.module_from_spec(spec)
spec.loader.exec_module(impact)


class CIImpactTests(unittest.TestCase):
    def setUp(self):
        self.rows = [{"ImportPath": "coordica/" + name, "Dir": str(impact.ROOT / name)}
                     for name in ("internal/agent", "internal/runner", "internal/nodeconsole",
                                  "cmd/coordica", "internal/store", "web",
                                  "internal/selfupdate", "cmd/coordica-updater")]
        self.rows[1]["TestImports"] = ["coordica/internal/agent"]
        self.rows[2]["XTestImports"] = ["coordica/internal/runner"]
        self.rows[3]["Imports"] = ["coordica/internal/nodeconsole", "coordica/web"]

    def test_transitive_reverse_dependency_and_test_imports(self):
        p = impact.plan(["internal/agent/native_windows.go"], self.rows)
        self.assertEqual(p["mode"], "scoped")
        self.assertEqual(p["go_packages"], ["./cmd/coordica", "./internal/agent",
                         "./internal/nodeconsole", "./internal/runner", "./internal/selfupdate"])
        self.assertFalse(p["frontend"])

    def test_test_only_selection_and_combined_web_scope(self):
        p = impact.plan(["internal/agent/native_windows_test.go"], self.rows)
        self.assertEqual(p["go_packages"], ["./internal/agent"])
        p = impact.plan(["internal/store/store_test.go"], self.rows)
        self.assertEqual(p["go_packages"], ["./internal/store"])
        p = impact.plan(["internal/agent/native_windows_test.go", "web/src/Example.tsx"], self.rows)
        self.assertTrue(p["frontend"])
        self.assertEqual(p["go_packages"], ["./cmd/coordica", "./internal/agent", "./internal/selfupdate", "./web"])
        self.assertTrue(p["python"])
        self.assertTrue(p["example"])


    def test_real_binaries_built_by_update_integration_tests(self):
        for changed in ("cmd/coordica/main.go", "web/src/App.tsx", "internal/runner/execute.go"):
            with self.subTest(path=changed):
                result = impact.plan([changed], self.rows)
                self.assertEqual(result["mode"], "scoped")
                self.assertIn("./internal/selfupdate", result["go_packages"])
        # Test-only edits do not change the command's production binary.
        result = impact.plan(["cmd/coordica/main_test.go"], self.rows)
        self.assertEqual(result["go_packages"], ["./cmd/coordica"])
        missing = [row for row in self.rows if row["ImportPath"] != "coordica/internal/selfupdate"]
        self.assertEqual(impact.plan(["cmd/coordica/main.go"], missing)["mode"], "full")

    def test_exact_git_diff_ancestry_rename_delete_and_checkout(self):
        # Git itself, not a mocked diff string; only the Go inventory is
        # synthetic. Both sides of a rename must be selected, and deletion of
        # the last package file cannot silently disappear from the inventory.
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory).resolve()
            def git(*args):
                return subprocess.run(["git", *args], cwd=root, check=True,
                                      stdout=subprocess.PIPE, stderr=subprocess.PIPE).stdout.decode().strip()
            git("init", "-q")
            git("config", "user.name", "Fixture")
            git("config", "user.email", "fixture@example.invalid")
            for name in ("internal/agent", "internal/runner"):
                (root / name).mkdir(parents=True)
            (root / "internal/agent/a.go").write_text("package agent", encoding="utf-8")
            (root / "internal/runner/b.go").write_text("package runner", encoding="utf-8")
            git("add", ".")
            git("commit", "-qm", "base")
            base = git("rev-parse", "HEAD")
            git("mv", "internal/agent/a.go", "internal/runner/a.go")
            git("commit", "-qm", "rename")
            rename = git("rev-parse", "HEAD")
            rows = [{"ImportPath": "coordica/" + name, "Dir": str(root / name)}
                    for name in ("internal/agent", "internal/runner", "internal/other")]
            original = impact.command
            def cmd(*args):
                if args[0] == "go":
                    return "\n".join(impact.json.dumps(row) for row in rows).encode()
                return original(*args)
            with patch.object(impact, "ROOT", root), patch.object(impact, "command", side_effect=cmd):
                # plan has a default root bound at definition time; use
                # current synthetic root to model a real checkout here.
                original_plan = impact.plan
                with patch.object(impact, "plan", side_effect=lambda paths,records: original_plan(paths, records, root)):
                    result = impact.from_git(base, rename)
                    self.assertEqual(result["go_packages"], ["./internal/agent", "./internal/runner"])
                    rows.pop(0)
                    self.assertEqual(impact.from_git(base, rename)["mode"], "full")
                    self.assertEqual(impact.from_git(rename, base)["mode"], "full")
                    git("checkout", "-q", "--detach", base)
                    (root / "new.txt").write_text("other branch", encoding="utf-8")
                    git("add", "new.txt")
                    git("commit", "-qm", "sibling")
                    sibling = git("rev-parse", "HEAD")
                    self.assertEqual(impact.from_git(rename, sibling)["mode"], "full")

    def test_windows_maintenance_recipe_scope_is_exact(self):
        # The production digest pins are intentionally immutable one-time
        # authorization, so later legitimate source changes must not make
        # this positive unit test fail. Exercise the verifier with synthetic
        # pinned bytes without changing any real production allowlist.
        recipe = sorted(impact.MAINTENANCE_RECIPE_SOURCE | impact.MAINTENANCE_RECIPE_DOC)
        planner = sorted(impact.MAINTENANCE_RECIPE_PLANNER)
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory).resolve()
            hashes = {}
            for name in impact.MAINTENANCE_RECIPE_SOURCE:
                p = root / name
                p.parent.mkdir(parents=True, exist_ok=True)
                p.write_bytes(("reviewed fixture: " + name).encode("utf-8"))
                hashes[name] = impact.hashlib.sha256(p.read_bytes()).hexdigest()
            rows = [{**row, "Dir": str(root / Path(row["Dir"]).relative_to(impact.ROOT))}
                    for row in self.rows]
            with patch.object(impact, "MAINTENANCE_RECIPE_HASHES", hashes):
                for paths in (recipe, recipe + planner):
                    result = impact.plan(paths, rows, root)
                    self.assertEqual(result["go_packages"], ["./internal/selfupdate"])
                    self.assertEqual(result["go_test_scope"], "maintenance_recipe")
                    self.assertFalse(result["frontend"])
                for paths in (recipe + ["internal/selfupdate/sign.go"],
                              recipe + ["internal/selfupdate/maintenance_live_windows.go"],
                              recipe + ["internal/app/access.go"],
                              recipe + planner[:1], planner, recipe[:-1]):
                    self.assertEqual(impact.plan(paths, rows, root)["mode"], "full")
                # Identical paths with different bytes must still select full CI.
                p = root / sorted(impact.MAINTENANCE_RECIPE_SOURCE)[0]
                p.write_bytes(b"unreviewed edit")
                self.assertFalse(impact.maintenance_recipe_only(recipe, root))
                self.assertEqual(impact.plan(recipe, rows, root)["mode"], "full")

    def test_shared_and_unknown_remain_full(self):
        for path in ("unknown.txt", "internal/deleted/new.go", "go.mod", ".github/workflows/ci.yml",
                     "scripts/ci-impact.py", "internal/domain/model.go", "internal/app/access.go",
                     "internal/process/process.go", "internal/selfupdate/signature.go",
                     "internal/agent/testdata/file.json", "web/src/api.generated.ts",
                     "examples/acceptance/test/greeting.test.mjs"):
            with self.subTest(path=path):
                self.assertEqual(impact.plan([path], self.rows)["go_packages"], ["./..."])

    def test_missing_or_invalid_inventory_or_diff(self):
        self.assertEqual(impact.plan([], self.rows)["mode"], "full")
        self.assertEqual(impact.plan(["internal/agent/native.go"], [])["mode"], "full")
        self.rows[0]["Incomplete"] = True
        self.assertEqual(impact.plan(["internal/agent/native.go"], self.rows)["mode"], "full")
        self.assertEqual(impact.from_git("missing", "missing")["mode"], "full")

    def test_json_stream(self):
        self.assertEqual(list(impact.parse_objects(' {"a":1}\n {"b":2}  ')), [{"a": 1}, {"b": 2}])


if __name__ == "__main__":
    unittest.main()
