#!/usr/bin/env python3
"""Fake CLI for the real Panel.qml; all files belong to the disposable HOME."""
import json
import os
from pathlib import Path
import sys
import time

home = Path('/picker-home')
if (os.environ.get('THEME_PROOF_FIXTURE') != '1' or os.environ.get('HOME') != str(home)
        or home.resolve() != home):
    sys.exit('picker proof requires disposable fixture roots; run overlay/tests/theme-swap/run.sh')

state_path = home / 'state.json'
config = home / 'config.toml'
slow = 'custom/slow'
latest = 'custom/z-' + 'x' * 30
mode = home / 'catalog-mode'
preview_mode = home / 'preview-mode'
capture = home / 'capture'
log = home / 'events'
release = home / 'release'


def publish(path, text):
    tmp = path.with_suffix('.tmp')
    tmp.write_text(text)
    tmp.replace(path)


def state(**kwargs):
    current = json.loads(state_path.read_text()) if state_path.exists() else {}
    publish(state_path, json.dumps(current | kwargs))


def save(id):
    publish(config, f'glow_style = "{id}"\n')


def event(text):
    with log.open('a') as output:
        print(text, file=output)


def wait_release():
    deadline = time.monotonic() + 3
    while not release.exists() and time.monotonic() < deadline:
        time.sleep(0.025)
    if not release.exists():
        sys.exit('fixture release not received')
    release.unlink()


args = sys.argv[1:]
if args == ['fixture', 'init']:
    link = home / 'state/cantrip/cli'
    link.symlink_to(Path(__file__).resolve())
    state(phase='idle', glow_style='horizon', last_error='fixture dictation failure')
    save('horizon')
    log.touch()
elif args[:1] == ['fixture']:
    match args[1]:
        case 'release': release.touch()
        case 'remove': mode.write_text('removed')
        case 'old': mode.write_text('old')
        case 'restore-catalog': mode.write_text('removed')
        case 'dev': state(phase='preview', preview_owner='dev')
        case 'slow-start' | 'late-state' | 'slow-stop' | 'fail-stop' | 'fail-stop-long':
            preview_mode.write_text(args[1])
elif args == ['paths', '--json']:
    event('paths')
    print(json.dumps(dict(state_file=str(state_path))))
elif args == ['status', '--json']:
    event('status')
    print('{}')
elif args == ['theme', 'list', '--json']:
    current_mode = mode.read_text() if mode.exists() else ''
    if current_mode == 'old':
        sys.exit('unknown command: theme')
    def row(id, name):
        return dict(id=id, name=name)
    same_name = 'Very long local theme name ' * 5
    ids = [slow] + [f'custom/theme-{i:03d}' for i in range(100)]
    if current_mode != 'removed':
        ids.append(latest)
    print(json.dumps(dict(builtin_styles=[row('horizon', 'Horizon'), row('prism', 'Prism')],
                          custom_styles=[row(id, same_name) for id in ids])))
elif args[:3] == ['config', 'set', 'glow_style']:
    id = args[-1]
    event('begin ' + id)
    if id == slow:
        wait_release()
    if id == 'custom/invalid':
        sys.exit('cantrip: custom/invalid failed preparation')
    save(id)
    event('save ' + id)
    if id == 'prism':
        sys.exit('cantrip: saved glow_style in fixture config, but the running daemon did not reload\n'
                 'daemon diagnostic, line 1\ndaemon diagnostic, line 2\n'
                 'daemon diagnostic, line 3\ndaemon diagnostic, line 4')
    state(glow_style=id)
elif args[:1] == ['preview']:
    action = args[1]
    id = config.read_text().split('"')[1]
    event(f'{action} {id}')
    if action == 'toggle':
        action = 'stop' if capture.exists() else 'start'
    behavior = preview_mode.read_text() if preview_mode.exists() else ''
    if action == 'stop' and behavior in ('fail-stop', 'fail-stop-long'):
        preview_mode.unlink()
        error = 'fixture preview stop failed'
        if behavior == 'fail-stop-long':
            error += '\npreview diagnostic, line 1\npreview diagnostic, line 2\n'
            error += 'preview diagnostic, line 3\npreview diagnostic, line 4'
        sys.exit(error)
    if behavior == 'slow-' + action:
        preview_mode.unlink()
        wait_release()
    session = 1 + sum(line.startswith(('started ', 'stopped ')) for line in log.read_text().splitlines())
    if action == 'start':
        capture.touch()
        snapshot = dict(phase='preview', preview_owner='picker', pid=1, session=session)
        if behavior == 'late-state':
            preview_mode.unlink()
        else:
            state(**snapshot)
        event('started ' + id)
        print(json.dumps(dict(ok=True, phase='preview', state=snapshot)))
    elif action == 'stop':
        capture.unlink(missing_ok=True)
        state(phase='idle', preview_owner='', pid=1, session=session)
        event('stopped ' + id)
        print(json.dumps(dict(ok=True, phase='idle')))
else:
    sys.exit(f'unexpected fixture command: {args}')
