#!/usr/bin/env python3
"""Verify a real installed CLI, helper and QSB under an isolated non-root home."""
import io
from itertools import combinations
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

from PIL import Image

FIXTURES = Path(__file__).resolve().parent
REPO = FIXTURES.parents[2]
WIRE = REPO / 'internal/themes/testdata/render-v1.json'


def rgba(data):
    with Image.open(io.BytesIO(data)) as png:
        assert (png.format, png.mode, png.size) == ('PNG', 'RGBA', (1440, 270))
        png.load()
        return png.copy()


def sample(image, x, y, expected, tolerance=4):
    actual = image.getpixel((x, y))
    assert all(abs(a - b) <= tolerance for a, b in zip(actual, expected)), ((x, y), actual, expected)


def snapshot(*roots):
    return {path: (path.lstat().st_mode, os.readlink(path) if path.is_symlink() else
                   path.read_bytes() if path.is_file() else None)
            for root in roots for path in root.rglob('*')}


def main(cli, qsb):
    assert os.getuid() != 0
    cli, qsb = Path(cli).resolve(strict=True), Path(qsb).resolve(strict=True)
    helper = cli.parents[1] / 'lib/cantrip/cantrip-theme-render'
    with tempfile.TemporaryDirectory(prefix='cantrip-render-') as tmp:
        home = Path(tmp)
        runtime = home / 'runtime'
        runtime.mkdir(mode=0o700)
        env = dict(PATH=os.defpath, HOME=str(home), XDG_RUNTIME_DIR=str(runtime),
                   LC_ALL='C.UTF-8', LIBGL_ALWAYS_SOFTWARE='1', GALLIUM_DRIVER='llvmpipe',
                   MESA_SHADER_CACHE_DISABLE='true')
        # Never give the built-in route a compiler, even at Cantrip's fixed search paths.
        assert not any(os.access(path, os.X_OK) for path in
                       ('/usr/lib/qt6/bin/qsb', '/usr/lib64/qt6/bin/qsb', '/usr/bin/qsb', '/bin/qsb'))
        custom_env = env | {'CANTRIP_QSB': str(qsb)}

        def run(*args, environ=env, input=None, code=0, diagnostic=''):
            result = subprocess.run(args, env=environ, input=input, stdin=subprocess.DEVNULL if input is None else None,
                                    capture_output=True, timeout=25)
            assert result.returncode == code and diagnostic in result.stderr.decode(errors='replace'), (args, result)
            if code and args[0] == helper:
                assert not result.stdout, 'failure returned image bytes'
            return result.stdout

        def render(id, output, **kwargs):
            run(cli, 'theme', 'render', id, '--out', output, **kwargs)
            return rgba(output.read_bytes())

        paths = json.loads(run(cli, 'paths', '--json'))
        assert paths['install_prefix'] == str(cli.parents[1])
        assert Path(paths['daemon_sock']).parent == runtime
        assert not json.loads(run(cli, 'status', '--json', '--no-health'))['daemon_running']
        run(cli, 'setup', '--prepare')
        sources = Path(os.fsdecode(run(cli, 'theme', 'path').strip()))
        missing_example = sources / 'cantrip/spec.md'
        missing_example.unlink()
        (sources / 'positions.frag').write_bytes((FIXTURES / 'positions.frag').read_bytes())
        (sources / 'portable-pixels.frag').write_bytes((REPO / 'internal/themes/testdata/portable-pixels.frag').read_bytes())
        (sources / 'transparent.frag').write_text('vec4 render(Shape s) { return vec4(1.0, 0.0, 0.0, 0.0); }\n')
        (sources / 'broken.frag').write_text('vec4 render(Shape s) { return missing; }\n')
        config, state = home / '.config', home / '.local/state'
        before = snapshot(config, state, runtime)

        ids = [item['id'] for item in json.loads(run(cli, 'theme', 'list', '--json'))['builtin_styles'] if 'thumbnail' in item]
        assert len(ids) == len(set(ids)) == 17
        signatures = {}
        for id in ids:
            image = render(id, home / (id + '.png'))
            for x in (0, 480, 960):
                alpha = image.crop((x, 0, x + 480, 270)).getchannel('A')
                low, high = alpha.getextrema()
                assert low <= 2 and high >= 16, (id, x, low, high)
            signatures[id] = [image.getpixel((x, y))[3] for x in range(0, 1440, 8) for y in range(0, 270, 8)]
        for (first, a), (second, b) in combinations(signatures.items(), 2):
            assert max(abs(x - y) for x, y in zip(a, b)) >= 8, (first, second, 'indistinguishable draws')
        print('installed built-ins: distinct effects with transparent background in all 51 views without qsb', flush=True)

        output = home / 'requested.png'
        run(cli, 'theme', 'render', 'custom/positions', '--out', output, code=1, diagnostic='qsb unavailable')
        assert not output.exists()
        image = render('custom/positions', output, environ=custom_env)
        for x, level in zip((0, 480, 960), (26, 128, 230)):
            sample(image, x + 2, 2, (0, 0, 0, 0))
            sample(image, x + 48, 54, (26, 51, level, 128))
            sample(image, x + 104, 54, (255, 0, 0, 255))  # The gl_FragCoord.x marker must restart in each view.
            sample(image, x + 360, 27, (191, 26, level, 128))
        # Exercise a second fixture whose RGB and alpha depend on the palette,
        # rect, time, bands, extra and wave uniforms.
        image = render('custom/portable-pixels', home / 'portable.png', environ=custom_env)
        # The middle and outer frames must differ at the same local coordinate.
        left, middle, right = [image.getpixel((x + 177, 52)) for x in (0, 480, 960)]
        assert left[3] < middle[3] < right[3] and left[0] < right[0], (left, middle, right)
        image = render('custom/transparent', home / 'transparent.png', environ=custom_env)
        assert image.getchannel('A').getextrema() == (0, 0)
        assert not missing_example.exists(), 'successful PNG decoding recreated a missing author kit file'
        print('installed custom shaders: local coordinates, asymmetric straight RGBA, voice levels and intentional transparency', flush=True)

        cache = Path(paths['themes_cache_dir'])
        wire = json.loads(WIRE.read_text())
        request = json.dumps(wire).encode()
        rgba(run(helper, '--render-theme', input=request))

        copied_prefix = home / 'copied-renderer'
        copied_helper = copied_prefix / helper.relative_to(cli.parents[1])
        copied_helper.parent.mkdir(parents=True)
        shutil.copy2(helper, copied_helper)
        overlay_assets = Path('share/cantrip/overlay')
        installed_overlay, copied_overlay = cli.parents[1] / overlay_assets, copied_prefix / overlay_assets
        shutil.copytree(installed_overlay, copied_overlay, ignore=shutil.ignore_patterns('GlowEffect.qml'))
        assert not run(copied_helper, '--render-theme', input=request, code=2, diagnostic='GlowEffect.qml')
        shutil.copy2(installed_overlay / 'GlowEffect.qml', copied_overlay)
        (copied_overlay / 'edge-glow.frag.qsb').unlink()
        assert not run(copied_helper, '--render-theme', input=request, code=2, diagnostic='edge-glow.frag.qsb')

        for invalid in (wire | {'schema': 2}, wire | {'frames': wire['frames'][:2]}):
            run(helper, '--render-theme', input=json.dumps(invalid).encode(), code=1, diagnostic='request')
        run(helper, '--render-theme', input=b' ' * 8193, code=1, diagnostic='request')
        backend = home / 'backend-only.frag'
        backend.write_bytes(run(sys.executable, FIXTURES.parent / 'theme-swap/check.py', '--backend-only-fragment'))
        rejection = cache / ('rejected.' + 'd' * 64 + '.qsb')
        run(qsb, '-o', rejection, backend)
        rejection.chmod(0o600)
        custom_wire = dict(wire)
        del custom_wire['builtin_index']

        def draw_leaf(leaf, diagnostic, code=1):
            target = custom_wire | {'custom': {'cache_root': str(cache), 'leaf': leaf}}
            run(helper, '--render-theme', input=json.dumps(target).encode(), code=code, diagnostic=diagnostic)

        draw_leaf(rejection.name, 'graphics pipeline', code=3)
        broken = cache / ('invalid.' + 'b' * 64 + '.qsb')
        broken.write_bytes(b'not a QSB')
        broken.chmod(0o600)
        draw_leaf(broken.name, 'loaded QSB', code=3)
        link = cache / ('symlink.' + 'c' * 64 + '.qsb')
        link.symlink_to(rejection)
        draw_leaf(link.name, 'cache artifact')
        fifo = cache / ('fifo.' + 'a' * 64 + '.qsb')
        os.mkfifo(fifo, 0o600)
        draw_leaf(fifo.name, 'cache artifact')
        draw_leaf('../' + rejection.name, 'cache artifact')

        backend_output = home / 'backend.png'
        for settings in ({'QT_QUICK_BACKEND': 'software'},
                         {'__EGL_VENDOR_LIBRARY_FILENAMES': str(home / 'missing-egl.json')}):
            run(cli, 'theme', 'render', 'orbit', '--out', backend_output, code=1,
                environ=env | settings, diagnostic='renderer unavailable')
            assert not backend_output.exists()
        run(cli, 'theme', 'render', 'custom/broken', '--out', home / 'broken.png', code=1,
            environ=custom_env, diagnostic='custom/broken')
        sentinel = home / 'existing.png'
        sentinel.write_bytes(b'keep me')
        symlink = home / 'symlink.png'
        symlink.symlink_to(sentinel)
        read_only = home / 'read-only'
        read_only.mkdir(mode=0o500)
        for path in (sentinel, symlink, home / 'missing' / 'render.png', read_only / 'render.png'):
            run(cli, 'theme', 'render', 'orbit', '--out', path, code=1, diagnostic='choose a new file')
        assert not any(read_only.iterdir())
        assert sentinel.read_bytes() == b'keep me' and symlink.readlink() == sentinel
        assert not (home / 'broken.png').exists()
        assert snapshot(config, state, runtime) == before
        assert not any(runtime.iterdir()) and not json.loads(run(cli, 'status', '--json', '--no-health'))['daemon_running']
        print('request, native pipeline, software scenegraph, compile and output refusals left user and daemon state unchanged', flush=True)


if __name__ == '__main__':
    if not __debug__:
        sys.exit('Installed renderer proof requires Python assertions.')
    main(*sys.argv[1:])
