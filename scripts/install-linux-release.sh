#!/bin/bash -p
# Download a published OpenAI CLI package before requesting installation privileges.

linux_release_uptime() {
  local uptime _
  read -r uptime _ < /proc/uptime || return 1
  printf '%s\n' "${uptime%%.*}"
}

# Confirm the selected package is actually installed before the caller can enroll its helper.
linux_release_verified_version() (
  set -euo pipefail
  # Check only the files the caller will use. A changed manual does not affect enrollment.
  incompatible() { printf '%s\n' 'OpenAI CLI: Keeping the installed system package. Could not verify its automatic-update helper.' >&2; exit 1; }
  local format=$1 name=$2 package=$3 transaction=$4 current control canonical=''
  current=$(/bin/sh -eu -c "$transaction" sh "$name" '' "$format" check "$package") || exit 1
  [[ $current == current ]] || incompatible
  if [[ $format == deb ]]; then
    receipts=$(dpkg-query --control-show openai md5sums) || incompatible
    package_version=$(dpkg-query -W -f='${Version}' openai) || incompatible
    expected_version=$(dpkg-deb --field "$package" Version) || incompatible
    if dpkg --compare-versions "$package_version" eq "$expected_version"; then
      # APT can keep different same-version bytes. Check the three trusted files against the downloaded DEB.
      control=$(mktemp -d "$work/control.XXXXXXXX") || incompatible
      dpkg-deb --control "$package" "$control" || incompatible
      canonical=$control/md5sums
      [[ -f $canonical ]] || incompatible
    fi
    checksum=md5sum
  else
    receipts=$(rpm -q --queryformat '[%{FILEDIGESTS}  %{FILENAMES}\n]' openai) || incompatible
    package_version=$(rpm -q --queryformat '%{VERSION}' openai) || incompatible
    case $(rpm -q --queryformat '%{FILEDIGESTALGO}' openai) in
      8) checksum=sha256sum ;; 10) checksum=sha512sum ;; *) incompatible ;;
    esac
  fi
  receipt_hash='$2 == path && NF == 2 {hash=$1; n++} END {if (n != 1) exit 1; print hash}'
  for file in /usr/bin/openai /usr/share/openai-cli/install.sh /usr/share/openai-cli/enable-updates.sh; do
    [[ -n $(find "$file" -prune -type f -user 0 ! -perm -020 ! -perm -002 -size +0 -print) ]] || incompatible
    key=$file
    if [[ $format == deb ]]; then key=${file#/}; fi
    digest=$(awk -v path="$key" "$receipt_hash" <<< "$receipts") || incompatible
    if [[ -n $canonical ]]; then
      expected=$(awk -v path="$key" "$receipt_hash" "$canonical") || incompatible
      [[ $digest == "$expected" ]] || incompatible
    fi
    printf '%s  %s\n' "$digest" "$file" | "$checksum" --check --status || incompatible
  done
  cli=(env -i HOME="$HOME" PATH=/usr/bin:/bin OPENAI_CLI_ARCHIVE_INSTALL=1 /usr/bin/openai)
  version=$("${cli[@]}" --version) || incompatible
  release=${version#'openai version '}
  [[ $version == "openai version $release" && v$release =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || incompatible
  if [[ $format == deb ]]; then package_version=${package_version#*:}; fi
  [[ $package_version == "$release" || $format == deb && $package_version == "$release"-* ]] || incompatible
  [[ $("${cli[@]}" __openai_linux_package_starter "$release") == ready ]] || incompatible
  printf '%s\n' "$release"
)

# The launcher downloads this file alone. Use isolated system Python for GitHub
# JSON, and the updater's pinned GitHub CLI for the actual signature checks.
linux_release_provenance() {
  python3 -I -S - "$1" "$work" "$tag" "$name" "$digest" "$arch" "$request_timeout" <<'PY'
from datetime import datetime
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tarfile
import time

mode, directory, tag, name, digest, arch, timeout = sys.argv[1:]
deadline = time.monotonic() + int(timeout)
os.chdir(directory)
repo = "openai/openai-cli"
origin = "https://github.com/" + repo
workflow = ".github/workflows/publish-release.yml"
identity = origin + "/" + workflow + "@refs/heads/main"
version = "2.103.3"
pins = {
    "386": ("fe105cd3cb52cde68623778f67a438d95a0b66b9372f1c0b707c07a0f045f71d", "a9eab42ca10c0e8dacbe3bf85c889eb1f9e8b212305cb075eb37f9b40d56397f"),
    "amd64": ("4c806978ffce1cec70853302a56d70ac6da4f19bae7adca4e1a8ab00633dd91d", "b768184570b12536be4ac1528893f6340d1c6a7b40b56ad45bca9cd0e87ad34d"),
    "arm64": ("ee32df2323c8847f5fac6cb6b4b69ca75828e9329a8f22f677021f7b3306ce63", "a82a52e1bbe05bcd485f8cbbd5aa67e11a76fce6bdad394a2d179e1c24cfe367"),
    "armv6": ("57f56848b069cad21f4fa72f2cc38c2ac01f5f69f443159213a42183a73c89ea", "09eb91328a96d314b67041af4bc5da63ab1a3138fdfc3a6e6cdff6dc092ed928"),
}


def require(condition):
    if not condition:
        raise ValueError("Invalid release evidence")


def remaining():
    seconds = deadline - time.monotonic()
    require(seconds > 0)
    return seconds


def unique(pairs):
    result = dict(pairs)
    require(len(result) == len(pairs))
    return result


def get(route, missing_ok=False):
    # Metadata must come directly from the public GitHub API. Never follow
    # links supplied by release data or send a user's GitHub credentials.
    result = subprocess.run([
        "curl", "-q", "--silent", "--proto", "=https", "--max-time", str(remaining()),
        "--connect-timeout", "15", "--max-filesize", "4194304", "--write-out", "%{http_code}",
        "https://api.github.com/repos/" + repo + "/" + route,
    ], stdout=subprocess.PIPE, check=True)
    body, code = result.stdout[:-3], result.stdout[-3:]
    if missing_ok and code == b"404":
        raise SystemExit(75)
    require(code == b"200" and len(body) <= 4194304)
    return json.loads(body, object_pairs_hook=unique)


def positive(value):
    return type(value) is int and value > 0


def selection():
    release = get("releases/tags/" + tag)
    require(release["tag_name"] == tag and release["draft"] is False and
            release["prerelease"] is False and positive(release["id"]))
    datetime.strptime(release["published_at"], "%Y-%m-%dT%H:%M:%SZ")
    require(isinstance(release["assets"], list))
    matches = [asset for asset in release["assets"] if asset["name"] == name]
    if not matches and mode == "select":
        raise SystemExit(75)
    asset, = matches
    require(asset["state"] == "uploaded" and positive(asset["id"]) and positive(asset["size"]) and
            asset["digest"] == "sha256:" + digest)
    datetime.strptime(asset["updated_at"], "%Y-%m-%dT%H:%M:%SZ")
    ref = get("git/ref/tags/" + tag)
    require(ref["ref"] == "refs/tags/" + tag)
    obj = ref["object"]
    for _ in range(5):
        sha = obj["sha"]
        require(re.fullmatch("[0-9a-f]{40}", sha))
        if obj["type"] == "commit":
            return dict(release_id=release["id"], published=release["published_at"], tag=tag, commit=sha,
                        asset_id=asset["id"], name=name, size=asset["size"], updated=asset["updated_at"], digest=digest)
        require(obj["type"] == "tag")
        obj = get("git/tags/" + sha)["object"]
    raise ValueError("Unresolved release tag")


def sha256(path):
    h = hashlib.sha256()
    with open(path, "rb") as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            h.update(block)
    return h.hexdigest()


def verifier():
    archive_digest, binary_digest = pins[arch]
    base = "gh_" + version + "_linux_" + arch
    if not Path("gh").exists():
        subprocess.run([
            "curl", "-qfsSL", "--proto", "=https", "--proto-redir", "=https",
            "--connect-timeout", "15", "--max-time", str(remaining()), "--max-filesize", "67108864",
            "--output", "gh.tar.gz", "https://github.com/cli/cli/releases/download/v" + version + "/" + base + ".tar.gz",
        ], check=True, stderr=subprocess.DEVNULL)
        require(sha256("gh.tar.gz") == archive_digest)
        with tarfile.open("gh.tar.gz", "r:gz") as archive, open("gh", "xb") as output:
            entry = archive.getmember(base + "/bin/gh")
            require(entry.isfile())
            with archive.extractfile(entry) as binary:
                shutil.copyfileobj(binary, output)
    require(sha256("gh") == binary_digest)
    os.chmod("gh", 0o700)
    return "./gh"


def published(item, selected):
    result = item["verificationResult"]
    cert = result["signature"]["certificate"]
    source = cert["sourceRepositoryDigest"]
    if (cert["subjectAlternativeName"] != identity or not re.fullmatch("[0-9a-f]{40}", source) or
            cert["sourceRepositoryURI"] != origin or cert["sourceRepositoryRef"] != "refs/heads/main" or
            cert["runnerEnvironment"] != "github-hosted"):
        return False
    statement = result["statement"]
    subjects = statement["subject"]
    if statement["predicateType"] != "https://slsa.dev/provenance/v1" or not isinstance(subjects, list):
        return False

    def hashes(filename):
        return [s["digest"]["sha256"] for s in subjects if s["name"] == filename]

    if hashes(name) != [digest]:
        return False
    # A dispatch may use a newer main than the packaged tag. Only the reviewed
    # pre-transition release can omit the source record (release-inputs job
    # 156386563045). Never infer the packaged revision from a dispatch SHA.
    record = hashes("openai-release-source.txt")
    expected = hashlib.sha256((tag + " " + selected["commit"] + "\n").encode()).hexdigest()
    legacy = (tag == "v1.66.1" and selected["release_id"] == 490414358 and
              selected["commit"] == source == "2da68f91fdf2c82696ddd12b66fe58b7dab4210e" and
              cert["runInvocationURI"] == origin + "/actions/runs/50681071938/attempts/1")
    if record != [expected] and not (legacy and not record):
        return False
    match = re.fullmatch(re.escape(origin) + r"/actions/runs/([1-9][0-9]*)/attempts/([1-9][0-9]*)",
                         cert["runInvocationURI"])
    if not match:
        return False
    run_id, attempt = match.groups()
    run = get("actions/runs/" + run_id + "/attempts/" + attempt)
    if not (positive(run["id"]) and run["id"] == int(run_id) and positive(run["run_attempt"]) and
            run["run_attempt"] == int(attempt) and run["repository"]["full_name"] == repo and
            run["event"] == "workflow_dispatch" and run["head_branch"] == "main" and
            run["path"] in (workflow, workflow + "@main") and run["head_sha"] == source):
        return False
    if run["status"] in ("queued", "requested", "in_progress", "pending", "waiting") and run["conclusion"] is None:
        raise SystemExit(75)
    return run["status"] == "completed" and run["conclusion"] == "success"


def verify(selected):
    package = "/proc/self/fd/8"
    require(os.fstat(8).st_size == selected["size"])
    entries = get("attestations/sha256:" + digest, missing_ok=True)["attestations"]
    require(isinstance(entries, list) and len(entries) <= 30)
    if not entries:
        raise SystemExit(75)
    with open("bundles.jsonl", "w") as bundles:
        for entry in entries:
            require(isinstance(entry["bundle"], dict))
            print(json.dumps(entry["bundle"]), file=bundles)
    env = {k: os.environ[k] for k in ("HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy",
                                      "NO_PROXY", "no_proxy", "SSL_CERT_FILE", "SSL_CERT_DIR") if k in os.environ}
    env.update(HOME=directory, PATH="/usr/bin:/bin", GH_NO_UPDATE_NOTIFIER="1")
    output = subprocess.run([
        verifier(), "attestation", "verify", package, "--bundle", "bundles.jsonl", "--hostname", "github.com",
        "--repo", repo, "--cert-identity", identity, "--source-ref", "refs/heads/main",
        "--deny-self-hosted-runners", "--format", "json",
    ], pass_fds=(8,), env=env, check=True, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=remaining())
    results = json.loads(output.stdout, object_pairs_hook=unique)
    require(isinstance(results, list) and any(published(item, selected) for item in results))
    require(selection() == selected and sha256(package) == digest)


try:
    if mode == "select":
        Path("selection.json").write_text(json.dumps(selection()))
    else:
        verify(json.loads(Path("selection.json").read_text()))
except Exception:
    # API payloads and verifier diagnostics may contain sensitive URLs.
    sys.exit("OpenAI CLI: Could not verify the Linux package and its release provenance. Check GitHub access and retry.")
PY
}

install_linux_release() (
  set -euo pipefail
  caller_umask=$(umask)
  umask 077
  export LC_ALL=C

  fail() { printf 'OpenAI CLI: %s\n' "$1" >&2; exit 1; }
  github=https://github.com/openai/openai-cli
  [ "$(uname -s)" = Linux ] && [ "$EUID" -ne 0 ] || fail 'Run this installer as an ordinary Linux user.'
  command -v python3 >/dev/null || fail 'Python 3 is required to verify the Linux package. Install it or use a verified tarball.'
  if command -v apt >/dev/null && command -v dpkg >/dev/null; then
    format=deb
    machine=$(dpkg --print-architecture)
  elif command -v dnf >/dev/null && command -v rpm >/dev/null; then
    format=rpm
    machine=$(rpm --eval '%{_arch}')
  else
    fail 'Use the Linux tarball on a system without apt or dnf.'
  fi
  case "$format:$machine" in
    deb:amd64|rpm:x86_64) arch=amd64 ;;
    deb:arm64|rpm:aarch64) arch=arm64 ;;
    deb:i386|rpm:i386|rpm:i486|rpm:i586|rpm:i686) arch=386 ;;
    deb:armhf|rpm:armv6hl|rpm:armv7hl) arch=armv6 ;;
    *) fail 'No release package supports this system architecture.' ;;
  esac

  transfer=(--fail --location --proto '=https' --proto-redir '=https' --connect-timeout 15)
  deadline=$(linux_release_uptime) || fail 'Could not read the system clock.'
  deadline=$((deadline + 1800))
  remaining() {
    now=$(linux_release_uptime) || fail 'Could not read the system clock.'
    left=$((deadline - now))
    (( left > 0 )) || fail 'The 30-minute wait for release availability expired. Retry later.'
    # Curl resets --max-time per attempt. Reserve its short retry window inside the availability budget.
    retry_window=$((left > 30 ? 15 : left / 2))
    request_timeout=$((left - retry_window))
    if (( retry_window > 0 )); then
      retries=(--retry 2 --retry-max-time "$retry_window")
    else
      retries=(--retry 0)
    fi
  }
  # The protected publisher stamps its immutable tag here. A source checkout
  # discovers the stable tag through the same public Releases page as a browser.
  tag=''
  pinned=$tag
  stable='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
  select_latest() {
    local result next
    remaining
    result=$(curl -q "${transfer[@]}" "${retries[@]}" --max-time "$request_timeout" --silent --head --output /dev/null \
      --write-out '%{http_code} %{url_effective}' "$github/releases/latest") || fail 'Could not find the public stable release.'
    next=${result#"200 $github/releases/tag/"}
    [[ $result == "200 $github/releases/tag/$next" && $next =~ $stable ]] || fail 'Expected an official stable OpenAI CLI release tag.'
    if [[ -n $tag && $tag != "$next" ]]; then
      printf '%s\n' "$tag" "$next" | sort -V -C || fail 'The public stable version moved backward. Stopped before installation.'
      printf 'A newer release is available. Checking %s...\n' "$next" >&2
    fi
    tag=$next
  }
  if [[ -z $pinned ]]; then
    printf 'Finding the latest stable OpenAI CLI release...\n' >&2
    select_latest
  else
    [[ $tag =~ $stable ]] || fail 'Expected an official stable OpenAI CLI release tag.'
  fi
  work=$(mktemp -d /tmp/openai-package.XXXXXXXX)
  wait_pid=''
  cleanup() {
    if [[ -n $wait_pid ]]; then
      kill "$wait_pid" 2>/dev/null || :
      wait "$wait_pid" 2>/dev/null || :
    fi
    rm -rf -- "$work"
  }
  trap cleanup EXIT
  trap 'exit 1' HUP INT TERM

  # Return to the outer loop only when Latest advances. Every other error stops the installer.
  download() {
    local asset=$1 output=$2 display=$3 selected=$tag code rc started probe=false notice_at=1800
    local -a options
    while :; do
      remaining
      if [[ $probe == true ]]; then
        options=(--max-time "$request_timeout" --silent --head --output /dev/null)
      elif [[ $display == --progress-bar ]]; then
        # A healthy package can take longer than the availability wait on a slow connection.
        started=$now
        options=(--progress-bar --output "$output")
      else
        options=(--max-time "$request_timeout" --silent --output "$output")
      fi
      rc=0
      code=$(curl -q "${transfer[@]}" "${retries[@]}" "${options[@]}" \
        --write-out '%{http_code}' "$github/releases/download/$tag/$asset") || rc=$?
      if [[ $rc == 0 && $code == 200 ]]; then
        if [[ $probe == true ]]; then probe=false; continue; fi
        if [[ $display == --progress-bar ]]; then
          now=$(linux_release_uptime) || fail 'Could not read the system clock.'
          deadline=$((deadline + now - started))
        fi
        return 0
      fi
      [[ -z $pinned && $rc == 22 && $code == 404 ]] || fail "Could not download $asset."
      remaining
      # Bash can defer an interrupt during foreground sleep. Its wait builtin handles signals immediately.
      sleep "$((left < 15 ? left : 15))" &
      wait_pid=$!
      if (( left <= notice_at )); then
        printf 'Waiting for %s from %s. Up to %d seconds remain. Press Ctrl-C to cancel.\n' "$asset" "$tag" "$left" >&2
        notice_at=$((left - 60))
      fi
      wait "$wait_pid" || fail 'Interrupted while waiting for the release.'
      wait_pid=''
      select_latest
      [[ $tag == "$selected" ]] || return 1
      # Poll without a progress bar until the package exists, then download it normally.
      if [[ $display == --progress-bar ]]; then probe=true; fi
    done
  }
  # The publisher uploads packages before its attestation job finishes.
  # Back off within the existing availability budget, including on a stamped install.
  provenance() {
    local rc delay=15
    while :; do
      remaining
      rc=0
      linux_release_provenance "$1" || rc=$?
      case "$rc" in
        0) return 0 ;;
        75) ;;
        *) exit 1 ;;
      esac
      remaining
      printf 'Waiting for verified publication of %s. Press Ctrl-C to cancel.\n' "$tag" >&2
      sleep "$((left < delay ? left : delay))" &
      wait_pid=$!
      wait "$wait_pid" || fail 'Interrupted while waiting for publication.'
      wait_pid=''
      if (( delay < 120 )); then delay=$((delay * 2)); fi
      if [[ -z $pinned ]]; then
        select_latest
        [[ $tag == "$selected" ]] || return 1
      fi
    done
  }
  # The unprivileged check and protected transaction use the same package database rules.
  # Only the opened package stream crosses into the administrator's staging directory.
  IFS= read -r -d '' transaction <<'TRANSACTION' || :
    if [ "$4" = install ]; then
      PATH=/usr/sbin:/usr/bin:/sbin:/bin; export PATH
      manager_umask=$(umask)
      umask 077
      stage=$(mktemp -d /tmp/openai-system-package.XXXXXXXX)
      trap 'rm -rf -- "$stage"' EXIT
      trap 'exit 1' HUP INT TERM
      package="$stage/$1"
      cat > "$package"
      if ! printf "%s  %s\n" "$2" "$package" | sha256sum --check --status; then
        printf "%s\n" "OpenAI CLI: the staged package failed its SHA-256 check." >&2
        exit 1
      fi
      chmod 0755 "$stage"
      chmod 0644 "$package"
      if [ "$3" = rpm ] && command -v flock >/dev/null 2>&1; then
        # Serialize cooperating installers. Strict DNF transactions still protect against other managers.
        # Keep the directory across calls so all waiters use the same inode until reboot.
        lockdir=/run/openai-cli-package-install
        if { mkdir -m 0700 "$lockdir" 2>/dev/null || [ -d "$lockdir" ]; } &&
          [ ! -L "$lockdir" ] && [ "$(stat -c %u:%a -- "$lockdir")" = 0:700 ]; then
          exec 9< "$lockdir"
          flock --exclusive 9
        fi
      fi
      umask "$manager_umask"
    else
      package=$5
    fi

    # Only the waiting parent keeps the lock. Package hooks cannot keep it alive.
    (
      exec 9>&-
      already_installed() {
        if [ "$4" = check ]; then printf "%s\n" current; exit 0; fi
        exit 76
      }
      fail() { printf 'OpenAI CLI: %s\n' "$1" >&2; exit 1; }
      if [ "$3" = rpm ]; then
        # The public release version and the verified header must agree before constructing a DNF request.
        expected=${1#openai_}
        expected=${expected%%_*}
        metadata=$(rpm -qp --queryformat '%{NAME}|%{EPOCHNUM}|%{VERSION}|%{RELEASE}|%{ARCH}|%{SHA256HEADER}' "$package")
        IFS='|' read -r name epoch version release architecture header <<RPM
$metadata
RPM
        [ "$metadata" = "$name|$epoch|$version|$release|$architecture|$header" ] &&
          [ "$name" = openai ] && [ "$version" = "$expected" ] || fail 'Unexpected RPM release identity.'
        case "$epoch" in ''|*[!0-9]*) fail 'Invalid RPM epoch.' ;; esac
        case "$release" in ''|*[!A-Za-z0-9._+~^]*) fail 'Invalid RPM release.' ;; esac
        case "$architecture" in ''|*[!A-Za-z0-9_]*) fail 'Invalid RPM architecture.' ;; esac
        case "$header" in ''|*[!0-9a-f]*) fail 'Invalid RPM header digest.' ;; esac
        [ "${#header}" -eq 64 ] || fail 'Invalid RPM header digest.'
        evr=$version-$release
        [ "$epoch" = 0 ] || evr=$epoch:$evr
      fi

      rpm_state() {
        # rpm.vercmp compares each EVR component, including on RPM before 4.16.
        # Use only the RPM database. A restrictive DNF policy can hide its metadata from the caller.
        installed=$(rpm -qa --queryformat '%{EPOCHNUM} %{VERSION} %{RELEASE} %{SHA256HEADER}\n' openai) || return 1
        if [ -z "$installed" ]; then printf 'absent\n'; return; fi
        OPENAI_INSTALLED_RPMS="$installed" OPENAI_WANTED_RPM="$epoch $version $release $header" rpm --eval '%{lua:
          local function fields(line) return assert(line:match("^(%d+) (%S+) (%S+) (%S+)$")) end
          local e, v, r, h = fields(os.getenv("OPENAI_WANTED_RPM"))
          local state = "older"
          for line in os.getenv("OPENAI_INSTALLED_RPMS"):gmatch("[^\n]+") do
            local ie, iv, ir, ih = fields(line)
            local order = rpm.vercmp(ie, e)
            if order == 0 then order = rpm.vercmp(iv, v) end
            if order == 0 then order = rpm.vercmp(ir, r) end
            if order > 0 then print("newer"); return end
            if order == 0 then state = ih == h and "equal" or "different" end
          end
          print(state)
        }'
      }
      deb_state() {
        query_status=0
        receipt=$(dpkg-query -W -f='${db:Status-Status} ${Version}' openai 2>/dev/null) || query_status=$?
        case "$query_status:$receipt" in
          1:*|0:not-installed\ *|0:config-files\ *) return 1 ;;
          0:installed\ *)
            version=$(dpkg-deb --field "$package" Version) || fail 'Could not read the verified Debian package version.'
            dpkg --compare-versions "${receipt#* }" ge "$version" ;;
          0:unpacked\ *|0:half-installed\ *|0:half-configured\ *|0:triggers-awaited\ *|0:triggers-pending\ *) return 1 ;;
          0:*) fail 'Could not determine the installed Debian package state.' ;;
          *) fail 'Could not read the package database.' ;;
        esac
      }
      if [ "$3" = deb ]; then
        if deb_state; then already_installed "$@"; else [ "$?" -eq 1 ] || exit 1; fi
      else
        state=$(rpm_state)
        case "$state" in
          newer|equal) already_installed "$@" ;;
          older|absent) ;;
          different) fail 'Keeping the installed system package. Its RPM header differs from the verified release.' ;;
          *) fail 'Could not compare installed RPM versions.' ;;
        esac
      fi
      [ "$4" = install ] || exit 0
      rc=0
      if [ "$3" = deb ]; then
        apt install --yes --no-remove --no-allow-downgrades "$package" || rc=$?
        # Only an independently installed newer version can satisfy a rejected downgrade.
        # An error after APT installed this version must keep its native status.
        if [ "$rc" -ne 0 ] && deb_state && dpkg --compare-versions "${receipt#* }" gt "$version"; then exit 76; fi
        exit "$rc"
      fi

      # Use a fixed relative path in the DNF command stream and stored transaction.
      # The outer trap removes this private directory and its link to the verified RPM.
      plan=$(mktemp -d "$stage/transaction.XXXXXXXX")
      mkdir -m 0700 "$plan/packages"
      ln -- "$package" "$plan/packages/verified.rpm"
      cd "$plan"
      dnf_version=$(dnf --version)
      case "$dnf_version" in
        'dnf5 version '*)
          if [ "$state" = older ]; then
            dnf --assumeyes upgrade ./packages/verified.rpm || rc=$?
          else
            # Replay an Install action so DNF rejects a concurrent downgrade.
            # Resolve dependencies against the current repository and signature policies.
            printf '{"version":"1.0","rpms":[{"nevra":"%s","action":"Install","reason":"User","repo_id":"@stored_transaction(@commandline)","package_path":"./packages/verified.rpm"}]}\n' \
              "openai-$evr.$architecture" > transaction.json
            dnf --assumeyes replay --ignore-extras . || rc=$?
            if [ "$rc" -ne 0 ]; then
              dnf replay --help >/dev/null 2>&1 || fail 'DNF5 replay is required for a first installation. Use the Linux tarball on this system.'
              # Another manager can install an older package before replay takes its lock.
              # Only a native upgrade may finish this request. Keep every normal DNF policy.
              after=$(rpm_state)
              if [ "$after" = older ]; then
                rc=0
                dnf --assumeyes upgrade ./packages/verified.rpm || rc=$?
              fi
            fi
          fi ;;
        4.*)
          # Load the exact package into DNF4's command-line repository before solving.
          printf 'repoquery ./packages/verified.rpm\nrepository-packages @commandline install "openai >= %s"\nrun\nexit\n' "$evr" |
            dnf --assumeyes shell || rc=$? ;;
        *) fail 'This DNF version does not support the verified local transaction.' ;;
      esac
      # DNF4 shell can return zero after a failed signature or dependency check.
      state=$(rpm_state)
      case "$state" in
        equal) [ "$rc" -eq 0 ] || exit "$rc" ;;
        newer) exit 76 ;;
        *) [ "$rc" -eq 0 ] || exit "$rc"; fail 'DNF did not install the verified RPM.' ;;
      esac
    )
TRANSACTION
  while :; do
    selected=$tag
    exec 8<&-
    rm -f -- "$work/checksums" "$work/package"
    name="openai_${tag#v}_linux_$arch.$format"
    download "openai_${tag#v}_checksums.txt" "$work/checksums" --silent || continue
    # The protected publisher includes this installer only for packages that support enrollment.
    digest=$(awk -v name="$name" '$2 == name || $2 == "install-linux-release.sh" {
      count[$2]++; if (NF != 2 || length($1) != 64 || $1 !~ /^[0-9a-f]+$/) bad=1
      if ($2 == name) value=$1
    } END { if (count[name] != 1 || count["install-linux-release.sh"] != 1 || bad) exit 1; print value }' "$work/checksums") ||
      fail "The release manifest lacks a unique valid checksum for $name or its supported installer."
    provenance select || continue
    printf 'Downloading %s...\n' "$name" >&2
    download "$name" "$work/package" --progress-bar || continue
    # Keep one inode through verification, package inspection and sudo. Opening
    # /proc/self/fd/8 for independent reads leaves the transaction offset at zero.
    exec 8< "$work/package" || fail 'Could not open the downloaded package.'
    package=/proc/self/fd/8
    printf '%s  %s\n' "$digest" "$package" | sha256sum --check --status ||
      fail 'The downloaded package failed its SHA-256 check.'
    printf 'Verifying %s with the GitHub CLI...\n' "$name" >&2
    provenance verify || continue
    remaining
    installed=$( /bin/sh -eu -c "$transaction" sh "$name" "$digest" "$format" check "$package" ) || exit 1
    if [[ -z $pinned ]]; then select_latest; fi
    [[ $selected == "$tag" ]] && break
  done
  if [[ $installed != current ]]; then
    command -v sudo >/dev/null || fail 'System packages require sudo. Use the Linux tarball without administrator access.'
    printf 'Verified %s. Installing the package...\n' "$name" >&2
    rc=0
    (umask "$caller_umask"; sudo /bin/sh -eu -c "$transaction" sh "$name" "$digest" "$format" install) <&8 8<&- || rc=$?
    case "$rc" in 0) ;; 76) installed=current ;; *) exit "$rc" ;; esac
  fi

  release=$(linux_release_verified_version "$format" "$name" "$package" "$transaction") || exit 1
  if [[ $installed == current ]]; then
    printf 'Keeping the installed OpenAI CLI %s and its verified automatic-update helper.\n' "$release" >&2
  fi
)

if [[ -z ${BASH_SOURCE[0]:-} || ${BASH_SOURCE[0]} == "$0" ]]; then
  PATH=/usr/sbin:/usr/bin:/sbin:/bin
  export PATH
  install_linux_release
fi
