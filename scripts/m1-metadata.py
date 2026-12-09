#!/usr/bin/env python3
"""Record reproducible check metadata without capturing environment secrets."""
import datetime
import hashlib
import json
import os
from pathlib import Path
import platform
import shutil
import subprocess
import sys


def command(*args):
    result = subprocess.run(args, text=True, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, check=False)
    return result.stdout.strip() if result.returncode == 0 else None


def source_paths():
    # Generated reports are not part of the checked source snapshot.
    excluded = {'.git', '__pycache__', 'evidence', '.tools'}
    for path in sorted(Path('.').rglob('*')):
        if path.is_symlink() or not path.is_file() or any(p in excluded for p in path.parts):
            continue
        if path.name == '.env' or (path.name.startswith('.env.') and path.name != '.env.example'):
            continue
        yield path


def save(path, data):
    path.write_text(json.dumps(data, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')


def begin(mode, directory):
    directory.mkdir(parents=True, exist_ok=True)
    manifest = {str(p): hashlib.sha256(p.read_bytes()).hexdigest() for p in source_paths()}
    save(directory / 'source-sha256.json', manifest)
    manifest_digest = hashlib.sha256((directory / 'source-sha256.json').read_bytes()).hexdigest()
    versions = {'python': platform.python_version(), 'git': command('git', '--version')}
    if shutil.which('go'):
        versions['go'] = command('go', 'version')
    for tool in ('gosec', 'gitleaks'):
        binary = shutil.which(tool)
        if binary and shutil.which('go'):
            versions[tool + '_buildinfo'] = command('go', 'version', '-m', binary)
    save(directory / 'metadata.json', {
        'started_at_utc': datetime.datetime.now(datetime.timezone.utc).isoformat(),
        'mode': mode, 'status': 'RUNNING',
        'commit': command('git', 'rev-parse', 'HEAD'),
        'branch': command('git', 'branch', '--show-current'),
        'working_tree': command('git', 'status', '--porcelain', '--untracked-files=normal'),
        'history_refs': command('git', 'show-ref'),
        'shallow': command('git', 'rev-parse', '--is-shallow-repository'),
        'platform': platform.platform(), 'versions': versions,
        'source_manifest_sha256': manifest_digest,
        'manifest_scope': 'Working files except .git, __pycache__, evidence, .tools, local .env files and symlinks; .env.example included.',
        'secrets_scope': ('Directory: tracked and nonignored working files, including tracked .env; '
                          'exclude generated evidence, .tools, __pycache__ and symlinks. '
                          'History: all fetched refs via git --log-opts=--all.'),
        'commands': [],
    })


def record(directory, label, exit_code, args):
    path = directory / 'metadata.json'
    data = json.loads(path.read_text())
    data['commands'].append({'label': label, 'argv': args, 'exit_code': int(exit_code)})
    save(path, data)


def tests(directory):
    events = [json.loads(line) for line in (directory / 'tests.json').read_text().splitlines() if line.strip()]
    skipped = [e.get('Test') for e in events if e.get('Action') == 'skip' and e.get('Test')]
    failures = [e.get('Test', e.get('Package')) for e in events if e.get('Action') == 'fail']
    passed = {e['Test'] for e in events if e.get('Action') == 'pass' and e.get('Test')}
    required = {'TestPostgresAccrualOnceAndPersistence', 'TestPostgresConcurrentDebits',
                'TestPostgresDebitIdempotenceAndRollback', 'TestPostgresClaimsAndRecovery',
                'TestHTTPScenariosWithPostgres', 'TestTokens', 'TestRoleBoundary',
                'TestM1AuthenticationRequiredMatrix', 'TestM1UserCannotAccessAdminRoutes',
                'TestM1AdminPositiveControls', 'TestM1NoPrivilegeEscalation',
                'TestM1SessionLifecycleAndCredentialStorage'}
    missing = sorted(required - passed)
    m1 = sorted(name for name in passed if name.startswith('TestM1') and '/' not in name)
    result = {'passed_test_events': len(passed), 'skipped': skipped, 'failures': failures,
              'missing_required_tests': missing, 'm1_tests': m1}
    save(directory / 'test-summary.json', result)
    return not skipped and not failures and not missing and bool(m1)


def finish(directory, shell_exit):
    path = directory / 'metadata.json'
    data = json.loads(path.read_text())
    reasons = []
    blockers = []
    commands = data['commands']
    data['shell_exit_code'] = int(shell_exit)
    if int(shell_exit):
        blockers.append('Runner terminated with exit code ' + shell_exit)
    for item in commands:
        if item['exit_code']:
            reasons.append(item['label'] + ': exit ' + str(item['exit_code']))
            if item['label'] == 'dependencies' or item['exit_code'] in (126, 127):
                blockers.append(item['label'] + ': tool or dependency unavailable')
            if item['label'].startswith('gitleaks-') and item['exit_code'] != 10:
                blockers.append(item['label'] + ': scanner error (findings use exit 10)')
    try:
        if data['mode'] == 'tests':
            if not tests(directory):
                reasons.append('Missing, skipped or failed required test; see test-summary.json')
        elif data['mode'] == 'sast':
            report = json.loads((directory / 'gosec.json').read_text())
            issues = report.get('Issues') or []
            active = [issue for issue in issues if not issue.get('suppressions')]
            suppressed = [issue for issue in issues if issue.get('suppressions')]
            errors = report.get('Golang errors') or {}
            stats = report.get('Stats') or {}
            data['findings'] = len(active)
            data['suppressed_findings'] = len(suppressed)
            data['load_errors'] = errors
            if active:
                reasons.append('SAST findings need review')
            if errors or not stats.get('files'):
                blockers.append('SAST package loading errors or empty scan')
        elif data['mode'] == 'secrets':
            data['findings'] = {}
            for name in ('gitleaks-dir', 'gitleaks-history'):
                report = json.loads((directory / (name + '.json')).read_text())
                # Gitleaks v8.24.3 can encode an empty findings slice as null.
                if report is None:
                    report = []
                if not isinstance(report, list):
                    raise ValueError('Expected findings array for ' + name)
                data['findings'][name] = len(report)
                if report:
                    reasons.append(name + ': findings need review')
            if data['shallow'] != 'false':
                blockers.append('Full available Git history was not confirmed')
        else:
            blockers.append('Unknown check mode')
    except (OSError, ValueError, KeyError) as error:
        blockers.append('Incomplete or invalid primary report: ' + type(error).__name__)
    if not commands:
        blockers.append('No check commands ran')
    data['finished_at_utc'] = datetime.datetime.now(datetime.timezone.utc).isoformat()
    data['status'] = 'BLOCKED' if blockers else ('FAIL' if reasons else 'PASS')
    data['reasons'] = reasons
    data['operational_errors'] = blockers
    save(path, data)
    print(data['mode'] + ': ' + data['status'] + '; metadata: ' + str(path))
    return bool(reasons or blockers)


def stage(destination):
    # The directory scan includes tracked and nonignored working files. This also
    # scans a tracked .env; gitignore is not a way to hide already committed data.
    result = subprocess.run(['git', 'ls-files', '--cached', '--others', '--exclude-standard', '-z'],
                            stdout=subprocess.PIPE, check=True)
    for raw in sorted(set(result.stdout.split(b'\0'))):
        if not raw:
            continue
        relative = Path(os.fsdecode(raw))
        if relative.is_absolute() or '..' in relative.parts:
            raise ValueError('Unsafe source path')
        if any(part in ('.git', 'evidence', '.tools', '__pycache__') for part in relative.parts):
            continue
        if relative.is_symlink():
            # Never copy a symlink target outside the checkout into an artifact.
            continue
        if not relative.is_file():
            continue
        target = destination / relative
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(relative, target)


if __name__ == '__main__':
    action = sys.argv[1]
    if action == 'begin':
        begin(sys.argv[2], Path(sys.argv[3]))
    elif action == 'record':
        record(Path(sys.argv[2]), sys.argv[3], sys.argv[4], sys.argv[5:])
    elif action == 'finish':
        sys.exit(finish(Path(sys.argv[2]), sys.argv[3]))
    elif action == 'stage':
        stage(Path(sys.argv[2]))
    else:
        raise SystemExit('Unknown action')
