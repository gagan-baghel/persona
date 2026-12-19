package assistantwire

// Resource routes are manager-owned; the hub only relays requests.
func init() {
	Routes = append(Routes,
		"GET /api/v1/resources",
		"POST /api/v1/resources/{action}",
		"PUT /api/v1/resources",
	)
}

// Lane tools use a node-attested caller. Only the main conversation can manage lanes.
const (
	ResourceLaneTool        = "resource_lane"
	ResourceLaneControlTool = "resource_lane_control"
)

func IsResourceLaneTool(name string) bool {
	return name == ResourceLaneTool || name == ResourceLaneControlTool
}
