package script

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/dop251/goja"
)

// machine is one JavaScript runtime with its event loop. It lives for one call only.
type machine struct {
	ctx context.Context
	c   *Context
	out Outcome
	vm  *goja.Runtime

	parse, stringify goja.Callable
	check, evaluate  goja.Callable

	ready    []task
	timers   []timer
	inflight int
	arrived  chan task     // finished bru.sendRequest calls
	done     chan struct{} // closed when the machine is thrown away
	stop     func() bool
}

type task func() error

type timer struct {
	at time.Time
	fn task
}

func newMachine(ctx context.Context, c *Context) (m *machine, err error) {
	defer recovered(func(e error) { err = e })
	m = &machine{ctx: ctx, c: c, vm: goja.New(), arrived: make(chan task), done: make(chan struct{})}
	m.stop = context.AfterFunc(ctx, func() { m.vm.Interrupt("stopped") })
	m.vm.SetMaxCallStackSize(3000)
	jsonObj := m.vm.Get("JSON").ToObject(m.vm)
	m.parse, _ = goja.AssertFunction(jsonObj.Get("parse"))
	m.stringify, _ = goja.AssertFunction(jsonObj.Get("stringify"))

	p, err := program("prelude")
	if err != nil {
		return m, err
	}
	v, err := m.vm.RunProgram(p)
	if err != nil {
		return m, err
	}
	setup, _ := goja.AssertFunction(v)
	hooks, err := setup(goja.Undefined(), m.host())
	if err != nil {
		return m, err
	}
	o := hooks.ToObject(m.vm)
	m.check, _ = goja.AssertFunction(o.Get("check"))
	m.evaluate, _ = goja.AssertFunction(o.Get("evaluate"))
	return m, nil
}

func (m *machine) close() {
	m.stop()
	close(m.done)
}

// loop runs timers and finished requests until nothing is waiting.
func (m *machine) loop() error {
	for {
		if err := m.ctx.Err(); err != nil {
			return err
		}
		if len(m.ready) > 0 {
			f := m.ready[0]
			m.ready = m.ready[1:]
			if err := f(); err != nil {
				return err
			}
			continue
		}
		next := -1
		for i, t := range m.timers {
			if next < 0 || t.at.Before(m.timers[next].at) {
				next = i
			}
		}
		if next < 0 && m.inflight == 0 {
			return nil
		}
		var due <-chan time.Time
		var wait *time.Timer
		if next >= 0 {
			wait = time.NewTimer(time.Until(m.timers[next].at))
			due = wait.C
		}
		select {
		case <-m.ctx.Done():
		case f := <-m.arrived:
			m.inflight--
			m.ready = append(m.ready, f)
		case <-due:
			m.ready = append(m.ready, m.timers[next].fn)
			m.timers = append(m.timers[:next], m.timers[next+1:]...)
		}
		if wait != nil {
			wait.Stop()
		}
	}
}

// message is what an error is reported as.
func (m *machine) message(err error) string {
	if cerr := m.ctx.Err(); cerr != nil {
		return "script stopped: " + cerr.Error()
	}
	var ex *goja.Exception
	if errors.As(err, &ex) {
		return m.describe(ex.Value())
	}
	return err.Error()
}

func (m *machine) describe(v goja.Value) (s string) {
	if v == nil {
		return "undefined"
	}
	defer func() {
		if r := recover(); r != nil {
			s = fmt.Sprint(r)
		}
	}()
	if o, ok := v.(*goja.Object); ok {
		if msg := o.Get("message"); msg != nil && !goja.IsUndefined(msg) {
			return msg.String()
		}
	}
	return v.String()
}

// throw raises a JavaScript Error from a host function.
func (m *machine) throw(format string, args ...any) {
	e, err := m.vm.New(m.vm.Get("Error"), m.vm.ToValue(fmt.Sprintf(format, args...)))
	if err != nil {
		panic(m.vm.NewGoError(err))
	}
	panic(e)
}

// toJS copies a Go value into the runtime, as JSON would carry it.
func (m *machine) toJS(v any) goja.Value {
	switch x := v.(type) {
	case nil:
		return goja.Null()
	case string, bool, int, int64, float64:
		return m.vm.ToValue(x)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return m.vm.ToValue(fmt.Sprint(v))
	}
	out, err := m.parse(goja.Undefined(), m.vm.ToValue(string(b)))
	if err != nil {
		panic(err)
	}
	return out
}

// fromJS copies a value out of the runtime.
func (m *machine) fromJS(v goja.Value) any {
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return nil
	}
	if _, ok := v.(*goja.Object); !ok {
		switch x := v.Export().(type) {
		case int64:
			return float64(x)
		case float64:
			if math.IsNaN(x) || math.IsInf(x, 0) {
				return nil
			}
			return x
		default:
			return x
		}
	}
	if _, ok := goja.AssertFunction(v); ok {
		return "[Function (anonymous)]"
	}
	s, err := m.stringify(goja.Undefined(), v)
	if err != nil {
		panic(err)
	}
	var out any
	if goja.IsUndefined(s) || json.Unmarshal([]byte(s.String()), &out) != nil {
		return nil
	}
	return out
}
