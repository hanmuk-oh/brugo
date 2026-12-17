//go:build !linux || android || nox11

package main

import (
	"gioui.org/io/event"

	"github.com/hanmuk-oh/brugo/gui/ui"
)

func x11Controls(event.Event) ui.WindowControls { return nil }
