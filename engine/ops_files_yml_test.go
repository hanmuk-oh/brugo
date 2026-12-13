package engine

import "testing"

// A patched file that nothing was changed in stays as it was, emoji and blank lines included.
func TestYmlWriteLeavesTextAlone(t *testing.T) {
	const file = `opencollection: 1.0.0

info:
  name: 결제 API 🚀

config:
  proxy:
    inherit: true
# kept by hand 💡
request:
  headers:
    - name: X-Mood
      value: 🙂 ok

docs:
  content: |-
    # Title 🎉

    text
  type: text/markdown
`
	doc, _, err := ymlParse([]byte(file))
	if err != nil {
		t.Fatal(err)
	}
	out, err := ymlWrite(doc, []byte(file))
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != file {
		t.Errorf("rewritten as:\n%s", out)
	}
}
