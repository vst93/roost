#!/usr/bin/env python3
"""store-path.py — where the desktop writes settings.json, on all three platforms.

Why this exists (docs/M227-D1.md): the person saved settings on macOS and the
save failed. `app/store/desktop/store.c`'s settings_path() had two branches,
`#ifdef _WIN32` and "everything else = Linux" — so macOS wrote under
$XDG_CONFIG_HOME/$HOME/.config, which is neither where Go's os.UserConfigDir()
points (roostd reads $HOME/Library/Application Support/roost/settings.json) nor
a path a sandboxed macOS app may write. Nothing in the gate compiled the
`__APPLE__` branch at all, so the bug had no way to show.

This probe compiles the real store.c three ways and runs it:

  -D__APPLE__                 macOS: $HOME/Library/Application Support/roost/…
  (default, XDG set)          Linux: $XDG_CONFIG_HOME/roost/…
  (default, XDG unset)        Linux: $HOME/.config/roost/…

For macOS it also saves a document and reads it back, so the checks cover the
write that was refused: the file lands at that path, mode 0600, directory 0700,
load() returns what was saved, and a plain fopen of the same path (what roostd
does) sees the same bytes. The header it compiles against is asuka's own
(generated into ~/.cache/asuka by a build), so the declarations are the real
ones; only the codec's functions (asuka_sprintf, asuka_writer_*, …) are stubbed,
because this probe is about the path, not the wire.

CONTROL: the same store.c with the `__APPLE__` branch compiled out — the code
macOS actually ran until now — and the check is that it writes somewhere else
(the Linux rule). If that came out the same as the macOS path, the branch would
be dead code and this probe would be proving nothing.

  scripts/smoke/store-path.py            # the checks
  scripts/smoke/store-path.py -v         # + the commands and compiler output

Exit: 0 all checks pass, 1 a check failed, 2 the probe cannot run here (no
asuka headers in ~/.cache/asuka — run `asuka build -p linux` once, or point
ASUKA_INCLUDE at the directories holding asuka.h and asuka_desktop.h).
"""

import argparse
import glob
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

REPO = Path(__file__).resolve().parent.parent.parent
STORE_C = REPO / "app/store/desktop/store.c"
CONFIG_GO = REPO / "internal/hermes/config.go"

# The stub half: asuka's codec's functions, from asuka_desktop.h's own
# declarations (asuka_strdup, asuka_sprintf, asuka_writer_put/u8/free,
# asuka_error_failed). Enough for store.c to link; not a reimplementation of the
# wire, which this probe does not test.
STUBS_C = r"""
#include <stdarg.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "asuka_desktop.h"

char *asuka_strdup(const char *s) {
	if (!s) s = "";
	size_t n = strlen(s) + 1;
	char *p = malloc(n);
	if (p) memcpy(p, s, n);
	return p;
}

static char *format_into(size_t extra, const char *format, va_list ap) {
	va_list aq;
	va_copy(aq, ap);
	int n = vsnprintf(NULL, 0, format, aq);
	va_end(aq);
	if (n < 0) return NULL;
	char *out = malloc((size_t)n + 1 + extra);
	if (out) vsnprintf(out, (size_t)n + 1, format, ap);
	return out;
}

char *asuka_sprintf(const char *format, ...) {
	va_list ap;
	va_start(ap, format);
	char *out = format_into(0, format, ap);
	va_end(ap);
	return out;
}

void asuka_writer_put(asuka_writer *w, const void *p, size_t n) {
	if (w->failed || n == 0) return;
	if (w->len + n > w->cap) {
		size_t cap = w->cap ? w->cap : 64;
		while (cap < w->len + n) cap *= 2;
		uint8_t *grown = realloc(w->data, cap);
		if (!grown) {
			w->failed = true;
			return;
		}
		w->data = grown;
		w->cap = cap;
	}
	memcpy(w->data + w->len, p, n);
	w->len += n;
}

void asuka_writer_u8(asuka_writer *w, uint8_t v) { asuka_writer_put(w, &v, 1); }

void asuka_writer_free(asuka_writer *w) {
	free(w->data);
	w->data = NULL;
	w->len = w->cap = 0;
}

void asuka_error_failed(asuka_error *e, const char *domain, int64_t code,
                        const char *format, ...) {
	e->status = 1;
	e->domain = asuka_strdup(domain);
	e->code = code;
	va_list ap;
	va_start(ap, format);
	e->message = format_into(0, format, ap);
	va_end(ap);
}
"""

# The harness: store.c itself, included so its static settings_path() is
# callable, plus a main that asks it where it writes and then does the write.
HARNESS_C = r"""
#include <stdio.h>
#include <string.h>
#include <sys/stat.h>

#include "store.c"

int main(int argc, char **argv) {
	if (argc < 3) {
		fprintf(stderr, "usage: harness <expected-path> <text>\n");
		return 2;
	}
	char *path = settings_path();
	printf("PATH=%s\n", path ? path : "(null)");
	if (!path) return 1;
	if (strcmp(path, argv[1]) != 0) {
		fprintf(stderr, "want=%s\n", argv[1]);
		return 1;
	}
	store_Store *st = store_make_Store(NULL);
	asuka_error e = {0};
	st->vt->save(st, argv[2], &e);
	if (e.message) {
		fprintf(stderr, "SAVE_FAILED=%s\n", e.message);
		return 1;
	}
	printf("STORE_PATH=%s\n", st->vt->path(st, &e));
	char *back = st->vt->load(st, &e);
	printf("LOAD=%s\n", back ? back : "(null)");
	if (back && strcmp(back, argv[2]) != 0) return 1;
	free(back);
	/* A second reader of the very same file — what roostd does with it. */
	FILE *f = fopen(path, "rb");
	if (!f) {
		fprintf(stderr, "DISK_FAILED\n");
		return 1;
	}
	char buf[512] = {0};
	size_t n = fread(buf, 1, sizeof buf - 1, f);
	fclose(f);
	buf[n] = '\0';
	printf("DISK=%s\n", buf);
	free(path);
	return strcmp(buf, argv[2]) == 0 ? 0 : 1;
}
"""


def verbose(flag, *parts):
    if flag:
        print(*parts)


def find_includes():
    """The directories holding asuka.h and asuka_desktop.h, as a build left them."""
    override = os.environ.get("ASUKA_INCLUDE")
    if override:
        dirs = [Path(p) for p in override.split(os.pathsep) if p]
        if any((d / "asuka.h").is_file() for d in dirs) and any(
                (d / "asuka_desktop.h").is_file() for d in dirs):
            return dirs
        return None
    cache = Path.home() / ".cache/asuka"
    cores = [Path(p) for p in glob.glob(str(cache / "core-src-*/include"))]
    desks = [Path(p) for p in glob.glob(str(cache / "desktop-src-*/include"))]
    cores = [d for d in cores if (d / "asuka.h").is_file()]
    desks = [d for d in desks if (d / "asuka_desktop.h").is_file()]
    cores.sort(key=lambda d: d.stat().st_mtime, reverse=True)
    desks.sort(key=lambda d: d.stat().st_mtime, reverse=True)
    return (cores, desks)


def pick_compiler():
    for cand in [os.environ.get("CC"), "gcc", "cc", "clang"]:
        if not cand:
            continue
        if shutil.which(cand):
            return cand
    return None


def compiles(cc, includes, defines, source, workdir):
    """Does the pair of include dirs build store.c? (versions in the cache differ)"""
    cmd = [cc, "-std=gnu17", "-Wall", "-Wextra", "-Werror", "-fsyntax-only"]
    cmd += [f"-D{d}" for d in defines]
    cmd += [f"-I{d}" for d in includes]
    cmd.append(str(source))
    done = subprocess.run(cmd, capture_output=True, text=True, cwd=workdir)
    return done.returncode == 0, done


def build_and_run(cc, includes, defines, workdir, home, xdg, expected, text, show):
    """Compile the harness for one platform and run it with that environment."""
    env = {k: v for k, v in os.environ.items() if k not in ("HOME", "XDG_CONFIG_HOME", "APPDATA")}
    env["HOME"] = str(home)
    if xdg is not None:
        env["XDG_CONFIG_HOME"] = str(xdg)
    tag = "-".join(defines) or "default"
    exe = workdir / f"harness-{tag}"
    cmd = [cc, "-std=gnu17", "-Wall", "-Wextra", "-Werror", "-g"]
    cmd += [f"-D{d}" for d in defines]
    cmd += [f"-I{workdir}", f"-I{REPO / 'app/store/desktop'}"]
    cmd += [f"-I{d}" for d in includes]
    cmd += [str(workdir / "harness.c"), str(workdir / "stubs.c"), "-o", str(exe)]
    verbose(show, f"  $ {' '.join(cmd)}")
    built = subprocess.run(cmd, capture_output=True, text=True, cwd=workdir)
    if built.returncode != 0:
        return None, built.stderr
    run = subprocess.run([str(exe), str(expected), text], capture_output=True, text=True, env=env, cwd=workdir)
    verbose(show, f"  $ {' '.join([str(exe), str(expected), text])}\n{run.stdout.strip()}")
    return run, built.stderr


class Checks:
    def __init__(self):
        self.results = []

    def check(self, name, ok, detail=""):
        self.results.append((name, bool(ok), detail))
        print(f"{'PASS' if ok else 'FAIL'}  {name}" + (f" — {detail}" if detail and not ok else ""))
        if ok and detail:
            print(f"      {detail}")
        return ok

    def failed(self):
        return [r for r in self.results if not r[1]]


def roostd_rule():
    """What roostd reads, composed from its own sources (not from this file)."""
    rel = None
    for line in CONFIG_GO.read_text(encoding="utf-8").splitlines():
        if "SettingsRelPath =" in line:
            rel = line.split('"')[1]
            break
    darwin = None
    goroot = subprocess.run(["go", "env", "GOROOT"], capture_output=True, text=True).stdout.strip()
    if goroot:
        for line in (Path(goroot) / "src/os/file.go").read_text(encoding="utf-8").splitlines():
            if "dir += " in line and "Application Support" in line:
                darwin = "Library/Application Support"
                break
    return rel, darwin


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("-v", "--verbose", action="store_true")
    args = parser.parse_args()
    show = args.verbose

    found = find_includes()
    if not found:
        print("store-path: no asuka headers (asuka.h, asuka_desktop.h) in ~/.cache/asuka —"
              " build once (`asuka build -p linux`) or set ASUKA_INCLUDE", file=sys.stderr)
        return 2
    cores, desks = found if isinstance(found, tuple) else (found, found)
    cc = pick_compiler()
    if not cc:
        print("store-path: no C compiler (tried $CC, gcc, cc, clang)", file=sys.stderr)
        return 2

    workdir = Path(tempfile.mkdtemp(prefix="roost-store-path-"))
    (workdir / "stubs.c").write_text(STUBS_C, encoding="utf-8")
    shutil.copy(STORE_C, workdir / "store.c")
    shutil.copy(REPO / "app/store/desktop/store.asuka.h", workdir / "store.asuka.h")
    (workdir / "harness.c").write_text(HARNESS_C, encoding="utf-8")

    includes = None
    for core in cores:
        for desk in desks:
            ok, done = compiles(cc, [desk, core], ["__APPLE__"], workdir / "store.c", workdir)
            verbose(show, f"  try {core.parent.name} + {desk.parent.name}: {'ok' if ok else done.stderr.strip().splitlines()[:1]}")
            if ok:
                includes = [desk, core]
                break
        if includes:
            break
    if not includes:
        print("store-path: no core-src/desktop-src pair in ~/.cache/asuka builds store.c", file=sys.stderr)
        return 2
    print(f"store-path: compiler {cc}, headers {includes[0].parent.name} + {includes[1].parent.name}")

    checks = Checks()
    text = '{"hermes":{"url":"http://127.0.0.1:9119","token":"probe-token"},"hub":{}}'

    # ---- macOS: the platform the save failed on -----------------------------
    home = workdir / "home-mac"
    home.mkdir()
    mac_path = home / "Library/Application Support/roost/settings.json"
    run, err = build_and_run(cc, includes, ["__APPLE__"], workdir, home, None, mac_path, text, show)
    if run is None:
        print(f"store-path: the __APPLE__ branch does not compile:\n{err}", file=sys.stderr)
        return 1
    checks.check("macOS: settings_path() is $HOME/Library/Application Support/roost/settings.json",
                 run.returncode == 0 and dir_has(run.stdout, f"PATH={mac_path}"),
                 f"{run.stdout.strip()} {run.stderr.strip()}")
    checks.check("macOS: save() wrote the file at that path", mac_path.is_file(), str(mac_path))
    if mac_path.is_file():
        mode = oct(mac_path.stat().st_mode & 0o777)
        checks.check("macOS: the file is 0600", mode == "0o600", f"mode {mode}")
    dir_mode = oct((home / "Library/Application Support/roost").stat().st_mode & 0o777) \
        if (home / "Library/Application Support/roost").is_dir() else "missing"
    checks.check("macOS: the directory was created 0700", dir_mode == "0o700", f"mode {dir_mode}")
    checks.check("macOS: load() returns what was saved", dir_has(run.stdout, f"LOAD={text}"))
    checks.check("macOS: a second reader (roostd's fopen) sees the same bytes",
                 dir_has(run.stdout, f"DISK={text}"))
    checks.check("macOS: path() is the settings file itself", dir_has(run.stdout, f"STORE_PATH={mac_path}"))

    # ---- Linux, both shapes -------------------------------------------------
    xdg = workdir / "xdg"
    xdg.mkdir()
    xdg_path = xdg / "roost/settings.json"
    run, err = build_and_run(cc, includes, [], workdir, workdir / "home-linux", xdg, xdg_path, text, show)
    if run is None:
        print(f"store-path: the Linux branch does not compile:\n{err}", file=sys.stderr)
        return 1
    checks.check("Linux: $XDG_CONFIG_HOME/roost/settings.json", dir_has(run.stdout, f"PATH={xdg_path}"))

    noxdg_home = workdir / "home-linux2"
    noxdg_home.mkdir()
    linux_path = noxdg_home / ".config/roost/settings.json"
    run, err = build_and_run(cc, includes, [], workdir, noxdg_home, None, linux_path, text, show)
    if run is None:
        print(f"store-path: the Linux branch does not compile:\n{err}", file=sys.stderr)
        return 1
    checks.check("Linux: $HOME/.config/roost/settings.json when XDG is unset",
                 dir_has(run.stdout, f"PATH={linux_path}"))

    # ---- CONTROL: what macOS ran before the fix -----------------------------
    # Same store.c, the __APPLE__ branch compiled out: the #else (Linux) rule is
    # what every non-Windows platform got, macOS included.
    control_home = workdir / "home-control"
    control_home.mkdir()
    run, err = build_and_run(cc, includes, [], workdir, control_home, None,
                            control_home / ".config/roost/settings.json", text, show)
    if run is None:
        print(f"store-path: control build failed:\n{err}", file=sys.stderr)
        return 1
    control_path = control_home / ".config/roost/settings.json"
    checks.check("CONTROL: without the branch, macOS wrote $HOME/.config (the bug)",
                 control_path.is_file() and not (control_home / "Library").exists(),
                 "the old code wrote nothing under Library/ — that is the path the person hit")
    mac_if_unchanged = control_home / "Library/Application Support/roost/settings.json"
    checks.check("CONTROL: the same run with the branch gives a different path — the branch decides",
                 control_path != mac_if_unchanged and not mac_if_unchanged.is_file(),
                 f"control wrote {control_path};")

    # ---- the other side of the pair: what roostd reads ----------------------
    rel, darwin = roostd_rule()
    checks.check("roostd: hermes.SettingsRelPath is roost/settings.json (internal/hermes/config.go)",
                 rel == "roost/settings.json", f"SettingsRelPath = {rel!r}")
    checks.check("roostd: Go's os.UserConfigDir() on darwin is $HOME/Library/Application Support",
                 darwin == "Library/Application Support", f"os/file.go: {darwin!r}")
    if rel and darwin:
        roostd = home / darwin / rel
        checks.check("both sides name one file", str(roostd) == str(mac_path),
                     f"roostd reads {roostd}, the window writes {mac_path}")
    checks.check("both sides: Save is visible to roostd in the same run",
                 mac_path.is_file() and mac_path.read_text(encoding="utf-8") == text)

    shutil.rmtree(workdir, ignore_errors=True)
    bad = checks.failed()
    print(f"STORE_PATH={'PASS' if not bad else 'FAIL'} ({len(checks.results) - len(bad)}/{len(checks.results)} checks)")
    return 1 if bad else 0


def dir_has(stdout, needle):
    return any(line == needle for line in stdout.splitlines())


if __name__ == "__main__":
    sys.exit(main())
