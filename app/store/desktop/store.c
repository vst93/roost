// roost's settings file on Windows, macOS and Linux: the same document roostd
// reads (%AppData%\roost\settings.json on Windows,
// $HOME/Library/Application Support/roost/settings.json on macOS,
// ~/.config/roost/settings.json on Linux), written whole and atomically with
// mode 0600.
//
// Why not std/store (docs/ASUKA-V2.md §3): it writes through umask, so a token
// kept there is 0644 — readable by every user on the machine. This file is the
// one place roost writes anything (D0 rule 1), so it sets the mode itself, and
// it reports a refused write instead of pretending it saved.
#include "store.asuka.h"

#include <errno.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#ifndef _WIN32
#include <fcntl.h>
#endif

#ifdef _WIN32
#include <direct.h>
#include <windows.h>
#else
#include <unistd.h>
#endif

// The settings document roostd reads: <config>/roost/settings.json, where
// <config> is what Go's os.UserConfigDir() calls the config directory — roostd
// finds this file with that call, so the two must agree on all three platforms.
static char *settings_path(void) {
#ifdef _WIN32
	const char *base = getenv("APPDATA");
	if (!base || !*base) return NULL;
	return asuka_sprintf("%s\\roost\\settings.json", base);
#elif defined(__APPLE__)
	// Not ~/.config: that is the Linux convention, and a sandboxed macOS app is
	// not allowed to write there, so Save was refused. Go's os.UserConfigDir()
	// answers $HOME/Library/Application Support on macOS — the same file roostd
	// reads.
	const char *base = getenv("HOME");
	if (!base || !*base) return NULL;
	return asuka_sprintf("%s/Library/Application Support/roost/settings.json", base);
#else
	const char *base = getenv("XDG_CONFIG_HOME");
	char *home = NULL;
	if (!base || !*base) {
		base = getenv("HOME");
		if (!base || !*base) return NULL;
		home = asuka_sprintf("%s/.config", base);
		base = home;
	}
	char *path = asuka_sprintf("%s/roost/settings.json", base);
	free(home);
	return path;
#endif
}

// The directory settings.json lives in: everything up to the last separator.
static char *settings_dir(const char *path) {
	const char *slash = strrchr(path, '/');
#ifdef _WIN32
	const char *back = strrchr(path, '\\');
	if (!slash || (back && back > slash)) slash = back;
#endif
	if (!slash) return asuka_sprintf(".");
	return asuka_sprintf("%.*s", (int)(slash - path), path);
}

// make_dir creates dir (0700) and, when it does not exist yet, its parent.
// Returns 0, or the errno that stopped it.
static int make_dir(const char *dir) {
	struct stat st;
	if (stat(dir, &st) == 0) return S_ISDIR(st.st_mode) ? 0 : ENOTDIR;
	char *parent = settings_dir(dir);
	int rc = 0;
	if (strcmp(parent, dir) != 0 && strcmp(parent, ".") != 0) rc = make_dir(parent);
	free(parent);
	if (rc) return rc;
#ifdef _WIN32
	if (_mkdir(dir) != 0 && errno != EEXIST) return errno;
#else
	if (mkdir(dir, 0700) != 0 && errno != EEXIST) return errno;
#endif
	return 0;
}

static char *s_load(store_Store *self, asuka_error *err) {
	(void)self;
	char *path = settings_path();
	if (!path) {
		asuka_error_failed(err, "rooststore", 0, "settings.json: no config directory");
		return NULL;
	}
	FILE *f = fopen(path, "rb");
	int rc = errno;
	free(path);
	if (!f) {
		if (rc == ENOENT) return asuka_strdup("");
		asuka_error_failed(err, "rooststore", rc, "settings.json: %s", strerror(rc));
		return NULL;
	}
	asuka_writer b = {0};
	char buf[4096];
	size_t n, total = 0;
	while ((n = fread(buf, 1, sizeof buf, f)) > 0) { asuka_writer_put(&b, buf, n); total += n; }
	rc = ferror(f) ? (errno ? errno : EIO) : 0;
	fclose(f);
	if (rc || !total) {
		asuka_writer_free(&b);
		asuka_error_failed(err, "rooststore", rc, "settings.json: %s", rc ? strerror(rc) : "empty document");
		return NULL;
	}
	asuka_writer_u8(&b, 0);
	char *text = asuka_strdup((const char *)b.data);
	asuka_writer_free(&b);
	return text;
}

static char *s_path(store_Store *self, asuka_error *err) {
	(void)self;
	(void)err;
	char *path = settings_path();
	return path ? path : asuka_strdup("");
}

// s_save writes the whole document: temp file, 0600, fsync, rename. A rename is
// what makes a half-written file impossible: a reader sees the old document or
// the new one, never a truncated token.
static void s_save(store_Store *self, const char *text, asuka_error *err) {
	(void)self;
	char *path = settings_path();
	if (!path) {
		asuka_error_failed(err, "rooststore", 0, "settings.json: no config directory");
		return;
	}
	char *dir = settings_dir(path);
	int rc = make_dir(dir);
	if (rc) {
		asuka_error_failed(err, "rooststore", rc, "%s: %s", dir, strerror(rc));
		free(dir);
		free(path);
		return;
	}
	free(dir);
	char *tmp = asuka_sprintf("%s.tmp", path);
	bool ok = false;
#ifdef _WIN32
	FILE *f = fopen(tmp, "wb");
#else
	// 0600 from the first byte: the token is in this file.
	int fd = open(tmp, O_WRONLY | O_CREAT | O_TRUNC, 0600);
	FILE *f = fd >= 0 ? fdopen(fd, "wb") : NULL;
	if (fd >= 0 && !f) close(fd);
#endif
	if (f) {
		size_t len = strlen(text);
		ok = fwrite(text, 1, len, f) == len;
#ifndef _WIN32
		ok = ok && fflush(f) == 0 && fsync(fileno(f)) == 0;
#endif
		ok = fclose(f) == 0 && ok;
#ifdef _WIN32
		ok = ok && MoveFileExA(tmp, path, MOVEFILE_REPLACE_EXISTING) != 0;
#else
		ok = ok && rename(tmp, path) == 0;
		// rename keeps the temp file's mode; say it out loud in case an editor
		// (or a backup tool) recreated it with something wider.
		if (ok) chmod(path, 0600);
#endif
	}
	if (!ok) {
		int saved = errno;
		remove(tmp);
		asuka_error_failed(err, "rooststore", saved, "%s: %s", path, strerror(saved));
	}
	free(tmp);
	free(path);
}

static const store_Store_vtable vt = {.load = s_load, .path = s_path, .save = s_save};

store_Store *store_make_Store(asuka_error *err) {
	(void)err;
	store_Store *it = malloc(sizeof *it);
	if (!it) return NULL;
	it->vt = &vt;
	return it;
}
