import hashlib
import json
from pathlib import Path
import tempfile
import unittest

from check_snapshot_cask import check_cask


class SnapshotCaskTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.dist = Path(temp.name)
        metadata = {"tag": "v1.2.3", "version": "v1.2.3-next"}
        (self.dist / "metadata.json").write_text(json.dumps(metadata))
        self.cask = self.dist / "homebrew/Casks/openai.rb"
        self.cask.parent.mkdir(parents=True)

    def test_downloads(self):
        for platform, extension in [("linux", "tar.gz"), ("macos", "zip")]:
            pairs = []
            for arch in ("amd64", "arm64"):
                data = arch.encode()
                filename = f"openai_v1.2.3-next_{platform}_{arch}.{extension}"
                (self.dist / filename).write_bytes(data)
                url = "https://github.com/openai/openai-cli/releases/download/v1.2.3/" + filename.replace(
                    "v1.2.3-next", "#{version}")
                pairs.append(f'sha256 "{hashlib.sha256(data).hexdigest()}"\n      url "{url}"')
            intel, arm = pairs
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
            check_cask(self.dist, platform, "openai/openai-cli")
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
            }.items():
                with self.subTest(platform=platform, case=case):
                    self.cask.write_text(invalid)
                    with self.assertRaises(ValueError):
                        check_cask(self.dist, platform, "openai/openai-cli")
