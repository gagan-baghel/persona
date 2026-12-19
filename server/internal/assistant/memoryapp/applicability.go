package memoryapp

import (
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
)

// The bounds of the optional applicability triple, as memory.schema.json states
// them. An invalid block is ignored as that one dimension (ValidateReported):
// the entry and its other dimensions survive.
const (
	applicabilityPlacesMost    = 32
	applicabilityExecutorsMost = 4
	placeIDMost                = 128
	placeNameMost              = 128
	whenEndRefMost             = 128
	whenEndLabelMost           = 128
)

var (
	// entryIDPattern and entrySpacePattern are the schema's entry-id and
	// space-slug shapes, compiled lazily like the rest of the server's regexes.
	// Place ids deliberately have a separate, opaque rule (placeIDOK).
	entryIDPattern    = lazyre.New(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
	entrySpacePattern = lazyre.New(`^[a-z0-9][a-z0-9-]{0,63}$`)
	whenDatePattern   = lazyre.New(`^[0-9]{4}(-[0-9]{2})?(-[0-9]{2})?$`)
)

// executorRoles are the closed who-dimension roles (MemoryWho.executors enum).
var executorRoles = map[string]bool{
	"main": true, "leader": true, "worker": true, "background": true,
}

// endEvents are the closed when-end events (MemoryWhenEnd.event enum).
var endEvents = map[string]bool{
	"todo_closed": true,
}

// Validate runs the entry-base rules and decodes the optional applicability
// triple. ok is false only for a base-rule violation (status, entry id, text,
// space, categories or rank), which drops the whole entry. A malformed
// dimension is returned nil and does not affect ok; use ValidateReported for
// its aggregate reason counts. The normalized text/tags mapping stays in the
// assistant root package, which owns its assembler DTO.
func Validate(w wire.MemoryEntry) (*proto.AssistantEntryWhere, *proto.AssistantEntryWho, *proto.AssistantEntryWhen, bool) {
	where, who, when, ok, _ := ValidateReported(w)
	return where, who, when, ok
}

// ValidateReported is Validate plus per-dimension "dimension/reason" counters.
// Each of where, who and when is validated independently: an invalid one is nil
// and counted, while the entry and the other valid dimensions are kept. This is
// the same with the assembly switch on or off because validation never reads it.
func ValidateReported(w wire.MemoryEntry) (*proto.AssistantEntryWhere, *proto.AssistantEntryWho, *proto.AssistantEntryWhen, bool, map[string]int) {
	text := strings.TrimSpace(w.Text)
	switch {
	case w.Status != "active", !entryIDPattern.MatchString(w.ID), text == "",
		utf8.RuneCountInString(w.Text) > EntryTextMost,
		w.OriginSpace != "" && !entrySpacePattern.MatchString(w.OriginSpace),
		len(w.Categories) > EntryCategoriesMost, w.Rank < 0, w.Rank > EntryRankMost:
		return nil, nil, nil, false, nil
	}
	where, who, when, drops := decodeReported(w)
	return where, who, when, true, drops
}

// Decode validates and maps the optional where/who/when blocks without the
// entry-base rules. ok reports whether every present block was valid; an
// invalid dimension is nil without suppressing the others. Callers that keep
// the entry regardless use DecodeReported.
func Decode(w wire.MemoryEntry) (*proto.AssistantEntryWhere, *proto.AssistantEntryWho, *proto.AssistantEntryWhen, bool) {
	where, who, when, drops := DecodeReported(w)
	return where, who, when, len(drops) == 0
}

// DecodeReported is Decode plus the ignored-dimension counters.
func DecodeReported(w wire.MemoryEntry) (*proto.AssistantEntryWhere, *proto.AssistantEntryWho, *proto.AssistantEntryWhen, map[string]int) {
	return decodeReported(w)
}

func decodeReported(w wire.MemoryEntry) (*proto.AssistantEntryWhere, *proto.AssistantEntryWho, *proto.AssistantEntryWhen, map[string]int) {
	var drops map[string]int
	where, reason := whereOfReason(w.Where)
	if reason != "" {
		where, drops = nil, AddDrop(drops, "where", reason)
	}
	who, reason := whoOfReason(w.Who)
	if reason != "" {
		who, drops = nil, AddDrop(drops, "who", reason)
	}
	when, reason := whenOfReason(w.When)
	if reason != "" {
		when, drops = nil, AddDrop(drops, "when", reason)
	}
	return where, who, when, drops
}

// whereOf keeps the original boolean shape for package tests and callers;
// whereOfReason carries the aggregate reason.
func whereOf(in *wire.MemoryWhere) (*proto.AssistantEntryWhere, bool) {
	out, reason := whereOfReason(in)
	return out, reason == ""
}

func whereOfReason(in *wire.MemoryWhere) (*proto.AssistantEntryWhere, string) {
	if in == nil {
		return nil, ""
	}
	mode := proto.AssistantEntryApplicabilityMode(in.Mode)
	if !mode.Valid() {
		return nil, "mode"
	}
	if len(in.Places) > applicabilityPlacesMost || len(in.Excluded) > applicabilityPlacesMost || len(in.Reincluded) > applicabilityPlacesMost {
		return nil, "too_many_places"
	}
	out := &proto.AssistantEntryWhere{Mode: mode}
	for _, set := range []struct {
		src []wire.MemoryPlaceRef
		dst *[]proto.AssistantEntryPlace
	}{{in.Places, &out.Places}, {in.Excluded, &out.Excluded}, {in.Reincluded, &out.Reincluded}} {
		for _, p := range set.src {
			kind := proto.AssistantEntryPlaceKind(p.Kind)
			if !kind.Valid() {
				return nil, "place_kind"
			}
			if !placeIDOK(p.ID.String()) {
				return nil, "place_id"
			}
			if utf8.RuneCountInString(p.Name) > placeNameMost {
				return nil, "place_name"
			}
			// One normalized value at the boundary: comparisons use the same
			// placeCoord, so Unicode, whitespace, case and punctuation match.
			id := placeCoord(p.ID.String())
			*set.dst = append(*set.dst, proto.AssistantEntryPlace{Kind: kind, ID: proto.AssistantEntryPlaceID(id), Name: p.Name})
		}
	}
	return out, ""
}

// placeIDOK applies the opaque place-id rule: 1..128 runes, not empty or all
// whitespace, and no Unicode control character. Leading/trailing ordinary
// whitespace and internal spaces are allowed and normalized afterwards.
func placeIDOK(s string) bool {
	if s == "" || utf8.RuneCountInString(s) > placeIDMost || strings.TrimSpace(s) == "" {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// whoOf keeps the original boolean shape; whoOfReason carries the reason.
func whoOf(in *wire.MemoryWho) (*proto.AssistantEntryWho, bool) {
	out, reason := whoOfReason(in)
	return out, reason == ""
}

func whoOfReason(in *wire.MemoryWho) (*proto.AssistantEntryWho, string) {
	if in == nil {
		return nil, ""
	}
	mode := proto.AssistantEntryApplicabilityMode(in.Mode)
	if !mode.Valid() {
		return nil, "mode"
	}
	if len(in.Executors) > applicabilityExecutorsMost {
		return nil, "too_many_executors"
	}
	for _, role := range in.Executors {
		if !executorRoles[role] {
			return nil, "executor"
		}
	}
	return &proto.AssistantEntryWho{Mode: mode, Executors: slices.Clone(in.Executors)}, ""
}

// whenOf keeps the original boolean shape; whenOfReason carries the reason.
func whenOf(in *wire.MemoryWhen) (*proto.AssistantEntryWhen, bool) {
	out, reason := whenOfReason(in)
	return out, reason == ""
}

func whenOfReason(in *wire.MemoryWhen) (*proto.AssistantEntryWhen, string) {
	if in == nil {
		return nil, ""
	}
	mode := proto.AssistantEntryApplicabilityMode(in.Mode)
	if !mode.Valid() {
		return nil, "mode"
	}
	if !dateOK(in.Start) {
		return nil, "start_date"
	}
	out := &proto.AssistantEntryWhen{Mode: mode, Start: in.Start}
	if in.End == nil {
		return out, ""
	}
	end := in.End
	if !dateOK(end.Date) {
		return nil, "end_date"
	}
	if utf8.RuneCountInString(end.Ref) > whenEndRefMost {
		return nil, "end_ref"
	}
	if utf8.RuneCountInString(end.Label) > whenEndLabelMost {
		return nil, "end_label"
	}
	if end.Date == "" && end.Event == "" {
		return nil, "end_required"
	}
	if end.Event != "" && !endEvents[end.Event] {
		return nil, "end_event"
	}
	out.End = &proto.AssistantEntryWhenEnd{Date: end.Date, Event: end.Event, Ref: end.Ref, Label: end.Label}
	return out, ""
}

// dateOK reports whether s is empty or a calendar date at day (YYYY-MM-DD),
// month (YYYY-MM) or year (YYYY) precision with a real calendar value. The
// schema pattern checks the shape; time.Parse checks the calendar (for example
// 2026-13 or 2026-02-30).
func dateOK(s string) bool {
	if s == "" {
		return true
	}
	if !whenDatePattern.MatchString(s) {
		return false
	}
	for _, layout := range []string{"2006-01-02", "2006-01", "2006"} {
		if _, err := time.Parse(layout, s); err == nil {
			return true
		}
	}
	return false
}
