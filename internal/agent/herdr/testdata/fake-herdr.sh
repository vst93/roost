#!/bin/sh
# fake-herdr.sh — a stand-in for the herdr CLI, used only by the tests.
#
# It answers exactly the two read-only subcommands the adapter is allowed to
# call (`agent list`, `agent read`) with fixed output, and fails loudly on
# anything else — so a test that accidentally reaches `agent prompt` /
# `agent send-keys` / `pane close` fails instead of typing into a real TUI.
#
# Knobs (environment):
#   FAKE_HERDR_LIST       file printed for `agent list`
#   FAKE_HERDR_LIST_MODE  empty | badjson | wrongid (overrides FAKE_HERDR_LIST)
#   FAKE_HERDR_READ       file printed for `agent read`
#   FAKE_HERDR_CALLS      when set, every invocation's argv is appended there,
#                         one line per call, so a test can assert "no command ran"
set -u

if [ -n "${FAKE_HERDR_CALLS:-}" ]; then
  printf '%s\n' "$*" >>"$FAKE_HERDR_CALLS"
fi

cmd="${1:-} ${2:-}"
case "$cmd" in
  "agent list")
    mode="${FAKE_HERDR_LIST_MODE:-file}"
    case "$mode" in
      empty)
        printf '{"id":"cli:agent:list","result":{"agents":[],"type":"agent_list"}}\n'
        ;;
      badjson)
        printf '{"id":"cli:agent:list","result":{"agents":\n'
        ;;
      wrongid)
        printf '{"id":"cli:agent:other","result":{"agents":[],"type":"agent_list"}}\n'
        ;;
      file | *)
        if [ -n "${FAKE_HERDR_LIST:-}" ] && [ -f "${FAKE_HERDR_LIST}" ]; then
          cat "$FAKE_HERDR_LIST"
        else
          printf '{"id":"cli:agent:list","result":{"agents":[],"type":"agent_list"}}\n'
        fi
        ;;
    esac
    ;;
  "agent read")
    if [ -n "${FAKE_HERDR_READ:-}" ] && [ -f "${FAKE_HERDR_READ}" ]; then
      cat "$FAKE_HERDR_READ"
    else
      printf '\342\224\202 fake pane \342\224\202\n'
    fi
    ;;
  *)
    printf 'fake-herdr: refusing unsupported command: %s\n' "$*" >&2
    exit 64
    ;;
esac
