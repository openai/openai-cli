import hashlib
import json
from pathlib import Path
import tempfile
import unittest

from check_snapshot import check_snapshot


class SnapshotTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.dist = Path(temp.name)
        metadata = {"tag": "v1.2.3", "version": "v1.2.3-next"}
        (self.dist / "metadata.json").write_text(json.dumps(metadata))
        self.cask = self.dist / "homebrew/Casks/openai.rb"
        self.cask.parent.mkdir(parents=True)

    def snapshot(self, platform, extension, arches):
        self.manifest = self.dist / "openai_v1.2.3-next_checksums.txt"
        rows = ["0" * 64 + "  openai.sh"]
        pairs = {}
        for arch in arches:
            data = arch.encode()
            filename = f"openai_v1.2.3-next_{platform}_{arch}.{extension}"
            (self.dist / filename).write_bytes(data)
            digest = hashlib.sha256(data).hexdigest()
            rows.append(f"{digest}  {filename}")
            url = "https://github.com/openai/openai-cli/releases/download/v1.2.3/" + filename.replace(
                "v1.2.3-next", "#{version}")
            pairs[arch] = f'sha256 "{digest}"\n      url "{url}"'
        self.manifest.write_text("\n".join(rows) + "\n")
        return pairs

    def test_windows_archives(self):
        self.snapshot("windows", "zip", ["386", "amd64", "arm64"])
        check_snapshot(self.dist, "windows", "openai/openai-cli")
        renamed = self.manifest.rename(self.dist / "checksums.txt")
        with self.assertRaises(ValueError):
            check_snapshot(self.dist, "windows", "openai/openai-cli")
        renamed.rename(self.manifest)
        manifest = self.manifest.read_text()
        for invalid in [manifest + manifest, manifest.replace("windows", "macos"), manifest.splitlines()[0]]:
            self.manifest.write_text(invalid)
            with self.assertRaises(ValueError):
                check_snapshot(self.dist, "windows", "openai/openai-cli")
        self.manifest.write_text(manifest)
        archive = self.dist / "openai_v1.2.3-next_windows_386.zip"
        archive.write_bytes(b"changed")
        with self.assertRaises(ValueError):
            check_snapshot(self.dist, "windows", "openai/openai-cli")
        archive.unlink()
        with self.assertRaises(ValueError):
            check_snapshot(self.dist, "windows", "openai/openai-cli")
        (self.dist / "openai_v1.2.3-next_macos_386.zip").write_bytes(b"386")
        with self.assertRaises(ValueError):
            check_snapshot(self.dist, "windows", "openai/openai-cli")

    def test_linux_downloads(self):
        self.check_downloads("linux", "tar.gz", ["amd64", "arm64", "386", "armv6"])

    def test_macos_downloads(self):
        self.check_downloads("macos", "zip", ["amd64", "arm64"])

    def check_downloads(self, platform, extension, arches):
        pairs = self.snapshot(platform, extension, arches)
        intel, arm = pairs["amd64"], pairs["arm64"]
        template = f'''cask "openai" do
  version "v1.2.3-next"
  on_{platform} do
    on_intel do
      %s
    end
    on_arm do
      %s
    end
  end
  name "openai"
end
'''
        valid = template % (intel, arm)
        self.cask.write_text(valid)
        check_snapshot(self.dist, platform, "openai/openai-cli")
        for case, invalid in {
            "wrong name with correct suffix": valid.replace("openai_#{version}", "wrong", 1),
            "swapped pairs": template % (arm, intel),
            "wrong host": valid.replace("github.com", "mirror.invalid", 1),
            "wrong repository": valid.replace("/openai/openai-cli/", "/other/openai-cli/", 1),
            "wrong release": valid.replace("/v1.2.3/", "/v1.2.4/", 1),
            "wrong cask version": valid.replace('version "v1.2.3-next"', 'version "v1.2.4-next"'),
            "wrong platform": valid.replace(f"on_{platform}", "on_other"),
            "wrong digest": valid.replace(hashlib.sha256(b"arm64").hexdigest(), "0" * 64),
            "extra block": valid + valid,
            "extra url": valid.replace('name "openai"', 'url("https://mirror.invalid")'),
            "extra digest": valid.replace('name "openai"', 'sha256(:no_check)'),
            "extra version": valid.replace('name "openai"', 'version\t"v1.0.0"'),
        }.items():
            with self.subTest(platform=platform, case=case):
                self.cask.write_text(invalid)
                with self.assertRaises(ValueError):
                    check_snapshot(self.dist, platform, "openai/openai-cli")
