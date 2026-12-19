package assistantwire

// liveCallRoutes are the routes of the calls going on now on the owner's devices (#21320,
// docs/assistant/voice.md "Calls going on now"): the list, the voice extension's report and end of one of its calls,
// and another device ending one. The manager keeps them; the hub relays them like Routes. The apps learn the list
// changed from the live_calls message (LiveCallsChanged).
var liveCallRoutes = []string{
	"GET /api/v1/assistant/live-calls",
	"PUT /api/v1/assistant/live-calls/{id}",
	"DELETE /api/v1/assistant/live-calls/{id}",
	"POST /api/v1/assistant/live-calls/{id}/end",
}

func init() { Routes = append(Routes, liveCallRoutes...) }
