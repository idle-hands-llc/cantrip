# Overlay theme protocol

Each line on the overlay socket is a complete JSON frame. The existing state,
geometry, level, bands and waveform fields are unchanged. `style` is the
requested built-in ID or the namespaced ID `custom/<slug>`, not a statement about
what the GPU drew.

- `shader` is present for a prepared custom artifact. It is a **filename only**:
  `[a-z0-9][a-z0-9-]{0,31}\.[a-f0-9]{64}\.(qsb|msl)`. The slug must match the
  custom ID and the suffix must be `.qsb` on Linux or `.msl` on macOS. Do not use
  absolute paths, remote URLs, path components, symlinks or nonregular files.
  A built-in style or absent/empty `shader` clears the custom request, including
  on frames from older senders.
- `shader_cache` matches `themes_cache_id` from `cantrip paths --json`: lowercase
  SHA-256 hex of the `themes_cache_dir` string. Resolve that interface locally
  using the daemon launch environment. Compare the fingerprint before opening
  the leaf beneath that private cache; if the environments disagree, fall back
  and log the mismatch. A frame cannot choose the consumer's cache root.
- `session` identifies the increasing capture generation within one daemon
  lifetime. An idle frame clears its generation and any older one; coalescing
  may skip whole generations. Do not treat it as globally unique across daemon
  restarts. `preview` is `picker` or `dev` for a preview frame and is otherwise
  absent. These two fields are optional for older senders.

Do not reload the same artifact on every frame. Native pipeline/effect loading
is asynchronous and must be checked against the current request on completion.
A rejected custom effect falls back to horizon, or the same development
preview's previous working effect. The renderer owns loaded resources and its
readiness; compiler success is not a renderer acknowledgment.

`cantrip theme list --json` returns `builtin_styles` in picker order and
`custom_styles` sorted by ID. Each row has `id`, `name`, `status`, optional
`source_path` (custom rows) and `error` (if known). `status` is `builtin`,
`unchecked`, `prepared` or `error`. Custom status, when available, is the last
known result for this ID in the daemon with matching roots; listing does not
compile a source. Use `id`, not `name`, as the picker key.

In daemon state, `glow_style` is the configured choice (after any environment
override); `requested_style` is the latest active overlay request. `theme_style`,
`theme_status` and `theme_error` describe preparation separately from
`last_error` for capture, recognition and delivery. `preview_owner` is `picker`
or `dev`; `preview_mode` is `live` or `synthetic`. Picker preview commands do
not take over or stop a development preview.
