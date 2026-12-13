package runner

// EngineState is where the engine stands.
type EngineState int

const (
	EngineStarting EngineState = iota
	EngineResident             // one engine serves every run
	EngineStopped
)

// Info is what brugo knows about the engine. Unknown values are empty.
type Info struct {
	State   EngineState
	Version string
	Error   string // why it stopped
}

// Info describes the engine without starting or running anything.
func (e *Engine) Info() Info {
	e.mu.Lock()
	defer e.mu.Unlock()
	select {
	case <-e.ready:
	default:
		return Info{State: EngineStarting}
	}
	if e.sc == nil {
		return Info{State: EngineStopped}
	}
	e.sc.mu.Lock()
	defer e.sc.mu.Unlock()
	in := Info{State: EngineResident, Version: e.sc.version}
	if e.sc.dead {
		in.State = EngineStopped
		if e.sc.deadErr != nil {
			in.Error = e.sc.deadErr.Error()
		}
	}
	return in
}
