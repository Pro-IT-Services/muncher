// Command muncher runs the Muncher media server.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"muncher/internal/app"
	"muncher/internal/buildinfo"
	"muncher/internal/config"
	"muncher/internal/logging"
)

const usage = `Usage: muncher [command] [flags]

Commands:
  serve     Run the server (default)
  backup    Write a backup of the database
  restore   Load a backup into an empty database (stop the server first)
  version   Print the version

Run "muncher <command> -h" for the command's flags.
`

func main() {
	args := os.Args[1:]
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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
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
