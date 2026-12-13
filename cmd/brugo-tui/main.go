// brugo-tui: brugo in the terminal. It sends, edits and tests the requests of a Bruno collection.
package main

import (
	"fmt"
	"os"
	"runtime/debug"

	tea "charm.land/bubbletea/v2"

	"github.com/hanmuk-oh/brugo/config"
	"github.com/hanmuk-oh/brugo/runner"
	"github.com/hanmuk-oh/brugo/tui"
)

func main() {
	if len(os.Args) > 2 || len(os.Args) == 2 && (os.Args[1] == "-h" || os.Args[1] == "--help") {
		fmt.Fprintln(os.Stderr, "usage: brugo-tui [COLLECTION_DIR]")
		os.Exit(2)
	}
	dir := "."
	if len(os.Args) == 2 {
		dir = os.Args[1]
	}
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(160 << 20)
	}
	engine := runner.NewEngine(runner.BruBin())
	defer engine.Close()
	m, err := tui.New(engine, config.Load(config.Dir()), dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "brugo-tui:", err)
		engine.Close()
		os.Exit(1)
	}
	if _, err := tea.NewProgram(m).Run(); err != nil {
		fmt.Fprintln(os.Stderr, "brugo-tui:", err)
		engine.Close()
		os.Exit(1)
	}
}
