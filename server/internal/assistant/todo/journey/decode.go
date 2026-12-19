package journey

import (
	"encoding/json"
)

// DecodeTodo adapts the manager's DTO without giving this pure projection a dependency on the manager.
func DecodeTodo(todo any) (Todo, error) {
	var out Todo
	raw, err := json.Marshal(todo)
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return Todo{}, err
	}
	return out, nil
}

// DecodeInput starts the pure journey input with the current to-do.
func DecodeInput(todo any) (Input, error) {
	decoded, err := DecodeTodo(todo)
	return Input{Todo: decoded}, err
}
