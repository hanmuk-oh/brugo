package httpx

import (
	"encoding/binary"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// startupInfo is STARTUPINFOW with the two fields Go leaves out, by which the C runtime hands
// a child its file descriptors.
type startupInfo struct {
	cb                          uint32
	reserved, desktop, title    *uint16
	x, y, xSize, ySize          uint32
	xChars, yChars, fill, flags uint32
	showWindow, cbReserved2     uint16
	lpReserved2                 *byte
	stdInput, stdOutput, stdErr windows.Handle
}

// startBrowser runs exe with in and out as its fds 3 and 4.
func startBrowser(exe string, args []string, in, out *os.File) (kill, exited func(), err error) {
	handles := []windows.Handle{windows.Handle(in.Fd()), windows.Handle(out.Fd())}
	for _, h := range handles {
		if err := windows.SetHandleInformation(h, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); err != nil {
			return nil, nil, err
		}
	}
	// int32 count, a flag byte per fd, then a handle per fd.
	const n, open, pipe = 5, 0x01, 0x08
	size := int(unsafe.Sizeof(windows.Handle(0)))
	block := make([]byte, 4+n+n*size)
	binary.LittleEndian.PutUint32(block, n)
	for fd := range n {
		h := ^uintptr(0) // closed
		if fd >= 3 {
			block[4+fd] = open | pipe
			h = uintptr(handles[fd-3])
		}
		at := block[4+n+fd*size:]
		if size == 8 {
			binary.LittleEndian.PutUint64(at, uint64(h))
		} else {
			binary.LittleEndian.PutUint32(at, uint32(h))
		}
	}

	attributes, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return nil, nil, err
	}
	defer attributes.Delete()
	// Only these two are inherited.
	err = attributes.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&handles[0]),
		uintptr(len(handles))*unsafe.Sizeof(handles[0]))
	if err != nil {
		return nil, nil, err
	}
	var si windows.StartupInfoEx
	si.ProcThreadAttributeList = attributes.List()
	info := (*startupInfo)(unsafe.Pointer(&si.StartupInfo))
	info.cb = uint32(unsafe.Sizeof(si))
	info.cbReserved2, info.lpReserved2 = uint16(len(block)), &block[0]

	path, err := exec.LookPath(exe)
	if err != nil {
		return nil, nil, err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, nil, err
	}
	quoted := []string{syscall.EscapeArg(path)}
	for _, a := range args {
		quoted = append(quoted, syscall.EscapeArg(a))
	}
	line, err := windows.UTF16PtrFromString(strings.Join(quoted, " "))
	if err != nil {
		return nil, nil, err
	}
	var process windows.ProcessInformation
	err = windows.CreateProcess(name, line, nil, nil, true, windows.EXTENDED_STARTUPINFO_PRESENT, nil, nil,
		&si.StartupInfo, &process)
	if err != nil {
		return nil, nil, err
	}
	windows.CloseHandle(process.Thread)
	done := make(chan struct{})
	kill = func() {
		select {
		case <-done: // the id may be another's by now
		default:
			tree := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(int(process.ProcessId)))
			tree.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
			if tree.Run() != nil {
				windows.TerminateProcess(process.Process, 1)
			}
		}
	}
	exited = func() {
		windows.WaitForSingleObject(process.Process, windows.INFINITE)
		close(done)
		windows.CloseHandle(process.Process)
	}
	return kill, exited, nil
}
