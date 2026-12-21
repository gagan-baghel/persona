package github

import (
	_ "embed"
	"encoding/json"
)

//go:embed manifest.json
var Manifest json.RawMessage
