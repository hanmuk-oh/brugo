package jscomplete

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"strings"
)

// The autocomplete hints live in hints.json, grouped by the object they belong to and kept in
// the order they are offered. In it:
//
//	label     what the list shows
//	insert    what is typed, when it differs: <|x|> is left selected to type over, <||> places
//	          the caret
//	desc      one line shown under the list
//	%value% %text% %number%   stand for an example that suits the editor
//
// The other fields say where a hint applies; "pm" entries also say what they turn into, with
// %s for the arguments as typed and %n for a quoted one without its quotes.
type hint struct {
	Label  string `json:"label"`
	Insert string `json:"insert"`
	Desc   string `json:"desc"`
	Detail string `json:"detail"`

	After      string `json:"after"`      // chai: the words it may follow
	Response   bool   `json:"response"`   // needs a response
	ScriptOnly bool   `json:"scriptOnly"` // not offered in assertions

	// pm
	Args   string `json:"args"`   // offered when none were typed; "-" = a property
	To     string `json:"to"`     // the Bruno code
	Quoted string `json:"quoted"` // the code for a quoted argument, if it differs
	Lower  bool   `json:"lower"`  // the argument is a header name
	Phase  string `json:"phase"`  // "res" needs a response, "pre" only before the request
}

//go:embed hints.json
var hintsJSON []byte

var hints = func() map[string][]hint {
	var out map[string][]hint
	d := json.NewDecoder(bytes.NewReader(hintsJSON))
	d.DisallowUnknownFields() // a misspelt field would be silently ignored
	if err := d.Decode(&out); err != nil {
		panic("hints.json: " + err.Error())
	}
	marks := strings.NewReplacer("<||>", SelMark, "<|", SelMark, "|>", SelMark) // one mark alone is a caret
	for _, list := range out {
		for i := range list {
			if list[i].Insert == "" {
				list[i].Insert = list[i].Label
			}
			list[i].Insert = marks.Replace(list[i].Insert)
		}
	}
	return out
}()
