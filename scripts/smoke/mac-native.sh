#!/usr/bin/env bash
# mac-native.sh — does every native package actually exist in a macOS build?
#
# Why this exists (docs/M261-R1.md): the person's macOS build answered
#
#   unsupported: no Swift rooststore: build the app with its packages' native code
#
# on Save, while every gate here was green. The reason is that on macOS a
# package's Swift runs and its C doesn't (docs/native.md), and Asuka decides
# whether a package has Swift by one file: `nativegen.HasPlatform(dir, "swift")`
# is `exists(dir/Package.swift)` (internal/nativegen/generate.go:36). All three
# of roost's native packages had only desktop/*.c, so `nativeFor(app, "macos")`
# (cmd/asuka/native.go:105) dropped all three, the mac bundle held none of them,
# and the app said "unsupported" at the first Save.
#
# Nothing else catches this: `asuka build -p linux` never looks at Swift,
# `asuka native check` only compares generated code with the declarations, and
# the C compiles fine. So this gate asks the four questions that have to be true
# for a package to be *in* the mac app:
#
#   1. Package.swift is there (that is the switch);
#   2. swift/ holds a hand-written implementation and the generated
#      <Name>.asuka.swift beside it;
#   3. the generated file's @objc(AsukaModule_<path>) is the same name the C
#      provider registers under (desktop/<path>.asuka.c's `.path = "<path>"`),
#      because the mac host finds the module by that class name;
#   4. `asuka native check` says nothing is stale.
#
#   scripts/smoke/mac-native.sh              # all three packages; store must be green
#   scripts/smoke/mac-native.sh store        # one package
#   ASUKA_BIN=/path/to/asuka scripts/smoke/mac-native.sh
#
# All three are required now: store is R1 (docs/M261-R1.md), net is R2
# (docs/M262-R2.md), sock is R3 (docs/M263-R3.md). A missing package is the
# failure this gate exists for, so every one of them fails the gate.
set -uo pipefail

repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
asuka=${ASUKA_BIN:-$HOME/go/bin/asuka}
[ -x "$asuka" ] || asuka=$(command -v asuka || true)
[ -n "$asuka" ] && [ -x "$asuka" ] || {
	echo "mac-native: no asuka CLI (set ASUKA_BIN; scripts/asuka-cli.sh installs the pinned one)" >&2
	exit 1
}

strict=0
want=()
for a in "$@"; do
	case "$a" in
	--strict) strict=1 ;;
	*) want+=("$a") ;;
	esac
done
[ ${#want[@]} -gt 0 ] || want=(store net sock)

# required: the packages whose round has landed. Everything else is reported.
# store is R1 (docs/M261-R1.md), net is R2 (docs/M262-R2.md), sock is R3
# (docs/M263-R3.md). All three have landed, so all three are required.
# Membership test, not string equality: this used to read `[ "$pkg" = "$required" ]`,
# which compared a package name against the literal "store net" and was therefore
# never true — so a required package that lost its Package.swift was reported
# PENDING instead of FAIL, which is precisely the failure this gate exists for.
required=" store net sock "
is_required() { case "$required" in *" $1 "*) return 0 ;; *) return 1 ;; esac; }

fail=0
for pkg in "${want[@]}"; do
	dir="$repo/app/$pkg"
	cfile="$dir/desktop/$pkg.asuka.c"
	[ -d "$dir" ] || { echo "mac-native: no package at app/$pkg" >&2; fail=1; continue; }
	# The provider path the C registers under: the mac host's class name is
	# AsukaModule_ + that path, so this is the string the two sides must agree on.
	path=$(sed -n 's/^[[:space:]]*\.path = "\([^"]*\)",.*/\1/p' "$cfile" 2>/dev/null | head -1)
	[ -n "$path" ] || { echo "mac-native: app/$pkg: no provider path in desktop/$pkg.asuka.c" >&2; fail=1; continue; }

	problems=()
	# 1. the switch
	[ -f "$dir/Package.swift" ] || problems+=("no Package.swift (Asuka drops this package from mac builds without it)")

	# 2. a hand-written implementation, and the generated file beside it.
	#
	# The generated file is named after the package's *directory*, not after the
	# provider path: nativegen.LoadAsuka sets `Path` from asuka.toml's name (what
	# the Objective-C class is called) but `Name` from the directory (what the
	# file is called). So store/ → Store.asuka.swift, rooststore → AsukaModule_
	# rooststore. Both are read from the tree, not assumed, and step 3 is what
	# ties them together.
	gen="$dir/swift/$(python3 - "$pkg" <<'PY'
import sys
# nativegen.upperCamel: letters and digits kept, the rest starts a new word.
s, out, up = sys.argv[1], [], True
for c in s:
    if not c.isalnum():
        up = True
        continue
    out.append(c.upper() if up else c)
    up = False
print("".join(out))
PY
).asuka.swift"
	if [ -d "$dir/swift" ]; then
		[ -f "$gen" ] || problems+=("no $(basename "$gen") (run: asuka native generate app/$pkg)")
		hand=$(find "$dir/swift" -maxdepth 1 -name '*.swift' ! -name '*.asuka.swift' | head -1)
		[ -n "$hand" ] || problems+=("swift/ has no hand-written implementation")
	else
		problems+=("no swift/ (the Swift that implements $path)")
	fi

	# 3. the class name the host looks up, and the path the C registers under
	if [ -f "$gen" ]; then
		want_class="AsukaModule_$path"
		got=$(sed -n 's/^@objc(\([^)]*\)).*/\1/p' "$gen" | head -1)
		[ "$got" = "$want_class" ] ||
			problems+=("$(basename "$gen") declares @objc($got), the host looks up $want_class")
	fi

	# 4. nothing stale
	if ! out=$("$asuka" native check "$dir" 2>&1); then
		problems+=("asuka native check: $(echo "$out" | head -3 | tr '\n' ' ')")
	fi

	# 5. the hand-written Swift really satisfies the protocol the generator wrote.
	#
	# This is the hole docs/M264-R4-spec.md was written about. Steps 1-4 are
	# structural facts about the tree: the manifest is there, swift/ has a file,
	# the @objc name matches, nothing is stale. None of them reads a signature,
	# and CI's `swiftc -parse` is a syntax pass rather than a type check. So
	# deleting `func search(...)` from app/net/swift/Net.swift, or changing
	# `lines: Int` to `lines: Int32`, left this gate at PASS while macOS would
	# refuse to compile the class (it stops conforming to Transport) — the same
	# "green gate, broken mac bundle" as the original complaint, one layer down.
	if ! out=$(python3 "$repo/scripts/smoke/swift-conformance.py" "$dir" 2>&1); then
		problems+=("$(echo "$out" | sed -n 's/^  - //p' | head -3 | tr '\n' ' ')")
	fi

	# 5b. the memberwise initializer's labels are in declaration order.
	#
	# docs/M265-R5.md: `asuka build -p mac` stopped at Net.swift:144 with
	# "argument 'text' must precede argument 'cwd'" — a type error in a call
	# site, which steps 1-5 all miss (they read the tree, the signatures and
	# the syntax, never a call). This runs the whole package's Swift, not just
	# the hand-written file, so a new file is covered without being listed.
	if ! out=$(python3 "$repo/scripts/smoke/swift-arg-order.py" "$dir" 2>&1); then
		problems+=("$(echo "$out" | head -2 | tr '\n' ' ')")
	fi

	# 6. store only: the Swift writes the same file the C does. On macOS only the
	# Swift runs, so a path that drifted from the C's __APPLE__ branch would move
	# the settings file away from where roostd reads it — the original complaint,
	# one layer down. Both sides spell the suffix literally on purpose (see the
	# Swift's settingsPath() comment); this asserts they spell it the same way.
	if [ "$pkg" = store ] && [ -n "${hand:-}" ]; then
		suffix='Library/Application Support/roost/settings.json'
		grep -qF "$suffix" "$hand" || problems+=("$(basename "$hand") does not spell '$suffix'")
		# The C's own file, not the generated provider: desktop/<pkg>.c is where the
		# path is spelled (desktop/<pkg>.asuka.c only registers the provider).
		cimpl="$dir/desktop/$pkg.c"
		grep -qF "$suffix" "$cimpl" || problems+=("desktop/$pkg.c does not spell '$suffix'")
	fi

	if [ ${#problems[@]} -eq 0 ]; then
		echo "MAC_NATIVE_${pkg^^}=PASS ($path: Package.swift + swift/ + $want_class + not stale)"
	elif [ -f "$dir/Package.swift" ] || is_required "$pkg" || [ "$strict" = 1 ]; then
		# Required, or has started its round: a real failure.
		echo "MAC_NATIVE_${pkg^^}=FAIL"
		for p in "${problems[@]}"; do echo "  - $p"; done
		fail=1
	else
		# Not this round's package: say so out loud, and say what is missing.
		echo "MAC_NATIVE_${pkg^^}=PENDING (not required yet: this package is not in the mac app)"
		for p in "${problems[@]}"; do echo "  - $p"; done
	fi
done

[ "$fail" = 0 ] && echo "MAC_NATIVE=PASS" || echo "MAC_NATIVE=FAIL"
exit "$fail"
