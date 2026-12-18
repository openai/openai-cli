#!/usr/bin/env python3
"""Capture every declared help path offline and report catalog/layout defects.

Generate the catalog with help-catalog-audit.go in a credential-free environment.
Check layout on compact help and declarations on full reference pages. Capture
the hidden completion protocol with a Bash probe instead of invoking it as help.
Usage: python3 scripts/audit-help.py CATALOG BINARY OUTPUT_DIRECTORY
"""
import concurrent.futures
import json
from pathlib import Path
import re
import subprocess
import sys
import tempfile

catalog_path, binary_path, output_path = map(Path, sys.argv[1:])
catalog = json.loads(catalog_path.read_text())
output_path.mkdir(parents=True, exist_ok=True)


# A placeholder can contain spaces inside quotes or commas within a word.
flag_label = re.compile(r"""(--?[^=,\s]+)(?:=(?:'[^']*'|"[^"]*"|\S*[^,\s]))?""")


def reference_names(text, sections):
    """Only count labels in reference rows, ignoring examples and prose."""
    flags, children = set(), set()
    section = ""
    for line in text.splitlines():
        if line and not line[0].isspace():
            section = line.removesuffix(":")
        elif section in {"FLAGS", "GLOBAL FLAGS"} and line.startswith(("  -", "    -")):
            # Only consecutive labels count. Prose can mention flags after commas.
            labels = line.lstrip()
            while match := flag_label.match(labels):
                flags.add(match[1])
                if not labels.startswith(", ", match.end()):
                    break
                labels = labels[match.end() + 1:].lstrip()
        elif section in sections and line.startswith("  ") and line[2:3].strip():
            children.add(line.split()[0])
    return flags, children


child_sections = {}
for record in catalog:
    if record["Path"] and record.get("Section"):
        child_sections.setdefault(tuple(record["Path"][:-1]), set()).add(record["Section"].upper())

with tempfile.TemporaryDirectory() as state:
    env = {"PATH": "/usr/bin:/bin", "HOME": state, "XDG_CONFIG_HOME": state,
           "XDG_CACHE_HOME": state, "OPENAI_CLI_NO_UPDATE_CHECK": "1",
           "OPENAI_BASE_URL": "http://127.0.0.1:1/v1", "NO_COLOR": "1",
           "LANG": "en_US.UTF-8", "TERM": "dumb"}

    def run(args, **extra_env):
        return subprocess.run(["openai", *args], executable=str(binary_path.resolve()),
                              env={**env, **extra_env}, stdin=subprocess.DEVNULL,
                              capture_output=True, timeout=20)

    def capture(item):
        index, record = item
        path = record["Path"]
        if path == ["__complete"]:
            # This hidden protocol expects shell state, not a help request.
            result = run(["__complete", "--", "files", "l"], COMPLETION_STYLE="bash")
        else:
            result = run([*path, "--help"])
        text = result.stdout.decode()
        (output_path / f"{index:04}.txt").write_text(text)
        issues = []
        if result.returncode or result.stderr:
            issues.append({"kind": "process", "code": result.returncode,
                           "stderr": result.stderr.decode()})
        for line_number, line in enumerate(text.splitlines(), 1):
            if "\t" in line or line.rstrip() != line:
                issues.append({"kind": "whitespace", "line": line_number, "text": line})
            if "\x1b" in line:
                issues.append({"kind": "escape", "line": line_number})
            if len(line) > 79:
                issues.append({"kind": "width", "line": line_number, "width": len(line), "text": line})
        if path == ["__complete"]:
            if "list" not in text.splitlines():
                issues.append({"kind": "completion", "expected": "list"})
        elif (path[:1] != ["help"] and path not in (["setup"], ["setup", "admin"])
              and not (record["Hidden"] and path and path[-1].startswith("__"))):
            # Compact pages intentionally omit flags. The setup and help guides
            # are authored prose. Hidden workers have no reference topic.
            reference = run(["help", "--all", *path])
            if reference.returncode or reference.stderr:
                issues.append({"kind": "reference_process", "code": reference.returncode,
                               "stderr": reference.stderr.decode()})
            else:
                sections = {"ACTIONS", "COMMAND GROUPS"} | child_sections.get(tuple(path), set())
                flags, children = reference_names(reference.stdout.decode(), sections)
                for flag in record["Flags"] or []:
                    for name in flag["Names"]:
                        prefix = "-" if len(name) == 1 else "--"
                        if prefix + name not in flags:
                            issues.append({"kind": "missing_flag", "name": name})
                for child in record["Children"] or []:
                    if child not in children:
                        issues.append({"kind": "missing_child", "name": child})
        return {"index": index, "path": record["Path"], "hidden": record["Hidden"],
                "bytes": len(result.stdout), "issues": issues}

    with concurrent.futures.ThreadPoolExecutor(max_workers=4) as pool:
        results = list(pool.map(capture, enumerate(catalog)))
    state_files = [str(p.relative_to(state)) for p in Path(state).rglob("*")]

(output_path / "audit.json").write_text(json.dumps({"results": results, "state_files": state_files}, indent=2) + "\n")
counts = {}
for item in results:
    for issue in item["issues"]:
        counts[issue["kind"]] = counts.get(issue["kind"], 0) + 1
print(json.dumps({"commands": len(results), "issue_counts": counts, "state_files": state_files}))
