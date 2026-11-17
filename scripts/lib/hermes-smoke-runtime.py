#!/usr/bin/env python3
"""Own the probe's temporary home/process group and restrict runtime file writes."""

import os
from pathlib import Path
import shutil
import signal
import subprocess
import sys
import tempfile
import time


def stop_group(process):
    try:
        os.killpg(process.pid, signal.SIGTERM)
    except ProcessLookupError:
        process.wait()
        return
    deadline = time.monotonic() + 2
    while time.monotonic() < deadline:
        process.poll()  # Reap the leader even if a descendant remains.
        try:
            os.killpg(process.pid, 0)
        except ProcessLookupError:
            break
        time.sleep(0.05)
    else:
        try:
            os.killpg(process.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass
    process.wait()


def interrupted(signum, _frame):
    raise SystemExit(128 + signum)


def serve(root, port, runtime_python=""):
    # A new HERMES_HOME cannot prevent CLI discovery/activation from writing
    # locks or leases in an existing installation. Enforce the filesystem
    # boundary for Hermes and its descendants; Go builds remain outside it.
    # A PID namespace also contains descendants that create their own session
    # and escape stop_group(). When the sandbox exits, its entire PID tree dies.
    sandbox = shutil.which("bwrap")
    if not sys.platform.startswith("linux") or sandbox is None:
        print("hermes-smoke: Linux with bwrap is required for read-only runtime isolation",
              file=sys.stderr)
        return 2
    root = Path(root).resolve()
    command = ["hermes"]
    if runtime_python:
        # Keep the venv path as spelled: resolving its Python symlink would
        # select the base interpreter and lose the installed dependencies.
        python = Path(runtime_python)
        if not python.is_absolute() or not python.is_file() or not os.access(python, os.X_OK):
            print("hermes-smoke: --runtime-python requires an absolute executable Python path",
                  file=sys.stderr)
            return 2
        # Explicitly borrow packages, never the installation's mutable state.
        # Hermes can retain a venv's dependencies with an empty HERMES_HOME;
        # disabling lazy installs avoids provisioning a fresh PM environment.
        os.environ["HERMES_DISABLE_LAZY_INSTALLS"] = "1"
        command = [str(python), "-I", "-B", "-m", "hermes_cli.main"]
    os.execv(sandbox, [sandbox, "--ro-bind", "/", "/", "--bind", str(root), str(root),
                      "--unshare-pid", "--dev", "/dev", "--proc", "/proc", "--die-with-parent",
                      "--chdir", str(root / "work"), "--",
                      *command, "serve", "--port", port, "--isolated", "--skip-build"])


def main():
    if sys.argv[1:2] == ["--serve"]:
        return serve(*sys.argv[2:])
    script, *args = sys.argv[1:]
    root = Path(tempfile.mkdtemp(prefix="roost-hermes-smoke-"))
    process = None
    try:
        (root / "home").mkdir(mode=0o700)
        (root / "work").mkdir(mode=0o700)
        env = os.environ.copy()
        # Optional, explicitly supplied throwaway profile for providers whose
        # current runtime requires config rather than environment credentials.
        # Never discover/copy the user's real profile. Config may contain secrets:
        # restrict permissions and remove it even when --keep retains evidence.
        probe_config = env.pop("ROOST_SMOKE_CONFIG", "")
        if probe_config:
            config = root / "home" / "config.yaml"
            config.touch(mode=0o600)
            config.write_bytes(Path(probe_config).read_bytes())
        # Profile/config and installation/activation overrides can point outside
        # HERMES_HOME. Let the CLI resolve its own installation for this run;
        # never carry a caller's runtime state into the throwaway instance.
        for name in ("HERMES_PROFILE", "HERMES_CONFIG", "HERMES_ENV",
                     "HERMES_CONFIG_PATH", "HERMES_ENV_PATH",
                     "HERMES_RUNTIME_DIR", "HERMES_INSTALL_ROOT", "__HERMES_ACTIVATED"):
            env.pop(name, None)
        env.update(HERMES_HOME=str(root / "home"), TMPDIR=str(root),
                   PYTHONDONTWRITEBYTECODE="1", PYTHONPYCACHEPREFIX=str(root / "pycache"))
        signal.signal(signal.SIGTERM, interrupted)
        signal.signal(signal.SIGINT, interrupted)
        process = subprocess.Popen(
            ["bash", str(Path(script).resolve()), "--isolated-child", str(root), *args],
            cwd=root / "work", env=env, start_new_session=True)
        code = process.wait()
        return code if code >= 0 else 128 - code
    finally:
        # A second signal must not interrupt cleanup halfway through.
        signal.signal(signal.SIGTERM, signal.SIG_IGN)
        signal.signal(signal.SIGINT, signal.SIG_IGN)
        if process is not None:
            stop_group(process)
        if "ROOST_SMOKE_CONFIG" in os.environ:
            shutil.rmtree(root / "home", ignore_errors=True)
        if "--keep" in args:
            print(f"hermes-smoke: kept artifacts in {root}; all probe processes stopped", flush=True)
        else:
            shutil.rmtree(root)


if __name__ == "__main__":
    sys.exit(main())
