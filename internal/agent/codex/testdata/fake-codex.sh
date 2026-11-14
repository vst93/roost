#!/bin/sh
# fake-codex.sh — a stand-in for `codex exec --json`, used only by the tests.
#
# It speaks the same JSONL frames as the real CLI (thread.started / turn.started
# / item.completed / turn.completed) and never touches the network or ~/.codex.
#
# Knobs (environment):
#   FAKE_CODEX_MODE          new (default) | resume | timeout | stderr | tools | nothread | nonGit | notice
#   FAKE_CODEX_SESSION_DIR   when set (nothread mode), a rollout is written there
#   FAKE_CODEX_ARGV_FILE     when set, the argv is written there, one per line
#   FAKE_CODEX_CHILD_PID_FILE when set (timeout mode), the sleep child's pid
#
# The real CLI is invoked as (docs/M2-D0.md §1: --skip-git-repo-check is not
# added unless the request asks for it):
#   codex exec --json [--skip-git-repo-check] [-C DIR] -- TEXT
#   codex exec resume ID --json [--skip-git-repo-check] -- TEXT
set -u

mode="${FAKE_CODEX_MODE:-new}"

if [ -n "${FAKE_CODEX_ARGV_FILE:-}" ]; then
  : >"$FAKE_CODEX_ARGV_FILE"
  for a in "$@"; do
    printf '%s\n' "$a" >>"$FAKE_CODEX_ARGV_FILE"
  done
fi

# The prompt is the last argument; resume's session id follows the literal
# "resume" token.
text=""
session=""
prev=""
for a in "$@"; do
  text="$a"
  if [ "$prev" = "resume" ]; then
    session="$a"
  fi
  prev="$a"
done

case "$mode" in
  timeout)
    # A child that the adapter must kill with the process group: if only the
    # script is killed, this one keeps running and the test notices.
    sleep 300 &
    child=$!
    if [ -n "${FAKE_CODEX_CHILD_PID_FILE:-}" ]; then
      printf '%s\n' "$child" >"$FAKE_CODEX_CHILD_PID_FILE"
    fi
    printf '{"type":"thread.started","thread_id":"aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"}\n'
    printf '{"type":"turn.started"}\n'
    sleep 300
    ;;
  stderr)
    printf 'fake codex exploded: provider rejected the request\n' >&2
    exit 3
    ;;
  nonGit)
    # What codex-cli 0.167.1 really does outside a git repository when roost did
    # not pass --skip-git-repo-check: nothing on stdout, this on stderr, exit 1.
    # (Verbatim from the D0 probe in /tmp/roost-probe.)
    printf 'Reading additional input from stdin...\n' >&2
    printf 'Not inside a trusted directory and --skip-git-repo-check was not specified.\n' >&2
    exit 1
    ;;
  notice)
    # A turn that exits 0 but carries an error item: codex reports non-fatal
    # notices this way. It must surface as a meta warning, never as an error.
    printf '{"type":"thread.started","thread_id":"55555555-6666-7777-8888-999999999999"}\n'
    printf '{"type":"turn.started"}\n'
    printf '{"type":"item.completed","item":{"id":"item_1","type":"error","message":"Model metadata for `gpt-5` not found"}}\n'
    printf '{"type":"item.completed","item":{"id":"item_2","type":"agent_message","text":"NOTICED"}}\n'
    printf '{"type":"turn.completed","usage":{"input_tokens":7,"output_tokens":1}}\n'
    ;;
  nothread)
    # A turn that never prints thread.started but does create a rollout: the
    # adapter must fall back to finding the session by cwd + time.
    if [ -n "${FAKE_CODEX_SESSION_DIR:-}" ]; then
      day=$(date +%Y/%m/%d)
      mkdir -p "$FAKE_CODEX_SESSION_DIR/$day"
      printf '{"timestamp":"%s","ordinal":0,"type":"session_meta","payload":{"session_id":"44444444-5555-6666-7777-888888888888","id":"44444444-5555-6666-7777-888888888888","cwd":"%s","originator":"codex_exec","source":"cli","thread_source":"user"}}\n' \
        "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$PWD" \
        >"$FAKE_CODEX_SESSION_DIR/$day/rollout-$(date +%Y-%m-%dT%H-%M-%S)-44444444-5555-6666-7777-888888888888.jsonl"
    fi
    printf '{"type":"turn.started"}\n'
    printf '{"type":"item.completed","item":{"id":"item_1","type":"agent_message","text":"NO-THREAD"}}\n'
    printf '{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":1}}\n'
    ;;
  tools)
    # A turn with one tool call: item.started announces it, item.completed
    # finishes it. The adapter must emit one tool_call and one tool_result.
    printf '{"type":"thread.started","thread_id":"33333333-4444-5555-6666-777777777777"}\n'
    printf '{"type":"turn.started"}\n'
    printf '{"type":"item.started","item":{"id":"item_1","type":"command_execution","command":["bash","-lc","ls"],"status":"in_progress"}}\n'
    printf '{"type":"item.updated","item":{"id":"item_1","type":"command_execution","command":["bash","-lc","ls"],"status":"in_progress"}}\n'
    printf '{"type":"item.completed","item":{"id":"item_1","type":"command_execution","command":["bash","-lc","ls"],"aggregated_output":"a.txt","exit_code":0,"status":"completed"}}\n'
    printf '{"type":"item.completed","item":{"id":"item_2","type":"agent_message","text":"done"}}\n'
    printf '{"type":"turn.completed","usage":{"input_tokens":20,"output_tokens":3}}\n'
    ;;
  resume)
    printf '{"type":"thread.started","thread_id":"%s"}\n' "${session:-00000000-0000-0000-0000-000000000000}"
    printf '{"type":"turn.started"}\n'
    printf '{"type":"item.completed","item":{"id":"item_1","type":"agent_message","text":"RESUMED-OK"}}\n'
    printf '{"type":"turn.completed","usage":{"input_tokens":5,"output_tokens":1}}\n'
    ;;
  *)
    printf '{"type":"thread.started","thread_id":"11111111-2222-3333-4444-555555555555"}\n'
    printf '{"type":"turn.started"}\n'
    printf '{"type":"item.completed","item":{"id":"item_1","type":"agent_message","text":"CODEX-OK"}}\n'
    printf '{"type":"turn.completed","usage":{"input_tokens":10,"cached_input_tokens":4,"output_tokens":2}}\n'
    ;;
esac

exit 0
