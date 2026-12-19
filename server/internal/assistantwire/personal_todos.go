package assistantwire

// PersonalTodosPath is the module's manager-local route prefix.
const PersonalTodosPath = "/api/v1/modules/personal-todos"

func init() {
	Routes = append(Routes,
		"GET "+PersonalTodosPath+"/items",
		"POST "+PersonalTodosPath+"/items",
		"GET "+PersonalTodosPath+"/items/{id}",
		"PATCH "+PersonalTodosPath+"/items/{id}",
		"DELETE "+PersonalTodosPath+"/items/{id}",
		"PUT "+PersonalTodosPath+"/items/{id}/someday",
		"DELETE "+PersonalTodosPath+"/items/{id}/someday",
		"PUT "+PersonalTodosPath+"/items/{id}/restored",
		"POST "+PersonalTodosPath+"/items/{id}/delegate",
		"GET "+PersonalTodosPath+"/items/{id}/handoff",
		"POST "+PersonalTodosPath+"/items/{id}/handoff",
		"GET "+PersonalTodosPath+"/calendar",
		"POST "+PersonalTodosPath+"/import/reminders",
	)
}
