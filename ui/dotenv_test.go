package ui

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"gioui.org/io/pointer"
)

// A made-up file with the shapes dotenv accepts.
const dotSample = "# header\r\n\r\nexport A=1   # one\r\nB = 'two words'\r\nC=\"l1\\nl2\"\r\n" +
	"D: colon\r\nE=\r\nF=`back`\r\nMULTI=\"first\r\nsecond\"\r\n# OLD=gone\r\n# note: A=b means nothing here\r\nG=x#y\r\n"

func dotRowNamed(t *testing.T, d *dotDoc, name string) *dotRow {
	t.Helper()
	for _, r := range d.rows() {
		if r.key.Text() == name {
			return r
		}
	}
	t.Fatalf("no row %s", name)
	return nil
}

func dotRender(t *testing.T, d *dotDoc) string {
	t.Helper()
	out, err := d.render()
	if err != nil {
		t.Fatal(err)
	}
	return out.text
}

func TestDotEnvParse(t *testing.T) {
	d := parseDot(dotSample)
	var got []string
	for _, r := range d.rows() {
		got = append(got, r.at.key+"|"+r.at.value+"|"+map[bool]string{true: "on", false: "off"}[r.on.Value])
	}
	want := []string{"A|1|on", "B|two words|on", "C|l1\nl2|on", "D|colon|on", "E||on", "F|back|on",
		"MULTI|first\nsecond|on", "OLD|gone|off", "G|x|on"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
	if text := dotRender(t, d); text != dotSample {
		t.Fatalf("untouched file changed: %q", text)
	}
}

func TestDotEnvEditsKeepTheRest(t *testing.T) {
	edit := func(name string, f func(*dotRow), old, new string) {
		t.Helper()
		d := parseDot(dotSample)
		f(dotRowNamed(t, d, name))
		if got, want := dotRender(t, d), strings.Replace(dotSample, old, new, 1); got != want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, want)
		}
	}
	val := func(v string) func(*dotRow) { return func(r *dotRow) { r.val.SetText(v) } }
	on := func(v bool) func(*dotRow) { return func(r *dotRow) { r.on.Value = v } }
	edit("A", val("9"), "A=1", "A=9")
	edit("A", val("a # b"), "A=1 ", "A='a # b' ")
	edit("B", val("new one"), "'two words'", "'new one'")
	edit("B", val("it's"), "'two words'", `"it's"`)
	edit("D", val("z"), "D: colon", "D: z")
	edit("E", val("now"), "E=\r\n", "E=now\r\n")
	edit("F", val("fr ont"), "`back`", "`fr ont`")
	edit("MULTI", val("x\ny\nz"), "\"first\r\nsecond\"", "\"x\r\ny\r\nz\"")
	edit("A", on(false), "export A=1", "# export A=1")
	edit("B", on(false), "B = 'two words'", "# B='two words'")
	edit("MULTI", on(false), "MULTI=\"first\r\nsecond\"", `# MULTI="first\nsecond"`)
	edit("OLD", on(true), "# OLD=gone", "OLD=gone")
	edit("A", func(r *dotRow) { r.key.SetText("AA") }, "A=1", "AA=1")
}

func TestDotEnvAddDelete(t *testing.T) {
	d := parseDot(dotSample)
	d.remove(dotRowNamed(t, d, "B"))
	r := d.add()
	d.add() // left blank: not written
	r.key.SetText("NEW")
	r.val.SetText("a b")
	want := strings.Replace(dotSample, "B = 'two words'\r\n", "", 1) + "NEW='a b'\r\n"
	if got := dotRender(t, d); got != want {
		t.Fatalf("got %q", got)
	}
	out, _ := d.render()
	d.commit(out)
	if len(d.rows()) != 10 || dotRender(t, d) != want {
		t.Fatalf("after commit: %d rows %q", len(d.rows()), dotRender(t, d))
	}

	// No final newline stays that way, both ways.
	d = parseDot("A=1\nB=2")
	r = d.add()
	r.key.SetText("C")
	if got := dotRender(t, d); got != "A=1\nB=2\nC=" {
		t.Fatalf("append: %q", got)
	}
	d = parseDot("A=1\nB=2")
	d.remove(dotRowNamed(t, d, "B"))
	if got := dotRender(t, d); got != "A=1" {
		t.Fatalf("delete last: %q", got)
	}

	d = parseDot("")
	r = d.add()
	r.val.SetText("v")
	if _, err := d.render(); err == nil {
		t.Fatal("a value without a name must not be written")
	}
	r.key.SetText("has space")
	if _, err := d.render(); err == nil {
		t.Fatal("bad name accepted")
	}
}

// nasty values must come back from the parser bru uses, or be refused.
func TestDotEnvValuesRoundTrip(t *testing.T) {
	values := []string{"", "plain", "two words", " padded ", "a#b", "a # b", "#", `"`, `'`, "`", `""`, `"q"`,
		`it's "x"`, "it's # \"x\"", "a\nb", "a\n# b\nc", "a\r\nb", `back\nslash`, "back\\", `'x\`, "x\\'y",
		"$HOME ${x}", "a=b", "{{v}}", "é ü\u00a0", "tab\there", "a'b\"c`d", "'a'b\"c`d#"}
	base := "K=old\nAFTER='keep'\nZ=\"q\"\n"
	written := map[string]string{}
	for _, v := range values {
		d := parseDot(base)
		r := dotRowNamed(t, d, "K")
		r.val.SingleLine = false
		r.val.SetText(v)
		out, err := d.render()
		if err != nil {
			t.Logf("refused %q", v)
			continue
		}
		got := dotPairs(out.text)
		if len(got) != 3 || got[0] != (dotPair{"K", v, true}) || got[1].value != "keep" || got[2].value != "q" {
			t.Errorf("%q written as %q reads %v", v, out.text, got)
		}
		written[out.text] = v
	}
	if len(written) < len(values)-3 {
		t.Errorf("too many refused: %d of %d", len(values)-len(written), len(values))
	}
	checkWithDotenv(t, written)
}

// checkWithDotenv compares the Go port with the real package, if node and bru are installed.
func checkWithDotenv(t *testing.T, written map[string]string) {
	t.Helper()
	found, _ := filepath.Glob(filepath.Join(os.Getenv("HOME"), ".local/share/pnpm/global/*/.pnpm/dotenv@16*/node_modules/dotenv"))
	node, err := exec.LookPath("node")
	if err != nil || len(found) == 0 {
		t.Log("dotenv package not found: not compared")
		return
	}
	texts := []string{dotSample, "A=\nB=1\n", "A=\n\n'q'\n", "\ufeffA=1\n", "A=\"open\nB=2\n", "A='x' y\n", "  export   A  =  1  \n"}
	for text := range written {
		texts = append(texts, text)
	}
	in, _ := json.Marshal(texts)
	cmd := exec.Command(node, "-e", `const d=require(process.argv[1]);process.stdout.write(JSON.stringify(`+
		`JSON.parse(require('fs').readFileSync(0,'utf8')).map(t=>d.parse(t))))`, found[0])
	cmd.Stdin = strings.NewReader(string(in))
	b, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var theirs []map[string]string
	if err := json.Unmarshal(b, &theirs); err != nil {
		t.Fatal(err)
	}
	for i, text := range texts {
		ours := map[string]string{}
		for _, v := range dotScan(lfOnly(text)) {
			ours[v.key] = v.value
		}
		a, _ := json.Marshal(ours)
		c, _ := json.Marshal(theirs[i])
		if string(a) != string(c) {
			t.Errorf("%q: ours %s, dotenv %s", text, a, c)
		}
	}
}

func TestDotEnvTableAndRaw(t *testing.T) {
	h := newEnvHarness(t)
	u := h.u
	path := filepath.Join(u.col.Root, ".env")
	writeFile(t, path, "# c\r\nDOT=old\r\nOTHER='x'\r\n")
	if err := os.Chmod(path, 0o664); err != nil {
		t.Fatal(err)
	}
	u.openEnvs()
	u.showEnvTab(envDotEnv, "")
	d := u.envs.dot
	if d.doc == nil || u.envs.dirty() {
		t.Fatal("expected a clean table")
	}
	u.setRaw(true)
	u.setRaw(false)
	if u.envs.dirty() {
		t.Fatal("switching views must not change anything")
	}

	// An edit survives going to the raw view and back.
	dotRowNamed(t, d.doc, "DOT").val.SetText("table")
	u.setRaw(true)
	if d.text.Text() != "# c\nDOT=table\nOTHER='x'\n" || !u.envs.dirty() {
		t.Fatalf("raw shows %q", d.text.Text())
	}
	d.text.SetText(d.text.Text() + "PASTED=1\n")
	u.setRaw(false)
	if dotRowNamed(t, d.doc, "PASTED").val.Text() != "1" || !u.envs.dirty() {
		t.Fatal("raw edit lost")
	}

	// Leaving asks.
	u.closeEnvs()
	if u.modal == nil || u.modal.title != "Unsaved changes" {
		t.Fatal("did not ask")
	}
	u.modal = nil
	h.frame()

	editor := dotRowNamed(t, d.doc, "DOT")
	added := d.doc.add()
	added.key.SetText("LAST")
	d.doc.add()
	h.save()
	want := "# c\r\nDOT=table\r\nOTHER='x'\r\nPASTED=1\r\nLAST=\r\n"
	if got := readFile(t, path); got != want {
		t.Fatalf("saved %q (%s)", got, u.summary)
	}
	if st, _ := os.Stat(path); runtime.GOOS != "windows" && st.Mode().Perm() != 0o664 {
		t.Fatalf("mode %v", st.Mode())
	}
	if u.envs.dirty() || dotRowNamed(t, d.doc, "DOT") != editor || len(d.doc.rows()) != 5 {
		t.Fatalf("after save: dirty %v, %d rows", u.envs.dirty(), len(d.doc.rows()))
	}
	if got := h.sent(); !strings.HasSuffix(got, "|table") {
		t.Fatalf("sent %q", got)
	}

	// A change made elsewhere is not overwritten without asking.
	editor.val.SetText("mine")
	writeFile(t, path, "DOT=theirs\n")
	h.save()
	if u.modal == nil || u.modal.title != "File changed on disk" {
		t.Fatalf("no conflict: %s", u.summary)
	}
}

func TestDotEnvClicks(t *testing.T) {
	h := newEnvHarness(t)
	u := h.u
	writeFile(t, filepath.Join(u.col.Root, ".env"), "A=1\nB=2\n")
	u.openEnvs()
	u.showEnvTab(envDotEnv, "")
	h.frame()
	click := func(x, y float32) {
		h.click(x, y, pointer.ButtonPrimary)
		h.frame()
	}
	click(1091, 116) // Raw
	if u.envs.dot.doc != nil {
		t.Fatal("Raw did not switch")
	}
	click(1038, 116) // Table
	if u.envs.dot.doc == nil {
		t.Fatal("Table did not switch")
	}
	click(1154, 194) // the first row's ×
	if text, _ := u.envs.dot.current(); text != "B=2\n" {
		t.Fatalf("delete: %q", text)
	}
	click(70, 240) // + Add variable
	if n := len(u.envs.dot.doc.rows()); n != 2 {
		t.Fatalf("add: %d rows", n)
	}
}

func TestShotDotEnv(t *testing.T) {
	h := newEnvHarness(t)
	u := h.u
	writeFile(t, filepath.Join(u.col.Root, ".env"), "# sample\nexport BASE_URL=http://127.0.0.1:8799\n"+
		"API_TOKEN=made-up-value\nGREETING='hello world'\n# DEBUG=1\nKEY=\"line one\nline two\"\n")
	u.openEnvs()
	u.showEnvTab(envDotEnv, "")
	h.shot(t, "dotenv-table")
	dotRowNamed(t, u.envs.dot.doc, "GREETING").val.SetText("changed")
	u.envs.dot.doc.add()
	u.envs.reveal.Value = true
	h.shot(t, "dotenv-dirty")
	u.setRaw(true)
	h.shot(t, "dotenv-raw")
}
