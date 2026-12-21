package todolist

import (
	"errors"
	"net/url"
)

// ParseFields validates the exclusive projection selector for a todo list.
func ParseFields(query url.Values, full, list, notes string) (string, error) {
	selected := full
	for _, field := range query["fields"] {
		switch field {
		case full:
			continue
		case list, notes:
			if selected == full || selected == field {
				selected = field
				continue
			}
		}
		return full, errors.New("fields must select either list or notes")
	}
	return selected, nil
}
