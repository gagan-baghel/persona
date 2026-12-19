package sorting_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/ownerwords/triage/sorting"
	"github.com/nwverse/persona/server/internal/domainkit/domaintest"
)

// someLineID is a valid line id.
func someLineID(t *testing.T) sorting.LineID {
	t.Helper()
	return domaintest.Ok(t, sorting.ParseLineID("line 1"))
}

// someTaskRef is a valid task id.
func someTaskRef(t *testing.T) sorting.TaskRef {
	t.Helper()
	return domaintest.Ok(t, sorting.ParseTaskRef("task 1"))
}

// someTitle is a valid title.
func someTitle(t *testing.T) sorting.Title {
	t.Helper()
	return domaintest.Ok(t, sorting.ParseTitle("title 1"))
}

// someReason is a valid reason.
func someReason(t *testing.T) sorting.Reason {
	t.Helper()
	return domaintest.Ok(t, sorting.ParseReason("reason 1"))
}

func TestParseLineIDNeverMakesTheZeroLineID(t *testing.T) {
	var zero sorting.LineID
	if someLineID(t) == zero {
		t.Error("ParseLineID made the zero LineID")
	}
}

func TestParseLineIDRefusesInvalidInput(t *testing.T) {
	got := domaintest.Fails(t, sorting.ParseLineID(" "))
	if want := "invalid sorting.line.empty line"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestParseTaskRefNeverMakesTheZeroTaskRef(t *testing.T) {
	var zero sorting.TaskRef
	if someTaskRef(t) == zero {
		t.Error("ParseTaskRef made the zero TaskRef")
	}
}

func TestParseTaskRefRefusesInvalidInput(t *testing.T) {
	got := domaintest.Fails(t, sorting.ParseTaskRef(" "))
	if want := "invalid sorting.task.empty task"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestParseTitleNeverMakesTheZeroTitle(t *testing.T) {
	var zero sorting.Title
	if someTitle(t) == zero {
		t.Error("ParseTitle made the zero Title")
	}
}

func TestParseTitleRefusesInvalidInput(t *testing.T) {
	got := domaintest.Fails(t, sorting.ParseTitle(" "))
	if want := "invalid sorting.title.empty title"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestParseReasonNeverMakesTheZeroReason(t *testing.T) {
	var zero sorting.Reason
	if someReason(t) == zero {
		t.Error("ParseReason made the zero Reason")
	}
}

func TestParseReasonRefusesInvalidInput(t *testing.T) {
	got := domaintest.Fails(t, sorting.ParseReason(" "))
	if want := "invalid sorting.reason.empty reason"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestParseProjectOfEmptyTextIsTheZeroProject(t *testing.T) {
	var zero sorting.Project
	if sorting.ParseProject("") != zero {
		t.Error("ParseProject of empty text is not no project")
	}
	if sorting.ParseProject("project 1") == zero {
		t.Error("ParseProject of a text made no project")
	}
}

func TestParseLaneOfEmptyTextIsTheZeroLane(t *testing.T) {
	var zero sorting.Lane
	if sorting.ParseLane("") != zero {
		t.Error("ParseLane of empty text is not no lane")
	}
	if sorting.ParseLane("lane 1") == zero {
		t.Error("ParseLane of a text made no lane")
	}
}
