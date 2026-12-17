//go:build !linux

package main

import "gioui.org/io/event"

func onWayland(event.Event) bool { return false }
