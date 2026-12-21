package writers

import (
	"time"

	"github.com/nwverse/persona/server/internal/modules/recording/writers/writerstest"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// These rules only need the user's time zone and a log sink.
type ruleCore struct{ recordingwire.Core }

func (ruleCore) Zone() *time.Location { return goldenZone }
func (ruleCore) Logf(string, ...any)  {}
func ruleEngine() *engine             { return &engine{Store: &store{core: ruleCore{}}} }

var goldenZone = writerstest.GoldenZone
