package script

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"
)

// expectCases are test() calls, one per subject and chain: every chain the short way knows,
// those it must hand to chai, passing and failing.
func expectCases() (code string, n int) {
	subjects := []string{
		"200", "'kim'", "''", "true", "false", "null", "undefined", "0", "-0", "NaN", "[]", "[1, 'a', null]", "[NaN]",
		"({})", "({ id: 7, name: 'kim', none: undefined, n: null })", "new String('kim')", "(function () {})",
		"new Date(5)", "'200'", "res.getStatus()", "res.body", "Symbol.for('s')",
	}
	chains := []string{
		".to.equal(200)", ".to.equal('kim')", ".to.equals(true)", ".to.eq(null)", ".to.not.equal(200)", ".not.to.equal('x')",
		".to.equal(undefined)", ".to.equal(NaN)", ".to.equal(0)", ".to.equal(200, 'with a message')",
		".to.eql(200)", ".to.eql('kim')", ".to.eql(NaN)", ".to.eql(0)", ".to.eql(-0)", ".to.eql([])", ".to.eql({})",
		".to.not.eql(200)", ".to.eqls(null)", ".to.deep.equal(200)", ".to.deep.equal({})",
		".to.be.true", ".to.be.false", ".to.be.null", ".to.be.undefined", ".to.be.ok", ".to.exist", ".to.be.empty",
		".to.not.be.true", ".to.not.be.null", ".to.not.be.undefined", ".to.not.be.ok", ".to.not.exist", ".to.not.be.empty",
		".to.be.NaN", ".to.be.json",
		".to.be.a('number')", ".to.be.a('string')", ".to.be.an('array')", ".to.be.an('object')", ".to.be.a('boolean')",
		".to.be.a('function')", ".to.be.a('null')", ".to.be.an('undefined')", ".to.be.a('Number')", ".to.be.a('date')",
		".to.not.be.a('string')", ".to.not.be.an('object')", ".to.be.a('symbol')", ".to.be.an('array').that.is.empty",
		".to.be.a('number').and.equal(200)", ".to.be.a('string').and.not.equal('x')",
		".to.be.above(199)", ".to.be.gt(200)", ".to.be.greaterThan(1)", ".to.be.at.least(200)", ".to.be.gte(201)",
		".to.be.below(201)", ".to.be.lt(200)", ".to.be.at.most(200)", ".to.be.lte(1)", ".to.be.within(100, 299)",
		".to.be.within(300, 400)", ".to.not.be.above(300)", ".to.be.above('a')", ".to.be.above(NaN)", ".to.not.be.within(1, 2)",
		".to.include('im')", ".to.contain('z')", ".to.includes(1)", ".to.contains(null)", ".to.include(NaN)", ".to.not.include('z')",
		".to.not.include(1)", ".to.include({ id: 7 })", ".to.include.members([1])", ".to.include('')", ".to.deep.include(1)",
		".to.have.lengthOf(3)", ".to.have.length(0)", ".to.have.lengthOf(2)", ".to.not.have.lengthOf(1)", ".to.have.length.above(1)",
		".to.have.lengthOf('3')",
		".to.match(/^k/)", ".to.match(/2/)", ".to.not.match(/z/)", ".to.match(/k/g)", ".to.matches(/im$/)",
		".to.be.oneOf([200, 'kim', null])", ".to.be.oneOf([1])", ".to.not.be.oneOf([200])", ".to.be.oneOf(200)",
		".to.have.property('id')", ".to.have.property('id', 7)", ".to.have.property('id', '7')", ".to.have.property('none')",
		".to.have.property('missing')", ".to.have.property('length')", ".to.have.property('name').that.is.a('string')",
		".to.have.property('name').that.equals('kim')", ".to.have.property('id').that.is.above(9)", ".to.not.have.property('id')",
		".to.have.property('n', null)", ".to.have.own.property('id')", ".to.have.nested.property('id')", ".to.have.property(0)",
		".to.have.keys(['id'])", ".to.be.an('object').that.has.property('id')", ".to.satisfy(function (v) { return v === 200; })",
		".to.be.closeTo(200, 1)", ".to.be.instanceOf(Date)", ".to.have.members([])", ".to.have.string('ki')",
		".to.not.include(NaN)", ".to.include('im').and.be.oneOf(['ki'])", ".to.include('im').and.not.be.oneOf(['ki'])",
		".to.include(1).and.not.be.oneOf([1])", ".to.have.lengthOf(3).and.above(2)", ".to.have.lengthOf(3).and.not.below(9)",
		".to.be.jsonBody()", ".which.is.ok", ".and.to.be.ok", ".is.not.ok", ".to.nonsense", ".to.be.a.string", ".then",
	}
	var b strings.Builder
	for _, s := range subjects {
		for _, c := range chains {
			fmt.Fprintf(&b, "test(%q, function () { expect(%s)%s; });\n", fmt.Sprint(n), s, c)
			n++
		}
	}
	return b.String(), n
}

func runExpect(t *testing.T, mode int, code string) Outcome {
	t.Helper()
	was := expectQuick
	expectQuick = mode
	defer func() { expectQuick = was }()
	out := Run(context.Background(), code, newContext(nil))
	if out.Error != "" {
		t.Fatal(out.Error)
	}
	return out
}

// An expect() that plainly passes does so without chai. Whatever it lets through chai would
// have passed too, and what fails reads as chai words it.
func TestQuickExpectAgreesWithChai(t *testing.T) {
	code, n := expectCases()
	quick, chai := runExpect(t, expectAlways, code).Tests, runExpect(t, expectChai, code).Tests
	if len(quick) != n || len(chai) != n {
		t.Fatalf("%d and %d results of %d", len(quick), len(chai), n)
	}
	lines := strings.Split(code, "\n")
	text := func(c Check) string {
		if c.Error != nil {
			return c.Status + ": " + *c.Error
		}
		return c.Status
	}
	want := map[string]string{}
	passed := 0
	for _, c := range chai {
		want[c.Description] = text(c)
		if c.Status == "pass" {
			passed++
		}
	}
	for _, c := range quick {
		if text(c) != want[c.Description] {
			i, _ := strconv.Atoi(c.Description)
			t.Errorf("%s\n  quick %s\n  chai  %s", lines[i], text(c), want[c.Description])
		}
	}
	if passed < n/8 || passed > n-n/8 {
		t.Errorf("%d of %d pass: the cases are one-sided", passed, n)
	}
}

// Chains that are not one statement, and what a script may do with expect besides calling it.
func TestQuickExpectIsStillChai(t *testing.T) {
	code := `
test("kept and used twice", function () { const e = expect(5).to.be; e.above(1); e.below(9); e.not.above(7); e.above(1); });
test("a failure after passes", function () { expect("kim").to.be.a("string").and.include("im").and.have.lengthOf(9); });
test("returned from an async test", async function () { return expect(1).to.equal(1); });
test("fail", function () { expect.fail("told to"); });
test("typeof", function () { if (typeof expect !== "function") throw new Error(typeof expect); });
test("a plugin", function () {
  require("chai").use(function (c) { c.Assertion.addProperty("five", function () { this.assert(this._obj === 5, "not five"); }); });
  expect(5).to.be.five;
  expect(5).to.equal(5);
});
test("after a plugin", function () { expect(6).to.be.five; });
test("property leaves the one it is called on", function () { const e = expect({ a: { b: 1 } }); e.to.have.property("a"); e.to.have.property("b"); });
test("a flag stays on the one it is read from", function () { const e = expect(5); e.not.to.equal(4); e.to.equal(5); });
test("should", function () { require("chai").should(); (5).should.equal(5); });
`
	text := func(c Check) string {
		if c.Error != nil {
			return c.Status + ": " + *c.Error
		}
		return c.Status
	}
	want := map[string]string{"kept and used twice": "fail", "a failure after passes": "fail", "returned from an async test": "pass",
		"fail": "fail", "typeof": "pass", "a plugin": "pass", "after a plugin": "fail", "should": "pass",
		"property leaves the one it is called on": "fail", "a flag stays on the one it is read from": "fail"}
	chai := map[string]string{}
	for _, c := range runExpect(t, expectChai, code).Tests {
		chai[c.Description] = text(c)
		if c.Status != want[c.Description] {
			t.Errorf("chai, %s: %s", c.Description, text(c))
		}
	}
	if len(chai) != len(want) {
		t.Errorf("%d results", len(chai))
	}
	for _, mode := range []int{expectUntilChai, expectAlways} {
		got := runExpect(t, mode, code).Tests
		for _, c := range got {
			if text(c) != chai[c.Description] {
				t.Errorf("mode %d, %s: %s, and with chai %s", mode, c.Description, text(c), chai[c.Description])
			}
		}
		if len(got) != len(want) {
			t.Errorf("mode %d: %d results", mode, len(got))
		}
	}
}

func TestPassingExpectLeavesChaiAlone(t *testing.T) {
	code := `test("ok", function () {
  expect(res.getStatus()).to.equal(200);
  expect(res.getStatus()).to.be.a("number").and.be.within(200, 299);
  expect(res.body).to.have.property("name").that.is.a("string").and.includes("im");
  expect(res.body.items).to.be.an("array").that.has.lengthOf(2);
  expect(res.body.id).to.eql(7);
  expect(res.body.none).to.be.undefined;
  expect(res.body.name).to.exist;
  expect(res.body.name).to.match(/^k/);
  expect(res.body.id > 1).to.be.true;
  expect(res.body.items).to.not.be.empty;
});`
	c := newContext(nil)
	out := Run(context.Background(), code, c)
	if out.Error != "" || len(out.Tests) != 1 || out.Tests[0].Status != "pass" {
		t.Fatalf("%+v", out)
	}
	expectQuick = expectChai
	chai := testing.AllocsPerRun(5, func() { Run(context.Background(), code, c) })
	expectQuick = expectUntilChai
	if n := testing.AllocsPerRun(5, func() { Run(context.Background(), code, c) }); n > chai/2 {
		t.Errorf("%.0f allocations, and %.0f with chai: chai was loaded", n, chai)
	}
}
