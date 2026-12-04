"""Regression coverage for build identity, independent of filename and version label."""

import unittest

from verify_ci_build import check_build_info


COMMIT = "a" * 40


def windows_info(**overrides):
    settings = {"GOOS": "windows", "GOARCH": "amd64", "vcs": "git",
                "vcs.revision": COMMIT, "vcs.modified": "false"}
    settings.update(overrides)
    return {
        "Path": "coordica/cmd/coordica",
        "Settings": [{"Key": k, "Value": v} for k, v in settings.items() if v is not None],
    }


class BuildInfoTests(unittest.TestCase):
    def test_accepts_expected_clean_commit_and_target(self):
        check_build_info(windows_info(), COMMIT, "windows-amd64")

    def test_rejects_stale_dirty_unstamped_or_wrong_target_binaries(self):
        for key, bad in (("vcs.revision", "b" * 40), ("vcs.modified", "true"),
                         ("vcs.revision", None), ("GOOS", "linux"), ("GOARCH", "arm64")):
            with self.subTest(key=key, bad=bad), self.assertRaisesRegex(ValueError, key):
                check_build_info(windows_info(**{key: bad}), COMMIT, "windows-amd64")

    def test_requires_the_coordica_entry_point(self):
        info = windows_info()
        info["Path"] = "coordica/cmd/contractgen"
        with self.assertRaisesRegex(ValueError, "Coordica CLI"):
            check_build_info(info, COMMIT, "windows-amd64")
