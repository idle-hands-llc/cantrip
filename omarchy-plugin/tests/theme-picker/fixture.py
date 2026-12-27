#!/usr/bin/env python3
"""Fake CLI for the staged Panel.qml; all files belong to the disposable HOME."""
import fcntl
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import time

from PIL import Image, ImageOps

home = Path('/picker-home')
if (os.environ.get('THEME_PROOF_FIXTURE') != '1' or os.environ.get('HOME') != str(home)
        or home.resolve() != home):
    sys.exit('picker proof requires disposable fixture roots; run overlay/tests/theme-swap/run.sh')

state_path = home / 'state.json'
config = home / 'config.toml'
mode = home / 'catalog-mode'
preview_mode = home / 'preview-mode'
thumb_mode = home / 'thumb-mode'
catalog_hold = home / 'catalog-hold'
catalog_release = home / 'catalog-release'
prism_failed = home / 'prism-failed'
invalid_failed = home / 'invalid-failed'
external_pending = home / 'external-pending'
fail_last = home / 'fail-last'
offline_save = home / 'offline-save'
revision_mode = home / 'revision-mode'
capture = home / 'capture'
log = home / 'events'
release = home / 'release'
daemon = 'A' * 26
latest = 'custom/z-' + 'x' * 30
slow = 'custom/slow'
external = 'custom/external'
invalid_diagnostic = ('Fixture shader check failed. ' + 'The shader compiler rejected the local source. ' * 10
                      + 'Edit the source and retry.')


def publish(path, text):
    tmp = path.with_suffix('.tmp')
    tmp.write_text(text)
    tmp.replace(path)


def state(**kwargs):
    # The panel can save a theme and stop a preview at once. Unlocked, the save could bring the preview back.
    with (home / 'state.lock').open('w') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        current = json.loads(state_path.read_text()) if state_path.exists() else {}
        publish(state_path, json.dumps(current | kwargs))


def configured():
    return config.read_text().split('"')[1]


def save(id):
    publish(config, f'glow_style = "{id}"\n')


def event(text):
    with log.open('a') as output:
        print(text, file=output)


def wait_release(path=release):
    deadline = time.monotonic() + 60
    while not path.exists() and time.monotonic() < deadline:
        time.sleep(0.025)
    if not path.exists():
        sys.exit('fixture release not received: ' + path.name)
    path.unlink()


def json_reply(**obj):
    print(json.dumps(obj))


def option(path):
    return path.read_text() if path.exists() else ''


def revision(id):
    return 'b' * 64 if id == 'custom/edit' and revision_mode.exists() else 'a' * 64


def still_path(id, rev):
    return home / (id.replace('/', '-') + '-' + rev + '.png')


def draw_still(id, rev):
    path = still_path(id, rev)
    channels = hashlib.sha256(id.encode()).digest()[:3]
    with Image.open(home / 'still.png') as sample:
        still = ImageOps.colorize(ImageOps.grayscale(sample), (5, 8, 12),
                                  tuple(120 + value // 2 for value in channels))
        still.putalpha(sample.convert('RGBA').getchannel('A'))
        still.save(path)
    return path


def row(id, name):
    thumb = dict(version=1, id=id, revision=revision(id), status='unchecked')
    if id.startswith('custom/theme-'):
        thumb.pop('revision')  # Keep the many rows but only a few consent candidates.
    path = still_path(id, revision(id))
    if path.exists():
        thumb.update(status='ready', path=str(path))
    elif id == 'prism' and prism_failed.exists():
        thumb.update(status='unavailable_renderer', diagnostic='fixture graphics backend missing')
    elif id == 'custom/invalid' and invalid_failed.exists():
        thumb.update(status='failed_check', diagnostic=invalid_diagnostic)
    elif id == external and external_pending.exists():
        thumb.update(status='pending')
    row = dict(id=id, name=name, thumbnail=thumb)
    if id == 'custom/edit':
        row.update(status='failed', error='old session shader rejected',
                   running_session=dict(status='failed', error='old session shader rejected'))
    return row


def next_session():
    return max(json.loads(state_path.read_text())['session'], int(option(capture) or 0)) + 1


def start_capture(session):
    capture.write_text(str(session))
    return dict(phase='preview', preview_owner='', pid=1, session=session)


args = sys.argv[1:]
if args == ['fixture', 'init']:
    link = home / 'state/cantrip/cli'
    link.symlink_to(Path(__file__).resolve())
    state(phase='idle', glow_style='horizon', pid=1, session=1, last_error='fixture dictation failure')
    save('horizon')
    log.touch()
elif args[:1] == ['fixture']:
    match args[1]:
        case 'release': release.touch()
        case 'hold-catalog': catalog_hold.touch()
        case 'release-catalog': catalog_release.touch()
        case 'external-config': save(args[2])
        case 'daemon-style': state(glow_style=args[2])
        case 'prism-failed':
            still_path('prism', revision('prism')).unlink(missing_ok=True)
            prism_failed.touch()
        case 'external-pending':
            still_path(external, revision(external)).unlink(missing_ok=True)
            external_pending.touch()
        case 'external-ready':
            if args[2:] == ['evict-horizon']:
                still_path('horizon', revision('horizon')).unlink()
            draw_still(external, revision(external))
        case 'fail-last': fail_last.touch()
        case 'offline-save': offline_save.touch()
        case 'legacy' | 'old' | 'empty' | 'missing' | 'broken-config': mode.write_text(args[1])
        case 'restore-catalog': mode.unlink(missing_ok=True)
        case 'edit': revision_mode.touch()
        case 'slow-thumb': thumb_mode.write_text(slow)
        case 'slow-prism': thumb_mode.write_text('prism')
        case 'dev' | 'dictation' | 'idle':
            session = next_session()
            capture.unlink(missing_ok=True)
            phase = {'dev': 'preview', 'dictation': 'listening', 'idle': 'idle'}[args[1]]
            state(phase=phase, preview_owner='dev' if args[1] == 'dev' else '', session=session)
        case 'independent' | 'replace': state(**start_capture(next_session()))
        case 'slow-start' | 'late-state' | 'slow-stop' | 'fail-stop' | 'slow-fail-stop' | 'no-proof':
            preview_mode.write_text(args[1])
        case 'shot':
            subprocess.run(['grim', str(home / 'screenshots' / (args[2] + '.png'))], check=True)

elif args == ['paths', '--json']:
    event('paths')
    json_reply(state_file=str(state_path))
elif args == ['status', '--json']:
    event('status')
    json_reply()
elif args == ['theme', 'list', '--json']:
    event('catalog')
    current_mode = option(mode)
    if current_mode == 'old':
        sys.exit('unknown command: theme')
    same_name = 'Very long local theme name ' * 5
    ids = [slow, 'custom/edit', 'custom/invalid', 'custom/fork'] + [f'custom/theme-{i:03d}' for i in range(100)]
    ids.append(latest)
    if external_pending.exists():
        ids.insert(4, external)
    if current_mode == 'missing':
        ids.remove(slow)
    if current_mode == 'empty':
        ids = []
    current = '' if current_mode == 'broken-config' else configured()
    missing = current if current.startswith('custom/') and current not in ids else ''
    short = list(dict.fromkeys(([current] if current and not missing else []) + ['prism', 'horizon', 'none']))
    reply = dict(builtin_styles=[row('horizon', 'Horizon'), row('prism', 'Prism'), dict(id='none', name='None')],
                 custom_styles=[row(id, 'Horizon' if id == 'custom/fork' else same_name) for id in ids])
    if current_mode != 'legacy':
        reply.update(short_list=short, configured_style=current, missing_configured_style=missing,
                     configuration_error='fixture configuration error' if not current else '')
    if catalog_hold.exists():
        catalog_hold.unlink()
        event('catalog sampled')
        wait_release(catalog_release)
    json_reply(**reply)
elif args[:2] == ['theme', 'thumbnail']:
    id, rev = args[2], args[4]
    event(f'thumbnail {id} {rev[0]}' + (' retry' if '--retry' in args else ''))
    assert not id.startswith('custom/') or '--allow-custom' in args
    if option(thumb_mode) == id:
        thumb_mode.unlink()
        wait_release()
    thumb = dict(version=1, id=id, revision=rev)
    if rev != revision(id):
        json_reply(**thumb, status='obsolete')
    elif id == 'custom/invalid':
        invalid_failed.touch()
        json_reply(**thumb, status='failed_check', diagnostic=invalid_diagnostic)
    elif id == 'custom/edit' and rev.startswith('a'):
        json_reply(**thumb, status='failed_check', diagnostic='fixture shader check failed; edit the source and retry')
    elif id == 'prism' and '--retry' not in args:
        json_reply(**thumb, status='unavailable_renderer', diagnostic='fixture graphics backend missing; retry after repair')
    else:
        path = draw_still(id, rev)
        json_reply(**thumb, status='ready', path=str(path))
elif args[:3] == ['config', 'set', 'glow_style']:
    id = args[3]
    assert args[4:] == ['--json']
    event('begin ' + id)
    if id == slow:
        wait_release()
    if id == 'custom/invalid' or id == latest and fail_last.exists():
        fail_last.unlink(missing_ok=True)
        detail = 'failed preparation\nTheme check failed\nEdit the source' if id == latest else 'failed preparation'
        json_reply(saved=False, reloaded=False, error=detail)
        sys.exit(1)
    save(id)
    event('save ' + id)
    if offline_save.exists():
        offline_save.unlink()
        json_reply(saved=True, reloaded=False)
        sys.exit(0)
    if id == 'prism':
        json_reply(saved=True, reloaded=False, error='the running daemon did not reload')
        sys.exit(1)
    state(glow_style=id)
    reply = dict(saved=True, reloaded=True)
    if id.startswith('custom/'):
        reply['thumbnail_request'] = dict(id=id, revision=revision(id))
    if id == 'custom/fork':
        json_reply(**reply, error='fixture hotkey rejected')
        sys.exit(1)
    json_reply(**reply)
elif args[:1] == ['preview']:
    action = args[1]
    id = configured()
    behavior = option(preview_mode)
    conditional = action == 'stop' and len(args) == 5
    event(f'{"conditional-stop" if conditional else action} {id}')
    if action == 'stop' and behavior in ('fail-stop', 'slow-fail-stop'):
        preview_mode.unlink()
        if behavior == 'slow-fail-stop':
            wait_release()
        sys.exit('fixture preview stop failed')
    if behavior == 'slow-' + action:
        preview_mode.unlink()
        wait_release()
    session = next_session()
    if action == 'start':
        old = option(capture)
        snapshot = start_capture(int(old) if old else session)
        if behavior == 'late-state':
            preview_mode.unlink()
        else:
            state(**snapshot)
        event('started ' + id)
        reply = dict(ok=True, phase='preview', state=snapshot)
        if behavior != 'no-proof':
            reply['preview_session'] = dict(daemon_id=daemon, session=snapshot['session'], acquired=not old)
        else:
            preview_mode.unlink()
        json_reply(**reply)
    elif action == 'stop':
        if conditional and args[2:] != ['--if-session', daemon, option(capture)]:
            event('conditional ignored')
            json_reply(ok=True, phase=json.loads(state_path.read_text())['phase'])
        else:
            capture.unlink(missing_ok=True)
            state(phase='idle', preview_owner='', pid=1, session=session)
            event('stopped ' + id)
            json_reply(ok=True, phase='idle')
else:
    sys.exit(f'unexpected fixture command: {args}')
