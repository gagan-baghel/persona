// Package personaltodos serves the owner's checklist and calendar through the shared to-do ledger.
//
//persona:layer application
package personaltodos

import (
	_ "embed"
	"encoding/json"
	"net/http"

	"github.com/nwverse/persona/server/internal/modapi"
)

//go:embed module.json
var manifest []byte

// Module contributes the personal checklist routes and tools.
type Module struct{}

func (Module) Info() modapi.Info {
	var info modapi.Info
	if err := json.Unmarshal(manifest, &info); err != nil {
		panic("personal-todos: module.json: " + err.Error())
	}
	return info
}

func (Module) Register(h modapi.Host) error {
	s := service{logf: h.Logf}
	if todos := h.Todos(); todos != nil {
		s.port = todos.Personal()
	}
	const items = modapi.PersonalTodosPath + "/items"
	routes := []struct {
		pattern string
		handle  http.HandlerFunc
	}{
		{"GET " + items, s.list},
		{"POST " + items, s.create},
		{"GET " + items + "/{id}", s.get},
		{"PATCH " + items + "/{id}", s.edit},
		{"DELETE " + items + "/{id}", s.delete},
		{"PUT " + items + "/{id}/someday", s.someday},
		{"DELETE " + items + "/{id}/someday", s.clearSomeday},
		{"PUT " + items + "/{id}/restored", s.restore},
		{"POST " + items + "/{id}/delegate", s.delegate},
		{"GET " + items + "/{id}/handoff", s.handoffOffers},
		{"POST " + items + "/{id}/handoff", s.handoff},
		{"GET " + modapi.PersonalTodosPath + "/calendar", s.calendar},
		{"POST " + modapi.PersonalTodosPath + "/import/reminders", s.importReminders},
	}
	for _, r := range routes {
		if err := h.AddHubRoute(r.pattern, s.ownerRoute(r.handle)); err != nil {
			return err
		}
	}
	for _, tool := range s.tools() {
		if err := h.AddMCPTool(tool); err != nil {
			return err
		}
	}
	return nil
}
