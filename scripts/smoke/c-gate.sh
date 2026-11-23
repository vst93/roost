#!/usr/bin/env bash
# c-gate.sh — compile the app's own C, with a compiler that actually reads it.
#
# Why this exists (docs/M223-C8.md): `ac53b76` said of itself "this package was
# never compiled by anything" for app/sock/desktop, and one round later a
# use-after-free shipped in app/sock/desktop/sock.c `run()` — `free(j)` then
# `sock_Socket_call_done(j->call, reply)`. Every probe in scripts/smoke pinned
# `CC=clang` (because gcc once failed std/svg's -Werror; gcc 16.1 passes now),
# and clang has no -Wuse-after-free at all — so the whole gate was blind to the
# one class of bug the person hit when they ran `asuka dev` on their own laptop.
# `asuka native check` does not stand in for this: it only fails when a native
# package's *generated* code is stale, it never compiles anything.
#
# So: pick a compiler that implements -Wuse-after-free, build the app with it,
# and (with --control) prove the gate has teeth by reintroducing the bug and
# requiring a failing compile.
#
#   scripts/smoke/c-gate.sh              # the gate: build the app's C
#   scripts/smoke/c-gate.sh --control    # + inject the use-after-free, must fail
#   ASUKA_BIN=/path/to/asuka scripts/smoke/c-gate.sh
#
# The last step is the macOS half of the same gap (docs/M227-D1.md):
# `asuka build -p linux` never preprocesses the `__APPLE__` branch, so a macOS
# path bug compiles nowhere here. scripts/smoke/store-path.py builds that branch
# and runs it; if it cannot (no asuka headers in ~/.cache/asuka), this says so
# rather than passing quietly.
set -uo pipefail

repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
app="$repo/app"
sock="$app/sock/desktop/sock.c"
asuka=${ASUKA_BIN:-/tmp/asuka-v0212/asuka}
[ -x "$asuka" ] || asuka=$(command -v asuka || true)
[ -n "$asuka" ] && [ -x "$asuka" ] || {
	echo "c-gate: no asuka CLI (set ASUKA_BIN; scripts/asuka-cli.sh installs the pinned one)" >&2
	exit 1
}
control=0
[ "${1:-}" = "--control" ] && control=1

# A compiler that cannot see a use-after-free is not a gate for this bug: the
# probe below is the same shape as the one that shipped.
probe=$(mktemp /tmp/roost-cgate-probe-XXXXXX.c)
cat >"$probe" <<'EOF'
#include <stdlib.h>
struct job { char *path; void *call; };
void done(void *c, char *r);
void run(void *op) {
	struct job *j = op;
	free(j->path);
	free(j);
	done(j->call, "x");
}
EOF
eats_uaf() {
	# -Wuse-after-free is a middle-end warning: it only fires when code is
	# actually generated, so `-fsyntax-only` would say every compiler is blind.
	# The output goes to a file, not a pipe: with `set -o pipefail`, a `grep -q`
	# that matches early closes the pipe, the compiler dies of SIGPIPE, and the
	# pipeline reports failure even though the warning was found.
	local out=/tmp/roost-cgate-probe.log
	"$1" -std=c17 -Wall -Wextra -Werror -Wuse-after-free=3 -c "$probe" -o /dev/null >"$out" 2>&1 && return 1
	grep -q "use-after-free" "$out"
}
cc=""
for cand in gcc cc "${CC:-}"; do
	[ -n "$cand" ] || continue
	command -v "$cand" >/dev/null 2>&1 || continue
	if eats_uaf "$cand"; then cc=$cand; break; fi
done
rm -f "$probe"
[ -n "$cc" ] || {
	echo "c-gate: no compiler here implements -Wuse-after-free (tried gcc, cc)." >&2
	echo "c-gate: this gate cannot vouch for the C — install gcc 12+ or say which compiler does." >&2
	exit 1
}
echo "c-gate: compiler $cc ($("$cc" -dumpversion 2>/dev/null || "$cc" --version | head -1)) sees use-after-free"

build() {
	(cd "$app" && CC=$cc "$asuka" build -p linux) >"$1" 2>&1
}
fail=0
log=/tmp/roost-cgate-build.log
[ -n "${ROOST_CGATE_LOG:-}" ] && log=$ROOST_CGATE_LOG

echo "c-gate: asuka build -p linux (CC=$cc)"
if build "$log"; then
	echo "C_GATE=PASS (app built with $cc, -Werror clean)"
else
	echo "C_GATE=FAIL (asuka build -p linux rejected the C)" >&2
	grep -m5 -n "error:" "$log" >&2
	fail=1
fi

if [ "$control" = 1 ]; then
	# Reintroduce exactly the defect M223-D0 fixed: read the call off the job
	# after the job was freed. Nothing else changes.
	backup=$(mktemp /tmp/roost-cgate-sock-XXXXXX.c)
	cp "$sock" "$backup"
	trap 'cp "$backup" "$sock"; rm -f "$backup"' EXIT
	python3 - "$sock" <<'PY'
import sys
p = sys.argv[1]
text = open(p, encoding="utf-8").read()
old = "\t\t\t\t\tasuka_call *call = j->call;\n"
if old not in text:
    sys.exit("c-gate: the fixed shape is not in sock.c — has the file moved on?")
# the defect again: free first, then read the field off the freed job
text = text.replace(old, "")
text = text.replace("\t\t\t\t\tsock_Socket_call_done(call, reply);",
                    "\t\t\t\t\tsock_Socket_call_done(j->call, reply);")
open(p, "w", encoding="utf-8").write(text)
PY
	echo "c-gate: control — the defect is back in sock.c, the build must refuse it"
	if build /tmp/roost-cgate-control.log; then
		echo "C_GATE_CONTROL=FAIL (the build accepted a use-after-free — the gate is blind)" >&2
		fail=1
	elif grep -q "use-after-free" /tmp/roost-cgate-control.log; then
		echo "C_GATE_CONTROL=PASS (rejected: $(grep -m1 -o "error:.*use-after-free.*" /tmp/roost-cgate-control.log))"
	else
		echo "C_GATE_CONTROL=INCONCLUSIVE (the build failed, but not on use-after-free)" >&2
		grep -m5 -n "error:" /tmp/roost-cgate-control.log >&2
		fail=1
	fi
fi

# The macOS branch the Linux build never sees: where settings.json goes, on all
# three platforms (docs/M227-D1.md). SKIP is not a pass — a checkout without
# asuka headers cannot vouch for the macOS path, so the gate says which it was.
python3 "$repo/scripts/smoke/store-path.py"
case $? in
0) echo "C_GATE_MACOS_PATH=PASS (the __APPLE__ branch writes where roostd reads)" ;;
2) echo "C_GATE_MACOS_PATH=FAIL (store-path.py could not run: no asuka headers —" \
        "the macOS path is not vouched for)" >&2; fail=1 ;;
*) echo "C_GATE_MACOS_PATH=FAIL (store-path.py: a settings path is wrong)" >&2; fail=1 ;;
esac

exit "$fail"
