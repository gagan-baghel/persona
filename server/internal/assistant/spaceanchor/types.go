// Package spaceanchor validates, persists, derives and renders the bounded business anchor of a space discussion.
// It has no Service field or root-package dependency: the assistant root supplies the current space and todo
// resolution through small function values.
//
//persona:layer application
package spaceanchor

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/spaceanchor/anchorwire"
	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/lazyre"
)

const (
	MaxCards            = 8
	MaxCardBytes        = 2048
	MaxTitleBytes       = 80
	MaxGoalBytes        = 240
	MaxProjects         = 5
	MaxRelations        = 8
	MaxBoundaries       = 6
	MaxBoundaryBytes    = 240
	MaxOpen             = 5
	MaxOpenBytes        = 200
	MaxOtherTitles      = 3
	MaxRelationTop      = 8
	ProjectSourcePinned = "pinned"
)

var (
	ErrInvalid  = errors.New("invalid discussion anchor")
	ErrTooLarge = errors.New("discussion anchor exceeds 2048 bytes")
	ErrConflict = errors.New("discussion anchor revision conflict")
	ErrNotFound = errors.New("discussion anchor not found")
	ErrLimit    = errors.New("a space can hold at most eight discussion anchors")
)

var (
	spaceSlugPattern = lazyre.New(`^[a-z][a-z0-9-]{1,31}$`)
	anchorIDPattern  = lazyre.New(`^[a-z0-9][a-z0-9-]{0,63}$`)
)

// The JSON-shaped card records live in anchorwire, a library package, so this application package declares no
// exported-field record of its own. These aliases keep the anchor API convenient for the root and tests.
type Relation = anchorwire.Relation
type Boundary = anchorwire.Boundary
type OpenQuestion = anchorwire.OpenQuestion
type Payload = anchorwire.Payload
type Card = anchorwire.Card

// Validate checks a stored or incoming card against the write contract. boundProjects is the space's effective
// project list; nil allows no project references. Individual field errors are 400s and an oversized whole card is
// ErrTooLarge (413).
func Validate(c Card, boundProjects []string) error {
	if !anchorIDPattern.MatchString(c.ID) {
		return invalid("id", "must match ^[a-z0-9][a-z0-9-]{0,63}$")
	}
	if strings.TrimSpace(c.Title) == "" {
		return invalid("title", "is required")
	}
	if len(c.Title) > MaxTitleBytes {
		return invalid("title", "is longer than 80 bytes")
	}
	if strings.TrimSpace(c.Goal) == "" {
		return invalid("goal", "is required")
	}
	if len(c.Goal) > MaxGoalBytes {
		return invalid("goal", "is longer than 240 bytes")
	}
	if len(c.Projects) > MaxProjects {
		return invalid("projects", "at most five")
	}
	bound := make(map[string]bool, len(boundProjects))
	for _, p := range boundProjects {
		bound[p] = true
	}
	for _, p := range c.Projects {
		if !bound[p] {
			return invalid("projects", fmt.Sprintf("%q is not bound to this space", p))
		}
	}
	if len(c.Relations) > MaxRelations {
		return invalid("relations", "at most eight")
	}
	for i, r := range c.Relations {
		if !validRelationKind(r.Kind) {
			return invalid(fmt.Sprintf("relations[%d].kind", i), "unknown kind")
		}
		if strings.TrimSpace(r.From) == "" || strings.TrimSpace(r.To) == "" {
			return invalid(fmt.Sprintf("relations[%d]", i), "both endpoints are required")
		}
		if r.From == r.To {
			return invalid(fmt.Sprintf("relations[%d]", i), "self-loop")
		}
	}
	if len(c.Boundaries) > MaxBoundaries {
		return invalid("boundaries", "at most six")
	}
	for i, b := range c.Boundaries {
		if strings.TrimSpace(b.Text) == "" {
			return invalid(fmt.Sprintf("boundaries[%d].text", i), "is required")
		}
		if len(b.Text) > MaxBoundaryBytes {
			return invalid(fmt.Sprintf("boundaries[%d].text", i), "is longer than 240 bytes")
		}
		if !ValidStoredSource(b.Source) {
			return invalid(fmt.Sprintf("boundaries[%d].source", i), "must be user, decision/<id>, chats/<id> or todo/<id>")
		}
	}
	if len(c.Open) > MaxOpen {
		return invalid("open", "at most five")
	}
	for i, q := range c.Open {
		if strings.TrimSpace(q.Text) == "" {
			return invalid(fmt.Sprintf("open[%d].text", i), "is required")
		}
		if len(q.Text) > MaxOpenBytes {
			return invalid(fmt.Sprintf("open[%d].text", i), "is longer than 200 bytes")
		}
	}
	if c.ContentBytes() > MaxCardBytes {
		return fmt.Errorf("%w: %w (%d bytes)", ErrInvalid, ErrTooLarge, c.ContentBytes())
	}
	return nil
}

func invalid(field, why string) error {
	return fmt.Errorf("%w: %s %s", ErrInvalid, field, why)
}

func validRelationKind(kind string) bool {
	switch kind {
	case kbwire.RelationOwns, kbwire.RelationReportsTo, kbwire.RelationDependsOn,
		kbwire.RelationConsumesFrom, kbwire.RelationOverlapsWith, kbwire.RelationDecidesFor:
		return true
	}
	return false
}

// ValidStoredSource reports whether source is one of the four write-side provenance forms.
func ValidStoredSource(source string) bool {
	if source == "user" {
		return true
	}
	for _, prefix := range []string{"decision/", "chats/", "todo/"} {
		id, ok := strings.CutPrefix(source, prefix)
		if ok && id != "" && !strings.ContainsAny(id, " \t\r\n\x00") {
			return true
		}
	}
	return false
}

// ValidDerivedSource additionally accepts the pinned-project provenance used by ephemeral cards.
func ValidDerivedSource(source string) bool {
	if ValidStoredSource(source) {
		return true
	}
	slug, ok := strings.CutPrefix(source, "projects/")
	if !ok {
		return false
	}
	slug, ok = strings.CutSuffix(slug, "#pinned")
	return ok && spaceSlugPattern.MatchString(slug)
}

// ValidSpaceSlug reports whether slug satisfies the table's space constraint.
func ValidSpaceSlug(slug string) bool { return spaceSlugPattern.MatchString(slug) }

// ValidID reports whether id satisfies the table's id constraint.
func ValidID(id string) bool { return anchorIDPattern.MatchString(id) }
