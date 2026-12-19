package historyconsent

import (
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// PlanChat is one chat a source's plan lists, with the facts the selection judges it by and the list's estimates.
// The zero PlanChat is no chat; only its builder makes one, and Accept raises a defect on it.
type PlanChat struct {
	id        ChatID
	name      ChatName
	kind      ChatKind
	muted     Flag
	collapsed Flag
	done      Flag
	bot       Flag
	estimate  Count
	filedAs   Filing
}

// PlanChatBuilder builds a PlanChat one part at a time.
// The zero PlanChatBuilder is a builder with no chat; NewPlanChatBuilder starts one with its identity.
type PlanChatBuilder struct{ planChatBuilder PlanChat }

// NewPlanChatBuilder starts a listed chat with its identity.
func NewPlanChatBuilder(id ChatID) PlanChatBuilder {
	return PlanChatBuilder{planChatBuilder: PlanChat{id: id}}
}

// Name sets the chat's display name.
func (b PlanChatBuilder) Name(n ChatName) PlanChatBuilder {
	c := b.planChatBuilder
	c.name = n
	return PlanChatBuilder{planChatBuilder: c}
}

// Kind sets the source's kind word.
func (b PlanChatBuilder) Kind(k ChatKind) PlanChatBuilder {
	c := b.planChatBuilder
	c.kind = k
	return PlanChatBuilder{planChatBuilder: c}
}

// Muted sets the muted mark.
func (b PlanChatBuilder) Muted(f Flag) PlanChatBuilder {
	c := b.planChatBuilder
	c.muted = f
	return PlanChatBuilder{planChatBuilder: c}
}

// Collapsed sets the collapsed mark.
func (b PlanChatBuilder) Collapsed(f Flag) PlanChatBuilder {
	c := b.planChatBuilder
	c.collapsed = f
	return PlanChatBuilder{planChatBuilder: c}
}

// Done sets the finished mark.
func (b PlanChatBuilder) Done(f Flag) PlanChatBuilder {
	c := b.planChatBuilder
	c.done = f
	return PlanChatBuilder{planChatBuilder: c}
}

// Bot sets the bot mark.
func (b PlanChatBuilder) Bot(f Flag) PlanChatBuilder {
	c := b.planChatBuilder
	c.bot = f
	return PlanChatBuilder{planChatBuilder: c}
}

// Estimate sets the estimated message count.
func (b PlanChatBuilder) Estimate(n Count) PlanChatBuilder {
	c := b.planChatBuilder
	c.estimate = n
	return PlanChatBuilder{planChatBuilder: c}
}

// FiledAs sets the source the chat is filed under when it is not the plan's source.
func (b PlanChatBuilder) FiledAs(f Filing) PlanChatBuilder {
	c := b.planChatBuilder
	c.filedAs = f
	return PlanChatBuilder{planChatBuilder: c}
}

// Build is the listed chat; the identity is the only required part and the constructor took a parsed id.
func (b PlanChatBuilder) Build() (out outcome.Of[PlanChat, Fail]) { return out.Ok(b.planChatBuilder) }

// PlanChatVisitor is told a listed chat's parts.
type PlanChatVisitor interface {
	VisitPlanChatID(ChatID)
	VisitPlanChatName(ChatName)
	VisitPlanChatKind(ChatKind)
	VisitPlanChatMuted(Flag)
	VisitPlanChatCollapsed(Flag)
	VisitPlanChatDone(Flag)
	VisitPlanChatBot(Flag)
	VisitPlanChatEstimate(Count)
	VisitPlanChatFiledAs(Filing)
}

// Accept tells v the chat's parts; the zero chat is a defect.
func (c PlanChat) Accept(v PlanChatVisitor) {
	if c.id == (ChatID{}) {
		defect.Raise("historyconsent.PlanChat.Accept", "the zero PlanChat")
	}
	v.VisitPlanChatID(c.id)
	v.VisitPlanChatName(c.name)
	v.VisitPlanChatKind(c.kind)
	v.VisitPlanChatMuted(c.muted)
	v.VisitPlanChatCollapsed(c.collapsed)
	v.VisitPlanChatDone(c.done)
	v.VisitPlanChatBot(c.bot)
	v.VisitPlanChatEstimate(c.estimate)
	v.VisitPlanChatFiledAs(c.filedAs)
}

// Approval is one chat's recorded read at the moment the owner approved the plan. The zero Approval is no approval.
type Approval struct {
	chat ChatID
	read Read
}

// NewApproval is the approval of chat with the read the owner saw.
func NewApproval(chat ChatID, read Read) Approval { return Approval{chat: chat, read: read} }

// PlanTimes are the plan's list generation time and, while approved, the approval time. The zero PlanTimes is a plan
// never generated and never approved.
type PlanTimes struct {
	generatedAt instant.Instant
	approvedAt  opt.Option[instant.Instant]
}

// NewPlanTimes is the generation and approval times of a restored plan.
func NewPlanTimes(generatedAt instant.Instant, approvedAt opt.Option[instant.Instant]) PlanTimes {
	return PlanTimes{generatedAt: generatedAt, approvedAt: approvedAt}
}

// PlanConsent is the restored approval records: each explicitly listed chat's approved read and the read the
// out-of-list search chats would get. The zero PlanConsent is an unapproved plan.
type PlanConsent struct {
	approvals []Approval
	unlisted  opt.Option[Read]
}

// NewPlanConsent is the approval records of a restored plan.
func NewPlanConsent(approvals []Approval, unlisted opt.Option[Read]) PlanConsent {
	return PlanConsent{approvals: approvals, unlisted: unlisted}
}

// Plan is one source's consent: the listed chats, when the list was generated, the owner's approval with what the
// selection read then, and the approval for chats found outside the list. The zero Plan is no plan; NewPlan and
// RestorePlan make one, and every method raises a defect on the zero.
type Plan struct {
	id          SourceID
	generatedAt instant.Instant
	approvedAt  opt.Option[instant.Instant]
	chats       []PlanChat
	approvals   []Approval
	unlisted    opt.Option[Read]
}

// NewPlan is a fresh plan for source, before any list refresh or approval.
func NewPlan(id SourceID) Plan {
	return Plan{id: id, approvedAt: opt.None[instant.Instant](), unlisted: opt.None[Read]()}
}

// RestorePlan is a plan read from its record: the source, the times, the listed chats and the approval records.
func RestorePlan(id SourceID, times PlanTimes, chats []PlanChat, consent PlanConsent) (out outcome.Of[Plan, Fail]) {
	if id == (SourceID{}) {
		return out.Err(invalidParts([]fail.Invalid{fail.NewInvalid(fail.NewCode("historyconsent.plan.no_source"),
			fail.NewPart("source"))}))
	}
	return out.Ok(Plan{
		id:          id,
		generatedAt: times.generatedAt,
		approvedAt:  times.approvedAt,
		chats:       chats,
		approvals:   consent.approvals,
		unlisted:    consent.unlisted,
	})
}

// ID is the source the plan belongs to, which stores and the driver refer to it by.
func (p Plan) ID() SourceID {
	p.known("historyconsent.Plan.ID")
	return p.id
}

// IsApproved says the owner has approved the current plan.
func (p Plan) IsApproved() bool {
	p.known("historyconsent.Plan.IsApproved")
	return !p.approvedAt.IsNone()
}

// known raises a defect when p is the zero Plan, which no function takes.
func (p Plan) known(op string) {
	if p.id == (SourceID{}) {
		defect.Raise(op, "the zero Plan")
	}
}

// chat finds the listed chat with id.
func (p Plan) chat(id ChatID) (PlanChat, bool) {
	for _, c := range p.chats {
		if c.id == id {
			return c, true
		}
	}
	return PlanChat{}, false
}

// approval finds the recorded approval of chat.
func (p Plan) approval(id ChatID) (Read, bool) {
	for _, a := range p.approvals {
		if a.chat == id {
			return a.read, true
		}
	}
	return Read{}, false
}

// PlanVisitor is told the plan's identity and times, each listed chat, each approval and the unlisted approval.
type PlanVisitor interface {
	VisitPlanID(SourceID)
	VisitPlanGeneratedAt(instant.Instant)
	VisitPlanApprovedAt(instant.Instant)
	VisitPlanNotApproved()
	VisitPlanChat(PlanChat)
	VisitPlanApproval(ChatID, Read)
	VisitPlanApprovedUnlisted(Read)
	VisitPlanNoApprovedUnlisted()
}

// Accept tells v the plan's parts.
func (p Plan) Accept(v PlanVisitor) {
	p.known("historyconsent.Plan.Accept")
	v.VisitPlanID(p.id)
	v.VisitPlanGeneratedAt(p.generatedAt)
	p.approvedAt.Match(v.VisitPlanApprovedAt, v.VisitPlanNotApproved)
	for _, c := range p.chats {
		v.VisitPlanChat(c)
	}
	for _, a := range p.approvals {
		v.VisitPlanApproval(a.chat, a.read)
	}
	p.unlisted.Match(v.VisitPlanApprovedUnlisted, v.VisitPlanNoApprovedUnlisted)
}

// ChatRead is one chat's read as the selection reads it now.
// The zero ChatRead is the pair of no chat and the zero read.
type ChatRead struct {
	chatID ChatID
	need   Read
}

// NewChatRead is the current read of chat.
func NewChatRead(chat ChatID, read Read) ChatRead { return ChatRead{chatID: chat, need: read} }

// CurrentReads is what the selection reads of the plan's chats now, plus the out-of-list search chats' read. The
// host computes it from the knowledge base selection; the consent slice compares it with the approval.
// The zero CurrentReads is the empty set of reads.
type CurrentReads struct {
	items    []ChatRead
	unlisted Read
}

// NewCurrentReads is the current reads of the listed chats and of the unlisted group.
func NewCurrentReads(items []ChatRead, unlisted Read) CurrentReads {
	return CurrentReads{items: items, unlisted: unlisted}
}

// forChat returns the current read of id; a chat the host did not evaluate is the zero (unread) read.
func (r CurrentReads) forChat(id ChatID) (Read, bool) {
	for _, cr := range r.items {
		if cr.chatID == id {
			return cr.need, true
		}
	}
	return Read{}, false
}

// Widening is the result of comparing the current selection with the approval: how many listed chats now read more
// than the owner saw (a newly read chat among them counts), and whether the out-of-list group would read more.
// The zero Widening is no widening.
type Widening struct {
	count    Count
	unlisted Flag
}

// Changed says the approval must be taken back: at least one chat reads more, or the unlisted group does.
func (w Widening) Changed() bool { return w.count.count > 0 || w.unlisted == FlagOn() }

// WideningVisitor is told the widening's count and unlisted flag.
type WideningVisitor interface {
	VisitWideningCount(Count)
	VisitWideningUnlisted(Flag)
}

// Accept tells v the widening's parts.
func (w Widening) Accept(v WideningVisitor) {
	v.VisitWideningCount(w.count)
	v.VisitWideningUnlisted(w.unlisted)
}

// VisitWidening compares the plan's approval with the current reads and tells v the verdict. A plan not approved
// never widens (there is no approval to outgrow).
func (p Plan) VisitWidening(now CurrentReads, v WideningVisitor) {
	p.known("historyconsent.Plan.VisitWidening")
	if !p.IsApproved() {
		v.VisitWideningCount(Count{})
		v.VisitWideningUnlisted(FlagOff())
		return
	}
	n := 0
	for _, c := range p.chats {
		need, ok := now.forChat(c.id)
		if !ok || !need.IsRead() {
			continue
		}
		was, approved := p.approval(c.id)
		if !approved || need.Wider(was) {
			n++
		}
	}
	unlisted := FlagOff()
	if now.unlisted.IsRead() {
		p.unlisted.Match(func(old Read) {
			if now.unlisted.Wider(old) {
				unlisted = FlagOn()
			}
		}, func() { unlisted = FlagOn() })
	}
	v.VisitWideningCount(Count{count: n})
	v.VisitWideningUnlisted(unlisted)
}
