package dispatchmatch

import "slices"

// Worker describes the original assignment, before its to-do title can be
// shortened. A retry may supply new distinct_from reasons for the same work.
type Worker struct {
	parent, machine, directory, title, prompt, goal, project, model, permission string
	readonly                                                                    bool
	doneWhen                                                                    []string
}

func NewWorker(parent, machine, directory, project string) Worker {
	return Worker{parent: parent, machine: machine, directory: cleanScopePath(directory), project: project}
}

func (w Worker) WithBrief(title, prompt, goal string, doneWhen []string) Worker {
	w.title, w.prompt, w.goal, w.doneWhen = title, prompt, goal, slices.Clone(doneWhen)
	return w
}

func (w Worker) WithExecution(model, permission string, readonly bool) Worker {
	w.model, w.permission, w.readonly = model, permission, readonly
	return w
}

func (a Worker) matches(b Worker) bool {
	return a.parent != "" && a.parent == b.parent && a.machine != "" && a.machine == b.machine &&
		a.directory == b.directory && a.title != "" && a.title == b.title &&
		a.prompt != "" && a.prompt == b.prompt && a.goal == b.goal && a.project == b.project &&
		a.model == b.model && a.permission == b.permission && a.readonly == b.readonly && slices.Equal(a.doneWhen, b.doneWhen)
}

// UniqueCoverage requires a distinct, unambiguous live to-do for every step.
// Never consume a partial match or use the iteration order to break a tie.
func UniqueCoverage(tasks []Worker, live map[string]Worker) []string {
	ids := make([]string, len(tasks))
	for i, task := range tasks {
		for id, other := range live {
			if !task.matches(other) {
				continue
			}
			if ids[i] != "" || slices.Contains(ids[:i], id) {
				return nil
			}
			ids[i] = id
		}
		if ids[i] == "" {
			return nil
		}
	}
	return ids
}
