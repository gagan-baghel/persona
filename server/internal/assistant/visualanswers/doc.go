// Package visualanswers holds fail-closed view sensitivity classification, MCP ui:// resource validation,
// and UI v14 action value helpers shared by the assistant's visual answers pipeline.
//
//persona:layer library
package visualanswers

import "github.com/nwverse/persona/sdk/go/wire"

// MergeActionValueFields registers literal and $expr-bound keys from an action's Values/ValueBindings maps as accepted
// reply field keys when they are not already declared by explicit form fields on the view.
func MergeActionValueFields(fields map[string]wire.Component, action *wire.Action) {
	if action == nil {
		return
	}
	for name := range action.Values {
		if _, exists := fields[name]; !exists {
			fields[name] = wire.Component{Type: "field", Kind: "text", Label: name}
		}
	}
	for name := range action.ValueBindings {
		if _, exists := fields[name]; !exists {
			fields[name] = wire.Component{Type: "field", Kind: "text", Label: name}
		}
	}
}
