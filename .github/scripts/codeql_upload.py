"""Publish candidate SARIF as data, using only GitHub-verified destinations."""

import base64
from datetime import datetime
import gzip
import io
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import time
from urllib.parse import quote
import zipfile

WORKFLOW = ".github/workflows/codeql.yml"
CI_WORKFLOW = ".github/workflows/ci.yml"
SOURCE_WORKFLOW = ".github/workflows/prepare-ci-source.yml"
CATEGORIES = {
    "actions": WORKFLOW + ":analyze/build-mode:none/language:actions",
    "go": WORKFLOW + ":analyze/build-mode:autobuild/language:go",
    "javascript-typescript": WORKFLOW + ":analyze/build-mode:none/language:javascript-typescript",
    "python": WORKFLOW + ":analyze/build-mode:none/language:python",
}
SHA = re.compile(r"[0-9a-f]{40}")


class StaleRun(Exception):
    pass


def api(route, payload=None, binary=False, missing_ok=False):
    command = ["gh", "api", "--hostname", "github.com", route]
    data = None
    if payload is not None:
        command += ["--method", "POST", "--input", "-"]
        data = json.dumps(payload).encode()
    result = subprocess.run(command, input=data, capture_output=True, check=False)
    if result.returncode:
        if missing_ok and b"HTTP 404" in result.stderr:
            raise StaleRun("Source ref no longer exists")
        # Never print response bodies, signed artifact URLs, or credentials.
        raise RuntimeError("GitHub API request failed")
    return result.stdout if binary else json.loads(result.stdout)


def pages(get, route, key=None):
    separator = "&" if "?" in route else "?"
    for page in range(1, 101):
        result = get(f"{route}{separator}per_page=100&page={page}")
        items = result[key] if key else result
        yield from items
        if len(items) < 100:
            return
    raise RuntimeError("Too many GitHub results")


def current_pull_requests(get, root, run, repository_id):
    """Resolve only current PR identities from authenticated GitHub metadata."""
    associated = run["pull_requests"]
    if not associated:
        associated = list(pages(get, f"{root}/commits/{run['head_sha']}/pulls"))
    if not associated:
        head = quote(run["head_repository"]["owner"]["login"] + ":" + run["head_branch"], safe="")
        associated = list(pages(get, f"{root}/pulls?state=open&head={head}"))
    candidates = []
    for number in sorted({int(p["number"]) for p in associated}):
        pr = get(f"{root}/pulls/{number}")
        if (pr["state"] == "open" and pr["head"]["sha"] == run["head_sha"] and
                pr["head"]["ref"] == run["head_branch"] and
                (pr["head"]["repo"] or {}).get("id") == run["head_repository"]["id"] and
                pr["base"]["repo"]["id"] == repository_id and pr["base"]["ref"] in {"main", "next"}):
            candidates.append(pr)
    return candidates


def destination(get, repository, repository_id, source, workflow=WORKFLOW):
    """Candidate metadata never selects the upload repository or destination."""
    root = f"repos/{repository}"
    run = get(f"{root}/actions/runs/{int(source['id'])}")
    if (run["id"] != source["id"] or run["run_attempt"] != source["run_attempt"]):
        raise StaleRun("Source workflow has been rerun")
    if (run["repository"]["id"] != repository_id or
            run["repository"]["full_name"] != repository or
            run["path"].split("@", 1)[0] != workflow or
            not SHA.fullmatch(run["head_sha"])):
        raise RuntimeError("Unexpected source workflow")
    if run["event"] == "pull_request":
        candidates = current_pull_requests(get, root, run, repository_id)
        if len(candidates) != 1:
            raise StaleRun("No unique current pull request for this run")
        pr = candidates[0]
        # Both run and PR base.sha snapshots can lag the authenticated branch.
        # Bind the selected merge to the live target, including on revalidation.
        base = get(f"{root}/git/ref/heads/{pr['base']['ref']}", missing_ok=True)
        base_sha = base["object"]["sha"]
        if (base["ref"] != "refs/heads/" + pr["base"]["ref"] or
                base["object"].get("type") != "commit" or
                not isinstance(base_sha, str) or not SHA.fullmatch(base_sha)):
            raise RuntimeError("Unexpected pull request target reference")
        ref = f"refs/pull/{pr['number']}/merge"
        merge = get(f"{root}/git/ref/pull/{pr['number']}/merge", missing_ok=True)
        sha = merge["object"]["sha"]
        if merge["ref"] != ref or sha != pr["merge_commit_sha"] or not SHA.fullmatch(sha):
            raise StaleRun("Pull request merge changed")
        commit = get(f"{root}/git/commits/{sha}")
        if [p["sha"] for p in commit["parents"]] != [base_sha, run["head_sha"]]:
            raise StaleRun("Pull request merge parents changed")
        if workflow == WORKFLOW:
            codeql_source_revision(get, root, run, repository, ref, commit["parents"])
    else:
        branch = run["head_branch"]
        if (run["head_repository"]["id"] != repository_id or
                not (run["event"] == "push" and branch in {"main", "next"} or
                     run["event"] == "merge_group" and branch.startswith(("gh-readonly-queue/main/", "gh-readonly-queue/next/")))):
            raise RuntimeError("Unexpected source event or branch")
        ref, sha = "refs/heads/" + branch, run["head_sha"]
        current = get(f"{root}/git/ref/heads/{quote(branch, safe='')}", missing_ok=True)
        if current["ref"] != ref or current["object"]["sha"] != sha:
            raise StaleRun("Source branch advanced")
    runs = pages(get, f"{root}/actions/workflows/{workflow.rsplit('/', 1)[-1]}/runs?head_sha={run['head_sha']}&event={run['event']}", "workflow_runs")
    for other in runs:
        if (other["id"] <= run["id"] or other["head_branch"] != run["head_branch"] or
                other["head_repository"]["id"] != run["head_repository"]["id"]):
            continue
        if run["event"] == "pull_request":
            other_prs = current_pull_requests(get, root, other, repository_id)
            if len(other_prs) != 1 or other_prs[0]["number"] != pr["number"]:
                continue
        raise StaleRun("A newer CodeQL run superseded this run")
    return run, {"sha": sha, "ref": ref}


def codeql_source_revision(get, root, run, repository, ref, parents):
    """Bind the PR base/head to GitHub's original reusable-workflow revision."""
    references = [entry for entry in run.get("referenced_workflows", [])
                  if SOURCE_WORKFLOW in entry.get("path", "")]
    if len(references) != 1:
        raise StaleRun("No unique CodeQL source workflow revision")
    source = references[0]
    sha = source.get("sha")
    if (not isinstance(sha, str) or not SHA.fullmatch(sha) or
            source.get("path") != f"{repository}/{SOURCE_WORKFLOW}@{sha}" or
            source.get("ref") != ref):
        raise StaleRun("Unexpected CodeQL source workflow revision")
    original = get(f"{root}/git/commits/{sha}", missing_ok=True)
    # Preparation permits a regenerated merge, but verifies its parents against
    # the original event. Unlike candidate context.json, this server-recorded
    # revision cannot be rewritten by the analysis job when the base advances.
    if [p["sha"] for p in original["parents"]] != [p["sha"] for p in parents]:
        raise StaleRun("CodeQL source merge parents changed")


def read_artifact(data, run, target, language):
    # Read fixed members in memory. Never extract or follow artifact paths.
    with zipfile.ZipFile(io.BytesIO(data)) as archive:
        if sorted(archive.namelist()) != ["context.json", "upload.sarif"]:
            raise RuntimeError("Unexpected SARIF artifact files")
        context = json.loads(archive.read("context.json"))
        expected = dict(target, run_id=run["id"], run_attempt=run["run_attempt"], language=language)
        if context != expected:
            raise StaleRun("SARIF does not describe the verified source revision")
        sarif = json.loads(archive.read("upload.sarif"))
    if sarif.get("version") != "2.1.0" or len(sarif.get("runs", [])) != 1:
        raise RuntimeError("Expected one SARIF analysis")
    analysis = sarif["runs"][0]
    if analysis["tool"]["driver"]["name"] != "CodeQL":
        raise RuntimeError("Expected CodeQL results")
    # These fields can affect attribution; candidate values have no authority.
    analysis["automationDetails"] = {"id": CATEGORIES[language] + "/"}
    analysis.pop("runAggregates", None)
    analysis.pop("versionControlProvenance", None)
    analysis["tool"]["driver"].pop("guid", None)
    return sarif


def execution_time(value):
    result = datetime.fromisoformat(value.replace("Z", "+00:00"))
    if result.tzinfo is None:
        raise RuntimeError("GitHub execution time has no timezone")
    return result


def successful_job_attempt(get, root, run, name, jobs_by_attempt):
    """Find a job's latest execution, including partial workflow reruns."""
    for attempt in range(run["run_attempt"], 0, -1):
        if attempt not in jobs_by_attempt:
            prefix = f"{root}/actions/runs/{run['id']}/attempts/{attempt}"
            info = get(prefix)
            if (info["id"], info["run_attempt"], info["head_sha"]) != (run["id"], attempt, run["head_sha"]):
                raise RuntimeError("CodeQL attempt does not match the source run")
            jobs_by_attempt[attempt] = (execution_time(info["run_started_at"]),
                                        list(pages(get, prefix + "/jobs", "jobs")))
        started_at, jobs = jobs_by_attempt[attempt]
        matches = [job for job in jobs
                   if job["name"] == name and job["run_attempt"] == attempt]
        if not matches:
            continue
        if len(matches) != 1:
            raise RuntimeError("Ambiguous CodeQL analysis job")
        job = matches[0]
        if job["run_id"] != run["id"] or job["head_sha"] != run["head_sha"]:
            raise RuntimeError("CodeQL job does not match the source run")
        if job["status"] == "completed" and job["conclusion"] == "skipped":
            continue
        # GitHub copies carried-forward successes into the newest attempt with
        # new job IDs and run_attempt values, but preserves execution times.
        if execution_time(job["started_at"]) < started_at:
            continue
        if job["status"] != "completed" or job["conclusion"] != "success":
            raise RuntimeError("Latest CodeQL language execution did not succeed")
        return attempt
    raise RuntimeError("No successful CodeQL language execution")


def analysis_attempt(get, root, run, language, jobs_by_attempt):
    return successful_job_attempt(get, root, run, f"CodeQL analysis ({language})", jobs_by_attempt)


def publish(get, repository, repository_id, source, sleep=time.sleep):
    run, target = destination(get, repository, repository_id, source)
    if run["status"] != "completed" or run["conclusion"] != "success":
        raise RuntimeError("CodeQL analysis did not succeed")
    root = f"repos/{repository}"
    artifacts = list(pages(get, f"{root}/actions/runs/{run['id']}/artifacts", "artifacts"))
    reports = []
    jobs_by_attempt = {}
    for language in CATEGORIES:
        attempt = analysis_attempt(get, root, run, language, jobs_by_attempt)
        if run["event"] == "pull_request":
            execution = get(f"{root}/actions/runs/{run['id']}/attempts/{attempt}")
            commit = get(f"{root}/git/commits/{target['sha']}")
            codeql_source_revision(get, root, execution, repository, target["ref"], commit["parents"])
        name = f"codeql-sarif-{run['id']}-{attempt}-{language}"
        matches = [a for a in artifacts if a["name"] == name and not a["expired"]]
        if len(matches) != 1:
            raise RuntimeError("Missing or duplicate SARIF artifact")
        data = get(f"{root}/actions/artifacts/{int(matches[0]['id'])}/zip", binary=True)
        reports.append(read_artifact(data, dict(run, run_attempt=attempt), target, language))
    # Recheck after downloads, before the first write. Explicit SHA/ref remain
    # immutable even if the branch moves after this check.
    if destination(get, repository, repository_id, source)[1] != target:
        raise StaleRun("Source changed while downloading results")
    for report in reports:
        payload = {"commit_sha": target["sha"], "ref": target["ref"],
                   "sarif": base64.b64encode(gzip.compress(json.dumps(report).encode())).decode(),
                   "tool_name": "CodeQL"}
        uploaded = get(f"{root}/code-scanning/sarifs", payload=payload)
        identifier = uploaded["id"]
        if not re.fullmatch(r"[A-Za-z0-9-]+", identifier):
            raise RuntimeError("Unexpected SARIF processing identifier")
        for _ in range(60):
            result = get(f"{root}/code-scanning/sarifs/{identifier}")
            if result["processing_status"] == "complete":
                break
            if result["processing_status"] != "pending":
                raise RuntimeError("CodeQL result processing failed")
            sleep(5)
        else:
            raise RuntimeError("CodeQL result processing timed out")
    print(f"Published CodeQL results for {target['sha']}")


def report(get, repository, repository_id, source, sleep=time.sleep):
    """Required statuses stay pending until all SARIF uploads are processed."""
    run, target = destination(get, repository, repository_id, source)

    def status(state):
        # Do not let a delayed completion overwrite a newer run or PR revision.
        current, current_target = destination(get, repository, repository_id, source)
        if current_target != target:
            raise StaleRun("Publication target changed")
        descriptions = {"pending": "Waiting for CodeQL analysis and publication",
                        "failure": "CodeQL analysis or publication failed",
                        "success": "CodeQL analysis published successfully"}
        for language in CATEGORIES:
            get(f"repos/{repository}/statuses/{target['sha']}", payload={
                "context": f"CodeQL ({language})", "state": state,
                "description": descriptions[state],
                "target_url": f"https://github.com/{repository}/actions/runs/{run['id']}",
            })

    status("pending")
    if run["status"] != "completed":
        return
    try:
        publish(get, repository, repository_id, source, sleep=sleep)
    except StaleRun:
        raise
    except Exception:
        status("failure")
        raise
    status("success")


def ci_source_revision(run, repository, target):
    """GitHub records the reusable workflow revision, not a candidate receipt."""
    # CI uses the local source workflow's default event-SHA checkout. The
    # test_codeql_source suite guards that contract; this metadata identifies
    # the same revision without trusting an artifact supplied by the candidate.
    references = [entry for entry in run.get("referenced_workflows", [])
                  if SOURCE_WORKFLOW in entry.get("path", "")]
    expected = {"path": f"{repository}/{SOURCE_WORKFLOW}@{target['sha']}",
                "ref": target["ref"], "sha": target["sha"]}
    if len(references) != 1 or any(references[0].get(key) != value for key, value in expected.items()):
        raise RuntimeError("CI source workflow does not match the current revision")


def report_ci(get, repository, repository_id, source):
    """Bind CI gates to the same merge revision as published CodeQL results."""
    run, target = destination(get, repository, repository_id, source, CI_WORKFLOW)
    if run["event"] != "pull_request":
        raise RuntimeError("CI bridge requires a pull request run")
    root = f"repos/{repository}"
    names = ("build", "lint", "test")

    def status(state):
        current, current_target = destination(get, repository, repository_id, source, CI_WORKFLOW)
        if current_target != target:
            raise StaleRun("CI publication target changed")
        for name in names:
            get(f"{root}/statuses/{target['sha']}", payload={
                "context": name, "state": state,
                "description": "CI results for the verified source revision",
                "target_url": f"https://github.com/{repository}/actions/runs/{run['id']}",
            })

    status("pending")
    if run["status"] != "completed":
        return
    try:
        ci_source_revision(run, repository, target)
        jobs_by_attempt = {}
        # A partial rerun may reuse source preparation and required jobs from
        # earlier attempts. Bind each actual execution to GitHub's source SHA.
        for name in ("source / prepare", *names):
            attempt = successful_job_attempt(get, root, run, name, jobs_by_attempt)
            execution = get(f"{root}/actions/runs/{run['id']}/attempts/{attempt}")
            ci_source_revision(execution, repository, target)
    except StaleRun:
        raise
    except Exception:
        status("failure")
        raise
    status("success")


def main():
    if sys.argv[1:] == ["record"]:
        language = os.environ["CODEQL_LANGUAGE"]
        if language not in CATEGORIES:
            raise RuntimeError("Unexpected CodeQL language")
        sha = subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip()
        context = {"sha": sha, "ref": os.environ["GITHUB_REF"], "language": language,
                   "run_id": int(os.environ["GITHUB_RUN_ID"]),
                   "run_attempt": int(os.environ["GITHUB_RUN_ATTEMPT"])}
        (Path(os.environ["SARIF_DIRECTORY"]) / "context.json").write_text(json.dumps(context))
    elif sys.argv[1:] in (["publish"], ["publish-ci"]) and os.environ["GITHUB_EVENT_NAME"] == "workflow_run":
        event = json.loads(Path(os.environ["GITHUB_EVENT_PATH"]).read_text())
        if event["repository"]["full_name"] != os.environ["GITHUB_REPOSITORY"]:
            raise RuntimeError("Unexpected event repository")
        publish_report = report_ci if sys.argv[1:] == ["publish-ci"] else report
        publish_report(api, os.environ["GITHUB_REPOSITORY"], int(os.environ["GITHUB_REPOSITORY_ID"]),
                       event["workflow_run"])
    else:
        raise RuntimeError("Unexpected uploader invocation")


if __name__ == "__main__":
    try:
        main()
    except StaleRun as error:
        print(f"Skipping stale CodeQL results: {error}")
    except Exception as error:
        print(f"CodeQL upload failed ({type(error).__name__})", file=sys.stderr)
        raise SystemExit(1)
