"""Disposable Linux release check; see docs/release-checklist.md for the mounts."""

import json
import os
from pathlib import Path
import shlex
import shutil
import signal
import subprocess
from tempfile import TemporaryDirectory
import time
from urllib.error import URLError
from urllib.request import urlopen


with TemporaryDirectory(prefix="cantrip-asr-") as tmp:
    home = Path(tmp)
    # Follow the staged unit without needing a systemd user session in the container.
    lines = Path("/cantrip-asr.service").read_text().splitlines()
    (command,) = (shlex.split(line.removeprefix("ExecStart=")) for line in lines if line.startswith("ExecStart="))
    (venv,) = (line.split("=", 2)[2] for line in lines if line.startswith("Environment=UV_PROJECT_ENVIRONMENT="))
    cache = home / ".cache"
    environment = Path(venv.replace("%C", str(cache)))
    env = dict(os.environ, HOME=str(home), XDG_CACHE_HOME=str(cache), UV_PROJECT_ENVIRONMENT=str(environment))
    project = Path(command[command.index("--project") + 1])
    assert not cache.exists() and os.statvfs(project).f_flag & os.ST_RDONLY, "expected a cold cache and read-only stage"
    assert environment.is_relative_to(cache), "expected uv to put the environment under the user cache"
    print(subprocess.check_output([command[0], "--version"], text=True).strip(), flush=True)
    with subprocess.Popen(command, env=env, start_new_session=True) as server:
        try:
            deadline = time.monotonic() + 900  # Allow the initial model download.
            while time.monotonic() < deadline and server.poll() is None:
                try:
                    with urlopen("http://127.0.0.1:8786/health", timeout=2) as response:
                        health = json.load(response)
                except URLError:
                    time.sleep(1)
                    continue
                assert health["message"] == "OK" and health["model"] == "nemo-parakeet-tdt-0.6b-v3", health
                assert (environment / "pyvenv.cfg").is_file(), "no environment in the user cache"
                print("Read-only staged recognizer reached /health:", health, flush=True)
                break
            else:
                raise RuntimeError(f"staged recognizer did not reach /health (exit status {server.poll()})")
        finally:
            if server.poll() is None:
                os.killpg(server.pid, signal.SIGKILL)

    for case, diagnostic in (("tampered", "needs to be updated"), ("deleted", "Unable to find lockfile")):
        copy = home / case
        shutil.copytree(project, copy)
        lock = copy / "uv.lock"
        expected = None
        if case == "tampered":
            original = lock.read_text()
            # Change the project's locked requirements without breaking the TOML syntax.
            expected = original.replace('extras = ["cpu", "hub"]', 'extras = ["cpu"]', 1)
            assert expected != original, "lock no longer has the expected project metadata"
            lock.write_text(expected)
        else:
            lock.unlink()
        result = subprocess.run(
            [arg.replace(str(project), str(copy)) for arg in command],
            env=env, capture_output=True, text=True, timeout=30,
        )
        assert result.returncode and diagnostic in result.stderr and "--locked" in result.stderr, result
        assert (lock.read_text() if lock.exists() else None) == expected, f"uv rewrote the {case} lockfile"
        print(f"Rejected {case} lockfile with --locked", flush=True)
