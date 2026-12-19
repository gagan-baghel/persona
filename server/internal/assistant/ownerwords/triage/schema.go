package triage

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/prompts"
)

// schemaName is the answer's schema as the upstream names it.
const schemaName = "owner_words_triage"

// answerSchema is the JSON Schema a batch's answer must match, sent as the model's strict structured output (ai.Schema),
// so the upstream enforces it while the model writes: {"lines": {<each line's id>: its answer}}, every line of the
// batch once and no other, in the order the batch shows them, and when the batch offers directions, "standing": the
// lines that are the owner's standing instruction for one of them, each with the direction and a reason (#29466). An answer is {"decision", "reason", …} with exactly the
// parts its outcome takes, and it names
// only what the batch offered: an attach's "task" is one of "tasks" or "new:" and another line of the batch (never
// words, which a model without the schema wrote there with no reason; never the line's own id, which a model offered
// one list for every line chose for a line it meant to open a task), a new task's "project" one of "projects" or "",
// its "lane" one of "lanes" or "". The prompt's "Answer" section describes the same shape, for the protocols the
// schema is not sent to.
//
// The outcome is the first part of every answer both as listed and in alphabetical order, which is the order a gateway
// measured wrote the parts in: the model's first word in an answer picks its outcome. Named "outcome", it came after
// a new task's "lane", so a model that started with the outcome could no longer answer "new", and in 240 lines of a
// replay it never did (it left those lines not sure, or joined two of them to each other).
//
// What a schema cannot say is still the triage's to check (sorting.Sort): a join to a line that opens no task, a title
// past its length, a blank reason.
func answerSchema(in prompts.OwnerWordsTriageInput) *ai.Schema {
	return ai.NewSchema(schemaName, answerSchemaBody(in))
}

// answerSchemaBody is answerSchema's JSON Schema itself. The tasks and the outcomes every line shares are written once,
// under "$defs"; each line has its own attach, whose joins leave the line itself out.
func answerSchemaBody(in prompts.OwnerWordsTriageInput) json.RawMessage {
	tasks := make([]string, 0, len(in.Tasks))
	for _, t := range in.Tasks {
		tasks = append(tasks, t.ID)
	}
	projects := append([]string{""}, in.Projects...)
	lanes := []string{""}
	for _, l := range in.Lanes {
		lanes = append(lanes, l.ID)
	}
	text := obj{{"type", "string"}}
	branch := func(outcome string, parts ...member) obj {
		props := obj{{answerDecision, oneOf(outcome)}, {"reason", text}}
		props = append(props, parts...)
		required := make([]string, len(props))
		for i, p := range props {
			required[i] = p.key
		}
		return obj{{"type", "object"}, {"properties", props}, {"required", required}, {"additionalProperties", false}}
	}
	defs := obj{
		{answerNew, branch(answerNew, member{"title", text}, member{"project", oneOf(projects...)}, member{"lane", oneOf(lanes...)})},
		{answerNotTask, branch(answerNotTask)},
		{answerUnsure, branch(answerUnsure)},
	}
	var offered []obj // what an attach's task may be: the offered tasks, then the joins
	if len(tasks) > 0 {
		defs = append(defs, member{"task", oneOf(tasks...)})
		offered = append(offered, ref("task"))
	}
	lines := make(obj, len(in.Lines))
	ids := make([]string, len(in.Lines))
	for i, l := range in.Lines {
		var joins []string
		for _, other := range in.Lines {
			if other.ID != l.ID {
				joins = append(joins, answerJoin+other.ID)
			}
		}
		task := slices.Clone(offered)
		if len(joins) > 0 {
			task = append(task, oneOf(joins...))
		}
		var answers []obj
		switch len(task) {
		case 0: // nothing to attach to: no task offered, and a batch of one line
		case 1:
			answers = append(answers, branch(answerAttach, member{"task", task[0]}))
		default:
			answers = append(answers, branch(answerAttach, member{"task", obj{{"anyOf", task}}}))
		}
		answers = append(answers, ref(answerNew), ref(answerNotTask), ref(answerUnsure))
		lines[i], ids[i] = member{l.ID, obj{{"anyOf", answers}}}, l.ID
	}
	props, required := obj{{"lines", obj{{"type", "object"}, {"properties", lines}, {"required", ids}, {"additionalProperties", false}}}}, []string{"lines"}
	if len(in.Directions) > 0 { // the standing instructions (#29466): each a line of the batch and a direction offered
		dirs := make([]string, len(in.Directions))
		for i, d := range in.Directions {
			dirs[i] = d.ID
		}
		item := obj{{"type", "object"}, {"properties", obj{{"direction", oneOf(dirs...)}, {"line", oneOf(ids...)}, {"reason", text}}},
			{"required", []string{"direction", "line", "reason"}}, {"additionalProperties", false}}
		props, required = append(props, member{answerStanding, obj{{"type", "array"}, {"items", item}}}), append(required, answerStanding)
	}
	root := obj{
		{"type", "object"},
		{"properties", props},
		{"required", required},
		{"additionalProperties", false},
		{"$defs", defs},
	}
	body, err := json.Marshal(root)
	if err != nil { // every part is a string, a bool or an obj: it always marshals
		panic(err)
	}
	return body
}

// ref is a schema that is the one under "$defs" named name.
func ref(name string) obj { return obj{{"$ref", "#/$defs/" + name}} }

// The prompt's words for the part of an answer that gives its outcome, and for the outcomes of a new task, not a task
// and not sure (answerAttach is attach); answerStanding the answer's list of standing instructions (#29466).
const (
	answerDecision = "decision"
	answerNew      = "new"
	answerNotTask  = "not_task"
	answerUnsure   = "unsure"
	answerStanding = "standing"
)

// oneOf is a string schema that takes only values.
func oneOf(values ...string) obj { return obj{{"type", "string"}, {"enum", values}} }

// obj is a JSON object that keeps its members in order: a schema's properties are written in that order, which the
// model's answer follows.
type obj []member

type member struct {
	key   string
	value any
}

func (o obj) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		k, err := json.Marshal(m.key)
		if err != nil {
			return nil, err
		}
		v, err := json.Marshal(m.value)
		if err != nil {
			return nil, err
		}
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// rawMember is one member of a JSON object as written: its key and its value.
type rawMember struct {
	key   string
	value json.RawMessage
}

// members is the JSON object raw's members in the order written, a key written twice kept twice; anything but one
// object is an error.
func members(raw json.RawMessage) ([]rawMember, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, errNotObject
	}
	var out []rawMember
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, _ := tok.(string)
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		out = append(out, rawMember{key: key, value: v})
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, errNotObject
	}
	return out, nil
}

var errNotObject = errors.New("not one JSON object")
