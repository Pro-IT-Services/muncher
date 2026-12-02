// Package service installs Muncher as a system service that starts with the
// computer: a Windows service, a systemd unit on Linux, a launchd daemon on
// macOS. The installers (MSI, .deb, .rpm) set up the same thing themselves;
// this is for people who run Muncher from the plain download.
package service

import (
	"errors"
	"os"
	"path/filepath"
)

// Name is the service's name on every system.
const Name = "muncher"

// DisplayName is what Windows' Services list shows.
const DisplayName = "Muncher Media Server"

// Description says what the service is.
const Description = "Muncher: movies, shows, music, books and photos from your own server."

// Options are what the service runs with.
type Options struct {
	Exe     string // Muncher's executable (default: this one)
	DataDir string // data directory (default: SystemDataDir)
	User    string // Linux: the account it runs as (default: muncher, created if missing)
	Listen  string // listen address, empty for the configured one
}

// ErrNotAdmin means the command must be run as administrator or root.
var ErrNotAdmin = errors.New("run this as administrator (Windows) or with sudo (Linux, macOS)")

// ErrUnsupported means this system has no service manager Muncher knows.
var ErrUnsupported = errors.New("no supported service manager on this system")

func (o *Options) defaults() error {
	if o.Exe == "" {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		if r, err := filepath.EvalSymlinks(exe); err == nil {
			exe = r
		}
		o.Exe = exe
	}
	if o.DataDir == "" {
		o.DataDir = SystemDataDir()
	}
	if o.User == "" {
		o.User = "muncher"
	}
	return nil
}

// args are the server's command line in the service.
func (o *Options) args() []string {
	a := []string{"serve", "--data-dir", o.DataDir}
	if o.Listen != "" {
		a = append(a, "--listen", o.Listen)
	}
	return a
}
