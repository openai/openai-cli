"""Exercise the trusted SDK producer and its export boundary without network access."""
import base64
import copy
import hashlib
import importlib.util
import io
import json
import os
from pathlib import Path
import tarfile
import tempfile
import unittest
from unittest.mock import Mock, patch
import urllib.request
import zipfile

SPEC = importlib.util.spec_from_file_location("sdk", Path(__file__).with_name("sdk_cross_link.py"))
sdk = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(sdk)


def source_archive(name="sdk/go.mod"):
    data = io.BytesIO()
    with tarfile.open(fileobj=data, mode="w:gz") as archive:
        module = f"module {sdk.MODULE}\n".encode()
        entry = tarfile.TarInfo(name)
        entry.size = len(module)
        archive.addfile(entry, io.BytesIO(module))
    return data.getvalue()


class ExportTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.directory = Path(temporary.name)
        self.out = self.directory / "go-sdk-artifact"
        repo = dict(id=sdk.REPOSITORY_ID, full_name=sdk.REPOSITORY, private=True)
        pr = dict(number=7, state="open", updated_at="now", user={"id": 51},
                  head=dict(repo=repo, sha="a" * 40, ref="other-team/feature"),
                  base=dict(repo=repo, ref="main"))
        self.event = dict(number=7, repository=repo, pull_request=pr)
        self.cli = Mock()
        self.cli.get.return_value = copy.deepcopy(pr)
        self.context = sdk.identity(self.event)
        self.root = f"repos/{sdk.GO_REPOSITORY}"
        self.repo = dict(id=sdk.GO_REPOSITORY_ID, full_name=sdk.GO_REPOSITORY, private=True)
        self.policy = dict(id=902, source_type="Repository", source=sdk.GO_REPOSITORY,
                           target="branch", enforcement="active",
                           conditions={"ref_name": {"include": ["refs/heads/cli-sdk-exports"], "exclude": []}},
                           rules=[{"type": k} for k in ("creation", "update", "deletion")])
        self.branch = dict(name="cli-sdk-exports", protected=True, commit={"sha": "b" * 40})
        self.path = f".github/cli-sdk-exports/7/{'a' * 40}.json"
        self.archive = source_archive()
        self.grant = dict(schema=1, cli_repository_id=repo["id"], cli_pr=7,
                          cli_head_sha="a" * 40, cli_author_id=51, sdk_pr=31,
                          sdk_repository_id=self.repo["id"], sdk_sha="c" * 40,
                          audience="all-cli-artifact-readers-and-untrusted-pr-code",
                          archive_sha256=hashlib.sha256(self.archive).hexdigest())
        self.record_error = None
        self.calls = []

    def get(self, route, binary=False):
        self.calls.append(route)
        if route == self.root:
            return self.repo
        if route == f"{self.root}/rulesets/902":
            return self.policy
        if route == f"{self.root}/branches/cli-sdk-exports":
            return self.branch
        if route == f"{self.root}/contents/{self.path}?ref={'b' * 40}":
            if self.record_error:
                raise self.record_error
            data = json.dumps(self.grant) if isinstance(self.grant, dict) else self.grant
            return dict(type="file", path=self.path, encoding="base64",
                        content=base64.encodebytes(data.encode()).decode())
        if route == f"{self.root}/tarball/{'c' * 40}" and binary:
            return self.archive
        raise AssertionError(f"Unexpected SDK request: {route}")

    def produce(self):
        self.calls.clear()
        return sdk.produce(self.event, self.cli, self, self.out, 123, 1, "902")

    def test_default_needs_no_sdk_credential_or_request(self):
        event_path = self.directory / "event.json"
        event_path.write_text(json.dumps(self.event), encoding="utf-8")
        output = self.directory / "output"
        env = dict(GITHUB_EVENT_NAME="pull_request_target", GITHUB_REF="refs/heads/main",
                   GITHUB_EVENT_PATH=str(event_path), GITHUB_OUTPUT=str(output),
                   RUNNER_TEMP=str(self.directory), GITHUB_RUN_ID="123", GITHUB_RUN_ATTEMPT="1",
                   GH_TOKEN="synthetic-cli")
        self.cli.get.side_effect = [{"artifacts": []}, self.cli.get.return_value]
        with patch.dict(os.environ, env, clear=True), patch("sys.argv", ["sdk", "produce"]), \
                patch.object(sdk, "GitHub", return_value=self.cli) as client:
            sdk.main()
        client.assert_called_once_with("synthetic-cli")
        self.assertIn("upload=true", output.read_text())
        self.assertEqual([p.name for p in self.out.iterdir()], ["manifest.json"])
        self.assertEqual(json.loads((self.out / "manifest.json").read_bytes())["mode"], "released")

    def test_unavailable_ruleset_or_branch_is_not_a_missing_grant(self):
        for suffix, status in [("/rulesets/902", 403), ("/rulesets/902", 404),
                               ("/branches/cli-sdk-exports", 404)]:
            with self.subTest(suffix=suffix, status=status):
                def unavailable(route, binary=False):
                    if route == self.root + suffix:
                        raise sdk.APIError(status)
                    return self.get(route, binary)

                api = Mock()
                api.get.side_effect = unavailable
                with self.assertRaises(sdk.APIError) as error:
                    sdk.produce(self.event, self.cli, api, self.out, 123, 1, "902")
                self.assertEqual(error.exception.status, status)
                api.get.assert_called_with(self.root + suffix)
                self.assertFalse(self.out.exists())

    def test_protection_must_restrict_creation_update_and_deletion(self):
        original = self.policy
        cases = [dict(original, id=1), dict(original, source="other/repo"), dict(original, target="tag"),
                 dict(original, enforcement="evaluate"),
                 dict(original, conditions={"ref_name": {"include": ["refs/heads/*"], "exclude": []}})]
        for rule in original["rules"]:
            cases.append(dict(original, rules=[r for r in original["rules"] if r != rule]))
        for policy in cases:
            with self.subTest(policy=policy):
                self.policy = policy
                with self.assertRaises(RuntimeError):
                    self.produce()
                self.assertEqual(self.calls, [self.root, f"{self.root}/rulesets/902"])

    def test_matching_or_hostile_branch_cannot_select_any_sdk_ref(self):
        self.record_error = sdk.APIError(404)
        for branch in ["other-team/feature", "main", "heads/x%2F..%2Fy?ref=trick", "d" * 40]:
            with self.subTest(branch=branch):
                self.out = self.directory / hashlib.sha256(branch.encode()).hexdigest()
                self.event["pull_request"]["head"]["ref"] = self.cli.get.return_value["head"]["ref"] = branch
                self.produce()
                self.assertFalse(any("/tarball/" in path for path in self.calls))
                self.assertEqual([f.name for f in self.out.iterdir()], ["manifest.json"])
                manifest = json.loads((self.out / "manifest.json").read_bytes())
                self.assertEqual(manifest["mode"], "released")
                self.assertNotIn("go_sha", manifest)

    def test_only_the_exact_authorized_export_reaches_a_consumer(self):
        name = self.produce()
        self.assertTrue(name.startswith("go-sdk-v2-"))
        self.assertEqual(self.calls[-1], f"{self.root}/tarball/{'c' * 40}")
        self.cli.get.assert_called_once_with(f"repos/{sdk.REPOSITORY}/pulls/7")
        payload = io.BytesIO()
        with zipfile.ZipFile(payload, "w") as artifact:
            for item in self.out.iterdir():
                artifact.write(item, item.name)
        manifest, source = sdk.unpack_artifact(payload.getvalue(), self.context, 123)
        self.assertEqual(manifest["go_sha"], self.grant["sdk_sha"])
        self.assertEqual(source, self.archive)
        sdk.extract_source(source, self.directory)
        self.assertEqual((self.directory / "go.mod").read_text(), f"module {sdk.MODULE}\n")

    def test_missing_mismatched_or_ambiguous_authority_rejected_before_fetch(self):
        valid = self.grant
        cases = [dict(valid, cli_repository_id=42), dict(valid, cli_pr=8),
                 dict(valid, cli_head_sha="f" * 40), dict(valid, cli_author_id=52),
                 dict(valid, sdk_pr=True), dict(valid, sdk_repository_id=42),
                 dict(valid, sdk_sha="refs/heads/other-team"), dict(valid, archive_sha256="x" * 64),
                 dict(valid, audience="sdk-readers-only"), dict(valid, schema=True),
                 dict(valid, additional_restrictions="no-redistribution"),
                 '{"audience":"private",' + json.dumps(valid)[1:]]
        cases.extend({k: v for k, v in valid.items() if k != omit} for omit in valid)
        for i, self.grant in enumerate(cases):
            with self.subTest(index=i):
                with self.assertRaises(RuntimeError):
                    self.produce()
                self.assertFalse(any("/tarball/" in path for path in self.calls))
                self.assertFalse(self.out.exists())

    def test_current_pr_and_protected_sdk_repository_required(self):
        pr = self.cli.get.return_value
        for obj, key, changed in [(pr, "state", "closed"), (pr, "number", 8), (pr["user"], "id", 52),
                                  (pr["head"], "sha", "f" * 40), (pr["head"]["repo"], "id", 42),
                                  (self.repo, "id", 42), (self.repo, "private", False),
                                  (self.branch, "name", "feature"), (self.branch, "protected", False)]:
            with self.subTest(key=key, value=changed):
                old, obj[key] = obj[key], changed
                with self.assertRaises(RuntimeError):
                    self.produce()
                self.assertFalse(any("/contents/" in p or "/tarball/" in p for p in self.calls))
                obj[key] = old

    def test_api_failures_never_produce_an_artifact(self):
        for status in (401, 403, 500):
            self.record_error = sdk.APIError(status)
            with self.assertRaises(sdk.APIError):
                self.produce()
            self.assertFalse(self.out.exists())

    def test_archive_substitution_never_writes_source(self):
        self.archive += b"changed"
        with self.assertRaisesRegex(RuntimeError, "authorized export"):
            self.produce()
        self.assertFalse(list(self.out.iterdir()))

    def test_unapproved_run_refuses_existing_output_directory(self):
        self.record_error = sdk.APIError(404)
        self.out.mkdir()
        (self.out / "sdk.tar.gz").write_bytes(self.archive)
        with self.assertRaises(FileExistsError):
            self.produce()
        self.assertFalse((self.out / "manifest.json").exists())

    def test_download_redirect_strips_credentials_and_rejects_downgrade(self):
        request = urllib.request.Request("https://api.github.com/", headers={"Authorization": "Bearer synthetic"})
        redirect = sdk.DownloadRedirect()
        for scheme in ["https", "http"]:
            args = (request, None, 302, "redirect", {}, f"{scheme}://storage.invalid/archive")
            if scheme == "https":
                self.assertFalse(redirect.redirect_request(*args).has_header("Authorization"))
            else:
                with self.assertRaises(RuntimeError):
                    redirect.redirect_request(*args)

    def test_consumer_still_rejects_traversal_in_an_export(self):
        with self.assertRaisesRegex(RuntimeError, "Unsafe"):
            sdk.extract_source(source_archive("sdk/../other"), self.directory)
