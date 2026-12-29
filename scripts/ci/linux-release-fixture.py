"""Offline GitHub responses and a synthetic pinned gh for test-install-linux-release."""

import hashlib
import io
import json
import os
from pathlib import Path
import re
import sys
import tarfile


# Executed by the installer with a clean environment, inside its private directory.
VERIFIER = b'''#!/usr/bin/python3 -I
import json, os, sys
from pathlib import Path

assert os.environ["HOME"] == os.getcwd()
assert not ({"GH_TOKEN", "GH_CONFIG_DIR", "OPENAI_API_KEY", "FIXTURE"} & os.environ.keys())
assert sys.argv[1:] == [
    "attestation", "verify", "/proc/self/fd/8", "--bundle", "bundles.jsonl",
    "--hostname", "github.com", "--repo", "openai/openai-cli", "--cert-identity",
    "https://github.com/openai/openai-cli/.github/workflows/publish-release.yml@refs/heads/main",
    "--source-ref", "refs/heads/main", "--deny-self-hosted-runners", "--format", "json",
]
bundle = json.loads(Path("bundles.jsonl").read_text())
assert Path("/proc/self/fd/8").read_bytes() == b"new package\\n"
if bundle["case"] == "invalid-signature":
    sys.exit("synthetic-private-verifier-error")
if bundle["case"] == "swap-path":
    Path("package").unlink()
    Path("package").write_bytes(b"other bytes")
if bundle["case"] == "modify-in-place":
    Path("package").write_bytes(b"bad package\\n")
print(json.dumps([{"verificationResult": bundle["result"]}]))
'''


def build(installer, work):
    # Replace only the eight reviewed pins in the test copy. Exercise the
    # installer's real download, archive validation and executable checks.
    script = installer.read_text()
    for arch in ("amd64", "arm64", "386", "armv6"):
        base = "gh_2.103.3_linux_" + arch
        path = work / (base + ".tar.gz")
        with tarfile.open(path, "w:gz") as archive:
            info = tarfile.TarInfo(base + "/bin/gh")
            info.size = len(VERIFIER)
            archive.addfile(info, io.BytesIO(VERIFIER))
        archive_hash = hashlib.sha256(path.read_bytes()).hexdigest()
        binary_hash = hashlib.sha256(VERIFIER).hexdigest()
        pattern = rf'"{arch}": \("[0-9a-f]{{64}}", "[0-9a-f]{{64}}"\)'
        script, count = re.subn(pattern, f'"{arch}": ("{archive_hash}", "{binary_hash}")', script)
        assert count == 1
    (work / "installer").write_text(script)


def api(route):
    case = os.environ["CASE"]
    work = Path(os.environ["FIXTURE"])
    tag = "v" + os.environ["EXPECTED_VERSION"]
    if case == "superseded" and (work / "latest-count").read_text().strip() == "1":
        tag = "v1.2.3"
    name = os.environ["NAME"].replace("1.2.3", tag[1:])
    digest = os.environ["DIGEST"]
    commit = "a" * 40
    source = "b" * 40 if case in ("republish", "wrong-record", "wrong-source") else commit
    repo = "openai/openai-cli"
    origin = "https://github.com/" + repo
    workflow = ".github/workflows/publish-release.yml"
    later = Path("bundles.jsonl").exists()
    waiting = not (work / "sleeps").stat().st_size

    if route == "releases/tags/" + tag:
        asset = dict(name=name, state="uploaded", id=456, size=(work / "package").stat().st_size,
                     digest="sha256:" + digest, updated_at="2026-01-01T00:00:00Z")
        release = dict(id=123, tag_name=tag, draft=False, prerelease=False,
                       published_at="2026-01-01T00:00:00Z", assets=[asset])
        if case == "unpublished":
            release["published_at"] = None
        if case == "bad-date":
            asset["updated_at"] = "invalid"
        if case == "deferred-asset" and waiting:
            release["assets"] = []
        if case == "duplicate-asset":
            release["assets"].append(asset)
        if case == "wrong-size":
            asset["size"] += 1
        if case == "wrong-digest":
            asset["digest"] = "sha256:" + "0" * 64
        if case == "draft":
            release["draft"] = True
        if later and case == "changed-release":
            release["id"] += 1
        if later and case == "changed-asset":
            asset["id"] += 1
        return release
    if route == "git/ref/tags/" + tag:
        if later and case == "changed-tag":
            commit = "c" * 40
        obj = dict(type="commit", sha=commit)
        if case == "annotated":
            obj = dict(type="tag", sha="d" * 40)
        return dict(ref="refs/tags/" + tag, object=obj)
    if case == "annotated" and route == "git/tags/" + "d" * 40:
        return dict(object=dict(type="commit", sha=commit))
    if route == "attestations/sha256:" + digest:
        if case == "missing" or (case == "delayed" and waiting):
            return dict(attestations=[])
        cert = dict(subjectAlternativeName=origin + "/" + workflow + "@refs/heads/main",
                    sourceRepositoryDigest=source, sourceRepositoryURI=origin,
                    sourceRepositoryRef="refs/heads/main", runnerEnvironment="github-hosted",
                    runInvocationURI=origin + "/actions/runs/321/attempts/2")
        if case == "wrong-signer":
            cert["subjectAlternativeName"] += "-other"
        if case == "self-hosted":
            cert["runnerEnvironment"] = "self-hosted"
        if case == "wrong-ref":
            cert["sourceRepositoryRef"] = "refs/heads/other"
        if case == "bad-uri":
            cert["runInvocationURI"] += "?other"
        subject = dict(name=name, digest=dict(sha256=digest))
        subjects = [subject]
        if case == "wrong-subject":
            subject["name"] += ".other"
        if case == "wrong-hash":
            subject["digest"]["sha256"] = "f" * 64
        if case not in ("no-record", "wrong-source"):
            record = f"{tag} {source}\n" if case == "wrong-record" else f"{tag} {commit}\n"
            subjects.append(dict(name="openai-release-source.txt",
                                 digest=dict(sha256=hashlib.sha256(record.encode()).hexdigest())))
        result = dict(statement=dict(predicateType="https://slsa.dev/provenance/v1", subject=subjects),
                      signature=dict(certificate=cert))
        return dict(attestations=[dict(bundle=dict(case=case, result=result))])
    if route == "actions/runs/321/attempts/2":
        run = dict(id=321, run_attempt=2, repository=dict(full_name=repo), event="workflow_dispatch",
                   head_branch="main", path=workflow, head_sha=source, status="completed", conclusion="success")
        if case == "pending" and waiting:
            run.update(status="in_progress", conclusion=None)
        if case == "annotated":
            run["path"] += "@main"
        overrides = {
            "wrong-run": ("id", 322), "wrong-attempt": ("run_attempt", 3),
            "wrong-repo": ("repository", dict(full_name="other/repo")), "wrong-event": ("event", "push"),
            "wrong-branch": ("head_branch", "next"), "wrong-workflow": ("path", "other.yml"),
            "wrong-sha": ("head_sha", "f" * 40), "failed": ("conclusion", "failure"),
        }
        if case in overrides:
            key, value = overrides[case]
            run[key] = value
        return run
    raise ValueError("Unexpected API request")


if sys.argv[1] == "build":
    build(Path(sys.argv[2]), Path(sys.argv[3]))
else:
    assert sys.argv[1] == "-q" and "--location" not in sys.argv
    assert sys.argv[sys.argv.index("--proto") + 1] == "=https"
    prefix = "https://api.github.com/repos/openai/openai-cli/"
    url = sys.argv[-1]
    assert url.startswith(prefix)
    if os.environ["CASE"] == "redirect-api":
        print("302", end="")
    elif os.environ["CASE"] == "malformed-api":
        print('{"id":1,"id":2}200', end="")
    else:
        print(json.dumps(api(url[len(prefix):])) + "200", end="")
