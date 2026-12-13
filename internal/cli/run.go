// Package cli is brugo without a screen: `brugo-tui run`, for scripts and CI servers.
package cli

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"github.com/hanmuk-oh/brugo/internal/collection"
	"github.com/hanmuk-oh/brugo/internal/report"
	"github.com/hanmuk-oh/brugo/internal/runner"
	"github.com/hanmuk-oh/brugo/internal/update"
)

// Exit codes. A CI job goes by them, so nothing that didn't run may look like a pass.
const (
	exitPassed = 0
	exitFailed = 1 // a request, a test or an assertion failed
	exitBroken = 2 // the run couldn't be made, or its report couldn't be written
)

const usage = `usage: brugo-tui run [PATH...] [flags]

PATH is a collection, or folders and requests of one; the collection around the current
folder if there is none. Exit status: 0 passed, 1 failures, 2 the run couldn't be made.

  --env NAME              the environment to use
  --env-var NAME=VALUE    set a variable of it, for secrets (repeatable)
  --reporter-junit FILE   write JUnit XML          (also --junit)
  --reporter-html FILE    write an HTML report     (also --html)
  -r                      with the subfolders of a folder
  --tags A,B              only requests with one of these tags
  --exclude-tags A,B      not those with any of these
  --bail                  stop at the first failure
  --delay MS              wait between requests
  --iteration-count N     run it all N times
  --insecure              don't verify TLS certificates
  --cacert FILE           trust this certificate authority too`

type options struct {
	paths             []string
	env, junit, html  string
	cacert            string
	vars              map[string]string
	tags, exclude     []string
	recursive, bail   bool
	insecure          bool
	delay, iterations int
}

func parse(args []string) (o options, err error) {
	o.vars = map[string]string{}
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&o.env, "env", "", "")
	fs.Func("env-var", "", func(s string) error {
		name, value, ok := strings.Cut(s, "=")
		if !ok || name == "" {
			return errors.New("want NAME=VALUE")
		}
		o.vars[name] = value
		return nil
	})
	for _, name := range []string{"junit", "reporter-junit"} {
		fs.StringVar(&o.junit, name, "", "")
	}
	for _, name := range []string{"html", "reporter-html"} {
		fs.StringVar(&o.html, name, "", "")
	}
	list := func(into *[]string) func(string) error {
		return func(s string) error { *into = append(*into, strings.Split(s, ",")...); return nil }
	}
	fs.Func("tags", "", list(&o.tags))
	fs.Func("exclude-tags", "", list(&o.exclude))
	fs.BoolVar(&o.recursive, "r", false, "")
	fs.BoolVar(&o.bail, "bail", false, "")
	fs.BoolVar(&o.insecure, "insecure", false, "")
	fs.StringVar(&o.cacert, "cacert", "", "")
	fs.IntVar(&o.delay, "delay", 0, "")
	fs.IntVar(&o.iterations, "iteration-count", 1, "")
	for { // flags and paths in any order
		if err := fs.Parse(args); err != nil {
			return o, err
		}
		if args = fs.Args(); len(args) == 0 {
			break
		}
		o.paths, args = append(o.paths, args[0]), args[1:]
	}
	if o.iterations < 1 {
		return o, errors.New("--iteration-count must be at least 1")
	}
	return o, nil
}

// requests finds the collection of the paths and the requests they name, in tree order.
func requests(paths []string, recursive bool) (*collection.Collection, []string, error) {
	if len(paths) == 0 {
		paths, recursive = []string{""}, true
	}
	var col *collection.Collection
	picked := map[string]bool{}
	for _, given := range paths {
		abs, err := filepath.Abs(given)
		if err != nil {
			return nil, nil, err
		}
		st, err := os.Stat(abs)
		if err != nil {
			return nil, nil, fmt.Errorf("no such file or folder: %s", given)
		}
		dir := abs
		if !st.IsDir() {
			dir = filepath.Dir(abs)
		}
		root, format, ok := collection.FindRoot(dir)
		if !ok {
			return nil, nil, fmt.Errorf("not a Bruno collection: %s", dir)
		}
		if col == nil {
			col = collection.Load(root, format)
		} else if col.Root != root {
			return nil, nil, errors.New("the paths aren't all of the same collection")
		}
		rel, err := filepath.Rel(root, abs)
		if err != nil {
			return nil, nil, err
		}
		rel = filepath.ToSlash(rel)
		// No path, or the collection itself, means all of it.
		whole := given == "" || rel == "."
		found := false
		for _, n := range col.Nodes {
			if n.IsDir {
				found = found || n.Rel == rel
				continue
			}
			parent := path.Dir(n.Rel)
			under := whole || parent == rel || recursive && strings.HasPrefix(n.Rel, rel+"/")
			if n.Rel == rel || under {
				picked[n.Rel], found = true, true
			}
		}
		if !found && !whole {
			return nil, nil, fmt.Errorf("not a request or folder of the collection: %s", given)
		}
	}
	var out []string
	for _, n := range col.Nodes {
		if picked[n.Rel] && !strings.EqualFold(n.Method, "ws") && !strings.EqualFold(n.Method, "grpc") {
			out = append(out, n.Rel)
		}
	}
	return col, out, nil
}

// clean strips what a file or a server could use to drive a terminal or forge a log.
func clean(s string) string {
	s = strings.ReplaceAll(ansi.Strip(s), "\r\n", "\n")
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

func line(s string) string { return strings.ReplaceAll(clean(s), "\n", " ") }

type ran struct {
	step runner.Step
	item report.Item
}

// Run is `brugo-tui run`. It returns the exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	broken := func(err error) int {
		fmt.Fprintln(stderr, "brugo-tui run:", line(err.Error()))
		return exitBroken
	}
	o, err := parse(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(stdout, usage)
		return exitPassed
	}
	if err != nil {
		return broken(err)
	}
	col, paths, err := requests(o.paths, o.recursive)
	if err != nil {
		return broken(err)
	}
	if o.env != "" && !slices.Contains(col.Envs, o.env) {
		return broken(fmt.Errorf("no environment %q; the collection has %s", o.env, strings.Join(col.Envs, ", ")))
	}

	engine := runner.NewEngine()
	defer engine.Close()
	engine.Open(col.Root, o.env)
	engine.SetPrefs(runner.Prefs{Insecure: o.insecure, CAFile: o.cacert})
	if len(o.tags)+len(o.exclude) > 0 {
		tags, err := engine.Tags()
		if err != nil {
			return broken(err)
		}
		paths = slices.DeleteFunc(paths, func(rel string) bool {
			has := func(wanted []string) bool {
				return slices.ContainsFunc(wanted, func(t string) bool { return slices.Contains(tags[rel], t) })
			}
			return len(o.tags) > 0 && !has(o.tags) || has(o.exclude)
		})
	}
	if len(paths) == 0 {
		return broken(errors.New("No requests to run"))
	}
	known, err := engine.Call("completions", map[string]any{"path": ""})
	if err != nil {
		return broken(err)
	}
	secrets := report.Secrets(known)
	for _, v := range o.vars {
		if !strings.Contains(v, "://") {
			secrets = append(secrets, v)
		}
	}
	mask := report.Mask(secrets)

	nodes := map[string]collection.Node{}
	for _, n := range col.Nodes {
		nodes[n.Rel] = n
	}
	item := func(rel string, iteration int, r *runner.Result) report.Item {
		n := nodes[rel]
		return report.Item{Name: n.Name, Path: strings.TrimSuffix(rel, path.Ext(rel)), Method: n.Method, Iteration: iteration, Result: r}
	}
	fmt.Fprintf(stdout, "%s · env %s · %d requests\n\n", line(col.Name), cmp.Or(o.env, "none"), len(paths))

	var mu sync.Mutex
	var rows []ran
	done := make(chan runner.PlanDone, 1)
	started := time.Now()
	plan := runner.Plan{
		Paths: paths, Delay: time.Duration(o.delay) * time.Millisecond, Iterations: o.iterations,
		StopOnFail: o.bail, EnvVars: maps.Clone(o.vars), Quiet: true,
	}
	engine.RunPlan(plan, func(s runner.Step) {
		if s.Result == nil {
			return
		}
		s.Result.Bytes, s.Result.Raw = nil, ""
		it := item(s.Rel, s.Iteration, s.Result)
		mu.Lock()
		defer mu.Unlock()
		rows = append(rows, ran{s, it})
		fmt.Fprintln(stdout, line(mask(outcome(it))))
	}, func(d runner.PlanDone) { done <- d })
	d := <-done

	switch {
	case len(d.Prompts) > 0:
		return broken(fmt.Errorf("the run asks for values nobody is there to give: %s", strings.Join(d.Prompts, ", ")))
	case d.Error != "":
		return broken(errors.New(mask(d.Error)))
	}
	mu.Lock()
	defer mu.Unlock()
	slices.SortStableFunc(rows, func(a, b ran) int { return slices.Compare(a.step.Order, b.step.Order) })
	var items []report.Item
	have := map[string]bool{}
	for _, r := range rows {
		items = append(items, r.item)
		have[fmt.Sprint(r.step.Iteration, " ", r.step.Rel)] = true
	}
	why := map[string]string{
		runner.HaltFailure: "stopped after the first failure",
		runner.HaltScript:  "a script stopped the run",
	}[d.Halt]
	for i := range o.iterations {
		for _, rel := range paths {
			if !have[fmt.Sprint(i, " ", rel)] {
				items = append(items, item(rel, i, &runner.Result{Skipped: true, StatusText: cmp.Or(why, "not run")}))
			}
		}
	}

	passed, failed, skipped, ok, checks := 0, 0, 0, 0, 0
	for _, it := range items {
		r := it.Result
		switch {
		case r.Skipped:
			skipped++
			continue
		case r.Passed:
			passed++
		default:
			failed++
		}
		for _, c := range r.Checks {
			checks++
			if c.Pass {
				ok++
			}
		}
	}
	if failed > 0 {
		fmt.Fprintln(stdout, "\nFailures")
		for _, it := range items {
			if r := it.Result; !r.Skipped && !r.Passed {
				fmt.Fprintln(stdout, " ", line(mask(it.Path+"  "+r.URL)))
				if r.Error != "" {
					fmt.Fprintln(stdout, "     ", line(mask(r.Error)))
				}
				for _, c := range r.Checks {
					if !c.Pass {
						fmt.Fprintln(stdout, "      ✗", line(mask(c.Msg)))
					}
				}
			}
		}
	}
	if d.Log != "" {
		fmt.Fprintln(stdout, "\nLog\n"+clean(mask(d.Log)))
	}
	summary := fmt.Sprintf("%d requests: %d passed, %d failed", len(items), passed, failed)
	if skipped > 0 {
		summary += fmt.Sprintf(", %d skipped", skipped)
	}
	if checks > 0 {
		summary += fmt.Sprintf(" · tests %d/%d", ok, checks)
	}
	fmt.Fprintln(stdout, "\n"+summary+" · "+d.Wall.Round(time.Millisecond).String())

	info := report.Info{
		Collection: col.Name, Environment: o.env, RunBy: report.Who(), Version: update.Current(),
		Started: started, Took: d.Wall, Note: why,
	}
	info.Commit, info.Dirty = report.Commit(context.Background(), col.Root)
	for _, f := range []struct {
		path  string
		write func(io.Writer, report.Info, []report.Item, []string) error
	}{{o.junit, report.JUnit}, {o.html, report.HTML}} {
		if f.path == "" {
			continue
		}
		var out strings.Builder
		err := f.write(&out, info, items, secrets)
		if err == nil {
			err = os.MkdirAll(filepath.Dir(f.path), 0o755)
		}
		if err == nil {
			err = os.WriteFile(f.path, []byte(out.String()), 0o644)
		}
		if err != nil {
			return broken(err)
		}
		fmt.Fprintln(stdout, "Wrote", f.path)
	}
	if failed > 0 || d.Halt == runner.HaltCancelled {
		return exitFailed
	}
	return exitPassed
}

// outcome is the line a request gets as it finishes.
func outcome(it report.Item) string {
	r := it.Result
	if r.Skipped {
		return "  - " + it.Path + "  skipped: " + r.StatusText
	}
	mark := "✓"
	if !r.Passed {
		mark = "✗"
	}
	status := "no response"
	if r.Status > 0 {
		status = fmt.Sprintf("%d  %.0f ms", r.Status, r.DurationMs)
	}
	return fmt.Sprintf("  %s %s  %s %s", mark, it.Path, strings.ToUpper(it.Method), status)
}
