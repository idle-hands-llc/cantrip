# Private offscreen renderer protocol (schema 1)

This is an installed CLI/helper contract, not a public command or an API for
passing files to a renderer. The CLI executes a sibling `CantripApp` inside
`Contents/MacOS` on Mac, or `<prefix>/lib/cantrip/cantrip-theme-render` on Linux,
with the single argument `--render-theme`. It sends one UTF-8 JSON object on
stdin (at most 8192 bytes) and closes stdin. There is no daemon, window, or other
input. Both hosts use their packaged shader and the ordinary overlay's shader
uniform and premultiplied blend contract. The Linux helper gets the built-in
QSB from `<prefix>/share/cantrip/overlay/edge-glow.frag.qsb` relative to itself.

- `schema`: integer `1`. Reject unsupported versions.
- `width`, `height`: the size of each view, `480` and `270` in schema 1.
- Exactly one of `builtin_index` (integer 0–16 in shader dispatch order, **not**
  catalog order) or `custom` (`cache_root` and `leaf`). The root is the Go
  Store's absolute cache directory. Open a nonempty, user-owned regular `0600`
  artifact of at most 4 MiB under the real, user-owned `0700` directory, with
  no symlinks. The leaf is a canonical `[a-z0-9][a-z0-9-]{0,31}`
  slug, a dot, 64 lowercase hex digits, and `.msl` on Mac / `.qsb` on Linux.
  Do not interpret it as a path or URL. Go prepares and holds the revision's
  pin until the helper has completed and the readback has been validated.
- `uniforms`: finite numbers `opacity`, `time`, `radius`, and four-number arrays
  `rect` (x, y, width, height), `accent`, `secondary`, `highlight`, `warm` (RGBA).
- `frames`: three objects in left-to-right order. Each has `level`, `bands`
  (four numbers), `extra` (hold, light, onset, flow), and `wave` (32 numbers,
  in order; `u_w0` through `u_w7` are successive groups of four). All values must
  be finite. In Qt, `opacity` maps to `qt_Opacity`, `width` / `height` become
  `u_resolution`, and `u_style` is `builtin_index` or zero for a custom shader.
  Other shader uniforms use the `u_` prefix. Use the Go-provided values, not
  native defaults or time/audio/environment values.

[`testdata/render-v1.json`](testdata/render-v1.json) is a request emitted for
`orbit` and checked by Go. To exercise the custom request shape, replace
`builtin_index` with `"custom":{"cache_root":"/absolute/cache/root","leaf":"<validated artifact leaf>"}`
using an artifact for the actual graphics backend.

Write only one RGBA8 PNG (maximum 2 MiB) to stdout on success, exactly 1440×270.
Render on transparent black and encode straight RGBA with a top-left origin
(PNG convention); convert from premultiplied native readback as needed. Each
view has its own local coordinates. The recipe renders quiet (0.1),
conversational (0.5) and loud (0.9); the conversational view is the middle
480×270 region. A successful transparent draw is valid. A native shader or
pipeline rejection must fail, independently of the pixel alpha; no fallback
style or blank success on failure. On failure, use bounded diagnostics on
stderr (8 KiB retained by Go). Exit 2 for an unavailable graphics backend or
missing installed renderer resources, exit 3 for an identified shader or
pipeline rejection, and exit 1 for other failures. Only exit 3 can record a
failed shader check for a custom draw; exit 1 and exit 2 remain retryable.
Never put diagnostics on stdout. Go imposes a 10-second helper deadline and
validates the completed PNG before publishing it.
