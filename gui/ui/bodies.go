package ui

import (
	bin "encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// Response bodies live on disk: a response is written to a temporary file as it arrives, and
// only the one on screen is in memory. The files are readable by their owner alone, are
// removed on exit, and what a crashed brugo left behind is removed by the next one.

const (
	spillPrefix = "brugo-bodies-"
	smallBody   = 4 << 10 // not worth a file
	bigBody     = 1 << 20 // worth giving memory back to the system for
	laidOutBig  = 64 << 10
	same        = ^uint64(0)

	releaseAfter = 3 * time.Second
)

type bodyStore struct {
	dir     string
	seq     int
	shown   *runner.Result // the one response that stays in memory
	release *time.Timer
}

// releaseSoon returns freed memory to the system once, when the large work that freed it has
// been over for a few seconds; left to itself the runtime holds on to it for minutes.
func (s *bodyStore) releaseSoon() {
	if s.release == nil {
		s.release = time.AfterFunc(releaseAfter, debug.FreeOSMemory)
		return
	}
	s.release.Reset(releaseAfter)
}

// textSize counts what the texts of r take, shared ones once.
func textSize(r *runner.Result) int {
	n := len(r.Bytes)
	if unsafe.StringData(r.Raw) != unsafe.SliceData(r.Bytes) {
		n += len(r.Raw)
	}
	if unsafe.StringData(r.Body) != unsafe.StringData(r.Raw) {
		n += len(r.Body)
	}
	return n
}

// park moves the texts of r to its file. If that can't be written they stay where they are.
func (s *bodyStore) park(r *runner.Result) {
	if r == nil || r.Away || textSize(r) < smallBody {
		return
	}
	if r.Parked == "" {
		path, err := s.write(r)
		if err != nil {
			return
		}
		r.Parked = path
		runtime.AddCleanup(r, func(p string) { os.Remove(p) }, path)
	}
	if textSize(r) >= bigBody {
		s.releaseSoon()
	}
	r.Body, r.Raw, r.Bytes, r.Away = "", "", nil, true
}

// load brings the texts of a parked response back.
func (s *bodyStore) load(r *runner.Result) {
	if !r.Away {
		return
	}
	r.Away = false
	b, err := os.ReadFile(r.Parked)
	if err != nil || len(b) < 24 {
		r.BodyDropped = true // deleted from under us, say by a cleaner of temporary files
		return
	}
	rest := b[24:]
	next := func(n uint64) []byte {
		n = min(n, uint64(len(rest)))
		part := rest[:n:n]
		rest = rest[n:]
		return part
	}
	// The strings are views of what was read, which nothing writes to.
	text := func(p []byte) string { return unsafe.String(unsafe.SliceData(p), len(p)) }
	bytesLen, rawLen, bodyLen := bin.LittleEndian.Uint64(b), bin.LittleEndian.Uint64(b[8:]), bin.LittleEndian.Uint64(b[16:])
	if bytesLen != same {
		r.Bytes = next(bytesLen)
	}
	if rawLen == same {
		r.Raw = text(r.Bytes)
	} else {
		r.Raw = text(next(rawLen))
	}
	if bodyLen == same {
		r.Body = r.Raw
	} else {
		r.Body = text(next(bodyLen))
	}
}

func (s *bodyStore) write(r *runner.Result) (string, error) {
	if s.dir == "" {
		dir, err := os.MkdirTemp("", spillPrefix+strconv.Itoa(os.Getpid())+"-")
		if err != nil {
			return "", err
		}
		s.dir = dir
	}
	bytesLen, rawLen, bodyLen := same, uint64(len(r.Raw)), uint64(len(r.Body))
	raw, body := r.Raw, r.Body
	if r.Bytes != nil {
		bytesLen = uint64(len(r.Bytes))
		if r.Raw == string(r.Bytes) {
			rawLen, raw = same, ""
		}
	}
	if r.Body == r.Raw {
		bodyLen, body = same, ""
	}
	head := bin.LittleEndian.AppendUint64(nil, bytesLen)
	head = bin.LittleEndian.AppendUint64(head, rawLen)
	head = bin.LittleEndian.AppendUint64(head, bodyLen)
	s.seq++
	path := filepath.Join(s.dir, fmt.Sprintf("%d", s.seq))
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	_, err = f.Write(head)
	if err == nil {
		_, err = f.Write(r.Bytes)
	}
	if err == nil {
		_, err = io.WriteString(f, raw)
	}
	if err == nil {
		_, err = io.WriteString(f, body)
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}

// removeStaleBodies deletes what a brugo that is no longer running left in dir.
func removeStaleBodies(dir string) {
	found, _ := filepath.Glob(filepath.Join(dir, spillPrefix+"*"))
	for _, p := range found {
		pid, _, _ := strings.Cut(strings.TrimPrefix(filepath.Base(p), spillPrefix), "-")
		if n, err := strconv.Atoi(pid); err == nil && !processAlive(n) {
			os.RemoveAll(p)
		}
	}
}

// Close removes the files of this session.
func (u *UI) Close() {
	if u.bodies.dir != "" {
		os.RemoveAll(u.bodies.dir)
		u.bodies.dir = ""
	}
}

// show brings in the response that is about to be drawn or acted on, and puts away the one
// that was there before, along with what the views made of it.
func (u *UI) show(r *runner.Result) {
	if r == nil {
		return
	}
	if old := u.bodies.shown; old != r {
		if old != nil {
			u.forgetViews(old)
			u.bodies.park(old)
		}
		u.bodies.shown = r
	}
	u.bodies.load(r)
}

// forgetViews drops the copies and editors made from r.
func (u *UI) forgetViews(r *runner.Result) {
	if textSize(r) >= laidOutBig {
		u.resetShaper() // it has r's layouts, which only a thousand newer ones would push out
	}
	if u.resp.of == r || u.resp.shown == r {
		u.resp = respView{raw: u.resp.raw}
	}
	f := &u.extra.find
	if f.textOf.of == r {
		f.textOf, f.lines, f.cont = findKey{}, nil, nil
		clear(f.shaped)
		clear(f.lineEds)
	}
	if f.key.of == r {
		f.key, f.matches = findKey{}, nil
	}
	if u.extra.image.of == r {
		u.extra.image = imageView{}
	}
	if u.complete.resp == r {
		u.complete.resp, u.complete.respBody = nil, nil
	}
}
