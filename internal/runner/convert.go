package runner

import conversion "github.com/hanmuk-oh/brugo/internal/convert"

// Converted is what a conversion reports back.
type Converted = conversion.Result

// Convert imports, exports or renames a collection; see convert.Run. It blocks.
func Convert(op string, args map[string]any) (Converted, error) { return conversion.Run(op, args) }
