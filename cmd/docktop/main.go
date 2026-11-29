package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/M1XZG/docktop/internal/engine"
	"github.com/M1XZG/docktop/internal/ui"
)

var version = "dev"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "docktop:", err)
		os.Exit(1)
	}
}
func run() error {
	config, err := ui.LoadConfig()
	if err != nil {
		return fmt.Errorf("read preferences: %w", err)
	}
	backendName := flag.String("backend", "docker", "docker or runc")
	dockerContext := flag.String("context", "", "Docker context (default: the CLI's active context)")
	runcRoot := flag.String("runc-root", os.Getenv("RUNC_ROOT"), "runC state root")
	defaultShell := config.Shell
	if defaultShell == "" {
		defaultShell = "/bin/sh"
	}
	refresh := flag.Duration("refresh", time.Duration(config.RefreshSeconds*float64(time.Second)), "refresh interval, 500ms to 60s (saved setting is the default)")
	readOnly := flag.Bool("read-only", config.ReadOnly, "disable lifecycle actions and shells")
	shell := flag.String("shell", defaultShell, "executable to launch inside the container")
	demo := flag.Bool("demo", false, "show a simulated dashboard without a container runtime")
	once := flag.Bool("once", false, "print a JSON snapshot and exit")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.BoolVar(showVersion, "v", false, "print version and exit")
	flag.StringVar(&config.Filter, "f", config.Filter, "initial filter")
	flag.StringVar(&config.Sort, "s", config.Sort, "sort: name, cpu, memory, network, state")
	flag.BoolVar(&config.RunningOnly, "a", config.RunningOnly, "show running containers only")
	flag.BoolVar(&config.Reverse, "r", config.Reverse, "reverse sort order")
	flag.StringVar(&config.Theme, "theme", config.Theme, "midnight, ember, nord, dracula, gruvbox, solarized, mono or custom")
	flag.Parse()
	if *showVersion {
		fmt.Println("docktop", version)
		return nil
	}
	if *refresh < 500*time.Millisecond || *refresh > time.Minute {
		return fmt.Errorf("refresh interval must be between 500ms and 60s")
	}
	if !ui.ValidTheme(config.Theme) {
		return fmt.Errorf("unknown theme %q", config.Theme)
	}
	found := false
	for _, s := range []string{"name", "cpu", "memory", "network", "state"} {
		if s == config.Sort {
			found = true
		}
	}
	if !found {
		return fmt.Errorf("unknown sort field %q", config.Sort)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var backend engine.Backend
	if *demo {
		backend = &engine.Demo{}
	} else {
		switch *backendName {
		case "docker":
			start, c := context.WithTimeout(ctx, 10*time.Second)
			backend, err = engine.NewDocker(start, *dockerContext)
			c()
		case "runc":
			backend, err = engine.NewRunc(*runcRoot)
		default:
			return fmt.Errorf("unknown backend %q", *backendName)
		}
	}
	if err != nil {
		return err
	}
	defer backend.Close()
	if *once {
		request, c := context.WithTimeout(ctx, 20*time.Second)
		defer c()
		if _, err = backend.Snapshot(request); err != nil {
			return err
		}
		time.Sleep(250 * time.Millisecond)
		items, e := backend.Snapshot(request)
		if e != nil {
			return e
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(items)
	}
	return ui.New(backend, ui.Options{Config: config, Refresh: *refresh, ReadOnly: *readOnly, Shell: *shell, Version: version}).Run(ctx)
}
