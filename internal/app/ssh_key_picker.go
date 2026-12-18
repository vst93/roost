package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
)

// openSSHKeyPicker is the native file dialog for choosing a private key. It is
// a package variable so a view test can answer it without a native window.
var openSSHKeyPicker = func(parent *mygo.Window, title, start string) (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent:          parent,
		Title:           title,
		DefaultPath:     start,
		ShowHiddenFiles: true,
	})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

// sshKeyPickerStart is the folder or file the picker opens on: the current
// key path when it exists, otherwise ~/.ssh when present, otherwise home.
func sshKeyPickerStart(current string) string {
	p := strings.TrimSpace(current)
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, p[1:])
		}
	}
	if p != "" {
		if info, err := os.Stat(p); err == nil {
			if info.IsDir() {
				return p
			}
			return filepath.Dir(p)
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		if dir := filepath.Join(home, ".ssh"); dirExists(dir) {
			return dir
		}
		return home
	}
	return ""
}

// pickSSHKeyPath asks the native file dialog for a private key and puts the
// chosen path into the form. Cancelling leaves the typed value alone.
func (a *App) pickSSHKeyPath() {
	start := sshKeyPickerStart(a.form.sshKeyPath.Peek())
	title := S("remote.sshKeyPickTitle")
	gen := a.formGen
	editing := a.form.editing
	go func() {
		path, err := openSSHKeyPicker(a.win, title, start)
		a.update(func() {
			if a.formGen != gen || a.form.editing != editing {
				return
			}
			if err != nil {
				a.toastErr(fmt.Sprintf(S("remote.sshKeyPickFailed"), err))
				return
			}
			if path == "" {
				return
			}
			a.form.sshKeyPath.Set(path)
			a.refresh()
		})
	}()
}
