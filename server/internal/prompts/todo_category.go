package prompts

// RenderTodoCategory asks for a machine-readable category ID from the supplied title and categories.
func RenderTodoCategory() string { return render("todo/category", nil) }
