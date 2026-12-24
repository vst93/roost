// Package androidinstall opens Android's system package installer for an APK
// roost downloaded into its own cache. Its Kotlin half (AppInstallPlugin)
// runs the FileProvider intent and the "install unknown apps" permission
// flow; desktops get errors.ErrUnsupported from the plugin bridge.
package androidinstall

import (
	"context"
	"errors"
	"fmt"

	"github.com/egoist/mygo"
)

const pluginID = "appinstall"

var (
	// ErrPermissionRequired means the system settings page for
	// ACTION_MANAGE_UNKNOWN_APP_SOURCES was opened and the person must grant
	// roost permission there before retrying.
	ErrPermissionRequired = errors.New("roost needs permission to install unknown apps")
	// ErrNoInstaller means the device has no activity for
	// application/vnd.android.package-archive.
	ErrNoInstaller = errors.New("no package installer available")
	// ErrDenied means the installer activity refused the intent.
	ErrDenied = errors.New("the package installer refused to open")
	// ErrUnsupported means this platform has no Android plugin bridge.
	ErrUnsupported = errors.New("opening an Android installer is unsupported on this platform")
)

// Install asks Android to install apkPath through the system package
// installer. apkPath must live under the app's files or cache directory, so
// the host's FileProvider (${applicationId}.mygo.files) can share it.
func Install(ctx context.Context, apkPath string) error {
	err := mygo.Native(pluginID).Call(ctx, "install", map[string]string{"path": apkPath}, nil)
	if err == nil {
		return nil
	}
	if errors.Is(err, errors.ErrUnsupported) {
		return ErrUnsupported
	}
	var ne *mygo.NativeError
	if errors.As(err, &ne) {
		switch ne.Code {
		case "PermissionRequired":
			return ErrPermissionRequired
		case "NoInstaller":
			return ErrNoInstaller
		case "Denied":
			return fmt.Errorf("%w: %s", ErrDenied, ne.Message)
		default:
			if ne.Message != "" {
				return fmt.Errorf("android installer (%s): %s", ne.Code, ne.Message)
			}
			return fmt.Errorf("android installer: %s", ne.Code)
		}
	}
	return err
}
