#!/usr/bin/env python3
"""Is the last event of a hub transcript an assistant reply?

R7's phone slice sends a real prompt and must prove the *wire* agrees with the
screen — a screenshot of "42" could otherwise be a stale render. This reads the
hub's own transcript JSON and exits 0 only when the last event is the agent's.

    r7-last-turn.py transcript.json

Prints the last two events either way, so a failure says what it saw.
"""
import json
import sys


def last_turn(events):
    return [(e.get("role"), e.get("text")) for e in events][-2:]


def main(argv):
    if len(argv) != 2:
        print("usage: r7-last-turn.py transcript.json", file=sys.stderr)
        return 2
    with open(argv[1], encoding="utf-8") as f:
        doc = json.load(f)
    events = doc.get("events") or []
    tail = last_turn(events)
    print("transcript after:", tail)
    if not tail or tail[-1][0] != "assistant":
        print("FAIL: the last event is not the agent's reply", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
