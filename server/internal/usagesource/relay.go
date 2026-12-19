package usagesource

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// An account-pool relay pools provider accounts behind one gateway and stores each account's quota
// windows, harvested from the headers upstream attaches to ordinary traffic. Its management API, all under
// /api/admin with "Authorization: Bearer <management key>":
//
//	GET  /accounts?view=compact&limit=   → {"accounts": [{id, name, provider, status, schedulable, last_error,
//	                                        quota_summary, …}], next_after_id?, next_after_priority?}  (no credentials,
//	                                        no email; paged with after_id and after_priority)
//	POST /accounts/usage {ids, refresh}  → {"accounts": [{account_id, plan_display_name, windows: [...], checked_at, …}]}
//
// refresh is always false here: the gateway answers from its database and never calls an upstream (a refresh would
// spend the pool's probe budget, and every probe leaves from the gateway's one address). No other route is used.
// Some gateways count the usage call as a write (refresh=true would probe upstream) and answer a read-only key 403;
// then the round goes on with the list's quota_summary alone (summaryEntry).
// A scoped key (an "onboarder" or "operator" group key, gateway/docs/admin-access.md) lists and reads only its group's accounts,
// so a dedicated group key is the recommended one.
const (
	relayAccountsPath = "/api/admin/accounts?view=compact"
	relayUsagePath    = "/api/admin/accounts/usage"
	// relayBatch is how many accounts one usage call names (the gateway accepts 500; smaller calls keep each read short).
	relayBatch = 100
	// relayPage is how many accounts one page of the list asks for (the gateway's most); a gateway before paging
	// ignores it and sends the whole list.
	relayPage = 500
)

type relayAccount struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Status   string `json:"status"`
	// Schedulable is nil from a gateway that does not say (taken as schedulable).
	Schedulable       *bool                    `json:"schedulable"`
	CooldownUntil     string                   `json:"cooldown_until"`
	LastError         string                   `json:"last_error"`
	QuotaSummary      []relaySummary           `json:"quota_summary"`
	ModelAvailability []relayModelAvailability `json:"model_availability"`
}

// relayText accepts a string, boolean or number where a model answer uses one, and turns any other shape into "".
// A malformed optional model answer must not fail the whole account list. The zero relayText is "".
type relayText struct {
	text string
}

func (v *relayText) UnmarshalJSON(raw []byte) error {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || bytes.Equal(t, []byte("null")) {
		*v = relayText{}
		return nil
	}
	var s string
	if json.Unmarshal(t, &s) == nil {
		*v = relayText{text: s}
		return nil
	}
	var b bool
	if json.Unmarshal(t, &b) == nil {
		if b {
			*v = relayText{text: "true"}
		} else {
			*v = relayText{text: "false"}
		}
		return nil
	}
	var n json.Number
	if json.Unmarshal(t, &n) == nil {
		*v = relayText{text: n.String()}
		return nil
	}
	*v = relayText{}
	return nil
}

// relayModelAvailability is the compact list's optional per-model answer. Times are text here so one malformed value
// is dropped with that field instead of failing the list.
type relayModelAvailability struct {
	Model         relayText   `json:"model"`
	Selectable    relayText   `json:"selectable"`
	State         relayText   `json:"state"`
	Capability    relayText   `json:"capability"`
	Reason        relayText   `json:"reason"`
	CooldownUntil relayText   `json:"cooldown_until"`
	AvailableAt   relayText   `json:"available_at"`
	CheckedAt     relayText   `json:"checked_at"`
	Stale         relayText   `json:"stale"`
	PublicModels  []relayText `json:"public_models"`
}

// relaySummary is the compact list's short form of one stored window: what a disabled account (never in the usage
// call) still shows.
type relaySummary struct {
	Kind        string     `json:"kind"`
	ScopedModel string     `json:"scoped_model"`
	UsedRatio   *float64   `json:"used_ratio"`
	ResetsAt    *time.Time `json:"resets_at"`
}

type relayWindow struct {
	Kind        string     `json:"kind"`
	Scope       string     `json:"scope"`
	ScopedModel string     `json:"scoped_model"`
	UsedRatio   *float64   `json:"used_ratio"`
	Remaining   *float64   `json:"remaining"`
	Limit       *float64   `json:"limit"`
	ResetsAt    *time.Time `json:"resets_at"`
	CheckedAt   time.Time  `json:"checked_at"`
}

type relayEntry struct {
	AccountID       string        `json:"account_id"`
	Plan            string        `json:"plan"`
	PlanRaw         string        `json:"plan_raw"`
	PlanDisplayName string        `json:"plan_display_name"`
	Windows         []relayWindow `json:"windows"`
	CheckedAt       *time.Time    `json:"checked_at"`
	Cached          bool          `json:"cached"`
	Error           string        `json:"error"`
	Unsupported     bool          `json:"unsupported"`
	Stale           bool          `json:"stale"`
}

// fetchRelay reads the gateway once: the account list (paged), then the stored usage of the accounts that are not
// disabled. One pass gives both the samples the sidebar's strip draws (Accounts, mapRelay) and the account list
// the extensions read (Inventory, docs/server/usage-windows.md"The gateway's account list"), disabled accounts included.
func fetchRelay(ctx context.Context, c *client, now time.Time) (Result, error) {
	list, complete, err := relayList(ctx, c)
	if err != nil {
		return Result{}, err
	}
	res := Result{Seen: Seen{Providers: map[string]int{}}, Complete: complete}
	ids := make([]string, 0, min(len(list), AccountsMost))
	byID := map[string]relayAccount{}
	var order []string // the inventory, in the gateway's order
	for _, a := range list {
		a.ID = strings.TrimSpace(a.ID)
		if a.ID == "" {
			// The sidebar can use the other rows. A scheduler cannot use this
			// roster as proof that it has seen every available account.
			res.Complete = false
			continue
		}
		if _, dup := byID[a.ID]; dup {
			continue
		}
		byID[a.ID] = a
		order = append(order, a.ID)
		if strings.ToLower(strings.TrimSpace(a.Status)) == "disabled" || len(ids) >= AccountsMost { // switched off on purpose: nothing to watch
			continue
		}
		ids = append(ids, a.ID)
	}
	entries := map[string]relayEntry{}
	sample := func(a relayAccount, e relayEntry) {
		if acct, windows, ok := mapRelay(a, e, now); ok {
			res.Accounts = append(res.Accounts, acct)
			res.Seen.Accounts++
			res.Seen.Windows += windows
			res.Seen.Providers[acct.Provider]++
		}
	}
	refused := -1 // the index in ids of the first account whose usage call was refused (403)
	for start := 0; start < len(ids); start += relayBatch {
		batch := ids[start:min(start+relayBatch, len(ids))]
		batchSet := make(map[string]struct{}, len(batch))
		for _, id := range batch {
			batchSet[id] = struct{}{}
		}
		body, _ := json.Marshal(map[string]any{"ids": batch, "refresh": false})
		var out struct {
			Accounts []relayEntry `json:"accounts"`
		}
		if err := c.do(ctx, "POST", relayUsagePath, bytes.NewReader(body), &out); err != nil {
			// A gateway that counts the usage call as a write (it can refresh) turns a read-only key away with 403
			// while that key reads the list. The list's quota_summary still carries each account's stored windows, so
			// the round goes on with those rather than failing. Any other error (401, 404, a timeout…) fails it as before.
			if CodeOf(err) == CodeForbidden {
				refused = start
				break
			}
			return Result{}, err
		}
		for _, e := range out.Accounts {
			id := strings.TrimSpace(e.AccountID)
			if _, ok := batchSet[id]; !ok { // an answer for an account we did not ask about is not used
				continue
			}
			a, ok := byID[id]
			if !ok {
				continue
			}
			if _, dup := entries[id]; dup {
				continue
			}
			e.AccountID = id
			entries[id] = e
			sample(a, e)
		}
	}
	if refused >= 0 {
		// The accounts of the refused call and every call after it (all of them when the first was refused) are drawn
		// from their summaries. An account an earlier call answered for, or left out of a successful answer, is treated
		// as on the usual path. entries stays as it is: the inventory gives these accounts their summary, marked stale,
		// the way it already does for an account the usage call did not read.
		for _, id := range ids[refused:] {
			if _, read := entries[id]; !read {
				sample(byID[id], summaryEntry(byID[id]))
			}
		}
	}
	res.Seen.Listed = len(order) // distinct ids: a page read twice does not count its accounts twice
	sort.SliceStable(res.Accounts, func(i, j int) bool { return res.Accounts[i].Ref < res.Accounts[j].Ref })
	res.Inventory = make([]proto.GatewayAccount, 0, len(order))
	for _, id := range order {
		e, read := entries[id]
		res.Inventory = append(res.Inventory, inventoryAccount(byID[id], e, read))
	}
	return res, nil
}

// summaryEntry is an account's compact-list quota_summary in the usage call's shape, for mapRelay when the usage call
// was refused (fetchRelay). The summary has no plan and no check time. Its windows carry no checked_at, so mapRelay
// stamps the sample with now, the time this round read the list: the summary is what the gateway had stored when it
// answered, and that is the newest moment the numbers are known to hold. They can be older (the gateway updates them
// from upstream's headers, and may cache the list), which the sample time cannot show; docs/server/usage-windows.md
// "What is read and how it maps" says so. This bends proto.UsageAccount.SampledAt ("when the source wrote the
// numbers"): the alternative, marking every such sample stale, would fade a read-only key's whole strip all the time,
// while a gateway that stops answering still ages the last samples as usual. Windows past their reset are dropped by
// the merge as any other. A summary kind with words beside its length and no scoped_model ("weekly_fable") is taken
// as that model's window, as the usage call's scope would say, so it does not stand in for the account's own window of
// the same length; a word that is only the account's provider ("codex_weekly") does not make it a model's.
func summaryEntry(a relayAccount) relayEntry {
	e := relayEntry{AccountID: a.ID, Windows: make([]relayWindow, 0, len(a.QuotaSummary))}
	provider := strings.ToLower(strings.TrimSpace(a.Provider))
	for _, w := range a.QuotaSummary {
		scope := summaryWindowScope(w.Kind, w.ScopedModel, provider)
		e.Windows = append(e.Windows, relayWindow{Kind: w.Kind, Scope: scope, ScopedModel: w.ScopedModel, UsedRatio: w.UsedRatio, ResetsAt: w.ResetsAt})
	}
	return e
}

// summaryWindowScope classifies a compact-list quota_summary window as "model" when it names a scoped_model or its
// kind carries words beside its length other than the account's normalized provider (for example "weekly_fable", not
// "codex_weekly"), matching what the usage endpoint's scope field reports.
func summaryWindowScope(kind, scopedModel, provider string) string {
	if strings.TrimSpace(scopedModel) != "" {
		return "model"
	}
	if _, rest, _ := splitKind(kind); rest != "" && rest != provider {
		return "model"
	}
	return "account"
}

// relayList reads the account list, page by page: {"accounts": [...], "next_after_id", "next_after_priority"}
// from a gateway that pages the compact view, {"accounts": [...]} or a bare array (the fields used are the same) from
// one before it. complete is false when the list stopped short: InventoryMost accounts, a cursor given again, or a page
// after the first that could not be read (the first one failing is the error).
func relayList(ctx context.Context, c *client) (list []relayAccount, complete bool, err error) {
	path := relayAccountsPath + "&limit=" + strconv.Itoa(relayPage)
	seen := map[string]bool{}
	for {
		page, next, err := relayPageOf(ctx, c, path)
		if err != nil {
			if len(seen) == 0 {
				return nil, false, err
			}
			return list, false, nil
		}
		for _, a := range page {
			if len(list) >= InventoryMost {
				return list, false, nil
			}
			list = append(list, a)
		}
		if next == "" || len(page) == 0 {
			return list, true, nil
		}
		if seen[next] { // the gateway gave a cursor again: its paging went wrong, the list is not known to be whole
			return list, false, nil
		}
		if len(list) >= InventoryMost {
			return list, false, nil
		}
		seen[next] = true
		path = relayAccountsPath + "&limit=" + strconv.Itoa(relayPage) + "&" + next
	}
}

// relayPageOf reads one page; next is the query of the page after it ("" when this is the last).
func relayPageOf(ctx context.Context, c *client, path string) (page []relayAccount, next string, err error) {
	var raw json.RawMessage
	if err := c.do(ctx, "GET", path, nil, &raw); err != nil {
		return nil, "", err
	}
	if t := bytes.TrimSpace(raw); len(t) > 0 && t[0] == '[' {
		if err := json.Unmarshal(t, &page); err != nil {
			return nil, "", &Error{Code: CodeBadResponse, Detail: "account list"}
		}
		return page, "", nil
	}
	var wrapped struct {
		Accounts     []relayAccount  `json:"accounts"`
		NextID       json.RawMessage `json:"next_after_id"`
		NextPriority json.RawMessage `json:"next_after_priority"`
	}
	if err := json.Unmarshal(raw, &wrapped); err != nil {
		return nil, "", &Error{Code: CodeBadResponse, Detail: "account list"}
	}
	id, priority := cursorOf(wrapped.NextID), cursorOf(wrapped.NextPriority)
	if id == "" {
		return wrapped.Accounts, "", nil
	}
	q := url.Values{"after_id": {id}}
	if priority != "" {
		q.Set("after_priority", priority)
	}
	return wrapped.Accounts, q.Encode(), nil
}

// cursorOf is a page cursor as the query carries it: a string as it is, a number as written ("" when absent or null).
func cursorOf(raw json.RawMessage) string {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || string(t) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(t, &s) == nil {
		return clip(s, 256)
	}
	var n json.Number
	if json.Unmarshal(t, &n) == nil {
		return n.String()
	}
	return ""
}

// reasonPattern is what of an account's last error is passed on: its head, a short lowercase token. The rest can be
// an upstream's free text (an address, a message naming the account) and is dropped.
var reasonPattern = lazyre.New(`^[a-z_]{1,32}$`)

func reasonOf(lastError string) string {
	head, _, _ := strings.Cut(strings.TrimSpace(lastError), ":")
	if head = strings.TrimSpace(head); reasonPattern.MatchString(head) {
		return head
	}
	return ""
}

// inventoryAccount is one account of the list as usage.gateway_accounts gives it: the usage call's reading when there
// is one (read), else the compact list's summary of its windows, marked stale (a disabled account, one past
// AccountsMost, one the gateway did not answer for).
func inventoryAccount(a relayAccount, e relayEntry, read bool) proto.GatewayAccount {
	provider := clip(strings.ToLower(strings.TrimSpace(a.Provider)), 32)
	out := proto.GatewayAccount{
		AccountID: clip(a.ID, 128), Name: clip(strings.TrimSpace(a.Name), 80), Provider: provider,
		Status: clip(strings.ToLower(strings.TrimSpace(a.Status)), 32), Schedulable: a.Schedulable == nil || *a.Schedulable,
		Reason: reasonOf(a.LastError), Windows: []proto.GatewayWindow{},
	}
	if t, err := time.Parse(time.RFC3339, strings.TrimSpace(a.CooldownUntil)); err == nil {
		t = t.UTC()
		out.CooldownUntil = &t
	}
	out.ModelAvailability = modelAvailabilityOf(a.ModelAvailability)
	var newest time.Time
	if read {
		out.Plan, out.PlanRaw, out.PlanDisplayName = clip(strings.TrimSpace(e.Plan), 40), clip(strings.TrimSpace(e.PlanRaw), 40), clip(strings.TrimSpace(e.PlanDisplayName), 40)
		out.Cached, out.Stale = e.Cached, e.Stale || e.Error != ""
		for _, w := range e.Windows {
			if len(out.Windows) >= WindowsMost {
				break
			}
			kind := clip(strings.TrimSpace(w.Kind), 64)
			if kind == "" {
				continue
			}
			out.Windows = append(out.Windows, proto.GatewayWindow{Kind: kind, Scope: clip(strings.TrimSpace(w.Scope), 16),
				ScopedModel: clip(strings.TrimSpace(w.ScopedModel), 80), UsedRatio: finite(w.UsedRatio), Limit: finite(w.Limit),
				Remaining: finite(w.Remaining), ResetsAt: utc(w.ResetsAt)})
			if w.CheckedAt.After(newest) {
				newest = w.CheckedAt
			}
		}
		if e.CheckedAt != nil && e.CheckedAt.After(newest) {
			newest = *e.CheckedAt
		}
	}
	if !read || len(e.Windows) == 0 {
		rawProvider := strings.ToLower(strings.TrimSpace(a.Provider))
		summary := false
		for _, w := range a.QuotaSummary {
			if len(out.Windows) >= WindowsMost {
				break
			}
			kind := clip(strings.TrimSpace(w.Kind), 64)
			if kind == "" {
				continue
			}
			model := clip(strings.TrimSpace(w.ScopedModel), 80)
			scope := summaryWindowScope(w.Kind, model, rawProvider)
			out.Windows = append(out.Windows, proto.GatewayWindow{Kind: kind, Scope: scope, ScopedModel: model,
				UsedRatio: finite(w.UsedRatio), ResetsAt: utc(w.ResetsAt)})
			summary = true
		}
		if summary || !read {
			out.Stale = true
		}
	}
	if !newest.IsZero() {
		t := newest.UTC()
		out.CheckedAt = &t
	}
	return out
}

// modelAvailabilityOf keeps the optional per-model answer in the shape the scheduler and extensions read. An empty
// or oversized raw list means "not reported", never "the account supports no models".
func modelAvailabilityOf(in []relayModelAvailability) []proto.GatewayModelAvailability {
	if len(in) == 0 || len(in) > ModelAvailabilityMost {
		return nil
	}
	out := make([]proto.GatewayModelAvailability, 0, len(in))
	for _, m := range in {
		model := clip(strings.TrimSpace(m.Model.text), 128)
		if model == "" {
			continue
		}
		out = append(out, proto.GatewayModelAvailability{
			Model:         model,
			Selectable:    proto.GatewayModelSelectable(modelSelectableOf(m.Selectable)),
			State:         proto.GatewayModelState(modelStateOf(m.State)),
			Capability:    proto.GatewayModelCapability(modelCapabilityOf(m.Capability)),
			Reason:        reasonOf(m.Reason.text),
			CooldownUntil: relayModelTime(m.CooldownUntil),
			AvailableAt:   relayModelTime(m.AvailableAt),
			CheckedAt:     relayModelTime(m.CheckedAt),
			Stale:         strings.EqualFold(strings.TrimSpace(m.Stale.text), "true"),
			PublicModels:  publicModelNamesOf(m.PublicModels),
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func modelSelectableOf(v relayText) string {
	switch strings.ToLower(strings.TrimSpace(v.text)) {
	case "":
		return ""
	case "yes", "true":
		return "yes"
	case "no", "false":
		return "no"
	case "unknown":
		return "unknown"
	default:
		return "unknown"
	}
}

func modelStateOf(v relayText) string {
	switch s := strings.ToLower(strings.TrimSpace(v.text)); s {
	case "":
		return ""
	case "available", "cooldown", "exhausted", "restricted", "unsupported", "unavailable", "unknown":
		return s
	default:
		return "unknown"
	}
}

func modelCapabilityOf(v relayText) string {
	switch s := strings.ToLower(strings.TrimSpace(v.text)); s {
	case "":
		return ""
	case "supported", "unsupported", "unknown":
		return s
	default:
		return "unknown"
	}
}

func relayModelTime(v relayText) time.Time {
	s := strings.TrimSpace(v.text)
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

func publicModelNamesOf(in []relayText) []string {
	var out []string
	for _, v := range in {
		model := clip(strings.TrimSpace(v.text), 128)
		if model == "" {
			continue
		}
		duplicate := false
		for _, kept := range out {
			if strings.EqualFold(kept, model) {
				duplicate = true
				break
			}
		}
		if !duplicate {
			out = append(out, model)
		}
	}
	return out
}

// finite is v when it is a number JSON can carry (nil for none, NaN or an infinity).
func finite(v *float64) *float64 {
	if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) {
		return nil
	}
	f := *v
	return &f
}

func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// mapRelay turns one account's stored quota into a usage account; ok is false when there is nothing to draw (the
// provider publishes no usage, or no window has a length and a number). windows counts the windows kept.
func mapRelay(a relayAccount, e relayEntry, now time.Time) (acct proto.UsageAccount, windows int, ok bool) {
	if e.Unsupported {
		return acct, 0, false
	}
	var list []proto.UsageWindow
	checkedAt := map[int]time.Time{}
	var newest time.Time
	for _, w := range e.Windows {
		if len(list) >= WindowsMost {
			break
		}
		minutes, rest, isWindow := splitKind(w.Kind)
		if !isWindow {
			continue
		}
		var used float64
		switch {
		case w.UsedRatio != nil:
			p, good := percent(*w.UsedRatio)
			if !good {
				continue
			}
			used = p
		case w.Limit != nil && w.Remaining != nil && *w.Limit > 0:
			p, good := percent(1 - *w.Remaining / *w.Limit)
			if !good {
				continue
			}
			used = p
		default:
			continue
		}
		model := strings.TrimSpace(w.ScopedModel)
		if model == "" && w.Scope == "model" {
			model = rest
		}
		model = clip(model, 40) // the same bound the generic source puts on a model
		out := proto.UsageWindow{Label: proto.WindowLabel(minutes), WindowMinutes: minutes, UsedPercent: used, ResetsAt: utc(w.ResetsAt), Model: model}
		list = addWindow(list, checkedAt, out, w.CheckedAt)
		if w.CheckedAt.After(newest) {
			newest = w.CheckedAt
		}
	}
	if len(list) == 0 {
		return acct, 0, false
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].WindowMinutes != list[j].WindowMinutes {
			return list[i].WindowMinutes < list[j].WindowMinutes
		}
		return list[i].Model < list[j].Model
	})
	sampled := newest
	if e.CheckedAt != nil && e.CheckedAt.After(sampled) {
		sampled = *e.CheckedAt
	}
	if sampled.IsZero() {
		sampled = now
	}
	provider := clip(strings.ToLower(strings.TrimSpace(a.Provider)), 32)
	name := clip(strings.TrimSpace(a.Name), 80)
	if name == "" {
		name = provider
	}
	plan := clip(firstNonEmpty(e.PlanDisplayName, e.Plan, e.PlanRaw), 40)
	acct = proto.UsageAccount{
		Provider: provider, Name: name, Plan: plan, Windows: list, SampledAt: notAfter(sampled.UTC(), now),
		Stale: e.Stale || e.Error != "", Ref: clip(a.ID, 128),
	}
	if e.Error != "" { // the gateway could not read the numbers just now and kept the stored ones; its text stays there
		acct.Problem = "error"
	}
	return acct, len(list), true
}

func firstNonEmpty(list ...string) string {
	for _, s := range list {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return ""
}

// clip cuts s to at most n runes (a name from outside should not be able to fill the sidebar).
var clip = textfmt.Cut
