package runner

import (
	"encoding/json"
	"strconv"
	"time"
)

// A load run: requests are sent once as a run sends them, and then the ones to load are resent
// as they went out, by several senders at once, for a while.

const (
	MaxLoadConcurrency = 200
	MaxLoadDuration    = 30 * time.Minute
)

type LoadPlan struct {
	Paths       []string // sent once, in order, before the load: a login, and the requests to load
	Load        []string // of those, the ones that are resent
	Concurrency int      // requests in flight at once
	Duration    time.Duration
	Prompts     map[string]string
}

// Limited is the plan within what a load run allows.
func (p LoadPlan) Limited() LoadPlan {
	p.Concurrency = min(max(p.Concurrency, 1), MaxLoadConcurrency)
	p.Duration = min(max(p.Duration, time.Second), MaxLoadDuration)
	return p
}

// LoadTarget is where a request of a load run would go.
type LoadTarget struct{ Rel, Method, URL string }

// LoadStats are the requests of a load run so far. Times are in milliseconds.
type LoadStats struct {
	Elapsed          time.Duration
	Requests, Failed int // failed: no response, or a status of 400 and up
	Bytes            int
	RPS              float64
	Mean, P50, P95   float64
	P99, Max         float64
}

// LoadPoint is one second of a load run.
type LoadPoint struct {
	T                int // seconds from the start
	Requests, Failed int
	P50, P95         float64
}

type LoadFailure struct {
	Text  string
	Count int
}

type LoadDone struct {
	Stats     LoadStats
	Series    []LoadPoint
	Status    map[int]int // responses by status
	Errors    []LoadFailure
	Senders   int
	Cancelled bool
	Error     string   // nothing was loaded
	Prompts   []string // nothing was sent: answers for these `{{?name}}`s are needed first
}

type rawLoadStats struct {
	ElapsedMs                     float64
	Requests, Failed, Bytes       int
	RPS, Mean, P50, P95, P99, Max float64
}

func (r rawLoadStats) stats() LoadStats {
	return LoadStats{Elapsed: time.Duration(r.ElapsedMs * float64(time.Millisecond)), Requests: r.Requests, Failed: r.Failed,
		Bytes: r.Bytes, RPS: r.RPS, Mean: r.Mean, P50: r.P50, P95: r.P95, P99: r.P99, Max: r.Max}
}

func (p LoadPlan) args() map[string]any {
	p = p.Limited()
	msg := map[string]any{"paths": p.Paths, "load": p.Load, "concurrency": p.Concurrency, "seconds": p.Duration.Seconds()}
	if p.Prompts != nil {
		msg["prompts"] = p.Prompts
	}
	return msg
}

// LoadTargets says where the plan's requests would go, sending nothing. With prompts, answers
// are needed first.
func (e *Engine) LoadTargets(p LoadPlan) (targets []LoadTarget, prompts []string, err error) {
	args := p.args()
	args["preview"] = true
	out, err := e.Call("load", args)
	if err != nil {
		return nil, nil, err
	}
	b, _ := json.Marshal(out)
	var reply struct {
		Targets []LoadTarget
		Prompts []string
	}
	err = json.Unmarshal(b, &reply)
	return reply.Targets, reply.Prompts, err
}

// RunLoad runs the plan. onTick is called about once a second and done exactly once at the
// end, both from background goroutines.
func (e *Engine) RunLoad(p LoadPlan, onTick func(LoadStats), done func(LoadDone)) Canceler {
	run := &engineRun{}
	go func() {
		e.wait()
		sc := e.resident()
		if sc == nil {
			done(LoadDone{Error: "the engine is not running"})
			return
		}
		if !run.setInner(func() { sc.call(map[string]any{"op": "cancel"}, nil, nil) }) {
			done(LoadDone{Cancelled: true})
			return
		}
		msg := p.args()
		msg["op"] = "load"
		sc.call(msg,
			func(r reply) {
				var st rawLoadStats
				if r.Event == "load" && json.Unmarshal(r.Result, &st) == nil {
					onTick(st.stats())
				}
			},
			func(r reply) {
				var end struct {
					Stats     rawLoadStats
					Series    []LoadPoint
					Status    map[string]int
					Errors    []LoadFailure
					Senders   int
					Cancelled bool
					Prompts   []string
				}
				_ = json.Unmarshal(r.raw, &end)
				d := LoadDone{Stats: end.Stats.stats(), Series: end.Series, Errors: end.Errors, Senders: end.Senders,
					Cancelled: end.Cancelled || r.Cancelled, Prompts: end.Prompts, Status: map[int]int{}}
				for code, n := range end.Status {
					if c, err := strconv.Atoi(code); err == nil {
						d.Status[c] = n
					}
				}
				if r.Ok != nil && !*r.Ok {
					d.Error = r.Error
				}
				done(d)
			})
	}()
	return run
}
