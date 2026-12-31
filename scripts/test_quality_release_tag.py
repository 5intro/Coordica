import importlib.util
import subprocess
import tempfile
import unittest
from pathlib import Path

spec = importlib.util.spec_from_file_location("quality_checker", Path(__file__).with_name("check-quality.py"))
checker = importlib.util.module_from_spec(spec)
spec.loader.exec_module(checker)


class ReleaseTagQualityTests(unittest.TestCase):
    def test_tag_new_ref_uses_exact_parent_not_same_head(self):
        with tempfile.TemporaryDirectory() as temp:
            repo = Path(temp)
            def git(*args):
                return subprocess.check_output(["git", *args], cwd=repo, text=True).strip()
            git("init", "-q")
            for name in ("base", "release"):
                (repo / "file").write_text(name)
                git("add", "file")
                git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", name)
            head, parent = git("rev-parse", "HEAD"), git("rev-parse", "HEAD^1")
            env = {"CI": "true", "GITHUB_REF_TYPE": "tag", "GITHUB_SHA": head, "QUALITY_BASE": "0"*40}
            self.assertEqual(checker.resolve_base(repo, env), parent)
            with self.assertRaises(SystemExit):
                checker.resolve_base(repo, dict(env, GITHUB_SHA=parent))
