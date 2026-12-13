package engine

// The Runner's plan: the loop of `bru run` over an explicit list, with iterations, delay, bail,
// jumps, and folders whose members run side by side.

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
)

type rnPlan struct {
	Paths       []string `json:"paths"`
	Delay       int      `json:"delay"` // ms
	Iterations  int      `json:"iterations"`
	Bail        bool     `json:"bail"`
	Parallel    []string `json:"parallel"`
	Concurrency int      `json:"concurrency"`
}

// rnStep is a request, or the members of a parallel folder, which start together.
type rnStep struct {
	item    *rnMerged
	members []rnMember
}

type rnMember struct {
	steps  []rnStep
	single bool // a request that is itself a member
}

type rnTree struct {
	name, dir string
	item      *rnMerged
	kids      []*rnTree
}

func rnPlanSteps(items []*rnMerged, parallel []string) []rnStep {
	root := &rnTree{}
	open := []*rnTree{root}
	for _, it := range items {
		parts := strings.Split(it.node.rel, "/")
		parts = parts[:len(parts)-1]
		depth := 0
		for depth < len(parts) && depth+1 < len(open) && open[depth+1].name == parts[depth] {
			depth++
		}
		open = open[:depth+1]
		for ; depth < len(parts); depth++ {
			f := &rnTree{name: parts[depth], dir: strings.Join(parts[:depth+1], "/")}
			open[depth].kids = append(open[depth].kids, f)
			open = append(open, f)
		}
		open[depth].kids = append(open[depth].kids, &rnTree{item: it})
	}
	var steps func(*rnTree) []rnStep
	steps = func(n *rnTree) []rnStep {
		if !slices.Contains(parallel, n.dir) {
			var out []rnStep
			for _, k := range n.kids {
				if k.item != nil {
					out = append(out, rnStep{item: k.item})
				} else {
					out = append(out, steps(k)...)
				}
			}
			return out
		}
		if len(n.kids) == 0 {
			return nil
		}
		var members []rnMember
		for _, k := range n.kids {
			if k.item != nil {
				members = append(members, rnMember{steps: []rnStep{{item: k.item}}, single: true})
			} else {
				members = append(members, rnMember{steps: steps(k)})
			}
		}
		return []rnStep{{members: members}}
	}
	return steps(root)
}

// rnLimiter hands out slots in the order they were asked for.
type rnLimiter struct {
	mu      sync.Mutex
	free    int
	waiting []chan struct{}
}

func (l *rnLimiter) enqueue() <-chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	c := make(chan struct{})
	if l.free > 0 {
		l.free--
		close(c)
	} else {
		l.waiting = append(l.waiting, c)
	}
	return c
}

func (l *rnLimiter) release() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.waiting) > 0 {
		close(l.waiting[0])
		l.waiting = l.waiting[1:]
	} else {
		l.free++
	}
}

type rnPlanRun struct {
	r     *rnRun
	plan  rnPlan
	slots *rnLimiter
	mu    sync.Mutex
	halt  string
	count int
}

func (p *rnPlanRun) over() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.halt != "" || p.r.ctx.Err() != nil
}

func (p *rnPlanRun) pause() {
	if p.plan.Delay <= 0 {
		return
	}
	select {
	case <-p.r.ctx.Done():
	case <-time.After(time.Duration(p.plan.Delay) * time.Millisecond):
	}
}

// request runs one request and reports it. order sorts it among the others however they
// finish. started is called once it has its place in line.
func (p *rnPlanRun) request(it *rnMerged, iteration int, order []int, beside bool, started func()) *rnResult {
	ticket := p.slots.enqueue()
	immediate := false
	select {
	case <-ticket:
		immediate = true
	default:
		started()
		<-ticket
	}
	defer p.slots.release()
	if p.over() {
		started()
		return nil
	}
	p.mu.Lock()
	p.count++
	slot := p.count
	p.mu.Unlock()
	p.r.call.Event("start", map[string]any{"result": map[string]any{"rel": it.node.rel, "iteration": iteration, "slot": slot, "order": order}})
	if immediate {
		started()
	}
	log := &rnLog{r: p.r}
	if beside {
		log.name = it.name
	}
	// Each run of a request starts from its own copy of what it inherits.
	m := *it
	m.folderVars, m.vars = rnCopy(it.folderVars), rnCopy(it.vars)
	res := p.r.runItem(&m, log, 0)
	log.flush()
	out := res.json()
	out["iterationIndex"], out["slot"], out["order"] = iteration, slot, order
	p.r.call.Event("result", map[string]any{"result": out})
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.halt == "" && p.plan.Bail && res.failed() {
		p.halt = "failure"
	} else if p.halt == "" && res.stop {
		p.halt = "script"
	}
	return res
}

// sequence takes the steps one after another. member says the list is one request that is
// itself a member of a parallel folder.
func (p *rnPlanRun) sequence(list []rnStep, iteration int, order []int, beside, member bool, started func()) error {
	jumps, taken := 0, 0
	warn := func(text string) { (&rnLog{r: p.r}).add("warn", text) }
	for at := 0; at < len(list) && !p.over(); {
		if taken > 0 {
			p.pause()
		}
		if p.over() {
			break
		}
		step := list[at]
		here := append(slices.Clip(order), taken)
		taken++
		if step.members != nil {
			errs := make([]error, len(step.members))
			var wg sync.WaitGroup
			for i, m := range step.members {
				ready := make(chan struct{})
				once := sync.OnceFunc(func() { close(ready) })
				wg.Add(1)
				go func() {
					defer wg.Done()
					defer once()
					errs[i] = p.sequence(m.steps, iteration, append(slices.Clip(here), i), true, m.single, once)
				}()
				<-ready // so that they start in tree order
			}
			started()
			wg.Wait()
			if err := errors.Join(errs...); err != nil {
				return err
			}
			at++
			continue
		}
		res := p.request(step.item, iteration, here, beside, started)
		if res == nil {
			break
		}
		if res.next == nil {
			at++
			continue
		}
		next := *res.next
		if member {
			warn("bru.setNextRequest in '" + step.item.name + "' is ignored: it runs in parallel with its siblings")
			break
		}
		if next == "" {
			break
		}
		if jumps++; jumps > 10000 {
			return errors.New("too many jumps, possible infinite loop")
		}
		to := slices.IndexFunc(list, func(s rnStep) bool { return s.item != nil && s.item.name == next })
		if to < 0 {
			where := ""
			if beside || slices.ContainsFunc(list, func(s rnStep) bool { return s.members != nil }) {
				where = " outside parallel folders in this sequence"
			}
			warn("Could not find request with name '" + next + "'" + where)
			at++
		} else {
			at = to
		}
	}
	return nil
}

// runPlan returns why the plan halted early, "" if it didn't.
func (r *rnRun) runPlan(plan rnPlan, items []*rnMerged) (string, error) {
	if plan.Concurrency <= 0 {
		plan.Concurrency = 8
	}
	p := &rnPlanRun{r: r, plan: plan, slots: &rnLimiter{free: plan.Concurrency}}
	steps := rnPlanSteps(items, plan.Parallel)
	if plan.Iterations > 1 {
		r.total = plan.Iterations
	}
	for i := 0; i < max(1, plan.Iterations) && !p.over(); i++ {
		r.iter = i
		if i > 0 {
			p.pause()
		}
		if p.over() {
			break
		}
		if err := p.sequence(steps, i, []int{i}, false, false, func() {}); err != nil {
			return p.halt, err
		}
	}
	return p.halt, nil
}
