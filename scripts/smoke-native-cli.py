#!/usr/bin/env python3
"""Run a packaged roostd on its native OS/CPU; no GUI or installed agent needed.

Usage: python3 scripts/smoke-native-cli.py --dist dist/roostd --target linux-amd64
The input is scripts/dist.sh roostd's output, including SHA256SUMS. All writes
and the explicitly started loopback hub belong to a temporary directory.
"""

import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import secrets
import socket
import subprocess
import sys
import tarfile
import tempfile
import time
import urllib.error
import urllib.request
import zipfile


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def unpack(dist, target, version, work):
    name = "roostd.exe" if target.startswith("windows-") else "roostd"
    extension = "zip" if name.endswith(".exe") else "tar.gz"
    relative = f"{target}/roostd-{version}-{target}.{extension}"
    archive = dist / relative
    rows = [line.split() for line in (dist / "SHA256SUMS").read_text().splitlines()]
    matches = [row[0] for row in rows if len(row) == 2 and row[1] == relative]
    require(len(matches) == 1, f"checksum missing or duplicated: {relative}")
    require(hashlib.sha256(archive.read_bytes()).hexdigest() == matches[0],
            f"checksum mismatch: {relative}")
    binary = work / name
    # Extract only the expected regular file, retaining Unix permissions. Never
    # chmod +x a damaged package: that would hide a distribution failure.
    if extension == "zip":
        with zipfile.ZipFile(archive) as packed:
            require(packed.namelist() == [name], "unexpected zip contents")
            binary.write_bytes(packed.read(name))
    else:
        with tarfile.open(archive) as packed:
            members = packed.getmembers()
            require(len(members) == 1 and members[0].name == name
                    and members[0].isfile(), "unexpected tar contents")
            binary.write_bytes(packed.extractfile(members[0]).read())
            binary.chmod(members[0].mode & 0o777)
    print(f"ok archive checksum and extraction: {relative}", flush=True)
    return binary


def probe(binary, version, work):
    fixture = work / "claude-fixture"
    transcripts = fixture / "transcripts"
    transcripts.mkdir(parents=True)
    source = transcripts / "ses_native.jsonl"
    source.write_text(json.dumps({
        "type": "assistant", "timestamp": "2026-11-17T00:00:00Z",
        "content": "native archive probe",
    }) + "\n", encoding="utf-8")
    before = (source.read_bytes(), source.stat().st_mtime_ns)
    # Avoid inherited ROOST_HUB/agent selections and proxy settings. We do not
    # change HOME or read the user's agent directories, credentials or config.
    env = {key: value for key, value in os.environ.items()
           if not key.upper().startswith("ROOST_")
           and key.lower() not in {"http_proxy", "https_proxy", "all_proxy"}}
    env["CLAUDE_CONFIG_DIR"] = str(fixture)

    def run(*args, code=0):
        result = subprocess.run([str(binary), *args], env=env, cwd=work,
                                capture_output=True, timeout=15)
        require(result.returncode == code,
                f"{args[0]} exit={result.returncode}, want {code}: "
                + result.stderr.decode("utf-8", errors="replace")[-1200:])
        return result

    require(run("version").stdout.decode().strip() == f"roostd {version}",
            "packaged version differs from app/asuka.json")
    commands = ("connect", "sessions", "transcript", "search", "send", "serve",
                "agents", "approvals", "approve", "interrupt", "token")
    for command in commands:
        result = run(command, "--help")
        require(f"Usage of {command}:".encode() in result.stdout and not result.stderr,
                f"{command} --help must print usage to stdout only")
    run("not-a-command", code=2)
    run("sessions", "--agent", "claude", "--unknown-flag", code=2)
    run("transcript", "--agent", "claude", "--id", "ses_missing", code=1)
    print("ok version, 11 command help screens and exit codes 0/1/2", flush=True)

    local_sessions = run("sessions", "--agent", "claude", "--json").stdout
    local_transcript = run("transcript", "--agent", "claude", "--id",
                           "ses_native", "--json").stdout
    sessions = json.loads(local_sessions)
    require(len(sessions) == 1 and sessions[0]["id"] == "ses_native",
            "local session does not match fixture")
    require(b"native archive probe" in local_transcript, "local transcript missing")
    token = secrets.token_hex(24)
    log = work / "hub.log"
    with log.open("wb") as output:
        process = subprocess.Popen(
            [str(binary), "serve", "--agent", "claude", "--listen", "127.0.0.1:0",
             "--token", token], env=env, cwd=work, stdout=output, stderr=output)
        address = None
        try:
            deadline = time.monotonic() + 15
            while time.monotonic() < deadline:
                match = re.search(r"listen:\s+(http://127\.0\.0\.1:\d+)",
                                  log.read_text(encoding="utf-8"))
                if match:
                    address = match[1]
                    break
                require(process.poll() is None, "hub exited before listening: "
                        + log.read_text(encoding="utf-8")[-1200:])
                time.sleep(0.05)
            require(address, "hub did not listen within 15s")
            opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))

            def request(path, bearer=None):
                headers = {"Authorization": f"Bearer {bearer}"} if bearer else {}
                req = urllib.request.Request(address + path, headers=headers)
                try:
                    response = opener.open(req, timeout=5)
                except urllib.error.HTTPError as error:
                    response = error
                with response:
                    return response.status, json.load(response)

            status, health = request("/healthz")
            require(status == 200 and health.get("ok") is True
                    and health.get("version") == version and health.get("sessions") == 1,
                    f"unexpected health: {status} {health}")
            for bearer in (None, "wrong"):
                require(request("/api/v1/sessions", bearer)[0] == 401,
                        "hub accepted missing or wrong token")
            status, body = request("/api/v1/sessions", token)
            require(status == 200 and body.get("sessions") == sessions,
                    "authenticated hub session differs from local fixture")
            common = ("--hub", address, "--token", token, "--agent", "claude", "--json")
            require(run("sessions", *common).stdout == local_sessions,
                    "hub and local sessions JSON differ byte for byte")
            require(run("transcript", *common, "--id", "ses_native").stdout
                    == local_transcript, "hub and local transcript JSON differ byte for byte")
            print("ok loopback hub, health, 401/200 and local/hub JSON equality", flush=True)
        finally:
            if process.poll() is None:
                process.terminate()
            try:
                process.wait(timeout=10)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait(timeout=5)
                raise RuntimeError("hub did not stop within 10s")
        # Windows terminate uses TerminateProcess, not Go's SIGTERM handler.
        # Check cleanup there, but do not claim a graceful console shutdown.
        if os.name != "nt":
            require(process.returncode == 0, f"hub shutdown exit={process.returncode}")
        if address:
            with socket.socket() as client:
                client.settimeout(1)
                require(client.connect_ex(("127.0.0.1", int(address.rsplit(":", 1)[1]))) != 0,
                        "hub port still accepts connections after exit")
    require(before == (source.read_bytes(), source.stat().st_mtime_ns),
            "fixture contents or mtime changed")
    print("ok process reaped, listener closed, fixture bytes/mtime unchanged", flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--dist", type=Path, required=True)
    parser.add_argument("--target", required=True)
    args = parser.parse_args()
    system = {"Linux": "linux", "Darwin": "darwin", "Windows": "windows"}.get(platform.system())
    machine = platform.machine().lower()
    arch = {"x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64", "arm64": "arm64"}.get(machine)
    require(args.target == f"{system}-{arch}",
            f"native target mismatch: requested {args.target}, host is {system}-{arch}")
    version = json.loads((Path(__file__).resolve().parents[1] / "app/asuka.json").read_text())["version"]
    with tempfile.TemporaryDirectory(prefix="roost-native-") as temporary:
        work = Path(temporary)
        binary = unpack(args.dist.resolve(), args.target, version, work)
        probe(binary, version, work)
    print(f"NATIVE_CLI=PASS ({args.target}, v{version})", flush=True)


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, RuntimeError, subprocess.SubprocessError,
            tarfile.TarError, zipfile.BadZipFile) as error:
        print(f"NATIVE_CLI=FAIL: {error}", file=sys.stderr)
        sys.exit(1)
