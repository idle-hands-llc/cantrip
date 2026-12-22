#!/usr/bin/env python3
"""Check the staged CLI's thumbnail protocol with the actual headless Qt helper."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys

from PIL import Image

home = Path('/thumbnail-home')
cli = '/stage/usr/bin/cantrip'
roots = {'XDG_CONFIG_HOME': 'config', 'XDG_STATE_HOME': 'state', 'XDG_CACHE_HOME': 'cache', 'XDG_RUNTIME_DIR': 'runtime'}
if (os.environ.get('THEME_PROOF_FIXTURE') != '1' or Path.home() != home or home.resolve() != home
        or any(k in os.environ for k in ('DISPLAY', 'WAYLAND_DISPLAY', 'WAYLAND_SOCKET'))
        or any(os.environ.get(key) != str(home / leaf) or (home / leaf).resolve() != home / leaf
               for key, leaf in roots.items()) or os.getuid() == 0):
    sys.exit('thumbnail proof requires disposable fixture roots; run overlay/tests/theme-swap/run.sh')


def run(*args, **kwargs):
    return subprocess.run([cli, *args], check=True, capture_output=True, timeout=40, **kwargs).stdout


def catalog():
    data = json.loads(run('theme', 'list', '--json'))
    return {row['id']: row['thumbnail'] for row in data['builtin_styles'] + data['custom_styles'] if 'thumbnail' in row}


def draw(ref, *args, **kwargs):
    reply = json.loads(run('theme', 'thumbnail', ref['id'], '--revision', ref['revision'], *args, **kwargs))
    assert all(reply[key] == ref[key] for key in ('id', 'revision', 'version')), reply
    return reply


paths = json.loads(run('paths', '--json'))
assert paths['install_prefix'] == '/stage/usr' and not Path(paths['daemon_sock']).exists()
assert not json.loads(run('status', '--json', '--no-health'))['daemon_running']
sources = Path(paths['themes_dir'])
assert sources == home / 'config/cantrip/themes' and sources.resolve() == sources
sources.mkdir(mode=0o700, parents=True)
source = sources / 'proof.frag'
source.write_text('vec4 render(Shape s) { return missing; }\n')
initial = catalog()
cache = Path(paths['themes_cache_dir'])
old = initial['custom/proof']
assert old['status'] == 'unchecked' and not cache.exists()
assert draw(old)['status'] == 'unchecked' and not cache.exists()
assert draw(old, '--allow-custom')['status'] == 'failed_check'
source.write_text('vec4 render(Shape s) { return vec4(0.25, s.lv, 0.75, 0.5); }\n')
fixed = catalog()['custom/proof']
assert fixed['revision'] != old['revision'] and fixed['status'] == 'unchecked'
assert draw(old, '--allow-custom')['status'] == 'obsolete'
builtin = initial['prism']
unavailable = draw(builtin, env=os.environ | {'QT_QUICK_BACKEND': 'software'})
assert unavailable['status'] == 'unavailable_renderer' and unavailable['diagnostic']
still = draw(builtin, '--retry')
assert still['status'] == 'ready', still
path = Path(still['path'])
mtime = path.stat().st_mtime_ns
assert catalog()['prism'] == draw(builtin) == still and path.stat().st_mtime_ns == mtime
built_in = Image.open(path).convert('RGBA')
assert built_in.size == (480, 270) and built_in.getchannel('A').getextrema()[1] > 16
shutil.copyfile(path, home / 'still.png')
custom = draw(fixed, '--allow-custom')
assert custom['status'] == 'ready', custom
custom_png = Image.open(custom['path']).convert('RGBA')
pixel = custom_png.getpixel((240, 135))
assert custom_png.size == (480, 270) and all(abs(x-y) <= 4 for x, y in zip(pixel, (64, 128, 191, 128))), pixel
strip = home / 'strip.png'
run('theme', 'render', fixed['id'], '--out', strip)
strip_png = Image.open(strip).convert('RGBA')
levels = [strip_png.getpixel((x + 240, 135))[1] for x in (0, 480, 960)]
assert levels[0] + 30 < levels[1] < levels[2] - 30 and abs(pixel[1] - levels[1]) <= 4, levels
assert not Path(paths['daemon_sock']).exists() and not Path(paths['config_path']).exists()
print('staged Qt thumbnails: headless pixels, warm cache, failure/retry, revision-bound consent and no daemon/config changes')
