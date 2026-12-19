package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
)

// maxImportedKeyBytes bounds a key copied into the vault. No private key this
// side of a 16384-bit RSA key comes near it, and it keeps a mistyped pick from
// filling the app's storage.
const maxImportedKeyBytes = 256 << 10

// readImportedKey reads a picked key file into memory for import, removing the
// temporary copy the mobile document picker made in the app's cache directory.
// Desktop keeps referencing the user's own file instead.
func readImportedKey(path string) ([]byte, string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, "", fmt.Errorf("%s", S("remote.sshKeyReadFailed"))
	}
	if info.IsDir() {
		return nil, "", fmt.Errorf("%s", S("remote.sshKeyNotFile"))
	}
	if info.Size() > maxImportedKeyBytes {
		return nil, "", fmt.Errorf("%s", S("remote.sshKeyTooLarge"))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "", fmt.Errorf("%s", S("remote.sshKeyReadFailed"))
	}
	if len(data) == 0 {
		return nil, "", fmt.Errorf("%s", S("remote.sshKeyMissing"))
	}
	name := filepath.Base(path)
	cleanupPickedCopy(path)
	return data, name, nil
}

// cleanupPickedCopy deletes the picker's temporary copy when the path is one:
// Android's picker writes cacheDir/picked/<nanos>/<name>, where TMPDIR is the
// cache directory. Anything else is left alone.
func cleanupPickedCopy(path string) {
	clean := filepath.Clean(path)
	dir := filepath.Dir(clean)
	picked := filepath.Dir(dir)
	root := filepath.Dir(picked)
	if filepath.Base(picked) != "picked" || root != filepath.Clean(os.TempDir()) {
		return
	}
	_ = os.Remove(clean)
	_ = os.Remove(dir)
}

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
	phone := a.phone()
	go func() {
		path, err := openSSHKeyPicker(a.win, title, start)
		var data []byte
		var name string
		if err == nil && path != "" && phone {
			data, name, err = readImportedKey(path)
		}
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
			if phone {
				// Phones cannot keep a path into another app's storage: the
				// picked bytes wait here and Save imports them, encrypted, into
				// roost's own vault.
				a.form.sshKeyData = data
				a.form.sshKeyLabel.Set(name)
				a.form.sshKeyPath.Set("")
			} else {
				a.form.sshKeyPath.Set(path)
			}
			a.refresh()
		})
	}()
}
