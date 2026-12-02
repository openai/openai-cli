"""Run both fixed admin probes in the existing disposable Ubuntu WSL 1 pilot."""
import argparse
import importlib.util
import json
import os
from pathlib import Path
import signal
import sys

HERE = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location("wsl_pilot", Path.cwd() / "scripts" / "check-wsl-pager.py")
pilot = importlib.util.module_from_spec(spec)
sys.modules[spec.name] = pilot
spec.loader.exec_module(pilot)

# Only the exit status and JSON receipt cross the guest boundary.
COLLECT = """
receipt=$1
shift
"$@" >/dev/null 2>&1
status=$?
printf '%s\\n' "$status"
if test -f "$receipt"; then /bin/cat -- "$receipt"; fi
"""


def driver_phase(name, output, failures):
    script = f"check_{name}.py"
    guest_output = "/home/cli-compat/" + name
    driver = ["/usr/bin/timeout", "--signal=TERM", "--kill-after=5s", "180s",
              "/usr/bin/python3", "-I", "-B", pilot.PAYLOAD_ROOT + script,
              "--binary", pilot.PAYLOAD_ROOT + "openai", "--output", guest_output]
    if name == "rates":
        driver.extend(["--expect-platform", "wsl1"])

    def arguments(_hashes, _result):
        return ["/bin/bash", "--noprofile", "--norc", "-c", COLLECT, "collect-receipt",
                guest_output + "/result.json", *driver]

    def validate(stdout, _stderr, _code):
        status, _, raw = stdout.partition(b"\n")
        exit_code = int(status)
        try:
            receipt = json.loads(raw)
            if not isinstance(receipt, dict):
                raise ValueError("expected a JSON object")
        except (UnicodeError, ValueError):
            receipt = {"status": "failed", "driver_exit": exit_code,
                       "error": "Driver did not produce a valid JSON receipt."}
        destination = output / name
        destination.mkdir(parents=True, exist_ok=True)
        with (destination / "result.json").open("x", encoding="utf-8") as target:
            json.dump(receipt, target, indent=2)
            target.write("\n")
        expected = "passed" if name == "costs" else "pass"
        if exit_code or receipt.get("status") != expected:
            failures.append(name)
        if name == "rates" and failures:
            raise RuntimeError("Failed native admin checks: " + ", ".join(failures))
        return {"exit_code": exit_code, "status": receipt.get("status")}

    return pilot.ProfilePhase(name, 195, ("checks", name), arguments, validate)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", type=Path, required=True)
    args = parser.parse_args()
    if not os.environ.get("WSL_PAGER_IMAGE"):
        parser.error("WSL_PAGER_IMAGE must identify the staged Ubuntu image")
    output = Path(os.environ["RUNNER_TEMP"]) / "native-admin-results"
    failures = []
    names = ("costs", "rates")
    payloads = [pilot.Payload("openai", args.binary, ("sha256", "openai"), "openai-")]
    for name in names:
        filename = f"check_{name}.py"
        payloads.append(pilot.Payload(filename, HERE / filename, ("sha256", filename), name + "-", False))
    plan = pilot.ProfilePlan("native-admin", "Ubuntu WSL 1 AMD64 admin checks", tuple(payloads),
                             tuple(driver_phase(name, output, failures) for name in names),
                             check_copied_artifacts=True)
    for sig in (signal.SIGINT, signal.SIGTERM):
        signal.signal(sig, pilot.interrupted)
    return pilot.pilot(plan)


if __name__ == "__main__":
    raise SystemExit(main())
