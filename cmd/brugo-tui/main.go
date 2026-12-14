// brugo-tui: brugo in the terminal. It sends, edits and tests the requests of an OpenCollection collection.
package main

import (
	"context"
	"fmt"
	"os"
	"runtime/debug"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/hanmuk-oh/brugo/internal/cli"
	"github.com/hanmuk-oh/brugo/internal/config"
	"github.com/hanmuk-oh/brugo/internal/runner"
	"github.com/hanmuk-oh/brugo/internal/tui"
	"github.com/hanmuk-oh/brugo/internal/update"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "run" { // a collection of that name is ./run
		limitMemory()
		os.Exit(cli.Run(os.Args[2:], os.Stdout, os.Stderr))
	}
	if len(os.Args) > 2 || len(os.Args) == 2 && (os.Args[1] == "-h" || os.Args[1] == "--help") {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	if len(os.Args) == 2 {
		switch os.Args[1] {
		case "-v", "--version", "version":
			fmt.Println("brugo-tui", update.Current())
			return
		case "update": // a collection of that name is ./update
			if err := selfUpdate(); err != nil {
				fmt.Fprintln(os.Stderr, "brugo-tui:", err)
				os.Exit(1)
			}
			return
		}
	}
	update.Cleanup()
	dir := "."
	if len(os.Args) == 2 {
		dir = os.Args[1]
	}
	limitMemory()
	engine := runner.NewEngine()
	defer engine.Close()
	m, err := tui.New(engine, config.Load(config.Dir()), dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "brugo-tui:", err)
		engine.Close()
		os.Exit(1)
	}
	m.CheckUpdates()
	if _, err := tea.NewProgram(m).Run(); err != nil {
		fmt.Fprintln(os.Stderr, "brugo-tui:", err)
		engine.Close()
		os.Exit(1)
	}
}

func limitMemory() {
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(160 << 20)
	}
}

const usage = `usage: brugo-tui [COLLECTION_DIR]
       brugo-tui run ...     run requests without a screen (brugo-tui run --help)
       brugo-tui update      replace brugo-tui with the latest release
       brugo-tui --version`

func selfUpdate() error {
	current := update.Current()
	latest, err := update.Latest(context.Background())
	if err != nil {
		return err
	}
	if update.IsRelease(current) && !update.Newer(latest, current) {
		fmt.Println("brugo-tui", current, "is the latest")
		return nil
	}
	fmt.Println("downloading", latest, "(about 25 MB) ...")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	if err := update.Apply(ctx, latest); err != nil {
		return err
	}
	fmt.Println("updated to", latest)
	return nil
}
