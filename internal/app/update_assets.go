package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/vst93/roost/internal/androidinstall"
	"github.com/vst93/roost/internal/updater"
)

// apkInstaller is the Android system-installer bridge behind an interface so
// the update flow stays testable without a phone and without the native
// plugin.
type apkInstaller interface {
	Install(ctx context.Context, apkPath string) error
}

type nativeAPKInstaller struct{}

func (nativeAPKInstaller) Install(ctx context.Context, apkPath string) error {
	return androidinstall.Install(ctx, apkPath)
}

type apkInstallerFunc func(context.Context, string) error

func (f apkInstallerFunc) Install(ctx context.Context, apkPath string) error {
	return f(ctx, apkPath)
}

// apkInstallStage maps an installer failure to the state shown on the About
// page: the permission prompt, a missing package installer, or a generic
// install failure with a retry.
func apkInstallStage(err error) string {
	switch {
	case errors.Is(err, androidinstall.ErrPermissionRequired):
		return "permission"
	case errors.Is(err, androidinstall.ErrNoInstaller):
		return "noInstaller"
	default:
		return "install"
	}
}

// validateUpdateDownload rejects an empty file and a download shorter or
// longer than the size the source announced. A total <= 0 means the server
// did not send Content-Length, so only non-empty is checked.
func validateUpdateDownload(n, total int64) error {
	if n <= 0 {
		return errors.New("downloaded update file is empty")
	}
	if total > 0 && n != total {
		return fmt.Errorf("downloaded %d bytes, want %d", n, total)
	}
	return nil
}

// saveUpdateAsset streams r into dest through a .part file, reporting
// progress at most every 150ms plus once at the end. The part file is
// removed when anything fails, including cancellation.
func saveUpdateAsset(ctx context.Context, r io.Reader, total int64, dest string, progress func(downloaded, total int64)) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return 0, err
	}
	part := dest + ".part"
	f, err := os.Create(part)
	if err != nil {
		return 0, err
	}
	closed := false
	done := false
	defer func() {
		if !closed {
			f.Close()
		}
		if !done {
			os.Remove(part)
		}
	}()
	buf := make([]byte, 32*1024)
	var n int64
	var last time.Time
	report := func(force bool) {
		if progress == nil {
			return
		}
		now := time.Now()
		if !force && !last.IsZero() && now.Sub(last) < 150*time.Millisecond {
			return
		}
		last = now
		progress(n, total)
	}
	for {
		if err := ctx.Err(); err != nil {
			return n, err
		}
		nr, rerr := r.Read(buf)
		if nr > 0 {
			nw, werr := f.Write(buf[:nr])
			if werr != nil {
				return n, werr
			}
			if nw != nr {
				return n, io.ErrShortWrite
			}
			n += int64(nw)
			report(false)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return n, rerr
		}
	}
	report(true)
	if err := validateUpdateDownload(n, total); err != nil {
		return n, err
	}
	if err := f.Close(); err != nil {
		closed = true
		return n, err
	}
	closed = true
	if err := os.Rename(part, dest); err != nil {
		return n, err
	}
	done = true
	return n, nil
}

// updateDownloadPercent is 0..100, clamping an overlong body to 100%.
func updateDownloadPercent(downloaded, total int64) int {
	if total <= 0 || downloaded <= 0 {
		return 0
	}
	p := downloaded * 100 / total
	if p > 100 {
		p = 100
	}
	return int(p)
}

func updateSizeText(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	return formatAttachmentSize(n)
}

// updateDownloadText is the status line of a download: percent and both
// sizes when the total is known, else the indeterminate wording with what
// has been downloaded so far.
func updateDownloadText(version string, downloaded, total int64) string {
	v := "v" + version
	if total > 0 {
		return fmt.Sprintf(S("update.downloading"), v, updateDownloadPercent(downloaded, total), updateSizeText(downloaded), updateSizeText(total))
	}
	return fmt.Sprintf(S("update.downloadingUnknown"), v, updateSizeText(downloaded))
}

// updateOpensFolder reports whether a downloaded desktop update is a file to
// open (a DMG or a setup installer) or an archive whose folder is opened
// instead (Linux tarballs).
func updateOpensFolder(kind updater.Kind, goos string) bool {
	if kind != updater.KindManual && kind != updater.KindPackage {
		return false
	}
	return goos != "darwin" && goos != "windows"
}

// openPathCommand is the platform command that opens path with its default
// application or file manager.
func openPathCommand(goos, path string) (string, []string) {
	switch goos {
	case "darwin":
		return "open", []string{path}
	case "windows":
		return "cmd", []string{"/c", "start", "", path}
	default:
		return "xdg-open", []string{path}
	}
}

func (a *App) updateDownloadDir(kind updater.Kind) (string, error) {
	if hook := a.updateHooks.downloadDir; hook != nil {
		return hook()
	}
	if kind == updater.KindAndroid {
		dir, err := mygo.App.Path(mygo.PathCache)
		if err != nil {
			return "", err
		}
		if dir == "" {
			return "", errors.New("no cache directory for downloaded updates")
		}
		return filepath.Join(dir, "updates"), nil
	}
	dir, err := mygo.App.Path(mygo.PathDownloads)
	if err != nil || dir == "" {
		dir, err = mygo.App.Path(mygo.PathTemp)
	}
	if err != nil {
		return "", err
	}
	if dir == "" {
		return "", errors.New("no downloads directory for downloaded updates")
	}
	return dir, nil
}

func (a *App) apkInstaller() apkInstaller {
	if hook := a.updateHooks.installAPK; hook != nil {
		return apkInstallerFunc(hook)
	}
	return nativeAPKInstaller{}
}

func (a *App) openDownloadedUpdate() error {
	path := a.updates.downloadedPath
	if path == "" {
		return errors.New("no downloaded update to open")
	}
	kind := a.updateKind()
	target := path
	if updateOpensFolder(kind, runtime.GOOS) {
		target = filepath.Dir(path)
	}
	if hook := a.updateHooks.openPath; hook != nil {
		return hook(target)
	}
	cmd, args := openPathCommand(runtime.GOOS, target)
	return exec.Command(cmd, args...).Start()
}
