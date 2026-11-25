#!/usr/bin/env python3
"""Build a Linux smoke bundle synchronously, recording completion and provenance.

Keep the caller's exec session alive until this command exits. A running manifest
is never proof of success; only exit 0 plus status=passed authorizes the bundle.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import shutil
import signal
import subprocess
import time


REPO = Path(__file__).resolve().parents[2]


def source_digest():
    paths = subprocess.check_output(['git', 'ls-files', '-z', 'app'], cwd=REPO)
    digest = hashlib.sha256()
    for name in paths.split(b'\0'):
        if name:
            digest.update(name + b'\0' + (REPO / os.fsdecode(name)).read_bytes())
    return digest.hexdigest()


def stop_group(proc):
    for sig in (signal.SIGTERM, signal.SIGKILL):
        try:
            os.killpg(proc.pid, sig)
        except ProcessLookupError:
            break
        if sig == signal.SIGTERM:
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                pass
    proc.wait()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--asuka', required=True, type=Path)
    parser.add_argument('--output', required=True, type=Path)
    parser.add_argument('--timeout', type=float, default=600)
    args = parser.parse_args()
    if args.timeout <= 0:
        parser.error('--timeout must be positive')
    cli = args.asuka.resolve()
    if not cli.is_file() or not os.access(cli, os.X_OK):
        parser.error(f'Asuka executable missing: {cli}')
    arch = {'x86_64': 'amd64', 'aarch64': 'arm64'}.get(platform.machine())
    if platform.system() != 'Linux' or arch is None:
        parser.error('this probe builds Linux amd64/arm64 only')
    output = args.output.resolve()
    output.mkdir(parents=True, exist_ok=False)
    command = [str(cli), 'build', '-p', 'linux', 'app']
    record = dict(status='running', command=command, source_sha256=source_digest(),
                  revision=subprocess.check_output(['git', 'rev-parse', 'HEAD'],
                                                   cwd=REPO, text=True).strip())
    manifest = output / 'build.json'

    def save():
        temporary = manifest.with_suffix('.tmp')
        temporary.write_text(json.dumps(record, indent=2) + '\n')
        temporary.replace(manifest)

    def interrupted(signum, frame):
        raise InterruptedError(f'received signal {signum}')

    for sig in (signal.SIGINT, signal.SIGTERM):
        signal.signal(sig, interrupted)
    started, proc, result = time.monotonic(), None, 1
    save()
    try:
        with (output / 'build.log').open('w') as log:
            proc = subprocess.Popen(command, cwd=REPO, stdout=log,
                                    stderr=subprocess.STDOUT, start_new_session=True)
            record['pid'] = proc.pid
            save()
            while proc.poll() is None:
                remaining = args.timeout - (time.monotonic() - started)
                if remaining <= 0:
                    raise subprocess.TimeoutExpired(command, args.timeout)
                try:
                    proc.wait(timeout=min(30, remaining))
                except subprocess.TimeoutExpired:
                    print(f'BUILD_RUNNING elapsed={time.monotonic()-started:.1f}s', flush=True)
        record['exit_code'] = proc.returncode
        if proc.returncode:
            raise RuntimeError(f'Asuka exited {proc.returncode}; see {output / "build.log"}')
        if source_digest() != record['source_sha256']:
            raise RuntimeError('app sources changed during build')
        bundle = REPO / f'app/dist/linux-{arch}/roost'
        binary = bundle / 'bin/roost'
        if not binary.is_file() or not os.access(binary, os.X_OK):
            raise RuntimeError(f'build returned 0 without executable: {binary}')
        # Copy the install tree, including assets, only after a successful build.
        shutil.copytree(bundle, output / 'bundle')
        frozen = output / 'bundle/bin/roost'
        record.update(status='passed', binary=str(frozen),
                      binary_sha256=hashlib.sha256(frozen.read_bytes()).hexdigest())
        result = 0
    except (OSError, RuntimeError, subprocess.SubprocessError) as error:
        record.update(status='timeout' if isinstance(error, subprocess.TimeoutExpired)
                      else 'interrupted' if isinstance(error, InterruptedError)
                      else 'failed', error=str(error))
    finally:
        if proc is not None:
            stop_group(proc)
            record['exit_code'] = proc.returncode
        record['elapsed_seconds'] = round(time.monotonic() - started, 3)
        save()
    print(f'LINUX_BUILD={"PASS" if result == 0 else "FAIL"} manifest={manifest}', flush=True)
    return result


if __name__ == '__main__':
    raise SystemExit(main())
