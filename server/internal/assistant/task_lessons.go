package assistant

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/memorylab"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/transcript"
)

// Lessons learned from accepted tasks (#12295, docs/assistant/todos.md "Lessons from accepted tasks"). With
// assistant.task_lessons on (off by default), a supervised task accepted with friction gets a background retrospective.
// Legacy friction is a rework round, an unmet criterion, an owner answer, a scope change, or a large estimate overrun.
// With both memorylab task-loop switches on, an owner answer is sufficient; otherwise rework or needs_user must join
// an unmet check, so scope or overrun alone cannot produce a lesson. The model (kb.project) reads the task's story and
// answers up to three lessons of four kinds (kb.LessonKinds). They go into project memory.jsonl under worker outcome
// ownership (projectsForTask). New Agents get repeated fresh lessons after the project block (renderProjectLessons).
// A smooth acceptance makes no model call. Repeated lessons increase their count; deleted versions stay excluded.
// Nothing here changes the supervisor's instructions or task_review.

const (
	lessonsReadTimeout  = time.Minute      // reading the Agent's last reply
	lessonsModelTimeout = 90 * time.Second // the model's answer
	lessonsModelTokens  = 1024
	lessonsPerTask      = 3    // lessons one acceptance may teach
	lessonTextMax       = 200  // runes of one lesson
	lessonsKnownMost    = 12   // each of the project's live and deleted lists shown to the model
	lessonsReviewsMost  = 8    // the latest reviews of the stretch of work read
	lessonsCriteriaMost = 10   // criteria, scope changes and answers read, each
	lessonsReplyMax     = 2000 // runes of the Agent's last reply
	lessonsRequestMax   = 1500 // runes of the owner's request
	lessonFieldMax      = 300  // runes of a note, an evidence or a scope change
)

// taskLessons is assistant.task_lessons in effect: off unless the owner turned it on.
func (s *Service) taskLessons(ctx context.Context) bool {
	v := s.settings(ctx).TaskLessons
	return v != nil && *v
}

// goLearnTaskLessons learns what task t, accepted at doneAt, taught, in the background (counted in tasks.outcomeRuns,
// as its outcome is): the acceptance's answer never waits for it. t is the to-do as it was when it closed, with its
// agents and ledger. Lessons still require assistant.task_lessons; the gated task loop may record an outcome without it.
func (s *Service) goLearnTaskLessons(ctx context.Context, t Todo, doneAt time.Time) {
	if t.Supervision == nil {
		return
	}
	lessons, loop := s.taskLessons(ctx), memorylab.TaskLoopEnabled(os.Getenv)
	if !lessons && !loop {
		return
	}
	ctx = context.WithoutCancel(ctx)
	s.tasks.outcomeRuns.Add(1)
	go func() {
		defer s.tasks.outcomeRuns.Done()
		if loop {
			reviews, _ := lessonReviews(*t.Supervision)
			memorylab.RecordTaskOutcome(os.Getenv, t.ID, doneAt, lessonReviewData(reviews))
		}
		if lessons {
			s.learnTaskLessons(ctx, t, doneAt)
		}
	}()
}

// learnTaskLessons is goLearnTaskLessons' work: friction first (no model call without it), then the health space's
// check as for the outcome line, the projects, the model, and one locked write per project.
func (s *Service) learnTaskLessons(ctx context.Context, t Todo, doneAt time.Time) {
	reviews, since := lessonReviews(*t.Supervision)
	brief, hasBrief := s.briefOfTodo(t.ID)
	answers := s.lessonAnswers(ctx, t.ID, since)
	var briefRef *TaskBrief
	if hasBrief {
		briefRef = &brief
	}
	if !lessonFriction(reviews, briefRef, since, len(answers)) || !s.knowledge.Writable(ctx) {
		return
	}
	// The health space's words and NoKBWrite tracks never become lessons, and neither do those of a to-do whose
	// conversations cannot be told now (todo_scope.go): a lesson is never held back to be written later.
	if s.outcomeKBVerdict(ctx, t, nil) != todoShown {
		return
	}
	e, err := s.knowledge.Get(ctx)
	if err != nil || e == nil {
		s.logf("task %s: lessons: knowledge base unavailable: %v", t.ID, err)
		return
	}
	a := lastAgent(t)
	projects := s.projectsForTask(ctx, e, t, a.MachineID, a.Cwd)
	if len(projects) == 0 {
		return // no project owns the task: nothing to learn for
	}
	key := kb.LessonKeyForCompletion(t.ID, doneAt)
	known := e.ProjectLessons(projects[0].Slug)
	if kb.LessonsLearned(known, key) {
		return
	}
	rctx, cancel := context.WithTimeout(ctx, lessonsReadTimeout)
	agents, _ := s.outcomeAgents(rctx, t)
	cancel()
	language := answerLanguage(s.hello(ctx).Locale)
	in := lessonsInput(language, t, briefRef, reviews, since, answers, agents, known)
	mctx, mcancel := context.WithTimeout(ctx, lessonsModelTimeout)
	defer mcancel()
	var out lessonsReply
	err = s.models().PurposeModel("kb.project").JSONMaxNoThinking(mctx, prompts.RenderTodoLessons(prompts.TodoLessons{Language: language, Owner: s.owner(ctx)}),
		prompts.RenderTodoLessonsInput(in), lessonsModelTokens, &out)
	if err != nil {
		if !ai.IsPaused(err) {
			s.logf("task %s: lessons: %v (nothing learned)", t.ID, err)
		}
		return
	}
	found := tidyLessons(out)
	if len(found) == 0 {
		return
	}
	now := time.Now()
	for _, p := range projects {
		if _, err := e.UpdateProjectLessons(p.Slug, func(cur kb.ProjectLessons) ([]kb.ProjectMemoryRecord, error) {
			return kb.PlanLessons(cur, t.ID, key, now, found), nil
		}); err != nil {
			s.logf("task %s: lessons for project %s: %v", t.ID, p.Slug, err)
		}
	}
}

// lessonReviewData is the root-to-memorylab adapter for review evidence.
func lessonReviewData(reviews []TaskReview) []memorylab.LessonReview {
	if len(reviews) == 0 {
		return nil
	}
	out := make([]memorylab.LessonReview, len(reviews))
	for i, review := range reviews {
		checks := make([]memorylab.LessonCheck, len(review.Checks))
		for j, check := range review.Checks {
			checks[j] = memorylab.NewLessonCheck(check.Met)
		}
		out[i] = memorylab.NewLessonReview(review.At, review.Verdict, checks)
	}
	return out
}

func lessonBriefData(brief *TaskBrief) *memorylab.LessonBrief {
	if brief == nil {
		return nil
	}
	log := make([]memorylab.LessonBriefEvent, len(brief.Log))
	for i, event := range brief.Log {
		log[i] = memorylab.NewLessonBriefEvent(event.At, event.Kind)
	}
	return memorylab.NewLessonBrief(brief.ExpectNow, brief.ActualMinutes, log)
}

// lessonReviews delegates the current work stretch's bounds to memorylab.
func lessonReviews(v Supervision) ([]TaskReview, time.Time) {
	start, since := memorylab.LessonReviewWindow(lessonReviewData(v.Reviews), lessonsReviewsMost)
	return v.Reviews[start:], since
}

// lessonFriction keeps the old entry point while memorylab owns the decision.
func lessonFriction(reviews []TaskReview, brief *TaskBrief, since time.Time, answers int) bool {
	return memorylab.LessonEvidenceAllowed(os.Getenv, lessonReviewData(reviews), lessonBriefData(brief), since, answers)
}

// lessonAnswers reads decision rows; memorylab selects explicit owner answers.
func (s *Service) lessonAnswers(ctx context.Context, id string, since time.Time) []prompts.TodoLessonsAnswer {
	st := s.todoDB()
	if st == nil {
		return nil
	}
	list, err := st.ListTodoDecisions(ctx, id, false)
	if err != nil {
		return nil
	}
	decisions := make([]memorylab.LessonDecision, len(list))
	for i, decision := range list {
		decisions[i] = memorylab.NewLessonDecision(decision.Source, decision.Question, decision.Choice, decision.CreatedAt)
	}
	selected := memorylab.OwnerLessonDecisions(decisions, since, lessonsCriteriaMost)
	var out []prompts.TodoLessonsAnswer
	for _, decision := range selected {
		out = append(out, prompts.TodoLessonsAnswer{Question: clip(oneLine(decision.Question()), lessonFieldMax), Choice: clip(oneLine(decision.Choice()), lessonFieldMax)})
	}
	return out
}

// lessonsInput is the task's story as the model reads it (todo/lessons_input): the brief's request, goal, criteria,
// scope changes and result when it has one (else the to-do's notes and done-when), the reviews with the criteria not
// met, the owner's answers, the time, the newest Agent's last reply, and the project's live and deleted lessons.
func lessonsInput(language string, t Todo, brief *TaskBrief, reviews []TaskReview, since time.Time,
	answers []prompts.TodoLessonsAnswer, agents []outcomeAgent, known kb.ProjectLessons) prompts.TodoLessonsInput {
	in := prompts.TodoLessonsInput{Language: language, Title: clip(oneLine(t.Title), lessonFieldMax), Answers: answers}
	criteria := t.Supervision.DoneWhen
	if brief != nil {
		if brief.Request != nil {
			in.Request = clipMiddle(strings.TrimSpace(brief.Request.Text), lessonsRequestMax)
		}
		if goal := clip(oneLine(brief.Goal), lessonFieldMax); goal != in.Title {
			in.Goal = goal
		}
		if len(brief.Criteria) > 0 {
			criteria = brief.Criteria
		}
		for _, ev := range brief.Log {
			if memorylab.LessonBriefChanged(ev.Kind) && !ev.At.Before(since) && len(in.Changes) < lessonsCriteriaMost {
				in.Changes = append(in.Changes, prompts.TodoLessonsChange{Change: clip(oneLine(ev.Change), lessonFieldMax), Why: clip(oneLine(ev.Why), lessonFieldMax)})
			}
		}
		if brief.Result != nil {
			for _, c := range brief.Result.Criteria[:min(len(brief.Result.Criteria), lessonsCriteriaMost)] {
				in.Result = append(in.Result, prompts.TodoLessonsCriterion{Criterion: clip(oneLine(c.Criterion), lessonFieldMax),
					State: c.State, Evidence: clip(oneLine(c.Evidence), lessonFieldMax)})
			}
		}
		in.ExpectMinutes, in.ActualMinutes = brief.ExpectNow, brief.ActualMinutes
	}
	if in.Request == "" {
		in.Request = clipMiddle(strings.TrimSpace(t.Notes), lessonsRequestMax)
	}
	for _, c := range criteria[:min(len(criteria), lessonsCriteriaMost)] {
		in.Criteria = append(in.Criteria, clip(oneLine(c), lessonFieldMax))
	}
	for _, r := range reviews {
		lr := prompts.TodoLessonsReview{Verdict: r.Verdict, By: r.By, Note: clip(oneLine(r.Note), lessonFieldMax), Round: r.Round}
		for _, c := range r.Checks {
			if !c.Met {
				lr.Unmet = append(lr.Unmet, prompts.TodoLessonsGap{Criterion: clip(oneLine(c.Criterion), lessonFieldMax), Evidence: clip(oneLine(c.Evidence), lessonFieldMax)})
			}
		}
		in.Reviews = append(in.Reviews, lr)
	}
	if len(agents) > 0 {
		in.Reply = clipMiddle(agents[0].Text, lessonsReplyMax)
	}
	in.Known = lessonsPromptList(known.Live)
	in.Deleted = lessonsPromptList(known.Retired)
	return in
}

func lessonsPromptList(records []kb.ProjectMemoryRecord) []prompts.TodoLessonsKnown {
	var list []prompts.TodoLessonsKnown
	for _, r := range records[:min(len(records), lessonsKnownMost)] {
		list = append(list, prompts.TodoLessonsKnown{ID: r.ID, Kind: r.Kind, Text: clip(oneLine(r.Conclusion), lessonTextMax)})
	}
	return list
}

// lessonsReply is what the model answers (todo/lessons).
type lessonsReply struct {
	Lessons []struct {
		Kind   string `json:"kind"`
		Text   string `json:"text"`
		SameAs string `json:"same_as"`
	} `json:"lessons"`
}

// tidyLessons keeps what the model answered that can be a lesson: a known kind, text that is not empty, at most
// lessonsPerTask, each text once. One that looks like it holds a credential is dropped rather than shortened.
func tidyLessons(r lessonsReply) []kb.FoundLesson {
	var out []kb.FoundLesson
	seen := map[string]bool{}
	for _, l := range r.Lessons {
		kind, text := strings.TrimSpace(l.Kind), clip(oneLine(l.Text), lessonTextMax)
		key := kb.LessonKey(text)
		if !kb.ValidLessonKind(kind) || key == "" || seen[key] || lessonHasSecret(text) {
			continue
		}
		seen[key] = true
		out = append(out, kb.NewFoundLesson(kind, text, strings.TrimSpace(l.SameAs)))
		if len(out) == lessonsPerTask {
			break
		}
	}
	return out
}

// lessonHasSecret: what the shared-transcript scrub would redact in text (private keys, bearer tokens, credential
// assignments, known key formats, secrets in a link).
func lessonHasSecret(text string) bool {
	clean, err := transcript.SanitizeShareText(text)
	return err != nil || strings.Contains(clean, "[REDACTED")
}

// renderProjectLessons is the lessons block (todo/project_lessons) a new Agent of project p gets after the project's
// own block: "" while assistant.task_lessons is off or no lesson is fresh, so the prompt is as before.
func (s *Service) renderProjectLessons(ctx context.Context, e *kb.Engine, p *kb.Project, language string) string {
	if !s.taskLessons(ctx) {
		return ""
	}
	shown := kb.LessonsToShow(e.ProjectLessons(p.Slug).Live, time.Now())
	if len(shown) == 0 {
		return ""
	}
	d := prompts.TodoProjectLessons{Language: language, Name: contextText(oneLine(p.Name))}
	loc := s.location(ctx)
	for _, r := range shown {
		when := ""
		if at, ok := kb.LessonLastSeen(r); ok {
			when = at.In(loc).Format(time.DateOnly)
		}
		d.Lessons = append(d.Lessons, prompts.TodoProjectLesson{Kind: r.Kind, Text: contextText(r.Conclusion), When: when, Seen: max(r.Seen, 1)})
	}
	return prompts.RenderTodoProjectLessons(d)
}
