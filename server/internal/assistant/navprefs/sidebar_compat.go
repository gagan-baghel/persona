package navprefs

import (
	"maps"
	"slices"
)

func sidebarPageKey(key string) string {
	switch key {
	case "knowledge":
		return "kb"
	case "schedules":
		return "routines"
	}
	return key
}

func keepOmittedPlaces(stored, incoming Pages, omitted []string) *Pages {
	missing := make(map[string]bool, len(omitted))
	for _, key := range omitted {
		missing[key] = true
	}
	for _, list := range [][]string{incoming.Order, incoming.Shown, incoming.Hidden} {
		for _, key := range list {
			delete(missing, sidebarPageKey(key))
		}
	}
	for key := range incoming.Assign {
		delete(missing, sidebarPageKey(key))
	}
	if len(missing) == 0 {
		return &incoming
	}
	keep := func(previous, next []string) []string {
		out := slices.Clone(next)
		for index, key := range previous {
			if missing[sidebarPageKey(key)] {
				out = slices.Insert(out, min(index, len(out)), key)
			}
		}
		return out
	}
	incoming.Order = keep(stored.Order, incoming.Order)
	incoming.Shown = keep(stored.Shown, incoming.Shown)
	incoming.Hidden = keep(stored.Hidden, incoming.Hidden)
	incoming.Assign = maps.Clone(incoming.Assign)
	for key, group := range stored.Assign {
		if missing[sidebarPageKey(key)] {
			if incoming.Assign == nil {
				incoming.Assign = make(map[string]string)
			}
			incoming.Assign[key] = group
		}
	}
	return &incoming
}
