"""Verify release archives, checksums and Homebrew downloads for one CI job."""

import hashlib
import json
import os
from pathlib import Path
import re
import sys


def check_snapshot(dist, platform, repository):
    # Pin the public names independently of GoReleaser. A missing build or
    # two platforms naming their archives identically must fail in isolation.
    extension, arches = {
        "linux": ("tar.gz", ("386", "amd64", "armv6", "arm64")),
        "macos": ("zip", ("amd64", "arm64")),
        "windows": ("zip", ("386", "amd64", "arm64")),
    }[platform]
    metadata = json.loads((dist / "metadata.json").read_text(encoding="utf-8"))
    tag, version = metadata["tag"], metadata["version"]
    if version != f"{tag}-next" or Path(version).name != version:
        raise ValueError("Unexpected snapshot version")

    expected = {f"openai_{version}_{platform}_{arch}.{extension}" for arch in arches}
    actual = {p.name for p in dist.iterdir() if p.name.endswith((".tar.gz", ".zip"))}
    if actual != expected:
        raise ValueError(f"Missing archives {expected - actual}, unexpected archives {actual - expected}")
    digests = {}
    for name in expected:
        with (dist / name).open("rb") as archive:
            digests[name] = hashlib.file_digest(archive, "sha256").hexdigest()

    manifest = dist / f"openai_{version}_checksums.txt"
    if list(dist.glob("*checksums.txt")) != [manifest]:
        raise ValueError(f"Expected a single checksum file named {manifest.name}")
    entries = []
    for line in manifest.read_text(encoding="utf-8").splitlines():
        digest, name = line.split()
        if name.endswith((".tar.gz", ".zip")):
            entries.append((name, digest))
    if sorted(entries) != sorted(digests.items()):
        raise ValueError(f"Archive checksums do not match the {platform} snapshot")
    if platform != "windows":
        check_cask(dist, platform, repository, tag, version, extension, digests)


def check_cask(dist, platform, repository, tag, version, extension, digests):
    # Match the pinned generator's complete download stanza without executing
    # Ruby. The URL uses the git tag for the directory and the cask version
    # for the archive name. Bind each pair to its enclosing OS and CPU.
    base = f"https://github.com/{repository}/releases/download/{tag}"
    expected = ['cask "openai" do', f'version "{version}"', f"on_{platform} do"]
    for cpu, arch in [("intel", "amd64"), ("arm", "arm64")]:
        suffix = f"_{platform}_{arch}.{extension}"
        digest = digests[f"openai_{version}{suffix}"]
        expected.extend([
            f"on_{cpu} do",
            f'sha256 "{digest}"',
            f'url "{base}/openai_#{{version}}{suffix}"',
            "end",
        ])
    expected.append("end")

    cask = (dist / "homebrew/Casks/openai.rb").read_text(encoding="utf-8")
    lines = [line.strip() for line in cask.splitlines() if line.strip() and not line.lstrip().startswith("#")]
    for index, declaration in enumerate(expected):
        if index >= len(lines) or lines[index] != declaration:
            raise ValueError(f"Unexpected Homebrew {platform} download block, expected {declaration}")
    if any(re.match(r"(?:on_\w*|sha256|url|version)\b", line) for line in lines[len(expected):]):
        raise ValueError("Unexpected additional Homebrew download declaration")


if __name__ == "__main__":
    check_snapshot(Path("dist"), sys.argv[1], os.environ["GITHUB_REPOSITORY"])
