package assistantwire

const (
	RouteTodoCategories     = "GET /api/v1/todos/categories"
	RoutePutTodoCategories  = "PUT /api/v1/todos/categories"
	RoutePutTodoCategory    = "PUT /api/v1/todos/{id}/category"
	RouteLearnTodoCategory  = "PUT /api/v1/todos/{id}/category/rule"
	MaxTodoCategories       = 8
	MaxRulesPerTodoCategory = 12
)

func init() {
	Routes = append(Routes, RouteTodoCategories, RoutePutTodoCategories, RoutePutTodoCategory, RouteLearnTodoCategory)
}

// TodoCategorySource records how an assignment was made.
type TodoCategorySource string

// TodoCategoryID identifies a category in one manager's catalog.
type TodoCategoryID string

const (
	TodoCategoryByRule TodoCategorySource = "auto_rule"
	TodoCategoryByAI   TodoCategorySource = "auto_ai"
	TodoCategoryManual TodoCategorySource = "manual"
)

type TodoCategoryAssignment struct {
	CategoryID     TodoCategoryID     `json:"category_id,omitempty"`
	CategorySource TodoCategorySource `json:"category_source,omitempty"`
}

type TodoCategoryRuleKind string

const (
	TodoCategoryRepository TodoCategoryRuleKind = "repository"
	TodoCategoryProject    TodoCategoryRuleKind = "project"
	TodoCategoryOrigin     TodoCategoryRuleKind = "source"
	TodoCategoryKeyword    TodoCategoryRuleKind = "keyword"
	TodoCategoryPattern    TodoCategoryRuleKind = "pattern"
)

type TodoCategoryRule struct {
	Kind  TodoCategoryRuleKind `json:"kind"`
	Value string               `json:"value"`
}

type TodoCategory struct {
	ID     TodoCategoryID     `json:"id,omitempty"` // omitted for a new category
	Name   string             `json:"name"`
	Hint   string             `json:"hint,omitempty"`
	Paused bool               `json:"paused,omitempty"`
	Rules  []TodoCategoryRule `json:"rules,omitempty"`
}

type TodoCategorySettings struct {
	Revision   int64          `json:"revision"`
	Enabled    bool           `json:"enabled"` // automatic matching, including the optional AI fallback
	UseAI      bool           `json:"use_ai,omitempty"`
	Categories []TodoCategory `json:"categories"`
}

type TodoCategoryCorrection struct {
	TodoCategoryAssignment
	Rule *TodoCategoryRule `json:"rule,omitempty"`
}
