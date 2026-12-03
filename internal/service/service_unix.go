//go:build !windows

package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

// SystemDataDir is where the service keeps its data.
func SystemDataDir() string {
	if runtime.GOOS == "darwin" {
		return "/Library/Application Support/Muncher"
	}
	return "/var/lib/muncher"
}

// IsService is false: systemd and launchd start Muncher as a plain process.
func IsService() bool { return false }

// Run is only used on Windows.
func Run(serve func(ctx context.Context) int) int { return serve(context.Background()) }

const (
	unitPath  = "/etc/systemd/system/muncher.service"
	plistPath = "/Library/LaunchDaemons/app.muncher.server.plist"
	label     = "app.muncher.server"
)

func root() error {
	if os.Geteuid() != 0 {
		return ErrNotAdmin
	}
	return nil
}

func run(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func systemd() bool {
	_, err := os.Stat("/run/systemd/system")
	return err == nil
}

// Install sets Muncher up to start with the computer and starts it.
func Install(o Options) error {
	if err := root(); err != nil {
		return err
	}
	if err := o.defaults(); err != nil {
		return err
	}
	if err := checkExe(o.Exe); err != nil {
		return err
	}
	switch {
	case runtime.GOOS == "darwin":
		return installLaunchd(o)
	case systemd():
		return installSystemd(o)
	}
	return ErrUnsupported
}

func installSystemd(o Options) error {
	if _, err := os.Stat(unitPath); err == nil {
		return errors.New("muncher.service is already installed (muncher service uninstall removes it)")
	}
	if _, err := user.Lookup(o.User); err != nil {
		if o.User != "muncher" {
			return fmt.Errorf("no user %q", o.User)
		}
		if err := run("useradd", "--system", "--user-group", "--home-dir", o.DataDir, "--no-create-home",
			"--shell", "/usr/sbin/nologin", "--comment", "Muncher media server", "muncher"); err != nil {
			return err
		}
	}
	// Hardware video encoding needs the GPU's device nodes.
	for _, g := range []string{"video", "render"} {
		if _, err := user.LookupGroup(g); err == nil {
			_ = run("usermod", "--append", "--groups", g, o.User)
		}
	}
	if err := os.MkdirAll(o.DataDir, 0o750); err != nil {
		return err
	}
	if err := run("chown", "-R", o.User+":", o.DataDir); err != nil {
		return err
	}
	if err := os.WriteFile(unitPath, []byte(SystemdUnit(o.Exe, o.User, o.args())), 0o644); err != nil {
		return err
	}
	if err := run("systemctl", "daemon-reload"); err != nil {
		return err
	}
	return run("systemctl", "enable", "--now", "muncher.service")
}

// SystemdUnit is the unit file for Muncher running as user.
func SystemdUnit(exe, user string, args []string) string {
	return `[Unit]
Description=` + DisplayName + `
Documentation=https://github.com/Pro-IT-Services/muncher
Wants=network-online.target
After=network-online.target postgresql.service

[Service]
Type=simple
User=` + user + `
Group=` + user + `
ExecStart=` + quoteArgs(append([]string{exe}, args...)) + `
Restart=on-failure
RestartSec=5
TimeoutStopSec=40
# Muncher only needs its data directory; media folders are read where they are.
NoNewPrivileges=true
ProtectSystem=full
PrivateTmp=true
UMask=0027

[Install]
WantedBy=multi-user.target
`
}

func quoteArgs(a []string) string {
	out := make([]string, len(a))
	for i, s := range a {
		if strings.ContainsAny(s, " \t\"\\") {
			s = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
		}
		out[i] = s
	}
	return strings.Join(out, " ")
}

func installLaunchd(o Options) error {
	if _, err := os.Stat(plistPath); err == nil {
		return errors.New("the Muncher daemon is already installed (muncher service uninstall removes it)")
	}
	if err := os.MkdirAll(o.DataDir, 0o755); err != nil {
		return err
	}
	var args strings.Builder
	for _, a := range append([]string{o.Exe}, o.args()...) {
		args.WriteString("\t\t<string>" + xmlEscape(a) + "</string>\n")
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + label + `</string>
	<key>ProgramArguments</key>
	<array>
` + args.String() + `	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
	</dict>
</dict>
</plist>
`
	if err := os.WriteFile(plistPath, []byte(plist), 0o644); err != nil {
		return err
	}
	return run("launchctl", "bootstrap", "system", plistPath)
}

func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// Uninstall stops and removes the service. The data directory and the
// muncher user are kept.
func Uninstall() error {
	if err := root(); err != nil {
		return err
	}
	if runtime.GOOS == "darwin" {
		_ = run("launchctl", "bootout", "system/"+label)
		return os.Remove(plistPath)
	}
	if _, err := os.Stat(unitPath); err != nil {
		return errors.New("muncher.service was not installed by muncher service install")
	}
	_ = run("systemctl", "disable", "--now", "muncher.service")
	if err := os.Remove(unitPath); err != nil {
		return err
	}
	return run("systemctl", "daemon-reload")
}

// Start starts the installed service.
func Start() error {
	if err := root(); err != nil {
		return err
	}
	if runtime.GOOS == "darwin" {
		return run("launchctl", "kickstart", "system/"+label)
	}
	return run("systemctl", "start", "muncher.service")
}

// Stop stops the installed service.
func Stop() error {
	if err := root(); err != nil {
		return err
	}
	if runtime.GOOS == "darwin" {
		return run("launchctl", "kill", "TERM", "system/"+label)
	}
	return run("systemctl", "stop", "muncher.service")
}

// Status describes the service's state.
func Status() (string, error) {
	if runtime.GOOS == "darwin" {
		if err := exec.Command("launchctl", "print", "system/"+label).Run(); err != nil {
			return "not installed or not running", nil
		}
		return "loaded", nil
	}
	out, _ := exec.Command("systemctl", "is-active", "muncher.service").Output()
	return strings.TrimSpace(string(out)), nil
}

// checkExe refuses to register a program that someone other than root could
// replace, with the FFmpeg next to it: the service starts it at boot (as
// root on macOS). The program, its folders up to / and an ffmpeg folder
// beside it must belong to root and be writable by no one else.
func checkExe(exe string) error {
	paths := []string{exe}
	if ff := filepath.Join(filepath.Dir(exe), "ffmpeg"); exists(ff) {
		paths = append(paths, ff)
		if es, err := os.ReadDir(ff); err == nil {
			for _, e := range es {
				paths = append(paths, filepath.Join(ff, e.Name()))
			}
		}
	}
	for d := filepath.Dir(exe); ; d = filepath.Dir(d) {
		paths = append(paths, d)
		if d == filepath.Dir(d) {
			break
		}
	}
	for _, p := range paths {
		if err := rootOnly(p); err != nil {
			return fmt.Errorf("%w; copy muncher (and its ffmpeg folder) to a root-owned folder such as "+
				"/usr/local/libexec/muncher and run \"sudo muncher service install\" from there", err)
		}
	}
	return nil
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

// rootOnly checks that p belongs to root and only root may change it.
func rootOnly(p string) error {
	fi, err := os.Lstat(p)
	if err != nil {
		return err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	if st.Uid != 0 {
		return fmt.Errorf("%s does not belong to root", p)
	}
	if fi.Mode().Perm()&0o022 != 0 && fi.Mode()&os.ModeSticky == 0 {
		return fmt.Errorf("%s can be changed by users other than root", p)
	}
	return nil
}
