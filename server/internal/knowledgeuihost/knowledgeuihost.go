// Package knowledgeuihost binds the assistant's existing tools and selection
// routes to the trusted history driver. Only the composition root supplies
// the driver. Consent, checkpoint reads and sent annotations remain available
// in the host independently of this binding.
package knowledgeuihost

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bgjobwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

// ModuleID is the installation ID: the kernel's switch turns it off by this name, and by PagesModuleID
// (modapi.ImpliedOff).
const ModuleID = "knowledge-history"

// PagesModuleID is the knowledge pages' client-only module (modapi.ClientModules), the id the history import had
// until #16266: switching it off switches the import off too.
const PagesModuleID = "knowledge-ui"

// Layer is what the core asks of the knowledge history module. The consent/checkpoint projection is core-owned
// (internal/kb/historyconsent); the module is the driver.
type Layer interface {
	JobSnapshots(context.Context) []bgjobwire.JobSnapshot
	// Call runs one of the history import's assistant tools (kb_history_plan, kb_history_status,
	// kb_history_stop, kb_history_resume).
	Call(ctx context.Context, name string, args json.RawMessage) (string, error)
	// RunScheduled runs what the history import of the knowledge base in data can run now.
	RunScheduled(ctx context.Context, data string, prepare func(context.Context, json.RawMessage, *[]int) error) error
	// Chats are source's chats for the selection page (GET /api/v1/kb/selection/candidates): its plan's while the
	// import runs or is stopped (cached), else listed by the source now (the names refreshed through the host). A
	// chat's Source is what it is filed under ("": the connector's id).
	Chats(ctx context.Context, data, source string) (chats []connectorwire.HistoryChat, listedAt time.Time, cached bool, err error)
	// ChatsProblem says why Chats failed: "no_history" (the source offers no history now), "stopped" (the import
	// stopped; text is why, in l) or "failed" (text is the error's code).
	ChatsProblem(err error, l i18n.Lang) (problem, text string)
}

// Host is the trusted driver's access to the assistant.
type Host interface {
	Logf(format string, args ...any)
	Lang(ctx context.Context) i18n.Lang
	Location(ctx context.Context) *time.Location
	// HistoryAssets exposes only the history import operations on the open archive.
	HistoryAssets(ctx context.Context) (assistantwire.KBHistoryAssets, error)
	HistorySettings(ctx context.Context) *assistantwire.KBHistory
	History(ctx context.Context) *assistantwire.KBHistory
	// Connected: the manager is connected to the hub.
	Connected() bool
	// Wake has the core's import loop look again now.
	Wake()
	JobWake(source string)
	// Notify pushes the import's notice to the owner.
	Notify(ctx context.Context, title, body string)
	EditHistory(ctx context.Context, source string, edit assistantwire.KBHistoryEdit) error
	RefreshNames(ctx context.Context, connector string, chats []connectorwire.HistoryChat)
	// The connectors' archives, through the hub (connectors.*).
	Archives(ctx context.Context) ([]assistantwire.ArchiveSource, error)
	HistoryChats(ctx context.Context, id string) ([]connectorwire.HistoryChat, error)
	HistoryPage(ctx context.Context, id string, q connectorwire.HistoryQuery) (connectorwire.HistoryPage, error)
	HistoryAnchors(ctx context.Context, id string, q connectorwire.HistoryAnchorsQuery) (connectorwire.HistoryAnchors, error)
	ArchiveMedia(ctx context.Context, id, ref string) (connectorwire.Media, error)
}

var port = moduleswitch.NewPort[func(Host) Layer]("knowledgeuihost")

// tools are the established Assistant names, reserved before a manager starts.
var tools []string

// Provide provides the module under its id: new makes its layer for one manager's host (init only; twice panics), and
// names are the assistant tools this seam answers (Tools).
func Provide(module string, new func(Host) Layer, names ...string) {
	tools = slices.Clone(names)
	port.Provide(module, new)
}

// InBuild says whether the module is in this build and s has it on.
func InBuild(s moduleswitch.Set) bool { return port.On(s) }

// Tools are the assistant tool names the layer answers (the names Provide stored), known without making
// one: nil when the module is not in this build (nothing provided) or s switches it off. The core appends their
// definitions from prompts/mcp and routes calls to the layer through the knowledge component's HistoryTool.
func Tools(s moduleswitch.Set) []string {
	if !port.On(s) {
		return nil
	}
	return slices.Clone(tools)
}

// New is the module's layer for h; false when the module is not in this build or s switched it off (the `modules`
// setting the manager started with), so it is absent exactly as one built out.
func New(s moduleswitch.Set, h Host) (Layer, bool) {
	newLayer, ok := port.Get(s)
	if !ok {
		return nil, false
	}
	return newLayer(h), true
}
