#!/usr/bin/env python3
"""Drive the installed-layout overlay on a disposable Wayland display."""
import hashlib
import json
import os
from pathlib import Path
import socket
import subprocess
import sys
import time

# Valid QSB with SPIR-V only: ShaderEffect loads it, but native OpenGL cannot draw it.
BACKEND_ONLY_FRAGMENT = '''#version 440
layout(location = 0) out vec4 color;
layout(std140, binding = 0) uniform buf { mat4 qt_Matrix; float qt_Opacity; };
void main() { color = vec4(qt_Opacity); }
'''
if sys.argv[1:] == ['--backend-only-fragment']:
    sys.stdout.write(BACKEND_ONLY_FRAGMENT)
    sys.exit(0)

home, runtime = Path('/proof-home'), Path('/proof-runtime')
cache_home = home / 'cache #1'
config_home, state_home = home / '.config', home / '.local/state'
prefix = Path('/stage/usr')
cli = state_home / 'cantrip/cli'
if (os.environ.get('THEME_PROOF_FIXTURE') != '1'
        or os.environ.get('HOME') != str(home)
        or os.environ.get('XDG_RUNTIME_DIR') != str(runtime)
        or os.environ.get('XDG_CACHE_HOME') != str(cache_home)
        or os.environ.get('XDG_CONFIG_HOME') != str(config_home)
        or os.environ.get('XDG_STATE_HOME') != str(state_home)
        or os.environ.get('WAYLAND_DISPLAY') != 'wayland-1' or os.environ.get('WAYLAND_SOCKET')
        or any(key.startswith('CANTRIP') for key in os.environ)
        or any(path.resolve() != path for path in (home, runtime, cache_home, config_home, state_home, runtime / 'wayland-1'))):
    sys.exit('theme proof requires disposable fixture roots; run overlay/tests/theme-swap/run.sh')

assert cli.resolve() == prefix / 'bin/cantrip' and not (home / '.local/bin/cantrip').exists()
paths = json.loads(subprocess.check_output([cli, 'paths', '--json']))
assert paths['install_prefix'] == str(prefix)
assert paths['overlay_dir'] == str(prefix / 'share/cantrip/overlay')
setup = json.loads(subprocess.check_output([cli, 'status', '--json', '--no-health']))['setup']
assert setup['outcomes']['config'] == 'completed'
cache = cache_home / 'cantrip/themes'
sources = config_home / 'cantrip/themes'
expected = dict(themes_cache_dir=cache, themes_dir=sources, config_path=config_home / 'cantrip/config.toml',
                daemon_sock=runtime / 'cantrip.sock', overlay_sock=runtime / 'cantrip-overlay.sock')
if any(paths.get(key) != str(path) or path.resolve() != path for key, path in expected.items()):
    sys.exit('theme proof requires disposable fixture roots; unexpected cantrip path')
assert hashlib.sha256(os.fsencode(cache)).hexdigest() == paths['themes_cache_id']
sources.mkdir(mode=0o700, parents=True, exist_ok=True)
colors = [(1, 0, 0), (0, 1, 0), (0, 0, 1)]
artifacts = []
for slug, rgb in zip(('pulse', 'pulse', 'other'), colors):
    old_leaves = set(cache.glob('*.qsb'))
    (sources / (slug + '.frag')).write_text('vec4 render(Shape s) { return vec4(%s, 1.0); }\n' % ', '.join(map(str, rgb)))
    (sources / (slug + '.frag')).chmod(0o600)
    subprocess.run([cli, 'config', 'set', 'glow_style', 'custom/' + slug], check=True)
    leaf, = set(cache.glob('*.qsb')) - old_leaves
    artifacts.append(leaf)
red, green, blue = artifacts
bad = cache / ('pulse.' + 'a' * 64 + '.qsb')
bad.write_bytes(b'Not a serialized QShader')
bad.chmod(0o600)

external = home / 'external.qsb'
external.write_bytes(blue.read_bytes())
link = cache / ('pulse.' + 'b' * 64 + '.qsb')
link.symlink_to(external)
fifo = cache / ('pulse.' + 'c' * 64 + '.qsb')
os.mkfifo(fifo, mode=0o600)


def screenshot():
    data = subprocess.check_output(['grim', '-t', 'ppm', '-'])
    _, dimensions, depth, pixels = data.split(b'\n', 3)
    assert depth == b'255'
    w, h = map(int, dimensions.split())
    middle = (h // 2 * w + w // 2) * 3
    return tuple(pixels[middle:middle + 3])


def wait_for(label, expected):
    deadline = time.monotonic() + 5
    while True:
        got = screenshot()
        if all(abs(a - b) < 8 for a, b in zip(got, expected)):
            print(f'{label}: {got}', flush=True)
            return
        assert time.monotonic() < deadline, (label, expected, got)
        time.sleep(0.1)


peer = socket.socket(socket.AF_UNIX)
for _ in range(100):
    try:
        peer.connect(paths['overlay_sock'])
        break
    except (FileNotFoundError, ConnectionRefusedError):
        time.sleep(0.05)
else:
    raise AssertionError('overlay socket never opened')


def frame(style, leaf=None, session=1, preview='dev', state='listening', send=True, **extra):
    msg = dict(state=state, style=style, monitor='*', rect=[20, 20, 88, 56], level=0.5)
    if session:
        msg.update(session=session, preview=preview)
    if leaf:
        msg.update(shader=leaf.name, shader_cache=paths['themes_cache_id'])
    wire = (json.dumps(msg | extra) + '\n').encode()
    if send:
        peer.sendall(wire)
    return wire


def diagnostic(text, occurrences=1):
    deadline = time.monotonic() + 5
    log = home / 'overlay.log'
    while log.read_text(errors='replace').count(text) < occurrences:
        assert time.monotonic() < deadline, (text, log.read_text(errors='replace'))
        time.sleep(0.05)


on_red, on_green = (255, 0, 0), (0, 255, 0)
background = screenshot()
frame('horizon')
# Only the first frame pays for the cold packaged pipeline and first buffer
# swap. On a contended software renderer these can outlast the warm-swap budget.
started = time.monotonic()
while screenshot() == background:
    assert time.monotonic() - started < 25, ('packaged horizon did not draw', background,
                                             (home / 'overlay.log').read_text(errors='replace'))
    time.sleep(0.1)
print(f'packaged horizon first draw after {time.monotonic() - started:.2f}s', flush=True)
time.sleep(0.6)
horizon = screenshot()
frame('custom/pulse', red)
wait_for('first custom effect', on_red)
red.unlink()
frame('custom/pulse', bad)
diagnostic('rejected QSB')
wait_for('bad edit after pruning the red cache file', on_red)
frame('custom/pulse', link)
diagnostic(link.name)
wait_for('symlink is never rendered', on_red)
frame('custom/pulse', fifo)
diagnostic(fifo.name)
wait_for('FIFO is never opened by ShaderEffect', on_red)
frame('custom/pulse', green)
wait_for('valid edit', on_green)
frame('custom/pulse', green, shader=str(external))
diagnostic('invalid QSB leaf')
wait_for('absolute path in a frame is never rendered', on_green)
frame('custom/pulse', green, session=2, preview='', shader_cache='0' * 64)
diagnostic('cache does not match')
wait_for('cache mismatch in regular session falls back to horizon', horizon)
frame('custom/other', blue, session=2, preview='')
wait_for('switch to another custom style', (0, 0, 255))
frame('horizon', blue, session=2)
wait_for('built-in ignores shader metadata', horizon)
frame('custom/pulse', green, session=2)
wait_for('return to a previously loaded URL', on_green)
frame('custom/pulse', session=0)
wait_for('old sender without shader clears custom effect', horizon)
frame('custom/pulse', green, session=3)
wait_for('new dev session', on_green)
frame('horizon', session=3, state='idle', instant=True)
frame('custom/pulse', green, session=3)
wait_for('idle is terminal for its session', background)
# Replace before the async check can complete; the new URL must never be loaded.
obsolete = cache / ('other.' + 'e' * 64 + '.qsb')
obsolete.write_bytes(blue.read_bytes())
obsolete.chmod(0o600)
peer.sendall(frame('custom/other', obsolete, session=4, send=False)
             + frame('custom/pulse', green, session=4, send=False))
wait_for('replacement supersedes outstanding validation', on_green)
time.sleep(0.25)
assert max(abs(a - b) for a, b in zip(screenshot(), on_green)) < 8
assert obsolete.name not in (home / 'overlay.log').read_text(errors='replace')
print('no stale effect after switching', flush=True)
green.unlink()
frame('custom/pulse', green, session=5, preview='')
wait_for('missing artifact falls back in next regular session', horizon)
peer.close()
peer = socket.socket(socket.AF_UNIX)
peer.connect(paths['overlay_sock'])
frame('custom/other', blue, session=1)
wait_for('reconnected peer may reset session numbering', (0, 0, 255))

missing = cache / ('other.' + 'f' * 64 + '.qsb')
frame('custom/other', missing, session=1)
diagnostic(missing.name)
wait_for('failed edit keeps the working effect on the same connection', (0, 0, 255))
peer.close()
peer = socket.socket(socket.AF_UNIX)
peer.connect(paths['overlay_sock'])
frame('custom/other', missing, session=1)
diagnostic(missing.name, occurrences=2)
wait_for('same style and session on reconnect cannot retain the old effect', horizon)

# Reconnect with exactly the last failed request after installing its artifact.
missing.write_bytes(blue.read_bytes())
missing.chmod(0o600)
peer.close()
peer = socket.socket(socket.AF_UNIX)
peer.connect(paths['overlay_sock'])
frame('custom/other', missing, session=1)
wait_for('identical failed request is revalidated on reconnect', (0, 0, 255))

# Deliberately bypass the Go compiler flags: this is valid QSB with SPIR-V
# but no GLSL backend variant. Qt accepts it before OpenGL rejects it.
source = home / 'backend-only.frag'
source.write_text(BACKEND_ONLY_FRAGMENT)
no_gl = cache / ('other.' + 'd' * 64 + '.qsb')
subprocess.run(['/usr/lib64/qt6/bin/qsb', '-o', no_gl, source], check=True)
no_gl.chmod(0o600)
frame('custom/other', no_gl, session=1)
diagnostic('No GLSL shader code found')
wait_for('known Qt limitation: backend-only rejection leaves blank', background)
frame('custom/other', blue, session=1)
on_blue = (0, 0, 255)
wait_for('known good loads again after backend rejection', on_blue)
for session in range(1, 6):
    if session != 1:
        frame('custom/other', blue, session=session)
        wait_for('custom effect restored for another fade', on_blue)
    frame('horizon', session=session, state='idle')
    deadline = time.monotonic() + 5
    faded = None
    while True:
        got = screenshot()
        if got == background:
            break
        opacity = (got[2] - background[2]) / (on_blue[2] - background[2])
        assert all(abs(g - (b + opacity * (c - b))) < 8 for g, b, c in zip(got, background, on_blue)), (
            'non-custom pixel during fade (Horizon flash)', got, background)
        if 0.05 < opacity < 0.95:
            faded = got
        assert time.monotonic() < deadline, ('custom effect did not fade out', got)
        time.sleep(0.005)
    if faded is not None:
        print(f'custom effect faded through {faded} to background {got}', flush=True)
        break
else:
    raise AssertionError('custom effect disappeared without a visible fade in five attempts')
peer.close()
