package historyconsentadapt

import (
	"errors"
	"fmt"
	"time"

	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
	"github.com/nwverse/persona/server/internal/kb/historyconsent"
)

// LoadRecord reads a source's plan record as an option: none when there is no plan file.
func LoadRecord(data, source string) (opt.Option[Record], error) {
	r, ok, err := loadRecord(data, source)
	if err != nil {
		return opt.None[Record](), err
	}
	if !ok {
		return opt.None[Record](), nil
	}
	return opt.Some(r), nil
}

// loadRecord is the internal (Record, presence, error) read.
func loadRecord(data, source string) (Record, bool, error) {
	var r Record
	ok, err := readJSON(planPath(data, source), &r)
	return r, ok, err
}

// SaveRecord writes a plan record atomically.
func SaveRecord(data string, r Record) error {
	return writeJSON(planPath(data, r.Source), r)
}

// LoadPlan reads and restores a source's consent plan as an option; none when there is no plan file.
func LoadPlan(data, source string) (opt.Option[historyconsent.Plan], error) {
	r, ok, err := loadRecord(data, source)
	if err != nil {
		return opt.None[historyconsent.Plan](), err
	}
	if !ok {
		return opt.None[historyconsent.Plan](), nil
	}
	p, err := RestorePlan(r)
	if err != nil {
		return opt.None[historyconsent.Plan](), err
	}
	return opt.Some(p), nil
}

// SavePlan stores the plan as decided.
func SavePlan(data string, p historyconsent.Plan) error {
	return SaveRecord(data, StorePlan(p))
}

// Apply restores rec into the consent entity, decides cmd on it and returns the stored record of the decided plan.
// The caller persists the record (or keeps it for an in-memory listing).
func Apply(rec Record, cmd historyconsent.Command) (Record, error) {
	p, err := RestorePlan(rec)
	if err != nil {
		return Record{}, err
	}
	decided, f := outcome.Unpack(historyconsent.Decide(p, cmd))
	if f != nil {
		return Record{}, failError(f)
	}
	out := Record{}
	decided.Accept(&applyRecorder{out: &out})
	return out, nil
}

// applyRecorder reads the decided plan from a Decided.
type applyRecorder struct{ out *Record }

func (r *applyRecorder) VisitDecidedPlan(p historyconsent.Plan) { *r.out = StorePlan(p) }
func (r *applyRecorder) VisitEvent(historyconsent.Event)        {}

// RestorePlan converts a stored record into the consent entity. A stored part that no longer parses is an error
// naming the core failure (the file is local state the import wrote; the lenient JSON read already handled shape).
func RestorePlan(r Record) (historyconsent.Plan, error) {
	id, f := unpack(historyconsent.ParseSourceID(r.Source))
	if f != nil {
		return zeroPlan(), failError(f)
	}
	gen := instant.At(r.GeneratedAt)
	var approvedAt opt.Option[instant.Instant]
	if r.ApprovedAt != nil {
		approvedAt = opt.Some(instant.At(*r.ApprovedAt))
	} else {
		approvedAt = opt.None[instant.Instant]()
	}
	chats := make([]historyconsent.PlanChat, 0, len(r.Chats))
	for _, c := range r.Chats {
		idc, f := unpack(historyconsent.ParseChatID(c.ID))
		if f != nil {
			return zeroPlan(), failError(f)
		}
		name := mustValue(historyconsent.ParseChatName(c.Name))
		kind := mustValue(historyconsent.ParseChatKind(c.Kind))
		muted := mustValue(historyconsent.ParseFlag(c.Muted))
		collapsed := mustValue(historyconsent.ParseFlag(c.Collapsed))
		done := mustValue(historyconsent.ParseFlag(c.Done))
		bot := mustValue(historyconsent.ParseFlag(c.Bot))
		estimate, f := unpack(historyconsent.ParseCount(c.Estimate))
		if f != nil {
			return zeroPlan(), failError(f)
		}
		filedAs := mustValue(historyconsent.ParseFiling(c.FiledAs))
		chatOut := historyconsent.NewPlanChatBuilder(idc).
			Name(name).Kind(kind).Muted(muted).Collapsed(collapsed).Done(done).Bot(bot).
			Estimate(estimate).FiledAs(filedAs).Build()
		chat, f := outcome.Unpack(chatOut)
		if f != nil {
			return zeroPlan(), failError(f)
		}
		chats = append(chats, chat)
	}
	approvals := make([]historyconsent.Approval, 0, len(r.Approved))
	for chatID, rr := range r.Approved {
		cid, f := unpack(historyconsent.ParseChatID(chatID))
		if f != nil {
			return zeroPlan(), failError(f)
		}
		approvals = append(approvals, historyconsent.NewApproval(cid, readFromRecord(rr)))
	}
	var unlisted opt.Option[historyconsent.Read]
	if r.ApprovedUnlisted != nil {
		unlisted = opt.Some(readFromRecord(*r.ApprovedUnlisted))
	} else {
		unlisted = opt.None[historyconsent.Read]()
	}
	p, f := outcome.Unpack(historyconsent.RestorePlan(id, historyconsent.NewPlanTimes(gen, approvedAt), chats,
		historyconsent.NewPlanConsent(approvals, unlisted)))
	if f != nil {
		return zeroPlan(), failError(f)
	}
	return p, nil
}

// zeroPlan names the documented zero Plan without a composite literal (the domain rules route construction through
// New/Restore; a missing plan is represented by the bool, not this value).
func zeroPlan() historyconsent.Plan { var p historyconsent.Plan; return p }

// StorePlan converts the consent entity into its stored record.
func StorePlan(p historyconsent.Plan) Record {
	rec := &planRecorder{record: Record{Chats: []chatRecord{}}}
	p.Accept(rec)
	return rec.record
}

// planRecorder fills a Record from a Plan's visitors.
type planRecorder struct {
	record Record
}

func (r *planRecorder) VisitPlanID(id historyconsent.SourceID) { r.record.Source = id.Wire() }

func (r *planRecorder) VisitPlanGeneratedAt(at instant.Instant) {
	if at.Known() {
		r.record.GeneratedAt = time.Unix(0, at.Wire()).UTC()
	}
}

func (r *planRecorder) VisitPlanApprovedAt(at instant.Instant) {
	t := time.Unix(0, at.Wire()).UTC()
	r.record.ApprovedAt = &t
}

func (r *planRecorder) VisitPlanNotApproved() { r.record.ApprovedAt = nil }

func (r *planRecorder) VisitPlanChat(c historyconsent.PlanChat) {
	c.Accept(&chatRecorder{out: &r.record.Chats})
}

func (r *planRecorder) VisitPlanApproval(chat historyconsent.ChatID, read historyconsent.Read) {
	if r.record.Approved == nil {
		r.record.Approved = map[string]readRecord{}
	}
	r.record.Approved[chat.Wire()] = readToRecord(read)
}

func (r *planRecorder) VisitPlanApprovedUnlisted(read historyconsent.Read) {
	rr := readToRecord(read)
	r.record.ApprovedUnlisted = &rr
}

func (r *planRecorder) VisitPlanNoApprovedUnlisted() { r.record.ApprovedUnlisted = nil }

// chatRecorder fills one chat record: the first visited field appends the record once and the rest write into it.
type chatRecorder struct {
	out *[]chatRecord
	cur *chatRecord
}

func (r *chatRecorder) begin() *chatRecord {
	if r.cur == nil {
		*r.out = append(*r.out, chatRecord{})
		r.cur = &(*r.out)[len(*r.out)-1]
	}
	return r.cur
}

func (r *chatRecorder) VisitPlanChatID(id historyconsent.ChatID)     { r.begin().ID = id.Wire() }
func (r *chatRecorder) VisitPlanChatName(n historyconsent.ChatName)  { r.begin().Name = n.Wire() }
func (r *chatRecorder) VisitPlanChatKind(k historyconsent.ChatKind)  { r.begin().Kind = k.Wire() }
func (r *chatRecorder) VisitPlanChatMuted(f historyconsent.Flag)     { r.begin().Muted = f.Wire() }
func (r *chatRecorder) VisitPlanChatCollapsed(f historyconsent.Flag) { r.begin().Collapsed = f.Wire() }
func (r *chatRecorder) VisitPlanChatDone(f historyconsent.Flag)      { r.begin().Done = f.Wire() }
func (r *chatRecorder) VisitPlanChatBot(f historyconsent.Flag)       { r.begin().Bot = f.Wire() }
func (r *chatRecorder) VisitPlanChatEstimate(n historyconsent.Count) { r.begin().Estimate = n.Wire() }
func (r *chatRecorder) VisitPlanChatFiledAs(f historyconsent.Filing) { r.begin().FiledAs = f.Wire() }

// readRecorder fills a readRecord from a Read.
type readRecorder struct{ rec readRecord }

func (r *readRecorder) VisitReadPresent(f historyconsent.Flag)  { r.rec.Read = f.Wire() }
func (r *readRecorder) VisitReadWhole(f historyconsent.Flag)    { r.rec.Whole = f.Wire() }
func (r *readRecorder) VisitReadPersonal(f historyconsent.Flag) { r.rec.Personal = f.Wire() }
func (r *readRecorder) VisitReadMine(f historyconsent.Flag)     { r.rec.Mine = f.Wire() }
func (r *readRecorder) VisitReadMentions(f historyconsent.Flag) { r.rec.Mentions = f.Wire() }
func (r *readRecorder) VisitReadContext(n historyconsent.Count) { r.rec.Context = n.Wire() }
func (r *readRecorder) VisitReadMentionContext(n historyconsent.Count) {
	r.rec.MentionContext = n.Wire()
}
func (r *readRecorder) VisitReadIgnoreBotSenders(f historyconsent.Flag) {
	r.rec.IgnoreBotSenders = f.Wire()
}
func (r *readRecorder) VisitReadDays(d historyconsent.Days) { r.rec.Days = d.Wire() }

func readToRecord(r historyconsent.Read) readRecord {
	rec := &readRecorder{}
	r.Accept(rec)
	return rec.rec
}

// readFromRecord builds the core Read of a stored read shape.
func readFromRecord(r readRecord) historyconsent.Read {
	present := mustValue(historyconsent.ParseFlag(r.Read))
	whole := mustValue(historyconsent.ParseFlag(r.Whole))
	personal := mustValue(historyconsent.ParseFlag(r.Personal))
	mine := mustValue(historyconsent.ParseFlag(r.Mine))
	mentions := mustValue(historyconsent.ParseFlag(r.Mentions))
	ignoreBots := mustValue(historyconsent.ParseFlag(r.IgnoreBotSenders))
	context := mustValue(historyconsent.ParseCount(r.Context))
	mentionContext := mustValue(historyconsent.ParseCount(r.MentionContext))
	days := mustValue(historyconsent.ParseDays(r.Days))
	readOut := historyconsent.NewReadBuilder().
		Present(present).Whole(whole).Personal(personal).Mine(mine).Mentions(mentions).
		Context(context).MentionContext(mentionContext).IgnoreBotSenders(ignoreBots).Days(days).Build()
	read := mustValue(readOut)
	return read
}

// unpack is outcome.Unpack with the core failure family.
func unpack[T any](o outcome.Of[T, historyconsent.Fail]) (T, historyconsent.Fail) {
	return outcome.Unpack(o)
}

// mustParse unpacks a Parse outcome for a field the writers always produce valid (a name, kind, flag or non-negative
// count from the plan record or the connector's list). An impossible failure is a data-invariant breach, reported
// through the kit's defect rather than dropped.
func mustValue[T any](o outcome.Of[T, historyconsent.Fail]) T {
	v, f := outcome.Unpack(o)
	if f != nil {
		defect.Raise("historyconsentadapt.mustParse", "a consent record field failed to parse")
	}
	return v
}

// failError renders a core failure as a plain error for file-load callers.
func failError(f historyconsent.Fail) error {
	if f == nil {
		return errors.New("historyconsent: unknown failure")
	}
	v := &failText{}
	f.Accept(v)
	if v.code != "" {
		return fmt.Errorf("historyconsent: %s %s", v.kind, v.code)
	}
	return errors.New("historyconsent: refused")
}

type failText struct {
	kind string
	code string
}

func (f *failText) VisitInvalid(code fail.Code, part fail.Part) {
	f.kind, f.code = "invalid", code.Wire()+"/"+part.Wire()
}
func (f *failText) VisitRefused(code fail.Code)  { f.kind, f.code = "refused", code.Wire() }
func (f *failText) VisitMissing(code fail.Code)  { f.kind, f.code = "missing", code.Wire() }
func (f *failText) VisitConflict(code fail.Code) { f.kind, f.code = "conflict", code.Wire() }
