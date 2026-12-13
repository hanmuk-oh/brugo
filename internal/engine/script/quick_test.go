package script

import (
	"context"
	"testing"

	"github.com/hanmuk-oh/brugo/internal/engine/model"
)

// quickCases are expressions and "operator operand" pairs of every kind the short way knows,
// passing and failing, with the values that trip a careless comparison.
func quickCases() (list []model.KV) {
	exprs := []string{
		"res.status", "res.body.name", "res.body.items", "res.body.id", "res.body.none", "res.body",
		"null", "undefined", "true", "false", "0", "''", "'200'", "NaN", "[]", "({})", "new String('kim')",
		"new Date(5)", "(() => { throw new Error('x') })()", "res.body.id > 1", "[1, '2', null]", "'a.c'",
	}
	values := []string{
		"eq 200", "200", `eq "200"`, "eq kim", "eq null", "eq undefined", "eq true", "eq NaN", "eq 7", "eq",
		"neq 200", "neq kim", "neq null", "neq NaN",
		"gt 199", "gt 200", "gt kim", "gte 200", "gte 201", "lt 201", "lt 200", "lte 200", "lte 199", "lt NaN",
		"in 200, 201", "in [kim, 7]", "in 1", "notIn [200, 201]", "notIn 5, x", "in null, 2",
		"contains im", "contains z", "contains 2", "contains 00", "notContains z", "notContains im", "notContains 1",
		"length 2", "length 3", "length 0", "length x", "length '3'",
		"matches /^k/", "matches ^2", "matches [", "matches a.c", "notMatches ^z", "notMatches ^k", "notMatches [",
		"startsWith ki", "startsWith z", "startsWith 2", "endsWith im", "endsWith z", "endsWith 0", "endsWith",
		"between 100, 299", "between 300, 400", "between 1", "between a, z", "between 200, 200",
		"isEmpty", "isNotEmpty", "isNull", "isUndefined", "isDefined", "isTruthy", "isFalsy", "isJson",
		"isNumber", "isString", "isBoolean", "isArray",
	}
	for _, e := range exprs {
		for _, v := range values {
			list = append(list, kv(e, v))
		}
	}
	return
}

// A passing assertion is judged without chai. Whatever it says, chai would have said too, and
// a failure reads as chai words it.
func TestQuickAssertionsAgreeWithChai(t *testing.T) {
	list := quickCases()
	judge := func(quick bool) []Check {
		was := assertQuick
		assertQuick = quick
		defer func() { assertQuick = was }()
		return Assert(context.Background(), list, newContext(nil))
	}
	quick, chai := judge(true), judge(false)
	if len(quick) != len(list) || len(chai) != len(list) {
		t.Fatalf("%d and %d checks of %d", len(quick), len(chai), len(list))
	}
	passed := 0
	for i := range list {
		text := func(c Check) string {
			if c.Error != nil {
				return c.Status + ": " + *c.Error
			}
			return c.Status
		}
		if text(quick[i]) != text(chai[i]) {
			t.Errorf("%s %s\n  quick %s\n  chai  %s", list[i].Name, list[i].Value, text(quick[i]), text(chai[i]))
		}
		if chai[i].Status == "pass" {
			passed++
		}
	}
	if passed < 100 || passed > len(list)-100 {
		t.Errorf("%d of %d pass: the cases are one-sided", passed, len(list))
	}
}

// Loading chai is most of what an assertion used to cost.
func TestPassingAssertionsLeaveChaiAlone(t *testing.T) {
	for _, value := range []string{
		"eq 200", "neq 201", "gt 199", "gte 200", "lt 201", "lte 200", "in 200, 201", "notIn 1, 2", "between 100, 299",
		"isDefined", "isNumber",
	} {
		list := []model.KV{kv("res.status", value), kv("res.body.name", "contains im"), kv("res.body.name", "startsWith ki"),
			kv("res.body.name", "endsWith im"), kv("res.body.name", "matches ^k"), kv("res.body.name", "notMatches ^z"),
			kv("res.body.name", "notContains z"), kv("res.body.name", "isString"), kv("res.body.items", "isArray"),
			kv("res.body.items", "length 2"), kv("res.body.items", "isNotEmpty"), kv("[]", "isEmpty"), kv("null", "isNull"),
			kv("res.body.none", "isUndefined"), kv("res.body.id > 1", "isTruthy"), kv("res.body.id < 1", "isFalsy"),
			kv("true", "isBoolean")}
		c := newContext(nil)
		for _, check := range Assert(context.Background(), list, c) {
			if check.Status != "pass" {
				t.Fatalf("%s %s: %s", check.LhsExpr, check.RhsExpr, *check.Error)
			}
		}
		// A runtime alone takes some 3,000 allocations, and chai 10,000 more.
		if n := testing.AllocsPerRun(5, func() { Assert(context.Background(), list, c) }); n > 8000 {
			t.Errorf("%s: %.0f allocations: chai was loaded", value, n)
		}
	}
}
