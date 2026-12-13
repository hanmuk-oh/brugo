package httpx

import (
	"io"
	"os"
	"syscall"
	"testing"
)

// The child finds its fds 3 and 4 the way Chrome does, through the C runtime.
func TestStartBrowserDescriptors(t *testing.T) {
	if os.Getenv("BRUGO_FD_CHILD") != "" {
		find := syscall.NewLazyDLL("msvcrt.dll").NewProc("_get_osfhandle")
		in, _, _ := find.Call(3)
		out, _, _ := find.Call(4)
		data := make([]byte, 4)
		io.ReadFull(os.NewFile(in, "in"), data)
		os.NewFile(out, "out").Write(append([]byte("got "), data...))
		os.Exit(0)
	}
	t.Setenv("BRUGO_FD_CHILD", "1")
	childIn, input, err1 := os.Pipe()
	output, childOut, err2 := os.Pipe()
	if err1 != nil || err2 != nil {
		t.Fatal(err1, err2)
	}
	self, _ := os.Executable()
	_, exited, err := startBrowser(self, []string{"-test.run=TestStartBrowserDescriptors"}, childIn, childOut)
	childIn.Close()
	childOut.Close()
	if err != nil {
		t.Fatal(err)
	}
	input.Write([]byte("ping"))
	data, err := io.ReadAll(output)
	exited()
	if string(data) != "got ping" {
		t.Fatalf("%q %v", data, err)
	}
}
