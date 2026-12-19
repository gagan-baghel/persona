package assistantwire

const RoutePatchTask = "PATCH /api/v1/assistant/tasks/{id}"

func init() { Routes = append(Routes, RoutePatchTask) }
