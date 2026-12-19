package assistant

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/turnread"
	"github.com/nwverse/persona/server/internal/closeout"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/nwverse/persona/server/internal/wireids"
)

// The triage's model (purpose agent.triage, "Model Settings › Triage"'s): the hub's models.json, the one place the Agents
// business uses a model besides the tab names (agents_start.go).

// triageOut is what the triage model answers (prompts/agents/triage.md). It classifies the stop and asks nothing:
// a card that asks the user only comes from a structured ask (workByModel), so a question in the reply is not read.
type triageOut struct {
	Phase string `json:"phase"`
	On    string `json:"on"`
	Line  string `json:"line"`
	Link  *struct {
		URL     string `json:"url"`
		Minutes int    `json:"minutes"`
	} `json:"link"`
	Wait *struct {
		What         string `json:"what"`
		Then         string `json:"then"`
		CheckMinutes int    `json:"check_minutes"`
		Agent        string `json:"agent"`
		Risky        bool   `json:"risky"`
		// Approved: the model says this is the very wait and next step the user already approved (same thing waited
		// for, same step on the same target); only asked about when there is such an approval (#3824).
		Approved bool `json:"approved"`
	} `json:"wait"`
	Artifacts []proto.WorkArtifact `json:"artifacts"`
}

// triageTurnModel settles a structured closeout before asking the model about plain-text replies. An unrecognized
// model phase leaves the work state unsure. A true same means the model recognized the previously approved wait.
func (s *Service) triageTurnModel(ctx context.Context, v *workView, machine string, c proto.Session) (w *proto.WorkState, same bool, err error) {
	ask, reply := s.triageRead(ctx, machine, c)
	if reply == "" {
		reply = turnread.ReplyText(c.LastText, false)
	}
	if reply == "" {
		return &proto.WorkState{}, false, nil
	}
	if co, artifacts, ok := closeout.Parse(reply); ok {
		s.checkCloseout(ctx, &co, artifacts)
		return closeoutWork(co, artifacts, s.lang(ctx)), false, nil
	}
	others, byShort := triageOthers(machine, c.SessionID, v.sessions(machine))
	name := machine
	if d, ok := v.device(machine); ok && d.Name != "" {
		name = d.Name
	}
	in := prompts.AgentTriageInput{
		Now: time.Now().In(s.location(ctx)).Format("2006-01-02 15:04 Mon"), Agent: agentLabel(c), Machine: name,
		Cwd: c.Cwd, Ask: textfmt.ClipMiddle(ask, 500), Reply: textfmt.ClipMiddle(reply, 1500), Others: others,
		Project: strings.Join(first(s.projectsFor(ctx, machine, c.SessionID, c.Cwd), 3), "、"),
	}
	s.work.mu.Lock()
	if a, ok := s.work.approved[[2]string{machine, c.SessionID}]; ok {
		in.ApprovedWait, in.ApprovedThen, in.ApprovedByTask = a.wait, a.then, a.task != ""
	}
	s.work.mu.Unlock()
	if st := s.fleetStore(); st != nil {
		// Bound the history read separately from the 20 question/answer pairs sent to the model.
		records, err := st.Interactions(ctx, machine, c.SessionID, 100)
		if err != nil {
			return nil, false, err
		}
		in.Answered = triageAnswered(records)
	}
	hello := s.hello(ctx)
	return judgeTriageWith(ctx, s.models().PurposeModel("agent.triage"), triageJudgeInput{
		System: prompts.AgentTriage{Owner: strings.TrimSpace(hello.Owner), Language: answerLanguage(hello.Locale)},
		Input:  in, Others: byShort, Lang: i18n.Lang(hello.Locale).Or(i18n.Default),
	})
}

// triageJudgeInput is everything the triage model's answer is judged on, read from the session and the hub
// (triageTurnModel) or written out by a test.
type triageJudgeInput struct {
	System prompts.AgentTriage
	Input  prompts.AgentTriageInput
	Others map[string]proto.WorkAgent // the agents it may wait for, by the ids in Input.Others
	Lang   i18n.Lang                  // the texts the hub fills in itself
}

// judgeTriageWith asks the model to classify a stopped turn. The same result means the model recognized the wait the
// user approved (#3824).
func judgeTriageWith(ctx context.Context, m jsonModel, j triageJudgeInput) (w *proto.WorkState, same bool, err error) {
	in := j.Input
	in.Language = j.System.Language // One captured language for both halves of this model call.
	var out triageOut
	if err := m.JSON(ctx, prompts.RenderAgentTriage(j.System), prompts.RenderAgentTriageInput(in), &out); err != nil {
		return nil, false, err
	}
	same = out.Wait != nil && out.Wait.Approved && j.Input.ApprovedThen != ""
	return triageWork(out, j.Others, time.Now(), j.Lang), same, nil
}

// Interactions returns newest first. Deferral, delegation and permission approval are not user decisions on questions.
func triageAnswered(records []db.InteractionRecord) []prompts.AgentAnswerItem {
	var answered []prompts.AgentAnswerItem
	for _, rec := range records {
		r := rec.Resolution
		if rec.Interaction.Kind != proto.IxQuestion || rec.Status != "resolved" || r == nil || r.Cancel || r.Dismiss || r.AnsweredBy == proto.AnsweredByAssistant {
			continue
		}
		for _, q := range rec.Interaction.Questions {
			a := strings.TrimSpace(r.Answers[q.Question])
			if strings.TrimSpace(q.Question) == "" || a == "" || deferredWorkOption(q, a) {
				continue
			}
			switch canonicalAnswer(a) {
			case answerSkip, answerNotNow, answerHold, answerWait, answerStop:
				continue
			}
			answered = append(answered, prompts.AgentAnswerItem{Question: textfmt.Cut(q.Question, 200), Answer: textfmt.Cut(a, 200)})
			if len(answered) == 20 {
				return answered
			}
		}
	}
	return answered
}

// projectsFor are the names of the knowledge base's projects the session on machine works for: the ones it was placed
// in, else those whose directories hold cwd (none when it cannot say): the assistant's own knowledge base (kb.go).
func (s *Service) projectsFor(ctx context.Context, machine, session, cwd string) []string {
	e, err := s.knowledge.Get(ctx)
	if err != nil || e == nil {
		return nil
	}
	var names []string
	for _, p := range e.ProjectsForAgent(machine, session, cwd) {
		names = append(names, p.Name)
	}
	return names
}

// triageWork turns the model's answer into a work state, keeping only what it may say.
// The texts the hub fills in itself are in lang (the user's).
func triageWork(out triageOut, others map[string]proto.WorkAgent, now time.Time, lang i18n.Lang) *proto.WorkState {
	w := &proto.WorkState{Line: clip(oneLine(out.Line), 60)}
	for _, a := range first(out.Artifacts, 5) {
		kind := proto.WorkArtifactKind(strings.ToLower(strings.TrimSpace(string(a.Kind))))
		if slices.Contains([]proto.WorkArtifactKind{proto.WorkArtifactPR, proto.WorkArtifactCommit, proto.WorkArtifactDoc,
			proto.WorkArtifactBuild, proto.WorkArtifactURL, "file"}, kind) && strings.TrimSpace(a.Ref) != "" {
			w.Artifacts = append(w.Artifacts, proto.WorkArtifact{Kind: kind, Ref: clip(strings.TrimSpace(a.Ref), 300)})
		}
	}
	switch proto.WorkPhase(strings.ToLower(strings.TrimSpace(out.Phase))) {
	case proto.WorkDone:
		w.Phase = proto.WorkDone
		if w.Line == "" {
			w.Line = i18n.T(lang, "assistant-agents_triage.done")
		}
		return w
	case proto.WorkBlocked:
		w.Phase = proto.WorkBlocked
	default:
		return &proto.WorkState{} // unsure, or made up
	}
	w.On = strings.ToLower(strings.TrimSpace(out.On))
	if wt := out.Wait; wt != nil {
		w.Wait, w.Then, w.Every = clip(oneLine(wt.What), 80), clip(oneLine(wt.Then), 80), wt.CheckMinutes
		if a, ok := others[strings.TrimSpace(wt.Agent)]; ok && w.On == proto.WaitAgent {
			w.Agent = &a
		}
		if wt.Risky {
			w.On = proto.WaitUser // never a wait the manager ends itself (docs/assistant/agent-work.md "Safety boundary")
		}
	}
	switch w.On {
	case proto.WaitAgent:
		if w.Agent == nil {
			w.On = proto.WaitExternal // it named no agent we know: check back on a timer
		}
	case proto.WaitExternal, proto.WaitUser:
	default:
		w.On = proto.WaitUser
	}
	if (w.On == proto.WaitExternal || w.On == proto.WaitAgent) && w.Wait == "" {
		w.Wait = w.Line
	}
	if w.On == proto.WaitUser {
		if l := out.Link; l != nil && httpsLink(l.URL) {
			w.Link = &proto.WorkLink{URL: strings.TrimSpace(l.URL)}
			if l.Minutes > 0 && l.Minutes <= 24*60 {
				at := now.Add(time.Duration(l.Minutes) * time.Minute).UTC()
				w.Link.ExpiresAt = at
			}
		}
	}
	if w.Line == "" {
		w.Line = i18n.T(lang, "assistant-agents_triage.waiting_for_you")
	}
	return w
}

// triageOthers are the agents working on machine besides sid (what it may wait for), by short id.
func triageOthers(machine, sid string, list []proto.Session) ([]prompts.AgentTriageOther, map[string]proto.WorkAgent) {
	var out []prompts.AgentTriageOther
	by := map[string]proto.WorkAgent{}
	for _, o := range list {
		if o.SessionID == sid || o.Status != proto.StatusWorking || o.Assistant || len(out) == 12 {
			continue
		}
		id := short(o.SessionID)
		line := o.Activity
		if line == "" {
			line = o.LastText
		}
		out = append(out, prompts.AgentTriageOther{ID: id, Label: agentLabel(o), Line: clip(oneLine(line), 80)})
		by[id] = proto.WorkAgent{MachineID: wireids.MachineID(machine), SessionID: wireids.SessionID(o.SessionID), Label: agentLabel(o)}
	}
	return out, by
}

// triageRead is the latest turn of machine's session c as the triage model is given it: read once per turn. A turn
// whose model call failed is tried again (backfillWork, every workRetryTriage while it stays unread), and the retry
// takes what the attempt before read (triedTurn) instead of asking the node again. A turn the session's runtime will
// not read without starting the agent (not_loaded: Paseo would relaunch the provider of an agent it let go, #8132)
// counts as read with nothing in it: the row's last words stand in for the reply, and the retries ask nothing either.
// A read that failed otherwise (the node away) is tried again by the next attempt.
func (s *Service) triageRead(ctx context.Context, machine string, c proto.Session) (ask, reply string) {
	k := [2]string{machine, c.SessionID}
	s.work.mu.Lock()
	t, ok := s.work.tried[k]
	s.work.mu.Unlock()
	if ok && t.read != nil && sameTurn(c, t.turn) {
		return t.read.ask, t.read.reply
	}
	ask, reply, items, err := turnread.Last(ctx, s, machine, c.SessionID)
	var re *rpc.Error
	if err != nil && !(errors.As(err, &re) && re.Code == proto.CodeNotLoaded) {
		return "", ""
	}
	s.work.mu.Lock()
	if t, ok := s.work.tried[k]; ok && sameTurn(c, t.turn) {
		t.read = &turnRead{ask: ask, reply: reply, items: items}
		s.work.tried[k] = t
	}
	s.work.mu.Unlock()
	return ask, reply
}

func first[T any](s []T, n int) []T {
	if len(s) > n {
		return s[:n]
	}
	return s
}

type agentWake = prompts.AgentWake

func renderWake(w agentWake) string { return prompts.RenderAgentWake(w) }

func renderAnswer(items []agentAnswerItem, language string) string {
	a := prompts.AgentAnswer{Language: language}
	for _, it := range items {
		a.Items = append(a.Items, prompts.AgentAnswerItem{Question: oneLine(it.question), Answer: it.answer})
	}
	return prompts.RenderAgentAnswer(a)
}

// renderDelegatedAnswer is renderAnswer for answers the assistant gave for the user, and why (delegate.go): the agent
// hears that they are the assistant's, and that the user may change them.
func renderDelegatedAnswer(items []agentAnswerItem, reason string, language string) string {
	a := prompts.AgentAnswer{Language: language, ByAssistant: true, Reason: oneLine(reason)}
	for _, it := range items {
		a.Items = append(a.Items, prompts.AgentAnswerItem{Question: oneLine(it.question), Answer: it.answer})
	}
	return prompts.RenderAgentAnswer(a)
}
