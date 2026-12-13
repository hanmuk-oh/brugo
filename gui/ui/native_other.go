//go:build !windows

package ui

import (
	"errors"

	"gioui.org/io/event"
)

const hasNativePicker = false

func pickFolderNative(uintptr, string, string) (string, bool, error) {
	return "", false, errors.New("no native folder dialog on this platform")
}

func windowHandle(event.Event) (uintptr, bool) { return 0, false }

func pickNative(uintptr, string, string, bool) (string, bool, error) {
	return pickFolderNative(0, "", "")
}
