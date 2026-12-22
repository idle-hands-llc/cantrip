#!/usr/bin/env python3
"""Exercise real Qt Quick frames without a window server or Cantrip daemon."""
import os
from pathlib import Path
import subprocess
import sys
import tempfile


WIDTH, HEIGHT = 96, 64
FIXTURES = Path(__file__).resolve().parent


def sample(pixels, x, y, expected):
    offset = (y * WIDTH + x) * 4
    actual = tuple(pixels[offset:offset + 4])
    assert all(abs(a - e) <= 3 for a, e in zip(actual, expected)), ((x, y), actual, expected)
    print(f'pixel ({x}, {y}): {actual} (expected {expected})')


def main(proof, qsb):
    proof, qsb = str(Path(proof).resolve()), str(Path(qsb).resolve())
    with tempfile.TemporaryDirectory(prefix='cantrip-offscreen-proof-') as tmp:
        root = Path(tmp)
        for name in ('home', 'runtime'):
            (root / name).mkdir(mode=0o700)
        # Launch only qsb and the proof executable, with no inherited display,
        # session bus, or Cantrip paths. There are no sockets in the runtime dir.
        env = dict(PATH=os.defpath, LC_ALL='C.UTF-8', HOME=str(root / 'home'),
                   XDG_RUNTIME_DIR=str(root / 'runtime'),
                   QT_QPA_PLATFORM='eglfs', QT_QPA_EGLFS_INTEGRATION='none',
                   QT_QPA_EGLFS_FB='/dev/null', QT_QPA_EGLFS_DISABLE_INPUT='1',
                   QT_QPA_EGLFS_WIDTH=str(WIDTH), QT_QPA_EGLFS_HEIGHT=str(HEIGHT),
                   QT_QPA_EGLFS_PHYSICAL_WIDTH='25', QT_QPA_EGLFS_PHYSICAL_HEIGHT='17',
                   QT_FORCE_STDERR_LOGGING='1', EGL_PLATFORM='surfaceless',
                   LIBGL_ALWAYS_SOFTWARE='1', GALLIUM_DRIVER='llvmpipe')
        source = root / 'backend-only.frag'
        source.write_bytes(subprocess.check_output(
            [sys.executable, FIXTURES.parent / 'theme-swap/check.py', '--backend-only-fragment'],
            env=env, timeout=10))
        for name in ('visible', 'transparent', 'backend-only'):
            flags = ['--glsl', '100 es,120,150'] if name != 'backend-only' else []
            subprocess.run([qsb, *flags, '-o', root / f'{name}.qsb',
                            source if name == 'backend-only' else FIXTURES / f'{name}.frag'],
                           check=True, env=env, timeout=10)

        def draw(name):
            result = subprocess.run([proof, FIXTURES / 'Effect.qml', root / f'{name}.qsb'],
                                    env=env, capture_output=True, timeout=10)
            stderr = result.stderr.decode(errors='replace')
            print(f'{name}: exit {result.returncode}\n{stderr}', end='')
            assert any(line.startswith('OpenGL renderer: llvmpipe') for line in stderr.splitlines()), (
                'did not reach Mesa software OpenGL')
            return result, stderr

        visible, _ = draw('visible')
        assert visible.returncode == 0 and len(visible.stdout) == WIDTH * HEIGHT * 4
        # Premultiplied RGBA at asymmetric points in all four quadrants.
        sample(visible.stdout, 12, 8, (96, 0, 0, 96))
        sample(visible.stdout, 36, 8, (0, 48, 0, 96))
        sample(visible.stdout, 12, 28, (0, 0, 72, 96))
        sample(visible.stdout, 76, 51, (96, 48, 72, 96))

        transparent, _ = draw('transparent')
        assert transparent.returncode == 0 and transparent.stdout == bytes(WIDTH * HEIGHT * 4)
        rejected, stderr = draw('backend-only')
        assert rejected.returncode == 3 and not rejected.stdout
        assert 'No GLSL shader code found' in stderr
        print('Mesa offscreen proof: visible pixels, transparent success, native pipeline rejection')


if __name__ == '__main__':
    if not __debug__:
        sys.exit('Offscreen proof requires Python assertions; remove -O and unset PYTHONOPTIMIZE.')
    main(*sys.argv[1:])
