package textfmt

import "github.com/nwverse/persona/sdk/go/textfmt"

// SafeID turns a source id into a directory name.
func SafeID(s string) string { return textfmt.SafeID(s) }
