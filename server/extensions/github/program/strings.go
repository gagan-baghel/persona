package program

import (
	_ "embed"
	"encoding/json"
)

//go:embed messages.json
var messagesJSON []byte
var translations map[string]map[string]string

func init() {
	if err := json.Unmarshal(messagesJSON, &translations); err != nil {
		panic(err)
	}
}
