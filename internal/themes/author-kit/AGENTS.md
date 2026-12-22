# Cantrip theme author kit

Run `cantrip theme path` to print the editable `themes_dir`. This kit is in its
`cantrip/` subdirectory: read `spec.md` for the portable fragment API and
`builtin/*.frag` for the actual built-in artwork.

Cantrip refreshes these managed examples. Make edits in a top-level `<slug>.frag`
file instead; the top-level `README.md` and custom sources belong to the user.
Files inside `cantrip/` are not discovered as custom themes. If Cantrip reports
a conflict in the kit, move the conflicting entry aside and retry with
`cantrip theme path`.

Treat fragments as trusted local GPU code. They are not sandboxed at draw time;
use and run only artwork you trust. Do not read setup records or include private
configuration in a theme. A shader only needs its own source and the API in
`spec.md`.

1. Create a starter with `cantrip theme new my-trace` or copy artwork with
   `cantrip theme fork horizon my-trace`. Edit the new `my-trace.frag`.
2. Run `cantrip theme check my-trace`. This checks compilation/translation,
   not whether a GPU drew the expected pixels.
3. Run `cantrip theme render custom/my-trace --out frame.png` at a fresh output
   path. Inspect the PNG from left to right at quiet, conversational and loud
   levels before calling the artwork done.
4. Optionally run `cantrip theme dev my-trace --sim --target monitor` with the
   daemon and overlay running. `--sim` does not use a microphone or recognition;
   Ctrl-C leaves the preview. Save a checked choice only when requested with
   `cantrip config set glow_style custom/my-trace`.
