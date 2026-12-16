"""Verify the download section of a single-platform GoReleaser snapshot cask."""

import hashlib
import json
import os
from pathlib import Path
import sys


def check_cask(dist, platform, repository):
    extension = {"linux": "tar.gz", "macos": "zip"}[platform]
    metadata = json.loads((dist / "metadata.json").read_text(encoding="utf-8"))
    tag, version = metadata["tag"], metadata["version"]
    if version != f"{tag}-next" or Path(version).name != version:
        raise ValueError("Unexpected snapshot version")

    # Match the pinned generator's complete download stanza without executing
    # Ruby. The URL uses the git tag for the directory and the cask version
    # for the archive name. Bind each pair to its enclosing OS and CPU.
    base = f"https://github.com/{repository}/releases/download/{tag}"
    expected = ['cask "openai" do', f'version "{version}"', f"on_{platform} do"]
    for cpu, arch in [("intel", "amd64"), ("arm", "arm64")]:
        suffix = f"_{platform}_{arch}.{extension}"
        with (dist / f"openai_{version}{suffix}").open("rb") as archive:
            digest = hashlib.file_digest(archive, "sha256").hexdigest()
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
    if any(line.startswith(("on_", "sha256 ", "url ", "version ")) for line in lines[len(expected):]):
        raise ValueError("Unexpected additional Homebrew download declaration")


if __name__ == "__main__":
    check_cask(Path("dist"), sys.argv[1], os.environ["GITHUB_REPOSITORY"])
