package xmlfmt

import "testing"

func TestPretty(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"nested", `<a><b x="1">t</b><c/></a>`, "<a>\n  <b x=\"1\">t</b>\n  <c/>\n</a>"},
		{"declaration and comment", `<?xml version="1.0"?><!-- hi --><r><i>1</i></r>`,
			"<?xml version=\"1.0\"?>\n<!-- hi -->\n<r>\n  <i>1</i>\n</r>"},
		{"already indented stays", "<a>\n  <b>1</b>\n</a>", "<a>\n  <b>1</b>\n</a>"},
		{"entities and cdata are kept", `<a><b>x &amp; y</b><c><![CDATA[<z>]]></c></a>`,
			"<a>\n  <b>x &amp; y</b>\n  <c><![CDATA[<z>]]></c>\n</a>"},
		{"namespaces are kept", `<s:E xmlns:s="u"><s:B/></s:E>`, "<s:E xmlns:s=\"u\">\n  <s:B/>\n</s:E>"},
		{"mixed content is left alone", `<p>one <b>two</b> three</p>`, `<p>one <b>two</b> three</p>`},
		{"preserved space is left alone", `<a xml:space="preserve"><b/>  <c/></a>`, `<a xml:space="preserve"><b/>  <c/></a>`},
		{"text with a comment is left alone", "<a>x <!--c-->y</a>", "<a>x <!--c-->y</a>"},
		{"empty element", `<a></a>`, `<a></a>`},
	} {
		got, ok := Pretty(c.in)
		if !ok || got != c.want {
			t.Errorf("%s: got %v %q, want %q", c.name, ok, got, c.want)
		}
		if again, _ := Pretty(got); again != got {
			t.Errorf("%s: not stable: %q", c.name, again)
		}
	}
}

func TestPrettyRefuses(t *testing.T) {
	for _, in := range []string{"", "plain", `<a><b></a>`, `<a>`, `<br>`, `<!DOCTYPE html><html><body></body></html>`, `{"a":1}`, "<a/> tail"} {
		if got, ok := Pretty(in); ok {
			t.Errorf("%q should be left alone, got %q", in, got)
		}
	}
}
