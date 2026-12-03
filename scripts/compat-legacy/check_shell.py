"""Verify Explore insertion in Bash. Check the documented rejection on native Windows."""

import argparse
import importlib.util
import json
import os
import platform
import shutil
import subprocess
import tempfile
import time
from pathlib import Path


def terminal_module():
    here = Path(__file__).resolve().parent
    driver = here / 'check_terminal.py'
    spec = importlib.util.spec_from_file_location('compat_terminal', driver)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def windows_check(binary, home, env):
    args = [str(binary), '@completion', 'pwsh', '--suggestions']
    result = subprocess.run(args, env=env, capture_output=True, text=True, timeout=20)
    assert result.returncode and not result.stdout, 'unsupported PowerShell integration emitted a script'
    assert 'PowerShell requires a separate shell integration' in result.stderr, 'unexpected PowerShell diagnostic'
    profile = home/'.bashrc'
    original = b'# synthetic profile\n'
    profile.write_bytes(original)
    args = [str(binary), '@completion', 'bash', '--install-suggestions', '--profile', str(profile)]
    result = subprocess.run(args, env=env, capture_output=True, text=True, timeout=20)
    assert result.returncode == 2 and not result.stdout, 'incorrect native Windows setup exit'
    message = 'Command insertion needs a Unix CLI build. On Windows, use the Linux CLI inside WSL.'
    assert message in result.stderr, 'incorrect native Windows setup guidance'
    assert profile.read_bytes() == original, 'native Windows installation changed the profile'
    return {'powershell_insertion_rejected': True, 'native_install_refused': True, 'untouched_profile': True}


def bash_check(binary, home, env, mod, shell):
    if not shell:
        raise RuntimeError('Bash 4.3 or later is required')
    subprocess.run([shell, '-c', '(( BASH_VERSINFO[0] > 4 || (BASH_VERSINFO[0] == 4 && BASH_VERSINFO[1] >= 3) ))'],
                   check=True, env=env, timeout=10)
    actual = home/'actual'
    actual.mkdir()
    (actual/'openai').symlink_to(binary)
    wrapper = home/'openai'
    wrapper.write_text('''#!/bin/sh
case "$1" in
  @completion|explore) PATH="$REAL_COMMAND_DIR:$PATH" exec openai "$@" ;;
  *) printf '%s\\n' "$*" >> "$HOME/submitted"; exit 0 ;;
esac
''')
    wrapper.chmod(0o700)
    profile = home/'bashrc'
    profile.write_text('''PS1='ready> '
HISTFILE=/dev/null
set -o emacs
source <(command openai @completion bash --suggestions)
capture_buffer() { printf '%s' "$READLINE_LINE" > "$HOME/buffer"; }
bind -x '"\\C-]": capture_buffer'
''')
    env.update(PATH=str(home) + os.pathsep + env['PATH'], REAL_COMMAND_DIR=str(actual), SHELL=shell)
    s = mod.Session([shell, '--noprofile', '--rcfile', str(profile), '-i'], env)
    def captured(expected):
        probe = home/'buffer'
        probe.unlink(missing_ok=True)
        s.key(b'\x1d')
        end = time.monotonic() + 8
        while not probe.exists() and time.monotonic() < end:
            time.sleep(.05)
        assert probe.exists() and probe.read_text() == expected, f'editable Bash buffer differs from {expected!r}'
        assert not (home/'submitted').exists(), 'selection submitted before a separate Enter'
    try:
        s.wait('ready> ')
        captured('')
        for invocation in ('explore', 'explore --full-screen'):
            start = s.key(('openai ' + invocation + '\r').encode())
            s.wait('Explore commands', start)
            s.wait('ready> ', s.key(b'\x1b'))
            captured('')
            start = s.key(('openai ' + invocation + '\r').encode())
            s.wait('Explore commands', start)
            s.key(b'count tokens offline')
            s.wait('tokenizer count', start)
            s.wait('ready> ', s.key(b'\r'))
            captured('')
            s.key(b'\x18\t')
            captured('openai tokenizer count')
            s.key(b'\x15')
            captured('')
        s.key(b'openai tokenizer count\r')
        end = time.monotonic() + 8
        while not (home/'submitted').is_file() and time.monotonic() < end:
            time.sleep(.05)
        assert (home/'submitted').read_text().splitlines() == ['tokenizer count'], 'manual submission control failed'
        s.key(b'exit\r')
        assert s.exit((0,)) == 0
        return {'modes': ['compact', 'expanded'], 'cancel_left_empty_buffer': True, 'selection_required_shortcut': True,
                'captured_buffer': 'openai tokenizer count', 'executions_before_enter': 0, 'manual_control_executions': 1}
    finally:
        s.terminal.close()


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('--pr', choices=['748'], default='748')
    parser.add_argument('--binary', type=Path, required=True)
    parser.add_argument('--bash', default=shutil.which('bash'))
    options = parser.parse_args()
    module = terminal_module()
    with tempfile.TemporaryDirectory(prefix='explore-shell-') as tmp:
        home = Path(tmp)
        env = module.environment(home)
        binary = options.binary.resolve(strict=True)
        result = windows_check(binary, home, env) if os.name == 'nt' else bash_check(binary, home, env, module, options.bash)
    print(json.dumps({'pr': 748, 'system': platform.system(), 'result': result}))
