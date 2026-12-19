package assistantwire

const (
	RouteAiSearchModels = "GET /api/v1/assistant/ai-search/models"
	RouteAiSearch       = "POST /api/v1/assistant/ai-search"
	AiSearchPath        = "/api/v1/assistant/ai-search"
	AiSearchBodyMax     = 512 << 10
)

func init() {
	Routes = append(Routes, RouteAiSearchModels, RouteAiSearch)
}
