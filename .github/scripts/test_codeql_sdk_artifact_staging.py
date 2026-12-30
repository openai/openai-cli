"""Exercise the workflow staging block with synthetic artifacts and no network."""
import copy
import hashlib
import importlib.util
import io
import json
import os
from pathlib import Path
import tempfile
import textwrap
import unittest
from unittest.mock import patch
import zipfile

ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location("fixture_sdk", Path(__file__).with_name("sdk_cross_link.py"))
sdk = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(sdk)


def archive(member, contents):
    output = io.BytesIO()
    with zipfile.ZipFile(output, "w") as artifact:
        artifact.writestr(member, contents)
    return output.getvalue()


class ArtifactStagingTest(unittest.TestCase):
    def setUp(self):
        repo = {"id": sdk.REPOSITORY_ID, "full_name": sdk.REPOSITORY, "private": True}
        self.event = {"number": 7, "repository": repo, "pull_request": {
            "head": {"repo": repo, "sha": "a" * 40, "ref": "synthetic"},
            "base": {"repo": repo, "ref": "main"}, "updated_at": "2026-01-01T00:00:00Z"}}
        context = sdk.identity(self.event)
        self.manifest = {"schema": 2, "context": context, "run_id": 200,
                         "run_attempt": 1, "go_repository": sdk.GO_REPOSITORY, "mode": "released"}
        self.run = {"event": "pull_request_target", "path": sdk.WORKFLOW,
                    "repository": repo, "head_repository": repo,
                    "head_branch": context["branch"], "head_sha": context["head_sha"],
                    "run_attempt": 1, "status": "completed", "conclusion": "success"}
        self.unrelated = dict(self.run, event="pull_request")
        self.attempt = copy.deepcopy(self.run)
        self.artifacts = [{"id": 1, "name": sdk.artifact_name(context), "expired": False,
                           "workflow_run": {"id": 100}},
                          {"id": 2, "name": sdk.artifact_name(context), "expired": False,
                           "workflow_run": {"id": 200}}]
        self.calls = []
        self.errors = {}
        self.trusted_payload = None

    def get(self, route, binary=False):
        route = route.removeprefix(f"repos/{sdk.REPOSITORY}/actions/")
        self.calls.append(route)
        if route in self.errors:
            raise sdk.APIError(self.errors[route])
        if route.startswith("artifacts?"):
            # Return newest first, as the service may; staging must sort by ID.
            return {"artifacts": list(reversed(self.artifacts))}
        if route == "runs/100":
            return self.unrelated
        if route == "runs/200":
            return self.run
        if route == "runs/200/attempts/1":
            return self.attempt
        if route == "artifacts/1/zip":
            return archive("unexpected.txt", "synthetic")
        if route == "artifacts/2/zip":
            self.downloaded_payload = self.trusted_payload or archive("manifest.json", json.dumps(self.manifest))
            return self.downloaded_payload
        raise AssertionError(f"Unexpected API request: {route}")

    def stage(self):
        self.calls.clear()
        workflow = ROOT / ".github/workflows/prepare-ci-source.yml"
        step = workflow.read_text().split(
            "      - name: Stage SDK snapshot without executing candidate code\n", 1)[1]
        shell = textwrap.dedent(step.split("        run: |\n", 1)[1].split("\n      - name:", 1)[0])
        code = shell.split("<<'PYTHON'\n", 1)[1].rsplit("\nPYTHON", 1)[0]
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            event_path = directory / "event.json"
            event_path.write_text(json.dumps(self.event))
            with patch.dict(os.environ, {"GITHUB_EVENT_PATH": str(event_path),
                                         "RUNNER_TEMP": temporary, "GH_TOKEN": "synthetic-unused"}), \
                    patch("importlib.util.spec_from_file_location", return_value=SPEC), \
                    patch("importlib.util.module_from_spec", return_value=sdk), \
                    patch.object(SPEC.loader, "exec_module"), \
                    patch.object(sdk.GitHub, "get", side_effect=self.get), \
                    patch("time.monotonic", side_effect=[0, 301]):
                try:
                    exec(compile(code, str(workflow), "exec"), {})
                except (RuntimeError, SystemExit) as error:
                    output = directory / "ci-sdk.zip"
                    self.staged_data = output.read_bytes() if output.exists() else None
                    return error, output.exists()
        raise AssertionError("Staging did not terminate")

    def assert_staged(self):
        error, staged = self.stage()
        self.assertIsInstance(error, SystemExit)
        self.assertEqual(error.code, 0)
        self.assertTrue(staged)
        self.assertLess(self.calls.index("runs/200"), self.calls.index("artifacts/2/zip"))
        self.assertEqual(self.staged_data, self.downloaded_payload)

    def test_unrelated_malformed_artifact_is_never_downloaded_including_retry(self):
        for _ in range(2):
            self.assert_staged()
        self.assertIn("runs/100", self.calls)
        self.assertNotIn("artifacts/1/zip", self.calls)

    def test_each_producer_identity_mismatch_is_skipped(self):
        mismatches = {"event": "push", "path": ".github/workflows/ci.yml",
                      "repository": {"id": 0}, "head_repository": {"id": 0},
                      "head_branch": "other", "head_sha": "b" * 40}
        for key, value in mismatches.items():
            with self.subTest(field=key):
                self.unrelated = dict(self.run, **{key: value})
                self.assert_staged()
                self.assertNotIn("artifacts/1/zip", self.calls)

    def test_legitimate_earlier_artifact_wins(self):
        self.artifacts[0]["id"], self.artifacts[1]["id"] = 3, 2
        self.assert_staged()
        self.assertNotIn("runs/100", self.calls)

    def test_expired_or_wrong_name_is_skipped_before_run_lookup(self):
        for field, value in [("expired", True), ("name", "other")]:
            with self.subTest(field=field):
                original = self.artifacts[0][field]
                self.artifacts[0][field] = value
                self.assert_staged()
                self.assertNotIn("runs/100", self.calls)
                self.artifacts[0][field] = original

    def test_deleted_run_or_artifact_is_skipped(self):
        for route in ["runs/100", "artifacts/1/zip"]:
            with self.subTest(route=route):
                self.unrelated = self.run
                self.errors = {route: 404}
                self.assert_staged()

    def test_other_api_errors_fail_closed(self):
        for route in ["runs/100", "artifacts/1/zip"]:
            with self.subTest(route=route):
                self.unrelated = self.run
                self.errors = {route: 403}
                error, staged = self.stage()
                self.assertIsInstance(error, sdk.APIError)
                self.assertEqual(error.status, 403)
                self.assertFalse(staged)

    def test_trusted_producer_corruption_fails_closed(self):
        self.trusted_payload = archive("unexpected.txt", "synthetic")
        error, staged = self.stage()
        self.assertEqual(str(error), "Unexpected Go source artifact files")
        self.assertFalse(staged)

    def test_manifest_identity_and_attempt_remain_required(self):
        original = copy.deepcopy(self.manifest)
        for change in [{"run_id": 100}, {"context": {}}, {"run_attempt": True},
                       {"run_attempt": 0}]:
            with self.subTest(change=change):
                self.manifest = dict(original, **change)
                error, staged = self.stage()
                self.assertIsInstance(error, RuntimeError)
                self.assertFalse(staged)

    def test_earlier_success_survives_later_failed_rerun(self):
        self.run.update(run_attempt=2, conclusion="failure")
        self.assert_staged()
        self.assertIn("runs/200/attempts/1", self.calls)

    def test_legacy_source_cannot_be_republished_as_ci_inputs(self):
        source = b"legacy SDK archive"
        for mode in ["linked", "released"]:
            with self.subTest(mode=mode):
                self.manifest.update(schema=1, mode=mode, go_sha="b" * 40,
                                     archive_sha256=hashlib.sha256(source).hexdigest())
                output = io.BytesIO()
                with zipfile.ZipFile(output, "w") as artifact:
                    artifact.writestr("manifest.json", json.dumps(self.manifest))
                    artifact.writestr("sdk.tar.gz", source)
                self.trusted_payload = output.getvalue()
                error, staged = self.stage()
                self.assertIsInstance(error, RuntimeError)
                self.assertFalse(staged)

    def test_linked_snapshot_bytes_and_checksum_are_preserved(self):
        # Staging validates the SDK archive's digest; extraction happens later.
        source = b"synthetic SDK archive bytes"
        self.manifest.update(mode="linked", go_sha="b" * 40,
                             archive_sha256=hashlib.sha256(source).hexdigest())
        for contents in [source, b"changed archive bytes"]:
            with self.subTest(valid=contents == source):
                output = io.BytesIO()
                with zipfile.ZipFile(output, "w") as artifact:
                    artifact.writestr("manifest.json", json.dumps(self.manifest))
                    artifact.writestr("sdk.tar.gz", contents)
                self.trusted_payload = output.getvalue()
                if contents == source:
                    self.assert_staged()
                else:
                    error, staged = self.stage()
                    self.assertEqual(str(error), "Go source archive checksum mismatch")
                    self.assertFalse(staged)

    def test_only_unrelated_artifacts_time_out_without_download(self):
        self.artifacts = self.artifacts[:1]
        error, staged = self.stage()
        self.assertEqual(str(error), "Timed out waiting for Prepare Go SDK")
        self.assertFalse(staged)
        self.assertNotIn("artifacts/1/zip", self.calls)

    def test_unsuccessful_or_mismatched_original_attempt_is_not_staged(self):
        for change in [{"conclusion": "failure"}, {"status": "in_progress"}, {"run_attempt": 2},
                       {"event": "push"}]:
            with self.subTest(change=change):
                self.attempt = dict(self.run, **change)
                error, staged = self.stage()
                self.assertEqual(str(error), "Timed out waiting for Prepare Go SDK")
                self.assertFalse(staged)


if __name__ == "__main__":
    unittest.main()
