package capability

import (
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// Level is how far a session may act without asking, from low to high: readonly (read, search, read the network and
// report to its parent), workspace (that, and write and run commands in its working directory; anything past it asks
// its parent) and full (asks nothing). It is comparable. The zero Level is no level; only its constructors and
// ParseLevel make one, and every method raises a defect on it.
type Level struct{ level uint8 }

// LevelReadonly reads, searches, reads the network and reports to its parent, and writes nothing.
func LevelReadonly() Level { return Level{level: 1} }

// LevelWorkspace is readonly's, and writing and running commands in its working directory.
func LevelWorkspace() Level { return Level{level: 2} }

// LevelFull asks nothing.
func LevelFull() Level { return Level{level: 3} }

// ParseLevel is the level raw names: "readonly", "workspace" or "full"; any other text is invalid.
func ParseLevel(raw string) (out outcome.Of[Level, Fail]) {
	switch raw {
	case "readonly":
		return out.Ok(LevelReadonly())
	case "workspace":
		return out.Ok(LevelWorkspace())
	case "full":
		return out.Ok(LevelFull())
	}
	return out.Err(invalidParts(wrong(nil, false, "capability.level.unknown", "level")))
}

// LevelVisitor is told which level it is.
type LevelVisitor interface {
	VisitReadonly()
	VisitWorkspace()
	VisitFull()
}

// Accept tells v which level it is; the zero Level is a defect.
func (l Level) Accept(v LevelVisitor) {
	switch l.level {
	case 1:
		v.VisitReadonly()
	case 2:
		v.VisitWorkspace()
	case 3:
		v.VisitFull()
	default:
		defect.Raise("capability.Level.Accept", "the zero Level")
	}
}

// Within says whether l is no higher than ceiling: a session its parent started under ceiling may run at l. The zero
// Level on either side is a defect.
func (l Level) Within(ceiling Level) bool {
	l.known("capability.Level.Within")
	ceiling.known("capability.Level.Within")
	return l.level <= ceiling.level
}

// known raises a defect when l is the zero Level; where names the function it was handed to.
func (l Level) known(where string) {
	if l.level == 0 {
		defect.Raise(where, "the zero Level")
	}
}
