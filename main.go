// Command ytgo is a terminal client for searching and playing YouTube videos.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
)

// version is set when building with Nix. Otherwise it comes from the module.
var version string

func versionString() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		return info.Main.Version
	}
	return "unknown"
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "ytgo:", err)
		os.Exit(1)
	}
}

func run() error {
	configPath := flag.String("config", "", "path to the config `file` (default "+defaultConfigPath()+")")
	terminalVideo := flag.Bool("t", false, "play video inside the terminal")
	importing := flag.Bool("import", false, "import the given files from FreeTube, Google Takeout or OPML and exit")
	exportPath := flag.String("export", "", "export the subscriptions to an OPML `file` and exit, - for the standard output")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Usage: ytgo [flags] [search query]\n       ytgo -import file...\n       ytgo -export file\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	if *showVersion {
		fmt.Println("ytgo", versionString())
		return nil
	}

	cfg, err := loadConfig(*configPath)
	if err != nil {
		return err
	}
	if *terminalVideo {
		cfg.TerminalVideo = true
	}

	library, err := openLibrary(cfg.DataPath)
	if err != nil {
		return err
	}

	if *importing {
		return importFiles(os.Stdout, library, flag.Args())
	}

	if *exportPath != "" {
		return exportOPML(os.Stdout, library, *exportPath)
	}

	if _, err := exec.LookPath("mpv"); err != nil {
		return fmt.Errorf("mpv is required for playback: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()

	return newApp(cfg, library).run(ctx, strings.Join(flag.Args(), " "))
}
