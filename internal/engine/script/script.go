// Package script runs Bruno's scripts, tests and assertions with goja.
package script

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/dop251/goja"

	"github.com/hanmuk-oh/brugo/internal/engine/model"
)

// Context is what a script can see and change. Scripts write through Vars, Req and Res.
type Context struct {
	Vars                              *model.Scopes
	Req                               *model.HTTPRequest
	Res                               *model.HTTPResponse // nil before the response
	CollectionPath, CollectionName    string
	EnvName, RequestPath, RequestName string
	Tags                              []string
	Iteration                         int

	Send func(context.Context, *model.HTTPRequest) (*model.HTTPResponse, error) // bru.sendRequest
	Run  func(context.Context, string) (*model.HTTPResponse, error)             // bru.runRequest
	Log  func(level, text string)                                               // console.*

	Cookies Cookies

	PathParams      []model.KV     // req.getPathParams
	IterationData   map[string]any // bru.runner.iterationData
	TotalIterations int            // 0: not a run over several
	Assertions      []Check        // set by Assert, read by bru.getAssertionResults
	// Set by any call, Assert and Eval included, that writes such a variable.
	EnvChanged, GlobalChanged bool
}

// Cookies is what bru.cookies reaches; a cookie is {key, value, domain, path, …}.
type Cookies interface {
	For(url string) []map[string]any
	Set(url string, cookie map[string]any) error
	Delete(url, name string) error
	Clear() error
}

// Check is the outcome of a test or an assertion.
type Check struct {
	Description string  `json:"description"`
	Status      string  `json:"status"` // pass|fail
	Error       *string `json:"error,omitempty"`
	LhsExpr     string  `json:"lhsExpr,omitempty"`
	RhsExpr     string  `json:"rhsExpr,omitempty"`
}

// Outcome is what a script did besides changing the Context.
type Outcome struct {
	Tests         []Check
	Error         string // uncaught error, "" if it finished
	SkipRequest   bool
	StopExecution bool
	NextRequest   *string // nil: not said; pointing at "": stop the run
	// Names written by bru.setEnvVar(..., {persist:true}) and the global equivalents, and
	// whether env or global variables changed at all.
	PersistEnv, PersistGlobal []string
	EnvChanged, GlobalChanged bool
}

// recovered turns a panic out of the interpreter into an error.
func recovered(set func(error)) {
	if r := recover(); r != nil {
		set(fmt.Errorf("script: %v", r))
	}
}

// Run runs one script (pre-request, post-response or tests).
func Run(ctx context.Context, code string, c *Context) (out Outcome) {
	if strings.TrimSpace(code) == "" {
		return out
	}
	if err := ctx.Err(); err != nil {
		return Outcome{Error: "script stopped: " + err.Error()}
	}
	m, err := newMachine(ctx, c)
	defer m.close()
	defer func() {
		out = m.out
		if err != nil {
			out.Error = m.message(err)
		}
	}()
	defer recovered(func(e error) { err = e })
	if err != nil {
		return
	}
	v, err := m.vm.RunScript("script.js", "(async () => {\n"+code+"\n})()")
	if err != nil {
		return
	}
	if err = m.loop(); err != nil {
		return
	}
	if p, ok := v.Export().(*goja.Promise); ok && p.State() == goja.PromiseStateRejected {
		m.out.Error = m.describe(p.Result())
		if m.out.Error == "" {
			m.out.Error = "script failed"
		}
	}
	return
}

// define makes variables global names, as Bruno does for expressions.
func (m *machine) define(vars map[string]any) {
	for k, v := range vars {
		if k != "bru" && k != "req" && k != "res" {
			m.vm.GlobalObject().Set(k, m.toJS(v))
		}
	}
}

var operators = []string{"eq", "neq", "gt", "gte", "lt", "lte", "in", "notIn", "contains",
	"notContains", "length", "matches", "notMatches", "startsWith", "endsWith", "between"}

var unaryOperators = []string{"isEmpty", "isNotEmpty", "isNull", "isUndefined", "isDefined",
	"isTruthy", "isFalsy", "isJson", "isNumber", "isString", "isBoolean", "isArray"}

// parseOperator splits "operator operand"; without a known operator it is eq.
func parseOperator(value string) (op, operand string, unary bool) {
	first, rest, _ := strings.Cut(strings.TrimSpace(value), " ")
	switch {
	case slices.Contains(unaryOperators, first):
		return first, "", true
	case slices.Contains(operators, first):
		return first, rest, false
	}
	return "eq", value, false
}

// assertQuick lets an assertion that plainly passes do so without chai. Tests turn it off to
// compare.
var assertQuick = true

// expectQuick does the same for expect() in scripts. Once a script has loaded chai, to extend
// it perhaps, expect is chai's own; expectAlways, for tests, keeps comparing the short way.
var expectQuick = expectUntilChai

const (
	expectChai = iota
	expectUntilChai
	expectAlways
)

// Assert evaluates Bruno's assertions: Name is the expression, Value "operator operand".
func Assert(ctx context.Context, assertions []model.KV, c *Context) (checks []Check) {
	enabled := slices.DeleteFunc(slices.Clone(assertions), func(a model.KV) bool { return !a.Enabled })
	if len(enabled) == 0 {
		return nil
	}
	m, err := newMachine(ctx, c)
	defer m.close()
	defer func() { c.Assertions = checks }()
	func() {
		defer recovered(func(e error) { err = e })
		if err == nil && c.Vars != nil {
			s := c.Vars
			for _, vars := range []map[string]any{s.Global, s.Collection, s.Env, s.Folder, s.Request, s.Runtime} {
				m.define(vars)
			}
			for k, v := range s.Process {
				m.define(map[string]any{k: v})
			}
		}
	}()
	for _, a := range enabled {
		rhs := ""
		if a.Value != nil {
			rhs = headerValue(a.Value)
		}
		check := Check{Status: "pass", LhsExpr: a.Name, RhsExpr: rhs}
		failed := err
		if failed == nil {
			failed = ctx.Err()
		}
		if failed == nil {
			func() {
				defer recovered(func(e error) { failed = e })
				op, operand, unary := parseOperator(rhs)
				_, failed = m.check(goja.Undefined(), m.vm.ToValue(a.Name), m.vm.ToValue(op), m.vm.ToValue(operand), m.vm.ToValue(unary))
			}()
		}
		if failed != nil {
			s := m.message(failed)
			check.Status, check.Error = "fail", &s
		}
		checks = append(checks, check)
	}
	return checks
}

// Eval evaluates an expression such as a post-response variable.
func Eval(ctx context.Context, expr string, c *Context) (result any, err error) {
	if expr == "" {
		return expr, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m, err := newMachine(ctx, c)
	defer m.close()
	defer recovered(func(e error) { result, err = nil, e })
	if err != nil {
		return nil, err
	}
	if c.Vars != nil {
		m.define(c.Vars.Env)
		m.define(c.Vars.Runtime)
	}
	v, err := m.evaluate(goja.Undefined(), m.vm.ToValue(strings.TrimSpace(expr)))
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return nil, cerr
		}
		return nil, fmt.Errorf("%s", m.message(err))
	}
	return m.fromJS(v), nil
}
