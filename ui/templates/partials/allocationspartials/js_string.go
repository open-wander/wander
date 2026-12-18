package allocationspartials

import "github.com/a-h/templ"

// jsString encodes value as a JavaScript string literal for an Alpine x-data
// expression. HTML escaping of the attribute alone would let a quote end the
// string once the browser decodes it. The encoder also escapes <, > and &, so
// the literal cannot close an enclosing element.
func jsString(value string) string {
	encoded, _ := templ.JSONString(value)
	return encoded
}
