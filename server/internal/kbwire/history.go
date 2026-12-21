package kbwire

import (
	"time"

	"github.com/nwverse/persona/sdk/go/history"
)

var ErrHistoryNotApproved = history.ErrHistoryNotApproved
var ErrHistoryReadChanged = history.ErrHistoryReadChanged
var ErrHistorySelectionUnavailable = history.ErrHistorySelectionUnavailable
var ErrSelection = history.ErrSelection
var ErrDownloadAborted = history.ErrDownloadAborted

const SearchIndexDir = history.SearchIndexDir
const HistoryFull = history.HistoryFull
const HistoryAnchor = history.HistoryAnchorMode
const HistoryRunning = history.HistoryRunning
const HistoryDone = history.HistoryDone
const HistoryPaused = history.HistoryPaused
const HistoryError = history.HistoryError
const HistoryUnreadable = history.HistoryUnreadable
const HistoryDeferred = history.HistoryDeferred
const TypeOmitted = history.TypeOmitted

type HistoryChatID = history.HistoryChatID
type HistoryState = history.HistoryState
type PositionState = history.PositionState
type PositionAnchor = history.PositionAnchor
type AnchorFilterState = history.AnchorFilterState
type ReadPlan = history.ReadPlan

func OmissionLine(at time.Time, n int) SourceMessage { return history.OmissionLine(at, n) }
