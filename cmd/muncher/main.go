// Command muncher runs the Muncher media server.
package main

// The Windows icon of muncher.exe (rsrc_windows_amd64.syso), from the icon
// made in assets/brand.
//go:generate go run ../../scripts/winres -ico ../../packaging/windows/muncher.ico -arch amd64 -o rsrc_windows_amd64.syso

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"muncher/internal/app"
	"muncher/internal/buildinfo"
	"muncher/internal/config"
	"muncher/internal/logging"
	"muncher/internal/service"
)

const usage = `Usage: muncher [command] [flags]

Commands:
  serve     Run the server (default)
  backup    Write a backup of the database
  restore   Load a backup into an empty database (stop the server first)
  service   Start Muncher with the computer: install, uninstall, start, stop, status
  reset-2fa Turn off two-factor sign-in for an account (a lost phone; stop the server first)
  health    Exit 0 when the server on this computer answers (for container health checks)
  version   Print the version

Run "muncher <command> -h" for the command's flags.
`

func main() {
	args := os.Args[1:]
	// Started by Windows' service manager: serve until Windows says stop.
	if service.IsService() {
		os.Exit(service.Run(func(ctx context.Context) int { return serveCtx(ctx, args) }))
	}
	cmd := "serve"
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		cmd, args = args[0], args[1:]
	}
	switch cmd {
	case "serve":
		os.Exit(serve(args))
	case "backup":
		os.Exit(backupCmd(args))
	case "restore":
		os.Exit(restoreCmd(args))
	case "service":
		os.Exit(serviceCmd(args))
	case "reset-2fa":
		os.Exit(reset2FACmd(args))
	case "health":
		os.Exit(healthCmd(args))
	case "version":
		fmt.Println("muncher", buildinfo.Version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
}

func newFlags(name string) (*flag.FlagSet, *string) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	dataDir := fs.String("data-dir", "", "data directory (default: $MUNCHER_DATA_DIR or the OS default)")
	return fs, dataDir
}

func serve(args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return serveCtx(ctx, args)
}

func serveCtx(ctx context.Context, args []string) int {
	if len(args) > 0 && args[0] == "serve" {
		args = args[1:]
	}
	fs, dataDirFlag := newFlags("serve")
	listen := fs.String("listen", "", "listen address, e.g. :8585 (overrides the configuration)")
	debug := fs.Bool("debug", false, "verbose logging")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	dataDir, err := config.ResolveDataDir(*dataDirFlag)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	log, closer, err := logging.Setup(filepath.Join(dataDir, "logs"), level)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open log file:", err)
		return 1
	}
	defer closer.Close()
	slog.SetDefault(log)

	if err := app.Run(ctx, app.Options{DataDir: dataDir, Listen: *listen, Log: log}); err != nil {
		log.Error("server stopped", "err", err)
		return 1
	}
	return 0
}

func cliLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

func backupCmd(args []string) int {
	fs, dataDirFlag := newFlags("backup")
	out := fs.String("out", "", "output file (default: <data dir>/backups/muncher-<time>-manual.zip)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	dataDir, err := config.ResolveDataDir(*dataDirFlag)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	path, m, err := app.BackupCommand(context.Background(), dataDir, *out)
	if err != nil {
		fmt.Fprintln(os.Stderr, "backup failed:", err)
		return 1
	}
	var rows int64
	for _, t := range m.Tables {
		rows += t.Rows
	}
	fmt.Printf("Backup written to %s (%s, schema %d, %d tables, %d rows)\n",
		path, m.SourceDriver, m.SchemaVersion, len(m.Tables), rows)
	return 0
}

func reset2FACmd(args []string) int {
	fs, dataDirFlag := newFlags("reset-2fa")
	user := fs.String("user", "", "the account's user name (required)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *user == "" {
		fmt.Fprintln(os.Stderr, "reset-2fa: -user is required")
		fs.Usage()
		return 2
	}
	dataDir, err := config.ResolveDataDir(*dataDirFlag)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := app.ResetTwoFactorCommand(context.Background(), dataDir, *user); err != nil {
		fmt.Fprintln(os.Stderr, "reset-2fa failed:", err)
		return 1
	}
	fmt.Printf("Two-factor sign-in is off for %s; they can sign in with their password and set it up again.\n", *user)
	return 0
}

func restoreCmd(args []string) int {
	fs, dataDirFlag := newFlags("restore")
	from := fs.String("from", "", "backup file to restore (required)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *from == "" {
		fmt.Fprintln(os.Stderr, "restore: -from is required")
		fs.Usage()
		return 2
	}
	dataDir, err := config.ResolveDataDir(*dataDirFlag)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	m, err := app.RestoreCommand(context.Background(), dataDir, *from, cliLogger())
	if err != nil {
		fmt.Fprintln(os.Stderr, "restore failed:", err)
		return 1
	}
	var rows int64
	for _, t := range m.Tables {
		rows += t.Rows
	}
	fmt.Printf("Restored %d rows from a %s backup taken %s into %s\n",
		rows, m.SourceDriver, m.CreatedAt.Local().Format("2006-01-02 15:04"), dataDir)
	return 0
}

const serviceUsage = `Usage: muncher service <install|uninstall|start|stop|status> [flags]

  install    Run Muncher as a system service that starts with the computer, and start it
             (Windows service, systemd on Linux, launchd on macOS; needs administrator or sudo)
  uninstall  Stop and remove the service (the data directory is kept)
  start, stop, status

The installers (.msi, .deb, .rpm) set the service up themselves.

Flags for install:
`

func serviceCmd(args []string) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Print(serviceUsage)
		installFlags(&service.Options{}).PrintDefaults()
		return 2
	}
	action, args := args[0], args[1:]
	var err error
	switch action {
	case "install":
		var o service.Options
		fs := installFlags(&o)
		if err := fs.Parse(args); err != nil {
			return 2
		}
		if err = service.Install(o); err == nil {
			dir := o.DataDir
			if dir == "" {
				dir = service.SystemDataDir()
			}
			fmt.Printf("Muncher is installed as a service and running. Its data is in %s.\n", dir)
			fmt.Println("Open http://localhost:8585 to finish setting it up.")
		}
	case "uninstall":
		if err = service.Uninstall(); err == nil {
			fmt.Println("The Muncher service is removed. Its data directory is kept.")
		}
	case "start":
		err = service.Start()
	case "stop":
		err = service.Stop()
	case "status":
		var st string
		if st, err = service.Status(); err == nil {
			fmt.Println(st)
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown service action %q\n\n%s", action, serviceUsage)
		return 2
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "service "+action+":", err)
		return 1
	}
	return 0
}

func installFlags(o *service.Options) *flag.FlagSet {
	fs := flag.NewFlagSet("service install", flag.ContinueOnError)
	fs.StringVar(&o.DataDir, "data-dir", "", "data directory (default: "+service.SystemDataDir()+")")
	fs.StringVar(&o.Listen, "listen", "", "listen address, e.g. :8585 (default: the configured one)")
	fs.StringVar(&o.User, "user", "", "Linux: the account the service runs as (default: muncher, created when missing)")
	return fs
}

// healthCmd checks that the server on this computer answers: exit 0 when it
// does. Containers use it as their health check (the image has no curl).
func healthCmd(args []string) int {
	fs := flag.NewFlagSet("health", flag.ContinueOnError)
	listen := fs.String("listen", "", "the server's listen address (default: $MUNCHER_LISTEN or :8585)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	addr := *listen
	if addr == "" {
		addr = os.Getenv("MUNCHER_LISTEN")
	}
	if addr == "" {
		addr = config.DefaultListen
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "health:", err)
		return 2
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	client := &http.Client{Timeout: 4 * time.Second}
	resp, err := client.Get("http://" + net.JoinHostPort(host, port) + "/api/v1/system/info")
	if err != nil {
		fmt.Fprintln(os.Stderr, "health:", err)
		return 1
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, "health: status", resp.Status)
		return 1
	}
	return 0
}
