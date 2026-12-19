package assistant

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	taskview "github.com/nwverse/persona/server/internal/assistant/task/projection"
	"github.com/nwverse/persona/server/internal/assistant/task/routes"
	"github.com/nwverse/persona/server/internal/assistant/todolist"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

type taskReadProjection struct {
	summary      assistantwire.TaskSummary
	view         assistantwire.TodoSummary
	wait         *assistantwire.TodoWait
	nextChangeAt time.Time
	listed       bool
}

func (s *Service) taskReadRoutes() {
	routes.Register(s.handle, s.tasksKernelEnabled, s.readTaskList, s.readTaskRevision, s.readTaskDetail, s.readTaskTimeline, s.todoRoundsHandler, s.todoImageHandler(writeTaskNotFound))
}

func (s *Service) tasksKernelEnabled(context.Context) bool { return true }

func (s *Service) taskManagerID() assistantwire.TaskManagerID {
	return assistantwire.TaskManagerID(cmp.Or(s.id, assistantwire.AssistantID))
}

func (s *Service) readTaskListProjection(ctx context.Context, cfg Settings) ([]listedTodo, todoProjection, error) {
	rows, err := s.collectTodoReadRows(ctx, false, false, nil, zoneOf(cfg.Timezone))
	if err != nil {
		return nil, todoProjection{}, err
	}
	directions := s.todoDirectionLabels(ctx, cfg)
	observeTodoListInput(ctx, directions, func(ctx context.Context) map[string]string { return s.todoDirectionLabels(ctx, cfg) })
	s.observeTodoDirectionAliases(ctx, rows)
	s.populateTodoEffectiveDirections(rows, directions)
	p := s.projectTodoReads(ctx, rows, s.todoViewNow(), nil, cfg, false, false)
	if p.err != nil {
		return nil, todoProjection{}, p.err
	}
	applyTodoProjection(rows, p)
	tasks := rows[:0]
	for i, row := range rows {
		if p.tasks[i].listed {
			tasks = append(tasks, row)
		}
	}
	return tasks, p, nil
}

func (s *Service) readTaskList(w http.ResponseWriter, r *http.Request) {
	page, err := assistantwire.ReadTaskPage(r.URL.Query())
	if err != nil {
		apierr.WriteCode(w, http.StatusBadRequest, assistantwire.TaskPageErrorCode(err), err)
		return
	}
	ctx, role := assistantwire.WithOwnerRows(r.Context(), page.OwnerRows()), r.Header.Get(RoleHeader)
	ext := role == roleExtension
	var partial bool
	build := func(ctx context.Context) (routes.ListSnapshot, error) {
		cfg := s.todoListSettings(ctx)
		gen, writes := s.todoViewGen(), s.trevision.writes.Load()
		rows, p, err := s.readTaskListProjection(ctx, cfg)
		if err != nil {
			return routes.ListSnapshot{}, err
		}
		var revision string
		if ext {
			if rows, partial, err = s.extensionRows(ctx, rows, p); err != nil || partial {
				return routes.ListSnapshot{}, err
			}
		} else {
			if s.todoViewsSeen(gen, p, nil) {
				s.todoViewDiffers()
			}
			if revision = s.taskListRevision(ctx, cfg, p, writes); revision == "" {
				rejectTodoListCache(ctx)
			} else {
				observeTodoListInput(ctx, revision, func(ctx context.Context) string { return s.currentTaskRevision(ctx, cfg) })
			}
		}
		snapshot := routes.NewListSnapshot(len(rows), revision)
		for _, row := range rows {
			summary := *row.taskSummary
			if ext {
				summary = taskview.WithoutEffectiveDirections(summary)
			}
			snapshot.Add(summary, row.Title, row.Notes, taskview.Count)
		}
		return snapshot, nil
	}
	var snapshot routes.ListSnapshot
	if role != "" && role != roleFull {
		snapshot, err = build(ctx)
	} else {
		if _, scoped := ctx.Value(extensionReaderKey{}).(extensionGrant); !scoped {
			ctx = todolist.WithRunDeadline(ctx)
		}
		snapshot, err = s.todoListResponses.tasks.Read(ctx, s.todoListSource(ctx), page.CacheKey(), build)
	}
	if err != nil {
		apierr.Write(w, http.StatusServiceUnavailable, errTodosUnavailable)
		return
	}
	if partial {
		writeTodoUntold(w)
		return
	}
	routes.ServeListPage(w, r, page, snapshot)
}

func (s *Service) taskRevision(cfg Settings, writes uint64, views [][32]byte, stale bool, labels map[string]string) string {
	meta, _ := json.Marshal(struct {
		Instance string
		Writes   uint64
		Settings todoRevisionPrefs
		Stale    bool
		Labels   map[string]string
	}{s.trevision.id(), writes, todoRevisionPrefsOf(cfg), stale, labels})
	return taskview.RevisionDigest(meta, views)
}

func (s *Service) currentTaskRevision(ctx context.Context, cfg Settings) string {
	b := &s.tview
	b.mu.Lock()
	writes := s.trevision.writes.Load()
	views := make([][32]byte, 0, len(b.listed))
	stale := b.listed == nil || len(b.machines) != 0 || b.rechecking
	now := b.clock()
	for _, row := range b.listed {
		if row.task == ([32]byte{}) {
			continue
		}
		views = append(views, row.task)
		if !row.taskNextChangeAt.IsZero() && !now.Before(row.taskNextChangeAt) {
			stale = true
		}
	}
	b.mu.Unlock()
	return s.taskRevision(cfg, writes, views, stale, s.todoDirectionLabels(ctx, cfg))
}

func (s *Service) taskListRevision(ctx context.Context, cfg Settings, p todoProjection, writes uint64) string {
	if writes != s.trevision.writes.Load() {
		return ""
	}
	views := make([][32]byte, 0, len(p.tasks))
	for _, task := range p.tasks {
		if task.listed {
			views = append(views, taskview.Fingerprint(task.summary))
		}
	}
	labels := s.todoDirectionLabels(ctx, cfg)
	tag := s.taskRevision(cfg, writes, views, false, labels)
	if tag == s.currentTaskRevision(ctx, cfg) && writes == s.trevision.writes.Load() {
		return tag
	}
	return ""
}

func (s *Service) readTaskRevision(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get(RoleHeader) == roleExtension {
		apierr.WriteCode(w, http.StatusConflict, assistantwire.CodeTaskRevisionUnavailable, i18n.Err("assistant-task_reads.revision_unavailable"))
		return
	}
	cfg, _ := s.settingsLastGood(r.Context())
	routes.Revision(w, r, s.currentTaskRevision(r.Context(), cfg))
}
