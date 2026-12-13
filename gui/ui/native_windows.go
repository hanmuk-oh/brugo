package ui

import (
	"errors"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"gioui.org/app"
	"gioui.org/io/event"
	"golang.org/x/sys/windows"
)

// The Explorer dialogs (IFileOpenDialog, IFileSaveDialog), called through COM without cgo.

const hasNativePicker = true

// saveDialog is the system's "Save as" window; tests replace it.
var saveDialog = saveReportNative

var (
	ole32            = windows.NewLazySystemDLL("ole32.dll")
	shell32          = windows.NewLazySystemDLL("shell32.dll")
	coCreateInstance = ole32.NewProc("CoCreateInstance")
	shCreateItem     = shell32.NewProc("SHCreateItemFromParsingName")

	clsidFileOpenDialog = windows.GUID{Data1: 0xdc1c5a9c, Data2: 0xe88a, Data3: 0x4dde, Data4: [8]byte{0xa5, 0xa1, 0x60, 0xf8, 0x2a, 0x20, 0xae, 0xf7}}
	iidFileOpenDialog   = windows.GUID{Data1: 0xd57c7288, Data2: 0xd4ad, Data3: 0x4768, Data4: [8]byte{0xbe, 0x02, 0x9d, 0x96, 0x95, 0x32, 0xd9, 0x60}}
	clsidFileSaveDialog = windows.GUID{Data1: 0xc0b4e2f3, Data2: 0xba21, Data3: 0x4773, Data4: [8]byte{0x8d, 0xba, 0x33, 0x5e, 0xc9, 0x46, 0xeb, 0x8b}}
	iidFileSaveDialog   = windows.GUID{Data1: 0x84bccd23, Data2: 0x5fde, Data3: 0x4cdb, Data4: [8]byte{0xae, 0xa4, 0xaf, 0x64, 0xb8, 0x3d, 0x78, 0xab}}
	iidShellItem        = windows.GUID{Data1: 0x43826d1e, Data2: 0xe718, Data3: 0x42ee, Data4: [8]byte{0xbc, 0x55, 0xa1, 0xe2, 0x61, 0xc3, 0x7b, 0xfe}}
)

const (
	fosPickFolders     = 0x20
	fosForceFilesystem = 0x40
	sigdnFileSysPath   = 0x80058000
	hrCancelled        = 0x800704c7

	// vtable slots
	slotRelease, slotShow, slotSetOptions, slotGetOptions = 2, 3, 9, 10
	slotSetFileTypes, slotSetFileName, slotSetExtension   = 4, 15, 22
	slotSetFolder, slotSetTitle, slotGetResult            = 12, 17, 20
	slotGetDisplayName                                    = 5
)

type comObject struct{ vtbl *[32]uintptr }

func (o *comObject) call(slot int, args ...uintptr) error {
	hr, _, _ := syscall.SyscallN(o.vtbl[slot], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	if int32(hr) < 0 {
		return syscall.Errno(uint32(hr))
	}
	return nil
}

func pickFolderNative(owner uintptr, title, start string) (string, bool, error) {
	return pickNative(owner, title, start, true)
}

// pickNative shows the Explorer open dialog, modal to owner. ok is false if the user cancels.
func pickNative(owner uintptr, title, start string, folders bool) (string, bool, error) {
	var options uint32
	if folders {
		options = fosPickFolders
	}
	return showFileDialog(owner, &clsidFileOpenDialog, &iidFileOpenDialog, title, start, options, nil)
}

type fileType struct{ name, pattern *uint16 } // COMDLG_FILTERSPEC

// saveReportNative shows the Explorer save dialog for an HTML file, offering path.
func saveReportNative(owner uintptr, title, path string) (string, bool, error) {
	kind, err := windows.UTF16PtrFromString("HTML report (*.html)")
	if err != nil {
		return "", false, err
	}
	pattern, err := windows.UTF16PtrFromString("*.html")
	if err != nil {
		return "", false, err
	}
	ext, err := windows.UTF16PtrFromString("html")
	if err != nil {
		return "", false, err
	}
	name, err := windows.UTF16PtrFromString(filepath.Base(path))
	if err != nil {
		return "", false, err
	}
	types := &fileType{kind, pattern}
	defer runtime.KeepAlive(types)
	return showFileDialog(owner, &clsidFileSaveDialog, &iidFileSaveDialog, title, filepath.Dir(path), 0, func(dlg *comObject) error {
		if err := dlg.call(slotSetFileTypes, 1, uintptr(unsafe.Pointer(types))); err != nil {
			return err
		}
		if err := dlg.call(slotSetExtension, uintptr(unsafe.Pointer(ext))); err != nil {
			return err
		}
		return dlg.call(slotSetFileName, uintptr(unsafe.Pointer(name)))
	})
}

// showFileDialog runs one of the two Explorer dialogs, starting in the folder start.
func showFileDialog(owner uintptr, clsid, iid *windows.GUID, title, start string, options uint32, setup func(*comObject) error) (path string, ok bool, err error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// S_FALSE (already initialised) comes back as an error too; only a mode clash is fatal.
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err == nil || errors.Is(err, syscall.Errno(1)) {
		defer windows.CoUninitialize()
	} else {
		return "", false, err
	}

	var dlg *comObject
	hr, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(clsid)), 0, 1, /* in-process */
		uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&dlg)))
	if int32(hr) < 0 {
		return "", false, syscall.Errno(uint32(hr))
	}
	defer dlg.call(slotRelease)

	var opts uint32
	if err := dlg.call(slotGetOptions, uintptr(unsafe.Pointer(&opts))); err != nil {
		return "", false, err
	}
	if err := dlg.call(slotSetOptions, uintptr(opts|options|fosForceFilesystem)); err != nil {
		return "", false, err
	}
	t, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return "", false, err
	}
	_ = dlg.call(slotSetTitle, uintptr(unsafe.Pointer(t)))

	if s, err := windows.UTF16PtrFromString(start); err == nil && start != "" {
		var item *comObject
		hr, _, _ := shCreateItem.Call(uintptr(unsafe.Pointer(s)), 0, uintptr(unsafe.Pointer(&iidShellItem)), uintptr(unsafe.Pointer(&item)))
		if int32(hr) >= 0 {
			_ = dlg.call(slotSetFolder, uintptr(unsafe.Pointer(item)))
			_ = item.call(slotRelease)
		}
	}

	if setup != nil {
		if err := setup(dlg); err != nil {
			return "", false, err
		}
	}

	if err := dlg.call(slotShow, owner); err != nil {
		if errors.Is(err, syscall.Errno(hrCancelled)) {
			return "", false, nil
		}
		return "", false, err
	}
	var item *comObject
	if err := dlg.call(slotGetResult, uintptr(unsafe.Pointer(&item))); err != nil {
		return "", false, err
	}
	defer item.call(slotRelease)
	var name *uint16
	if err := item.call(slotGetDisplayName, sigdnFileSysPath, uintptr(unsafe.Pointer(&name))); err != nil {
		return "", false, err
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(name))
	return windows.UTF16PtrToString(name), true, nil
}

// windowHandle extracts the HWND from a Gio event, if it carries one.
func windowHandle(e event.Event) (uintptr, bool) {
	v, ok := e.(app.Win32ViewEvent)
	return v.HWND, ok
}
