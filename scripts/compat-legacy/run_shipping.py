"""Exercise one pinned shipping checkout with synthetic data on a native runner."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import shutil
import subprocess
import sys
import tempfile

HERE = Path(__file__).resolve().parent
CLI = './cmd/openai'
SUITES = {
    402: [(CLI, r'^TestMainDebug(Capture|Timing|LiveAudio)', 27 if os.name == 'nt' else 30),
          ('./internal/debugmiddleware', r'^Test', 50)],
    405: [(CLI, r'^TestMainLimitsWorkflow(ReadableAndFormats|MissingLimitAndPartialFailures|CostsPrecisionAndPartialFailure|NoninteractiveGuards)$', 4),
          ('./internal/app', r'^Test(LimitsWorkspace(ReviewRequiresExplicitApply|ResizeClearsApplyAndBlocksTinySubmission|ControlCFromEveryState|PreflightFailureRequiresRefresh|RefreshClearsStaleStatusAndRewrapsDetails|AlertRefreshRetainsIntent)|LimitsDraftRatesSendOnlyExplicitChanges)$', 7)],
    411: [(CLI, r'^TestMainCompletionValues', 12 if os.name == 'nt' else 13),
          ('./internal/app', r'^TestCompletionValues', 3),
          ('./internal/autocomplete', r'^Test(StaticCompletionCapabilityEnvironmentIsScoped|FishFileCompletionPreservesAssignments)$', 2)],
    417: [(CLI, r'^TestMainActionHelpPreservesConsequencesAndPreconditions$', 1)],
    421: [(CLI, r'^TestMainSkillZIP(Upload|RequestSelection)$', 2)],
    422: [(CLI, r'^TestMainKeyInventory', 11 if os.name == 'nt' else 13),
          ('./internal/app', r'^TestKeyInventory', 4),
          ('./internal/output/transform', r'^TestKeyInventory', 4)],
    748: [(CLI, r'^TestMainExploreQueryWorksOfflineInPipes$', 1),
          ('./internal/commandsuggest', r'^TestCommandPicker(SearchSelectAndCancel|FullScreenPreservesSearchAndSelection|FullScreenLayoutAndResize)$', 3)],
}


def execute(args, **kwargs):
    return subprocess.run(args, check=True, text=True, capture_output=True, timeout=900, **kwargs).stdout.strip()


def go_test(package, pattern, minimum, receipt):
    command = ['go', 'test', '-mod=readonly', '-p', '2', '-count=1', '-timeout=10m', '-json', package, '-run', pattern]
    result = subprocess.run(command, capture_output=True, text=True, errors='replace', timeout=810)
    states = {}
    locations = set()
    for line in result.stdout.splitlines():
        if not line.startswith('{'):
            continue
        event = json.loads(line)
        name, action = event.get('Test'), event.get('Action')
        if name and action in ('pass', 'skip', 'fail'):
            states[name] = action
        if 'Output' in event:
            locations.update(re.findall(r'\b[\w.-]+_test\.go:[0-9]+', event['Output']))
    roots = {name: action for name, action in states.items() if '/' not in name}
    fails = sorted(name for name, action in states.items() if action == 'fail')
    receipt.append({'package': package, 'selector': pattern, 'roots': roots,
                    'passed': sorted(n for n in states if states[n] == 'pass'),
                    'skipped': sorted(n for n in states if states[n] == 'skip'), 'failed': fails,
                    'exit_code': result.returncode})
    allowed_skips = {'TestMainCompletionValuesBashCallerDirectoryCapture',
                     'TestMainKeyInventoryInterruptClosesPagination'} if os.name == 'nt' else set()
    unexpected_skips = {n for n, state in states.items() if state == 'skip'} - allowed_skips
    if result.returncode or unexpected_skips or sum(v == 'pass' for v in roots.values()) < minimum:
        print('Unexpected skips:', sorted(unexpected_skips), flush=True)
        print('Go test incomplete:', package, 'passed roots', sum(v == 'pass' for v in roots.values()),
              'failed', fails[:16], 'locations', sorted(locations)[:20], flush=True)
        if not roots:
            print('Build diagnostic locations:', re.findall(r'[\w.-]+\.go:\d+(?::\d+)?', result.stderr)[:20])
        raise RuntimeError('Go test failed or executed too few tests')


def extra_checks(pr, binary, temp, result):
    if os.environ.get('VERIFY_WINDOWS_CANCEL') == '1':
        if pr != 748 or os.name != 'nt':
            raise RuntimeError('Expected the native Windows picker job')
        output = Path(os.environ['RUNNER_TEMP']) / 'windows-cancel.json'
        require_resize = 'no' if os.environ['VERIFY_REVISION'] == 'main' else 'yes'
        probe = subprocess.run([sys.executable, '-I', '-B', HERE / 'check_windows_cancel.py', '--binary', binary,
                                '--output', output, '--expect-resize', require_resize], timeout=360)
        if output.exists():
            result['keyboard'] = json.loads(output.read_text(encoding='utf-8'))
        if probe.returncode:
            raise RuntimeError('Native keyboard check incomplete')
        # Also rerun the original resize scenario and the supported shell contract on the final fix.
    if pr in (405, 748, 417, 421, 422):
        script = 'check_terminal.py' if pr in (405, 748) else 'check_commands.py'
        command = [sys.executable, '-I', '-B', HERE / script, '--pr', str(pr), '--binary', binary]
        if pr == 748 and os.name == 'nt':
            command.extend(['--capture', Path(os.environ['RUNNER_TEMP']) / 'explore-frame.json'])
        output = execute(command)
        result.update(json.loads(output))
        if pr == 422 and os.name == 'nt':
            output = execute([sys.executable, '-I', '-B', HERE / 'check_inventory_interrupt.py', '--binary', binary])
            result['console_interrupt'] = json.loads(output)
        if pr == 748:
            output = execute([sys.executable, '-I', '-B', HERE / 'check_shell.py', '--pr', '748', '--binary', binary])
            result['shell_insertion'] = json.loads(output)['result']
        return result
    if pr == 411:
        pwsh = shutil.which('pwsh')
        if not pwsh:
            raise RuntimeError('PowerShell missing on runner')
        output = execute([pwsh, '-NoProfile', '-NonInteractive', '-File', HERE / 'check_completion.ps1',
                          '-Binary', binary, '-TempDirectory', temp], cwd=temp)
        result['powershell'] = json.loads(output)
        if os.name != 'nt':
            # Exercise actual interactive Bash and Zsh editors from the shipping checkout.
            out = temp / 'tab-results'
            script = Path('scripts/demos/completion-values/native_check.py')
            tabs = subprocess.run([sys.executable, '-I', '-B', script, binary, out, '--zsh', shutil.which('zsh')],
                                  timeout=900, stdout=subprocess.DEVNULL)
            data = json.loads((out / 'report.json').read_text())
            result['tab_mismatches'] = []
            result['tab_case_ids'] = {}
            case_contracts = {
                'shipping': (83, '581ca7dae618488f1153f072706c9b23120f5d44462950a3b07653f24f216746'),
                'main': (85, 'b06d52e0421e6f0b8e5f2e2528c4c232f5216013f16e5cc7450c9619ffdb4c39'),
            }
            revision = os.environ['VERIFY_REVISION']
            expected_count, expected_digest = case_contracts['main' if revision == 'zsh-fix' else revision]
            valid_ids = True
            for shell in data['shells']:
                cases = shell['cases']
                ids = sorted(c['case'] for c in cases)
                result['tab_case_ids'][shell['shell']] = ids
                case_digest = hashlib.sha256('\n'.join(ids).encode()).hexdigest()
                valid_ids = valid_ids and len(set(ids)) == len(ids) == expected_count and case_digest == expected_digest
                result[shell['shell']] = sum(c['status'] == 'pass' for c in cases)
                for c in cases:
                    if c['status'] != 'pass':
                        mismatch = {key: c.get(key) for key in ('case', 'status', 'expected', 'observed')}
                        mismatch['shell'] = shell['shell']
                        result['tab_mismatches'].append(mismatch)
                        print('Synthetic Tab mismatch:', json.dumps(mismatch), flush=True)
            if not valid_ids or tabs.returncode or result['tab_mismatches'] or set(s['shell'] for s in data['shells']) != {'bash', 'zsh'}:
                raise RuntimeError('Interactive Tab cases did not all pass')
        return result
    return {}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--pr', required=True, type=int, choices=SUITES)
    parser.add_argument('--commit', required=True)
    parser.add_argument('--output', required=True, type=Path)
    args = parser.parse_args()
    os.umask(0o077)
    for key in list(os.environ):
        if key.startswith('OPENAI_') or key in ('GITHUB_TOKEN', 'GH_TOKEN'):
            del os.environ[key]
    os.environ.update(OPENAI_CLI_NO_UPDATE_CHECK='1', OPENAI_CLI_NO_AUTO_UPDATE='1', NO_COLOR='1')
    receipt = {'pr': args.pr, 'os': platform.system(), 'arch': platform.machine(),
               'kernel': platform.release(), 'suites': [], 'status': 'incomplete'}
    errors = []
    try:
        with tempfile.TemporaryDirectory() as tmp:
            temp = Path(tmp)
            sha = execute(['git', 'rev-parse', 'HEAD'])
            if sha != args.commit or execute(['git', 'status', '--porcelain']):
                raise RuntimeError('Shipping source does not match')
            receipt.update(commit=sha, tree=execute(['git', 'rev-parse', 'HEAD^{tree}']), go=execute(['go', 'version']))
            binary = temp / ('openai.exe' if os.name == 'nt' else 'openai')
            execute(['go', 'build', '-mod=readonly', '-buildvcs=true', '-trimpath', '-o', binary, CLI])
            metadata = execute(['go', 'version', '-m', binary])
            expected_os = 'windows' if os.name == 'nt' else 'linux'
            expected_arch = os.environ['EXPECTED_GOARCH']
            native = platform.machine().lower()
            arches = {'amd64': {'x86_64', 'amd64'}, 'arm64': {'arm64', 'aarch64'}}
            if native not in arches[expected_arch]:
                raise RuntimeError('Unexpected native architecture')
            settings = {line.strip().split()[-1] for line in metadata.splitlines() if line.strip()}
            if not {'vcs.revision=' + sha, 'vcs.modified=false', 'GOOS=' + expected_os, 'GOARCH=' + expected_arch} <= settings:
                raise RuntimeError('Binary provenance mismatch')
            with binary.open('rb') as f:
                receipt['binary_sha256'] = hashlib.file_digest(f, 'sha256').hexdigest()
            selected = list(SUITES[args.pr])
            if args.pr == 411 and os.name == 'nt':
                selected = [suite for suite in selected if suite[0] != './internal/autocomplete']
            if args.pr == 411 and os.environ.get('VERIFY_REVISION') == 'zsh-fix':
                selected.append(('./internal/autocomplete', r'^TestZshFileReferencesWithoutRegexModule$', 1))
            if args.pr == 748 and os.environ.get('VERIFY_REVISION') in ('fix', 'windows-fix'):
                selected.append(('./internal/commandsuggest', r'^TestCommandPicker(ObservesOutputResize|UnreadableOutputSizeBlocksEnter)$', 2))
            if args.pr == 748 and os.environ.get('VERIFY_REVISION') == 'windows-fix':
                selected.append((CLI, r'^TestMainDispatchExploreWindowsCancel$', 1))
            if args.pr == 421 and os.name != 'nt':
                selected.append((CLI, r'^TestMainAutomaticUpdateEligibilityAndConfirmation$', 1))
            for package, pattern, minimum in selected:
                try:
                    go_test(package, pattern, minimum, receipt['suites'])
                except (RuntimeError, subprocess.SubprocessError) as exc:
                    errors.append(type(exc).__name__ + ' ' + package)
            try:
                receipt['public_checks'] = {}
                extra_checks(args.pr, binary, temp, receipt['public_checks'])
            except subprocess.CalledProcessError as exc:
                # These local helpers run only fixed synthetic cases in the disposable runner.
                print('Probe diagnostic:', (exc.stderr or exc.stdout or '')[-1800:], flush=True)
                errors.append('public check exit ' + str(exc.returncode))
            if not errors:
                receipt['status'] = 'passed'
    except Exception as exc:
        errors.append(type(exc).__name__)
        if isinstance(exc, RuntimeError):
            print(str(exc), flush=True)
    finally:
        receipt['errors'] = errors
        args.output.write_text(json.dumps(receipt, indent=2) + '\n', encoding='utf-8')
    print('PR', args.pr, receipt['status'], 'errors:', errors)
    return int(bool(errors))


if __name__ == '__main__':
    sys.exit(main())
