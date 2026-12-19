package knowledge

import "context"

// ProjectSlugsForDir lists the live projects whose code directories contain dir
// on machine, through the engine's existing ProjectsForDir rule. An unreadable
// or off knowledge base yields none so the caller can fail open. Multiple slugs
// are returned unchanged; choosing a unique one is the memory assembly's pure
// decision.
func (c *Component) ProjectSlugsForDir(ctx context.Context, machine, dir string) []string {
	e, err := c.Get(ctx)
	if err != nil || e == nil {
		return nil
	}
	var out []string
	for _, p := range e.ProjectsForDir(machine, dir) {
		if p != nil {
			out = append(out, p.Slug)
		}
	}
	return out
}
