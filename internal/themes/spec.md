# Cantrip portable fragment API v1

<!-- Created by Cantrip. You can edit or remove this copy. `cantrip theme spec` prints the original. -->

A theme is one top-level `<slug>.frag` file, selected as `custom/<slug>`.
A slug starts with a lowercase ASCII letter or digit and contains at most 32
lowercase ASCII letters, digits or hyphens. Implement `vec4 render(Shape s)`
and return straight RGB and alpha, each in [0,1]. Cantrip applies opacity and
premultiplies once. Local GLSL helpers are allowed; do not use `#version`,
external includes, raw uniforms, additional bindings, `main`, or native
platform entry points. Treat themes as trusted local GPU code; Cantrip does not
sandbox shaders at draw time.

## Author loop

```sh
cantrip theme path
cantrip theme new my-trace                   # or: cantrip theme fork horizon my-trace
cantrip theme check my-trace
cantrip theme dev my-trace --sim --target monitor
# Press Ctrl-C to leave development preview before saving:
cantrip config set glow_style custom/my-trace
```

`theme list --json` lists built-ins and discovered custom IDs without compiling.
`theme check` also accepts `custom/my-trace` or an explicit local `.frag` path.
Pass the real path to a regular `.frag` file; neither the file nor its parent
directories may be symlinks.
Checking or preparing a theme verifies compilation/translation, not that the
renderer drew it. Linux custom themes use Qt 6 `qsb` (`CANTRIP_QSB` can name the
executable). On macOS, `glslangValidator` and `spirv-cross` are opt-in for
custom themes (`brew install glslang spirv-cross`). Built-ins do not need these
tools at runtime.

Development preview needs a running daemon and overlay. Without `--sim`, it
uses live microphone input; with it, the speech data repeats without audio or
recognition. The connection owns preview until it closes or dictation starts.
A source compilation failure during a hot edit keeps the previous working
visualization when available. **Linux limitation:** if Qt loads a compiled
shader and the graphics backend then rejects it, the glow stays blank until
you choose another theme or save a valid edit during development preview. In
`journalctl --user -u cantrip-overlay.service`, look for the Qt backend error
and the preceding QSB load line with the style ID. On macOS, renderer errors
are in Console under subsystem `dev.idlehands.cantrip`, category `themes`.

The daemon and CLI must agree on `themes_dir` and `themes_cache_dir` from
`cantrip paths --json`. Keep the editable sources and derived cache separate.
`theme path`, `new` and `fork` can create this guide but do not overwrite an
existing copy or source. Before downgrading, run
`cantrip config set glow_style horizon` and clear any custom `CANTRIP_GLOW_STYLE`
override from the app or service environment. Keep your source files.

## Shape

Coordinates are in top-left logical pixels, x right and y down.

| Type | Fields |
| --- | --- |
| `vec2` | `px`: monitor point; `rp`: target origin; `rs`: target size; `hf`: half-size; `rel`: center-relative point. |
| `float` | `sd`: rounded-box signed distance (negative inside); `inside`: smoothed coverage; `nx`, `ny`: clamped normalized target coordinates. |
| `float` | `dB`, `dT`: distances from the bottom and top; `dIn`, `dOut`: nonnegative inside and outside depths; `cr`: corner radius; `room`: minimum margin to the monitor edge. |
| `float` | `lv`: normalized level; `t`: time in seconds; `hold`: release envelope; `light`: light theme flag; `onset`: transient; `flow`: energy phase. |
| `vec4` | `bands`: low, low-mid, high-mid, air, all in [0,1]. |
| `vec3` | `acc`, `sec`, `hi`, `warm`: accent, secondary, highlight and warm RGB palette. |

## Helpers

```glsl
const float PI, TAU;
float sdRoundedBox(vec2 p, vec2 halfSize, float radius);
float sdSegment(vec2 p, vec2 a, vec2 b);
vec3 themeTriBlend(float t, vec3 c1, vec3 c2, vec3 c3);
float hash1(float n);
float hash2(vec2 p);
float vnoise(vec2 p);
float fbm(vec2 p);
float ridgedFbm(vec2 p);
vec3 oklch(float L, float C, float hueRadians);
float waveAt(int index);             // 0–31, signed sample
float sampleWave(float position);   // 0–1, cubic interpolation
float perimeterSym(vec2 rel, vec2 halfSize); // bottom-center 0 to top-center 1
```

```glsl
vec4 render(Shape s) {
    float trace = sampleWave(s.nx) * (0.06 + 0.28 * s.lv);
    float glow = exp(-abs(s.ny - 0.5 + trace) * 35.0);
    return vec4(mix(s.acc, s.hi, s.onset), glow * s.inside * 0.75);
}
```
