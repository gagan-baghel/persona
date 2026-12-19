package inboxrun

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
)

// Host is what the component needs from the root assistant package. Only the
// inbox round entry point and one existence probe touch the root book; the
// root adapter is a handful of one-line methods.
type Host interface {
	// Store returns the durable settings KV (the manager store).
	Store() KV
	// ApplyRound applies one inbox round through the normal collection path
	// (dedup, persistence, deterministic rule tier).
	ApplyRound(ctx context.Context, round assistantwire.InboxRound) error
	// Exists reports whether the item for one source move is already in the book.
	Exists(sourceID, thread, last string) bool
	// Done files one item through the owner-archive path, including its
	// exclusive spawned to-dos.
	Done(ctx context.Context, itemID string) error
	// Logf records a diagnostic line.
	Logf(format string, args ...any)
}

// applyRound runs one named source round and reports the resulting items, with
// New set from a pre-collection existence probe.
func (r *Runner) applyRound(ctx context.Context, sourceID, name string, things []connectorwire.InboxThing) ([]CollectedItem, error) {
	existed := make(map[string]bool, len(things))
	for _, t := range things {
		existed[ConnectorItemID(sourceID, t.Thread, t.Last)] = r.host.Exists(sourceID, t.Thread, t.Last)
	}
	// A source's static tier is the model-free tier for a record's FIRST
	// creation (it makes triage skip the model). On a later poll the same record
	// is already in the book and a run-script verdict may have moved it (e.g.
	// action -> fyi); re-sending the static tier would overwrite that decision.
	// Drop Tier/Why for already-present moves so collection never re-decides
	// them; the first round still carries the tier and sets it at creation.
	for i := range things {
		if existed[ConnectorItemID(sourceID, things[i].Thread, things[i].Last)] {
			things[i].Tier = ""
			things[i].Why = ""
		}
	}
	round := assistantwire.InboxRound{Round: "inboxrun:" + name, Sources: []assistantwire.InboxSource{{ID: sourceID, Name: name, Things: things}}}
	if err := r.host.ApplyRound(ctx, round); err != nil {
		return nil, err
	}
	items := CollectedFromThings(things, existed, ConnectorItemID)
	for i := range items {
		items[i].SourceName = name
	}
	return items, nil
}

// applyVerdict settles one item: done uses the owner-archive path (so its
// exclusive spawned to-dos settle too), fyi re-presents a tier-only round
// through collection, escalate leaves the item on the normal user/AI path.
func (r *Runner) applyVerdict(ctx context.Context, it CollectedItem, action, note string) error {
	switch action {
	case VerdictDone:
		return r.host.Done(ctx, it.ID)
	case VerdictFYI:
		things := VerdictThings(it, action, note)
		name := it.SourceName
		if name == "" {
			name = "run-script"
		}
		return r.host.ApplyRound(ctx, assistantwire.InboxRound{Sources: []assistantwire.InboxSource{{ID: SourceID, Name: name, Things: things}}})
	default:
		return nil
	}
}

// Runner runs command sources and script rules. It is stateless: interval
// throttling comes from the persisted audit ring, so a Service constructs a
// fresh Runner per tick without owning a field.
type Runner struct {
	host Host
	now  func() time.Time
}

// NewRunner builds a Runner.
func NewRunner(host Host) *Runner {
	return &Runner{host: host, now: time.Now}
}

// RunDue scans the config once and runs every enabled source whose interval is
// due. It returns the number of source runs attempted.
func (r *Runner) RunDue(ctx context.Context, cfg Config) int {
	NormalizeConfig(&cfg)
	if !cfg.Enabled {
		return 0
	}
	now := r.now().UTC()
	lastRuns := LastRunTimes(ctx, r.host.Store())
	ran := 0
	for _, src := range cfg.Sources {
		if !src.Enabled {
			continue
		}
		if !NextDue(lastRuns[src.ID], time.Duration(src.IntervalSeconds)*time.Second, now) {
			continue
		}
		ran++
		r.RunSource(ctx, cfg, src)
	}
	return ran
}

// RunSource executes one source, parses and ingests its records, then runs the
// matching script rules for the new items.
func (r *Runner) RunSource(ctx context.Context, cfg Config, src CommandSource) {
	started := r.now().UTC()
	timeout := time.Duration(src.TimeoutSeconds) * time.Second
	res := RunExecutable(ctx, src.Command, src.Args, nil, timeout)
	detail := res.Stderr
	ok := res.ExitCode == 0 && !res.TimedOut
	if res.TimedOut {
		detail = "command timed out after " + timeout.String()
	}
	// Every audit detail is bounded to 512 bytes, including a successful run
	// whose stderr carried a large diagnostic blob.
	detail = clip(detail, 512)
	_ = AppendAudit(ctx, r.host.Store(), AuditEntry{
		Kind: "source_run", RefID: src.ID, RefName: src.Name, OK: ok,
		ExitCode: res.ExitCode, TimedOut: res.TimedOut, Truncated: res.Truncated,
		DurationMS: res.Duration.Milliseconds(), Detail: detail,
	})
	if !ok {
		r.host.Logf("inboxrun: source %q failed: %s", src.ID, detail)
		return
	}
	records, err := ParseOutput(src.Format, res.Stdout)
	if err != nil {
		_ = AppendAudit(ctx, r.host.Store(), AuditEntry{
			Kind: "source_run", RefID: src.ID, RefName: src.Name, OK: false,
			DurationMS: res.Duration.Milliseconds(), Detail: clip("parse: "+err.Error(), 512),
		})
		r.host.Logf("inboxrun: source %q output parse failed: %v", src.ID, err)
		return
	}
	if len(records) == 0 {
		return
	}
	things := ToThings(src, records, started)
	items, err := r.applyRound(ctx, SourceID, src.Name, things)
	if err != nil {
		_ = AppendAudit(ctx, r.host.Store(), AuditEntry{
			Kind: "source_run", RefID: src.ID, RefName: src.Name, OK: false,
			DurationMS: res.Duration.Milliseconds(), Detail: clip("ingest: "+err.Error(), 512),
		})
		r.host.Logf("inboxrun: source %q ingest failed: %v", src.ID, err)
		return
	}
	// Rules match the Inbox source every command-source item is filed under
	// (SourceID, "command"), not this registration's per-source config id;
	// per-source separation is carried by the item tags.
	r.applyRules(ctx, cfg, SourceID, items)
}

// applyRules finds a matching rule for each new item and runs its script.
func (r *Runner) applyRules(ctx context.Context, cfg Config, sourceID string, items []CollectedItem) {
	scripts := map[string]Script{}
	for _, sc := range cfg.Scripts {
		scripts[sc.ID] = sc
	}
	for _, it := range items {
		if !it.New {
			continue
		}
		rule := MatchRule(cfg.Rules, sourceID, it.Tags)
		if rule == nil {
			continue
		}
		sc, ok := scripts[rule.ScriptID]
		if !ok || !sc.Enabled {
			continue
		}
		r.runScriptFor(ctx, rule, sc, it)
	}
}

// MatchRule returns the first enabled-shaped rule matching the source and one of
// the item's tags. Rules are evaluated in registration order; the caller keeps
// the list deterministic.
func MatchRule(rules []Rule, sourceID string, tags []Tag) *Rule {
	for i := range rules {
		rl := &rules[i]
		if rl.Source != sourceID {
			continue
		}
		for _, t := range tags {
			if t.Key == rl.Tag && t.Value == rl.Value {
				return rl
			}
		}
	}
	return nil
}

func (r *Runner) runScriptFor(ctx context.Context, rule *Rule, sc Script, it CollectedItem) {
	payload := ItemPayload{
		ID: it.ID, Source: SourceID, Kind: "command", Title: it.Title,
		Preview: it.Preview, Body: it.Body, Tags: it.Tags,
	}
	raw, _ := json.Marshal(payload)
	timeout := time.Duration(sc.TimeoutSeconds) * time.Second
	res := RunExecutable(ctx, sc.Path, sc.Args, raw, timeout)
	verdict := Verdict{Action: VerdictEscalate}
	ok := res.ExitCode == 0 && !res.TimedOut
	note := ""
	if ok {
		v, err := ParseVerdict(res.Stdout)
		if err != nil {
			ok = false
			note = "invalid script verdict: " + err.Error()
		} else {
			verdict = v
			note = v.Note
		}
	} else if res.TimedOut {
		note = "script timed out"
	} else {
		note = clip(firstNonEmpty(res.Stderr, "script exited "+itoa(res.ExitCode)), 512)
	}
	if !ok {
		// Fail closed: the item stays on the normal user/AI path.
		verdict.Action = VerdictEscalate
	}
	applyErr := r.applyVerdict(ctx, it, verdict.Action, note)
	detail := note
	if applyErr != nil {
		detail = clip(fmt.Sprintf("%s; apply: %v", detail, applyErr), 512)
		r.host.Logf("inboxrun: apply verdict for %s failed: %v", it.ID, applyErr)
	}
	_ = AppendAudit(ctx, r.host.Store(), AuditEntry{
		Kind: "script_run", RefID: sc.ID, RefName: sc.Name, ItemID: it.ID, RuleID: rule.ID,
		OK: ok && applyErr == nil, ExitCode: res.ExitCode, Verdict: verdict.Action,
		TimedOut: res.TimedOut, Truncated: res.Truncated, DurationMS: res.Duration.Milliseconds(),
		Detail: clip(detail, 512),
	})
}

// Loop ticks until ctx ends. The interval is short so a newly enabled source is
// picked up promptly; due timing still comes from each source's own interval.
const LoopTick = 15 * time.Second

// Loop runs RunDue on a ticker. Config is read through the host each tick so
// setting changes take effect without a restart.
func (r *Runner) Loop(ctx context.Context, load func(context.Context) (Config, error)) {
	t := time.NewTicker(LoopTick)
	defer t.Stop()
	r.tick(ctx, load)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			r.tick(ctx, load)
		}
	}
}

// LoopWithStore runs Loop, loading the registration from kv on every tick. It
// keeps the root wiring to a single call.
func (r *Runner) LoopWithStore(ctx context.Context, kv KV) {
	r.Loop(ctx, func(c context.Context) (Config, error) { return LoadConfig(c, kv) })
}

func (r *Runner) tick(ctx context.Context, load func(context.Context) (Config, error)) {
	cfg, err := load(ctx)
	if err != nil {
		r.host.Logf("inboxrun: config load failed: %v", err)
		return
	}
	r.RunDue(ctx, cfg)
}
