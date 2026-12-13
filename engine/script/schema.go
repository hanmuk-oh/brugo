package script

import (
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// schemaMismatch is why the value does not match the JSON schema, "" if it does.
func schemaMismatch(value, schema string) string {
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(schema))
	if err != nil {
		return "bad schema: " + err.Error()
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft7)         // ajv's
	c.UseLoader(jsonschema.SchemeURLLoader{}) // no reading of files or addresses a schema names
	if err := c.AddResource("schema.json", doc); err != nil {
		return "bad schema: " + err.Error()
	}
	compiled, err := c.Compile("schema.json")
	if err != nil {
		return "bad schema: " + err.Error()
	}
	v, err := jsonschema.UnmarshalJSON(strings.NewReader(value))
	if err != nil {
		return "the value is not JSON"
	}
	if err := compiled.Validate(v); err != nil {
		return err.Error()
	}
	return ""
}
