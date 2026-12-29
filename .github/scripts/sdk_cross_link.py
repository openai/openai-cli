"""Fetch approved Go exports in trusted CI; consume it in ordinary PR jobs.

The producer never extracts or executes either candidate. Only the consumer
runs Go, and it runs without the App credential or credential environment.
"""

import argparse
import base64
import hashlib
import io
import json
import os
from pathlib import Path, PurePosixPath
import re
import shutil
import subprocess
import tarfile
import tempfile
import urllib.error
import urllib.parse
import urllib.request
import zipfile


REPOSITORY = "openai/openai-cli-internal"
REPOSITORY_ID = 1253662577
GO_REPOSITORY = "openai/openai-go-internal"
GO_REPOSITORY_ID = 1253662992
EXPORT_BRANCH = "cli-sdk-exports"
EXPORT_AUDIENCE = "all-cli-artifact-readers-and-untrusted-pr-code"
MODULE = "github.com/openai/openai-go/v4"
WORKFLOW = ".github/workflows/sdk-cross-link.yml"
SHA = re.compile(r"[0-9a-f]{40}")


class APIError(RuntimeError):
    def __init__(self, status):
        self.status = status
        super().__init__(f"GitHub request failed (HTTP {status})")


class DownloadRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        if urllib.parse.urlsplit(newurl).scheme != "https":
            raise RuntimeError("Refusing a non-HTTPS download redirect")
        redirected = super().redirect_request(req, fp, code, msg, headers, newurl)
        # Archive downloads redirect to signed storage URLs. Never forward the
        # GitHub credential, or print the signed destination in diagnostics.
        redirected.remove_header("Authorization")
        return redirected


class GitHub:
    def __init__(self, token):
        if not token:
            raise RuntimeError("Missing GitHub token")
        self.token = token

    def get(self, route, binary=False):
        if not route.startswith("repos/"):
            raise RuntimeError("Unexpected GitHub API route")
        request = urllib.request.Request(
            "https://api.github.com/" + route,
            headers={"Authorization": "Bearer " + self.token,
                     "Accept": "application/vnd.github+json",
                     "X-GitHub-Api-Version": "2022-11-28"},
        )
        try:
            with urllib.request.build_opener(DownloadRedirect()).open(request, timeout=30) as response:
                data = response.read()
        except urllib.error.HTTPError as error:
            raise APIError(error.code) from None
        except (urllib.error.URLError, TimeoutError):
            raise RuntimeError("GitHub download failed or timed out") from None
        return data if binary else json.loads(data)


def identity(event):
    repo = event["repository"]
    pr = event["pull_request"]
    if (repo["id"] != REPOSITORY_ID or repo["full_name"] != REPOSITORY or
            not repo["private"] or pr["head"]["repo"]["id"] != REPOSITORY_ID or
            pr["base"]["repo"]["id"] != REPOSITORY_ID or pr["base"]["ref"] != "main"):
        raise RuntimeError("Cross-linking is limited to same-repository internal PRs into main")
    head = pr["head"]["sha"]
    if type(event["number"]) is not int or event["number"] < 1 or not SHA.fullmatch(head):
        raise RuntimeError("Invalid CLI PR or commit")
    return {"repository_id": REPOSITORY_ID, "pr": event["number"],
            "head_sha": head, "branch": pr["head"]["ref"],
            "updated_at": pr["updated_at"]}


def artifact_name(context):
    # Both pull_request and pull_request_target receive the same PR payload.
    # Reopening a PR produces a new identity; a rerun reuses the same snapshot.
    digest = hashlib.sha256(json.dumps(context, sort_keys=True).encode()).hexdigest()
    # Never select a snapshot from the former branch-based producer.
    return "go-sdk-v2-" + digest


def unique_fields(pairs):
    fields = dict(pairs)
    if len(fields) != len(pairs):
        raise RuntimeError("Duplicate Go export field")
    return fields


def approved_export(sdk, context, author_id, ruleset_id):
    """Read grants only from the private SDK owners' restricted branch."""
    if not re.fullmatch(r"[1-9][0-9]*", ruleset_id):
        raise RuntimeError("Invalid Go export ruleset ID")
    root = f"repos/{GO_REPOSITORY}"
    repo = sdk.get(root)
    if (repo["id"] != GO_REPOSITORY_ID or repo["full_name"] != GO_REPOSITORY or
            repo["private"] is not True):
        raise RuntimeError("Unexpected Go repository")
    # The branch's protected flag alone can mean just a required status
    # check. Require the SDK-owned ruleset provisioned for this purpose.
    policy = sdk.get(f"{root}/rulesets/{ruleset_id}")
    ref = f"refs/heads/{EXPORT_BRANCH}"
    if (policy["id"] != int(ruleset_id) or policy["source_type"] != "Repository" or
            policy["source"] != GO_REPOSITORY or policy["target"] != "branch" or
            policy["enforcement"] != "active" or
            policy["conditions"] != {"ref_name": {"include": [ref], "exclude": []}} or
            not {"creation", "update", "deletion"} <= {rule["type"] for rule in policy["rules"]}):
        raise RuntimeError("Expected SDK owner restrictions on Go exports")
    branch = sdk.get(f"{root}/branches/{EXPORT_BRANCH}")
    revision = branch["commit"]["sha"]
    if (branch["name"] != EXPORT_BRANCH or branch["protected"] is not True or
            not SHA.fullmatch(revision)):
        raise RuntimeError("Expected protected Go export branch")

    # Neither the approval location nor the archive ref uses the CLI branch.
    path = f".github/cli-sdk-exports/{context['pr']}/{context['head_sha']}.json"
    try:
        entry = sdk.get(f"{root}/contents/{path}?ref={revision}")
    except APIError as error:
        if error.status == 404:
            return None
        raise
    if entry["type"] != "file" or entry["path"] != path or entry["encoding"] != "base64":
        raise RuntimeError("Unexpected Go export record")
    raw = base64.b64decode("".join(entry["content"].split()), validate=True)
    grant = json.loads(raw, object_pairs_hook=unique_fields)
    expected = {"schema": 1, "cli_repository_id": REPOSITORY_ID, "cli_pr": context["pr"],
                "cli_head_sha": context["head_sha"], "cli_author_id": author_id,
                "sdk_repository_id": GO_REPOSITORY_ID, "audience": EXPORT_AUDIENCE}
    if (not isinstance(grant, dict) or set(grant) != expected.keys() | {"sdk_pr", "sdk_sha", "archive_sha256"} or
            any(type(grant[k]) is not type(v) or grant[k] != v for k, v in expected.items()) or
            type(grant["sdk_pr"]) is not int or grant["sdk_pr"] < 1 or
            not SHA.fullmatch(grant["sdk_sha"]) or not re.fullmatch(r"[0-9a-f]{64}", grant["archive_sha256"])):
        raise RuntimeError("Invalid Go export authorization")
    return grant


def produce(event, cli, sdk, destination, run_id, attempt, ruleset_id=""):
    context = identity(event)
    current = cli.get(f"repos/{REPOSITORY}/pulls/{context['pr']}")
    author_id = current["user"]["id"]
    if (current["state"] != "open" or current["number"] != context["pr"] or
            type(author_id) is not int or author_id < 1 or author_id != event["pull_request"]["user"]["id"] or
            current["head"]["sha"] != context["head_sha"] or current["head"]["ref"] != context["branch"] or
            current["head"]["repo"]["id"] != REPOSITORY_ID or
            current["base"]["repo"]["id"] != REPOSITORY_ID or current["base"]["ref"] != "main"):
        raise RuntimeError("PR changed before the Go source could be prepared")
    grant = approved_export(sdk, context, author_id, ruleset_id) if ruleset_id else None
    manifest = {"schema": 2, "context": context, "run_id": run_id, "run_attempt": attempt,
                "go_repository": GO_REPOSITORY, "mode": "released"}
    # A released-only run must never upload leftovers from an earlier attempt.
    destination.mkdir(parents=True, exist_ok=False)
    if grant is not None:
        sha = grant["sdk_sha"]
        archive = sdk.get(f"repos/{GO_REPOSITORY}/tarball/{sha}", binary=True)
        if hashlib.sha256(archive).hexdigest() != grant["archive_sha256"]:
            raise RuntimeError("Go archive differs from the authorized export")
        (destination / "sdk.tar.gz").write_bytes(archive)
        manifest.update(mode="linked", go_sha=sha, archive_sha256=grant["archive_sha256"])
    (destination / "manifest.json").write_text(json.dumps(manifest), encoding="utf-8")
    return artifact_name(context)


def trusted_run(run, context):
    # REST run metadata identifies the PR head, even though pull_request_target
    # executes the base workflow. Bind both that head and the artifact manifest.
    return (run["event"] == "pull_request_target" and run["path"] == WORKFLOW and
            run["repository"]["id"] == REPOSITORY_ID and
            run["head_repository"]["id"] == REPOSITORY_ID and
            run["head_branch"] == context["branch"] and run["head_sha"] == context["head_sha"])


def successful_attempt(api, context, run_id, attempt):
    if type(attempt) is not int or attempt < 1:
        raise RuntimeError("Invalid Go source workflow attempt")
    original = api.get(f"repos/{REPOSITORY}/actions/runs/{run_id}/attempts/{attempt}")
    return (trusted_run(original, context) and original["run_attempt"] == attempt and
            original["status"] == "completed" and original["conclusion"] == "success")


def existing_snapshot(api, context, run_id):
    # A rerun retains the run ID and immutable artifacts from earlier attempts.
    # Reuse that source instead of moving the Go revision or colliding on upload.
    result = api.get(f"repos/{REPOSITORY}/actions/runs/{run_id}/artifacts?per_page=100")
    for artifact in result["artifacts"]:
        if artifact["name"] == artifact_name(context) and not artifact["expired"]:
            data = api.get(f"repos/{REPOSITORY}/actions/artifacts/{artifact['id']}/zip", binary=True)
            manifest, _ = unpack_artifact(data, context, run_id)
            return successful_attempt(api, context, run_id, manifest["run_attempt"])
    return False


def unpack_artifact(data, context, run_id):
    with zipfile.ZipFile(io.BytesIO(data)) as artifact:
        names = artifact.namelist()
        if len(names) != len(set(names)) or set(names) not in (
                {"manifest.json"}, {"manifest.json", "sdk.tar.gz"}):
            raise RuntimeError("Unexpected Go source artifact files")
        manifest = json.loads(artifact.read("manifest.json"))
        # During rollout a PR can still receive a manifest from main's prior
        # producer. Only source-free release manifests are backwards compatible.
        legacy_release = manifest["schema"] == 1 and manifest["mode"] == "released"
        if ((manifest["schema"] != 2 and not legacy_release) or manifest["context"] != context or
                manifest["run_id"] != run_id or manifest["go_repository"] != GO_REPOSITORY):
            raise RuntimeError("Go source artifact does not match this PR event")
        if manifest["mode"] == "released" and names == ["manifest.json"]:
            return manifest, None
        if manifest["mode"] != "linked" or not SHA.fullmatch(manifest["go_sha"]):
            raise RuntimeError("Invalid Go source revision")
        archive = artifact.read("sdk.tar.gz")
        if hashlib.sha256(archive).hexdigest() != manifest["archive_sha256"]:
            raise RuntimeError("Go source archive checksum mismatch")
        return manifest, archive


def extract_source(data, destination):
    """Extract regular source files under a fresh directory on every platform."""
    with tarfile.open(fileobj=io.BytesIO(data), mode="r:gz") as archive:
        seen = set()
        root = None
        for member in archive:
            path = PurePosixPath(member.name)
            if (path.is_absolute() or ".." in path.parts or "\\" in member.name or
                    ":" in member.name or not path.parts or
                    not (member.isdir() or member.isfile())):
                raise RuntimeError("Unsafe Go source archive entry")
            if root is None:
                root = path.parts[0]
            if path.parts[0] != root:
                raise RuntimeError("Go source archive has multiple roots")
            relative = Path(*path.parts[1:])
            key = relative.as_posix().casefold()
            if key in seen:
                raise RuntimeError("Duplicate Go source archive entry")
            seen.add(key)
            target = destination / relative
            if member.isdir():
                target.mkdir(parents=True, exist_ok=True)
            else:
                target.parent.mkdir(parents=True, exist_ok=True)
                with archive.extractfile(member) as source, target.open("xb") as output:
                    shutil.copyfileobj(source, output)
    if not (destination / "go.mod").is_file():
        raise RuntimeError("Go source archive has no module")


def link_source(source, workspace):
    env = {key: value for key, value in os.environ.items() if key not in ("GH_TOKEN", "SDK_TOKEN")}
    module = subprocess.run(["go", "mod", "edit", "-json"], cwd=source, env=env,
                            check=True, capture_output=True, text=True)
    if json.loads(module.stdout)["Module"]["Path"] != MODULE:
        raise RuntimeError("Unexpected Go SDK module path")
    subprocess.run(["go", "mod", "edit", f"-replace={MODULE}={source}"],
                   cwd=workspace, env=env, check=True)
    subprocess.run(["go", "mod", "tidy"], cwd=workspace, env=env, check=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=["produce", "consume"])
    args = parser.parse_args()
    expected_event = "pull_request_target" if args.mode == "produce" else "pull_request"
    if os.environ["GITHUB_EVENT_NAME"] != expected_event:
        raise RuntimeError("Unexpected workflow event")
    event = json.loads(Path(os.environ["GITHUB_EVENT_PATH"]).read_text(encoding="utf-8"))
    context = identity(event)
    if args.mode == "produce":
        api = GitHub(os.environ.get("GH_TOKEN"))
        if os.environ["GITHUB_REF"] != "refs/heads/main":
            raise RuntimeError("Producer must run from main")
        run_id = int(os.environ["GITHUB_RUN_ID"])
        reused = existing_snapshot(api, context, run_id)
        ruleset_id = os.environ.get("SDK_EXPORT_RULESET_ID", "")
        name = artifact_name(context) if reused else produce(
            event, api, GitHub(os.environ.get("SDK_TOKEN")) if ruleset_id else None,
            Path(os.environ["RUNNER_TEMP"]) / "go-sdk-artifact",
            run_id, int(os.environ["GITHUB_RUN_ATTEMPT"]), ruleset_id)
        with open(os.environ["GITHUB_OUTPUT"], "a") as output:
            output.write(f"artifact-name={name}\n")
            output.write(f"upload={'false' if reused else 'true'}\n")
        return
    data = (Path(os.environ["RUNNER_TEMP"]) / "ci-inputs" / "ci-sdk.zip").read_bytes()
    with zipfile.ZipFile(io.BytesIO(data)) as artifact:
        run_id = json.loads(artifact.read("manifest.json"))["run_id"]
    manifest, archive = unpack_artifact(data, context, run_id)
    if archive is None:
        summary = "No approved Go SDK export; using the committed released dependency."
    else:
        source = Path(tempfile.mkdtemp(prefix="go-sdk-", dir=os.environ["RUNNER_TEMP"]))
        extract_source(archive, source)
        link_source(source, Path(os.environ["GITHUB_WORKSPACE"]))
        summary = f"Cross-linked Go SDK commit: {manifest['go_sha']}"
    print(summary)
    with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as output:
        output.write(summary + "\n")


if __name__ == "__main__":
    try:
        main()
    except Exception as error:
        # Do not include URLs, HTTP response bodies, or candidate-controlled
        # archive names in exception diagnostics.
        if type(error) in (RuntimeError, APIError):
            print(str(error), file=__import__("sys").stderr)
        else:
            print(f"Go SDK cross-link failed ({type(error).__name__})", file=__import__("sys").stderr)
        raise SystemExit(1)
