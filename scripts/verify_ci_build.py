"""Record the identity of the native CI executable and smoke its CLI entry points."""

import argparse
import hashlib
import json
from pathlib import Path
import re
import subprocess
import sys

from release_binary import validate_binary


PLATFORMS = ("linux-amd64", "darwin-arm64", "windows-amd64")
HELP_FLAGS = {
    "serve": {"-data", "-listen", "-console-listen", "-codex-pilot-routing"},
    "pair": {"-center", "-data", "-name", "-tool-executable"},
    "runner": {"-data", "-console-listen"},
}


def check_build_info(info, commit, platform):
    if info.get("Path") != "coordica/cmd/coordica":
        raise ValueError("expected the Coordica CLI executable")
    os_name, architecture = platform.split("-")
    settings = {entry["Key"]: entry["Value"] for entry in info.get("Settings", [])}
    required = {
        "vcs": "git",
        "vcs.revision": commit,
        "vcs.modified": "false",
        "GOOS": os_name,
        "GOARCH": architecture,
    }
    for key, expected in required.items():
        observed = settings.get(key)
        if observed != expected:
            raise ValueError(f"build {key}: expected {expected}, found {observed or 'missing'}")


def output(command, expected_code=0):
    result = subprocess.run(command, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                            stderr=subprocess.STDOUT, encoding="utf-8", timeout=20)
    if result.returncode != expected_code:
        raise ValueError(f"{command[0]} {command[1]} exited {result.returncode}, expected {expected_code}")
    return result.stdout


def verify(binary, commit, platform):
    binary = binary.resolve()
    data = binary.read_bytes()
    validate_binary(data, platform, binary.name)
    info = json.loads(output(["go", "version", "-m", "-json", str(binary)]))
    check_build_info(info, commit, platform)

    version = output([str(binary), "version"]).strip()
    if not version or len(version.splitlines()) != 1:
        raise ValueError("expected one version line from the built CLI")
    for command, expected_flags in HELP_FLAGS.items():
        # flag.ContinueOnError reports help through the CLI's usual exit status.
        help_text = output([str(binary), command, "--help"], expected_code=1)
        flags = {line.split()[0] for line in help_text.splitlines() if line.lstrip().startswith("-")}
        if f"Usage of {command}:" not in help_text or not expected_flags <= flags:
            raise ValueError(f"{command} --help did not list the expected pilot flags")

    return {
        "commit": commit, "platform": platform, "binary": binary.name,
        "sha256": hashlib.sha256(data).hexdigest(), "go_version": info["GoVersion"],
        "cli_version": version, "cli_smoke": ["version", *(f"{cmd} --help" for cmd in HELP_FLAGS)],
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--commit", required=True)
    parser.add_argument("--platform", choices=PLATFORMS, required=True)
    args = parser.parse_args()
    if not re.fullmatch(r"[0-9a-f]{40}", args.commit):
        parser.error("--commit must be a full Git commit SHA")
    binary = Path("bin") / ("coordica.exe" if args.platform == "windows-amd64" else "coordica")
    try:
        print(json.dumps(verify(binary, args.commit, args.platform), sort_keys=True))
    except (KeyError, OSError, ValueError, subprocess.TimeoutExpired) as error:
        sys.exit(f"CI build verification failed: {error}")


if __name__ == "__main__":
    main()
