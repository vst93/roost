#!/usr/bin/env python3
"""Compare Codex read output from two roostd builds using isolated rollouts."""

import argparse
import datetime
import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("before", type=Path)
    parser.add_argument("after", type=Path)
    args = parser.parse_args()
    binaries = [args.before.resolve(), args.after.resolve()]
    with tempfile.TemporaryDirectory(prefix="roost-codex-read-") as directory:
        root = Path(directory)
        when = datetime.datetime.now(datetime.timezone.utc) - datetime.timedelta(days=1)
        stamp = when.isoformat()
        sid = "dddddddd-0000-0000-0000-000000000001"
        rollout = root / "sessions" / when.strftime("%Y/%m/%d") / f"rollout-probe-{sid}.jsonl"
        rollout.parent.mkdir(parents=True)
        payloads = [
            ("session_meta", {"id": sid, "timestamp": stamp, "cwd": "/tmp/roost-probe", "source": "cli"}),
            ("response_item", {"type": "message", "role": "user", "content": [{"type": "input_text", "text": "read-only regression"}]}),
            ("event_msg", {"type": "item_completed", "item": {"type": "CommandExecution", "id": "probe", "command": ["echo", "fixture"], "aggregated_output": "x" * 12000, "exit_code": 0, "status": "completed"}}),
            ("response_item", {"type": "message", "role": "assistant", "content": [{"type": "output_text", "text": "OK"}]}),
        ]
        rollout.write_text("".join(json.dumps({"timestamp": stamp, "type": kind, "payload": payload}, separators=(",", ":")) + "\n" for kind, payload in payloads))
        os.utime(rollout, (when.timestamp(), when.timestamp()))
        original = (rollout.read_bytes(), rollout.stat().st_mtime_ns)
        # Only these subprocesses see the temporary history root.
        env = {**os.environ, "CODEX_HOME": str(root)}
        outputs = {}
        for name, command in [
            ("sessions", ["sessions"]),
            ("transcript", ["transcript", "--id", sid]),
            ("expand", ["transcript", "--id", sid, "--expand"]),
        ]:
            results = [subprocess.run([str(binary), *command, "--agent", "codex", "--json"], env=env, capture_output=True, check=True, timeout=30).stdout for binary in binaries]
            if results[0] != results[1]:
                raise RuntimeError(f"{name}: output changed")
            outputs[name] = results[1]
            print(f"{name}: byte-identical, {len(results[1])} bytes, sha256={hashlib.sha256(results[1]).hexdigest()[:16]}")
        if len(json.loads(outputs["sessions"])) != 1 or not json.loads(outputs["transcript"]):
            raise RuntimeError("empty fixture output would not prove compatibility")
        if outputs["transcript"] == outputs["expand"]:
            raise RuntimeError("fixture did not exercise truncation/expansion")
        if (rollout.read_bytes(), rollout.stat().st_mtime_ns) != original:
            raise RuntimeError("read changed the rollout content or mtime")
        print("PASS: nonempty reads, expansion, content and mtime preserved")


if __name__ == "__main__":
    main()
