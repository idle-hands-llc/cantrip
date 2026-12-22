# Picker CLI contract (thumbnail version 1)

`cantrip theme list --json` is passive. It retains `builtin_styles` and
`custom_styles` and their old fields. `short_list` is an ordered array of IDs
referencing those rows; do not recompute it. `configured_style` is the effective
local choice and `missing_configured_style` identifies a choice absent from the
catalog. `discovery_error` describes a custom-directory read failure, if any.
`configuration_error` describes a `config.toml` that failed to load. After a
validation error `configured_style` is still the decoded choice; after a read or
decode error it is empty, so show the error and no current choice, not a default.

The built-in row `none` turns the glow off. It has no `thumbnail`, cannot be drawn
or forked, and is always last in `short_list`.

Every other row's `thumbnail` and each successful `theme thumbnail` JSON reply use:

- `version: 1`, `id`, and `revision` (a lowercase SHA-256 hex string; empty if an
  unreadable source could not be fingerprinted). A custom revision fingerprints
  the editable bytes, not the daemon's currently loaded artifact.
- `status`: `unchecked`, `pending`, `ready`, `failed_check`,
  `unavailable_renderer`, or `obsolete` (the request no longer matches).
- `path`: an absolute local PNG path only when ready. The conversational still
  is 480×270. It may be pruned after the reply; refresh if image loading fails.
- `diagnostic`: an actionable diagnostic when available. A missing compiler or
  graphics backend is not a failed check of the source.

Ignore unversioned `status` and `error` when deciding what the current source
can draw. `running_session` labels those diagnostics separately; it carries no
source revision. Old CLIs may omit all additive fields.

Run `cantrip theme thumbnail ID --revision REV` asynchronously for missing
built-ins. To render custom thumbnails, pass `--allow-custom` for the exact
pairs shown when the user consented to running local shader code. Do not
rescan that batch or reuse its approval for edits or new files. Drop results
that do not match the displayed ID and revision. `--retry` bypasses the short
cooldown on unavailable dependencies and retries failed checks. Passive list
polling never launches a compiler or renderer.

`cantrip config set glow_style ID --json` returns `saved`, `reloaded` and, on
error, `error` (nonzero exit). `saved: true` with `reloaded: false` can mean an
ordinary offline save; an error distinguishes a failed reload. A saved custom
selection may include `thumbnail_request: {id, revision}`. It authorizes an
asynchronous `--allow-custom` request only for the prepared revision. Queue it
separately; selection and live preview do not depend on its result.

`cantrip preview start` can add `preview_session: {daemon_id, session, acquired}`.
Keep only an acquired proof for automatic close, not one returned when
refreshing an already-active preview. Use `cantrip preview stop --if-session
DAEMON_ID SESSION`; the daemon checks both values and ordinary ownership
atomically. No proof (including old-daemon responses) means no automatic stop.
`cantrip preview stop` retains its manual behavior.
