package ui

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// mapFile gives a file's bytes without reading them in: pages come from the file as they are
// touched and are shared with whoever else has it open. It stays mapped until brugo exits.
func mapFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close() // the mapping outlives it
	info, err := f.Stat()
	if err != nil || info.Size() == 0 {
		return os.ReadFile(path)
	}
	m, err := windows.CreateFileMapping(windows.Handle(f.Fd()), nil, windows.PAGE_READONLY, 0, 0, nil)
	if err != nil {
		return os.ReadFile(path)
	}
	defer windows.CloseHandle(m)
	p, err := windows.MapViewOfFile(m, windows.FILE_MAP_READ, 0, 0, 0)
	if err != nil {
		return os.ReadFile(path)
	}
	return unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&p))), info.Size()), nil
}
