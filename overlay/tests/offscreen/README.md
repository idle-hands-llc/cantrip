# Qt Quick offscreen draw proof

Run from the worktree root on Linux (a disposable container works). Use a C++17
compiler, pkg-config, Qt 6 Quick and OpenGL development libraries, Qt's EGLFS
platform plugin, `qsb`, Mesa with llvmpipe, and Python 3. For example, on Fedora
use `qt6-qtdeclarative-devel`, `qt6-qtshadertools-devel`, `mesa-libEGL`, and
`mesa-dri-drivers` alongside the build tools. On Arch, `qsb` is typically
`/usr/lib/qt6/bin/qsb`.

```bash
set -euo pipefail
for key in ${!CANTRIP@}; do unset "$key"; done
out=$(mktemp -d)
trap 'rm -rf "$out"' EXIT
timeout 30s c++ -std=c++17 -fPIC -Wall -Wextra -Werror -o "$out/qt-draw-proof" \
  overlay/tests/offscreen/qt-draw-proof.cpp $(pkg-config --cflags --libs Qt6Quick Qt6OpenGL)
timeout 65s python3 overlay/tests/offscreen/check.py "$out/qt-draw-proof" /usr/lib64/qt6/bin/qsb
```

The runner gives its children a fresh environment and private home and runtime
paths. It does not start a compositor, X server, or Cantrip daemon, create a
native window, or take a screenshot. Qt EGLFS runs over Mesa surfaceless EGL;
`/dev/null` satisfies the platform plugin's framebuffer open without accessing a
real framebuffer. The proof requires the OpenGL backend and the actual
llvmpipe GL renderer, not Qt Quick's software scenegraph. This EGLFS route needs
Mesa's no-config context support; the plugin can log a missing screen/EGLConfig
while the offscreen context still works.

The oracle draws and reads a 96×64 RGBA texture via `QQuickRenderControl`. It
checks asymmetric top-left-origin samples (with tolerance) for geometry, opacity
and premultiplied channels. A second QSB intentionally writes zero alpha
throughout and must succeed. The third QSB uses the exact SPIR-V-only fixture
from [theme-swap](../theme-swap/check.py). It must reach `ShaderEffect.Compiled`
but exit with a rejection and no image bytes. The distinguishing signal is Qt
Quick's native graphics-pipeline warning during the draw, independently of
readback; QSB compilation, `ShaderEffect.status`, and pixel alpha alone cannot
establish this distinction.

This is not a production helper or wire protocol. The EGLFS behavior and Qt
warning are implementation details: rerun all three cases when changing Qt or
Mesa rather than assuming another backend or Qt build behaves the same way.
