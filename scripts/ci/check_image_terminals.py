"""Run the image tests that require a sized terminal or a live output observer."""

import os
from pathlib import Path
import subprocess
import sys
import tempfile

SCRIPTS = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(SCRIPTS))
from terminal_test import run_terminal_test


def check(directory):
    main = directory / "openai.test"
    images = directory / "images.test"
    subprocess.run(["go", "test", "-c", "-p", "2", "-o", directory,
                    "./cmd/openai", "./internal/commands/images"], cwd=SCRIPTS.parent, check=True)

    # Exercise final reporting and process exit through the public entrypoint.
    cli = directory / "openai"
    subprocess.run(["go", "build", "-o", cli, "./cmd/openai"], cwd=SCRIPTS.parent, check=True)
    for case in ("verbose-quit", "verbose-blocked-stderr"):
        subprocess.run([sys.executable, "-I", "-B", SCRIPTS / "check-image-konsole-interactive.py",
                        cli, directory / case, "--case", case], check=True)

    # These observers release the synthetic response after seeing the
    # required terminal output or validate the transmitted image bytes.
    for name, binaries in [
        ("loading", [main]),
        ("progress", [images, main]),
        ("output-compatibility", [main]),
    ]:
        subprocess.run([sys.executable, "-I", "-B", SCRIPTS / f"check-image-{name}.py",
                        *binaries, directory / name], check=True)

    env = {key: value for key, value in os.environ.items() if not key.startswith("OPENAI_")}
    for binary, name in [
        (main, "TestMainSavedImagePreviewTerminal"),
        (main, "TestMainInlineSavedImageWarningsOnTerminal"),
        (main, "TestMainImageInlinePreferenceFailureTerminal"),
        (images, "TestSavedImagePreviewTerminal"),
        (images, "TestSavedImagePreviewRejectsChangedResponseTerminal"),
        (images, "TestImageInlinePreferenceWarningTerminal"),
    ]:
        code, output = run_terminal_test(binary, name, env)
        if code or b"--- SKIP:" in output or f"--- PASS: {name} (".encode() not in output:
            failures = [line.strip() for line in output.splitlines()
                        if line.lstrip().startswith((b"--- FAIL:", b"--- SKIP:"))]
            raise RuntimeError(f"{name} did not pass in the terminal (exit {code}): {failures}")
        print(f"Passed {name}", flush=True)


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="openai-image-pty-") as temporary:
        check(Path(temporary))
