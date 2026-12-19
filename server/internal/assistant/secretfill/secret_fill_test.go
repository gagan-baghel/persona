package secretfill

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/placement"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
)

// fakeNodes is what each computer's node announced: machine -> capability.
type fakeNodes map[string]map[string]bool

func (n fakeNodes) NodeAnnounced(id, capability string) bool { return n[id][capability] }

// fakeSecrets is the provider extensions: the items they provide, the items Always rules cover (keyed item, site and
// machine), and the rules a fill keeps, with whether the context they were kept with had ended.
type fakeSecrets struct {
	mu        sync.Mutex
	providers map[string]extension.SecretProvider
	covered   map[[3]string]bool
	asked     [][3]string
	added     [][]extmgr.HandoffRule
	addedCtx  []error
	addErr    error
}

func (f *fakeSecrets) SecretProviderOf(reference string) (extension.SecretProvider, bool) {
	p, ok := f.providers[reference]
	return p, ok
}

func (f *fakeSecrets) FillRuleCovers(_ context.Context, item, site, machine string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, [3]string{item, site, machine})
	return f.covered[[3]string{item, site, machine}]
}

func (f *fakeSecrets) AddHandoffRules(ctx context.Context, rules []extmgr.HandoffRule) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.added = append(f.added, rules)
	f.addedCtx = append(f.addedCtx, ctx.Err())
	return f.addErr
}

// fakeHost is the fill's Host over platformtest's base. It answers the card with answer (or askErr), running onAsk
// first, and the claim with claim; calls are the Host calls a fill made, in order.
type fakeHost struct {
	*platformtest.FakeBase
	nodes     Nodes
	known     map[string]bool
	secrets   Secrets
	userTurn  bool
	answer    proto.Resolution
	askErr    error
	onAsk     func()
	claim     fakeClaim
	ownerWait time.Duration
	cardWait  time.Duration

	calls  []string
	asked  []proto.Interaction
	waited []time.Duration
}

type fakeClaim struct {
	device       string
	always, okay bool
}

func (h *fakeHost) PhysicalNodes() Nodes { return h.nodes }

func (h *fakeHost) KnowsMachine(machine string) bool { return h.known[machine] }

func (h *fakeHost) FillSecrets() Secrets { return h.secrets }

func (h *fakeHost) HandoffUserTurn(_ context.Context, machine, self string) bool {
	h.calls = append(h.calls, "turn "+machine+"/"+self)
	return h.userTurn
}

func (h *fakeHost) AskSecretForm(_ context.Context, ix proto.Interaction) (proto.Resolution, error) {
	h.calls = append(h.calls, "ask "+ix.ID)
	h.asked = append(h.asked, ix)
	if h.onAsk != nil {
		h.onAsk()
	}
	return h.answer, h.askErr
}

func (h *fakeHost) TakeHandoffClaim(id string) (string, bool, bool) {
	h.calls = append(h.calls, "claim "+id)
	return h.claim.device, h.claim.always, h.claim.okay
}

func (h *fakeHost) TakeHandoffPush(id string) func(time.Duration) string {
	h.calls = append(h.calls, "push "+id)
	return func(waited time.Duration) string {
		h.waited = append(h.waited, waited)
		return "The hand-off card expired unanswered after 10 minutes. The hand-off card stayed pending."
	}
}

func (h *fakeHost) OwnerCardMaxWait() time.Duration { return h.ownerWait }

func (h *fakeHost) HandoffCardWait() time.Duration { return h.cardWait }

var _ Host = (*fakeHost)(nil)

const (
	testSite = "https://login.example.com"
	testItem = "op://Personal/Example Login"
)

// newFakeHost is a manager on a hub that vouches for approvals, connecting box (Box, reachable), whose resident node
// announced the browser fill, with one provider for testItem.
func newFakeHost(t *testing.T) *fakeHost {
	t.Helper()
	base := platformtest.NewBase(t)
	base.SetHello(assistantwire.Hello{SecretHandoffGate: true})
	base.SetDevices(assistantwire.Device{ID: "box", Name: "Box", Online: true, Reachable: true})
	return &fakeHost{
		FakeBase:  base,
		nodes:     fakeNodes{"box": {nodeproto.BrowserSecretFill: true, nodeproto.NodeResume: true}},
		known:     map[string]bool{"box": true},
		secrets:   &fakeSecrets{providers: map[string]extension.SecretProvider{testItem: {Extension: "example-vault", Name: "Example Vault"}}},
		ownerWait: 24 * time.Hour,
		cardWait:  10 * time.Minute,
	}
}

func testCard() proto.SecretHandoffInput {
	return proto.SecretHandoffInput{Agent: "Browser", MachineName: "Box", Cwd: testSite,
		Variables: []proto.SecretHandoffVariable{{Name: "username", Provider: "example-vault"}, {Name: "password", Provider: "example-vault"}}}
}

func TestReadyNeedsTheGateTheComputerAndItsNode(t *testing.T) {
	const (
		offline = "Box is not connected right now, so no secret can be filled there: try again once it is back online"
		pending = "Box has a resident node (Persona Link's) the hub's connection has not reached yet, so no secret can be " +
			"filled there now. Nothing needs installing: the connection moves to it by itself once it runs and nothing " +
			"there is busy (on a Mac it runs once someone has signed in to the desktop since the Mac started). Try again in a minute"
		stdio = "Box has no resident node, so no secret can be filled there: the hub starts its node over ssh for each " +
			"connection, and only a resident node (Persona Link's) keeps the values hidden after the call. To fix it, install " +
			"Persona Link on Box (on a Mac the hub reaches over ssh, its resident node is enough: scripts/deploy/node-launchd.sh " +
			"install, run on that Mac), then reconnect it on the Machines page"
		older    = "Box runs a Persona Link older than this, so no secret can be filled there: update Persona on it (the Machines page offers the update), then try again"
		notOurs  = "box is not connected by this manager: secrets are filled only on its own computers"
		oldHub   = "the hub is older than secret hand-offs (it does not check who approves them): update the hub first"
		unlisted = "box is not connected right now, so no secret can be filled there: try again once it is back online"
	)
	for _, c := range []struct {
		name string
		set  func(h *fakeHost)
		want string
	}{
		{"ready", func(*fakeHost) {}, ""},
		{"an older hub", func(h *fakeHost) { h.SetHello(assistantwire.Hello{}) }, oldHub},
		{"not this manager's", func(h *fakeHost) { h.known = nil }, notOurs},
		{"devices that cannot say", func(h *fakeHost) { h.nodes = nil }, notOurs},
		{"a node from before", func(h *fakeHost) { h.nodes = fakeNodes{"box": {nodeproto.NodeResume: true}} }, older},
		{"no resident node", func(h *fakeHost) { h.nodes = fakeNodes{} }, stdio},
		{"a resident node not reached yet", func(h *fakeHost) { h.nodes = fakeNodes{"box": {nodeproto.ResidentPending: true}} }, pending},
		{"offline", func(h *fakeHost) {
			h.nodes = fakeNodes{}
			h.SetDevices(assistantwire.Device{ID: "box", Name: "Box", Online: true})
		}, offline},
		{"not listed", func(h *fakeHost) {
			h.nodes = fakeNodes{"box": {nodeproto.ResidentPending: true}}
			h.SetDevices()
		}, unlisted},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newFakeHost(t)
			c.set(h)
			err := New(h).Ready(context.Background(), "box")
			if got := errText(err); got != c.want {
				t.Fatalf("Ready = %q\nwant    %q", got, c.want)
			}
		})
	}
}

func TestNodeMissingSaysWhatIsNotDone(t *testing.T) {
	h := newFakeHost(t)
	nodes := fakeNodes{"box": {nodeproto.NodeResume: true}}
	err := New(h).NodeMissing(context.Background(), "box", nodes, "handed to an Agent")
	want := "Box runs a Persona Link older than this, so no secret can be handed to an Agent there: update Persona on it " +
		"(the Machines page offers the update), then try again"
	if errText(err) != want {
		t.Fatalf("NodeMissing = %v", err)
	}
	// The nodes it is handed are the ones it asks, not the Host's.
	h.nodes = nil
	if err := New(h).NodeMissing(context.Background(), "box", fakeNodes{"box": {nodeproto.ResidentPending: true}}, "filled"); !strings.Contains(errText(err), "has not reached yet") {
		t.Fatalf("NodeMissing with the nodes handed in = %v", err)
	}
}

func TestFactSaysWhyAComputerCannotTakeAFill(t *testing.T) {
	reachable := assistantwire.Device{ID: "box", Name: "Box", Online: true, Reachable: true}
	for _, c := range []struct {
		name string
		set  func(h *fakeHost)
		d    assistantwire.Device
		want placement.MachineFact
	}{
		{"ready", func(*fakeHost) {}, reachable, placement.KnownFact(true)},
		{"offline", func(h *fakeHost) { h.nodes, h.known = nil, nil }, assistantwire.Device{ID: "box", Online: true}, placement.UnknownFact("connection_not_available")},
		{"devices that cannot say", func(h *fakeHost) { h.nodes = nil }, reachable, placement.ExplainedFact(false, "not_connected_by_this_manager")},
		{"not this manager's", func(h *fakeHost) { h.known = nil }, reachable, placement.ExplainedFact(false, "not_connected_by_this_manager")},
		{"a resident node not reached yet", func(h *fakeHost) { h.nodes = fakeNodes{"box": {nodeproto.ResidentPending: true}} }, reachable, placement.ExplainedFact(false, "resident_node_not_reached_yet")},
		{"no resident node", func(h *fakeHost) { h.nodes = fakeNodes{} }, reachable, placement.ExplainedFact(false, "no_resident_node_install_persona_link")},
		{"a node from before", func(h *fakeHost) { h.nodes = fakeNodes{"box": {nodeproto.NodeResume: true}} }, reachable, placement.ExplainedFact(false, "persona_link_older_than_secret_fill")},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newFakeHost(t)
			c.set(h)
			if got := New(h).Fact(c.d); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("Fact = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestApproveNeedsProvidersItemsAndVariables(t *testing.T) {
	for _, c := range []struct {
		name  string
		set   func(h *fakeHost)
		items []string
		card  func() proto.SecretHandoffInput
	}{
		{"no providers", func(h *fakeHost) { h.secrets = nil }, []string{testItem}, testCard},
		{"no items", func(*fakeHost) {}, nil, testCard},
		{"no variables", func(*fakeHost) {}, []string{testItem}, func() proto.SecretHandoffInput { return proto.SecretHandoffInput{MachineName: "Box"} }},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newFakeHost(t)
			c.set(h)
			by, answer, err := New(h).Approve(context.Background(), "server", "s1", "box", testSite, c.items, c.card())
			if by != "" || answer != "" || errText(err) != "this manager has no secret providers" || len(h.calls) != 0 {
				t.Fatalf("Approve = %q, %q, %v; calls %q", by, answer, err, h.calls)
			}
		})
	}
}

func TestApproveByAlwaysRulesOnlyInATurnTheUserSent(t *testing.T) {
	const other = "op://Personal/Other Login"
	t.Run("every item covered", func(t *testing.T) {
		h := newFakeHost(t)
		h.userTurn = true
		fs := h.secrets.(*fakeSecrets)
		fs.covered = map[[3]string]bool{{testItem, testSite, "box"}: true, {other, testSite, "box"}: true}
		by, answer, err := New(h).Approve(context.Background(), "server", "s1", "box", testSite, []string{testItem, other}, testCard())
		if by != "rule" || answer != "" || err != nil {
			t.Fatalf("Approve = %q, %q, %v", by, answer, err)
		}
		if !slices.Equal(h.calls, []string{"turn server/s1"}) || !reflect.DeepEqual(fs.asked, [][3]string{{testItem, testSite, "box"}, {other, testSite, "box"}}) {
			t.Fatalf("calls %q, rules asked %q", h.calls, fs.asked)
		}
	})
	t.Run("one item not covered", func(t *testing.T) {
		h := newFakeHost(t)
		h.userTurn = true
		fs := h.secrets.(*fakeSecrets)
		fs.covered = map[[3]string]bool{{testItem, testSite, "box"}: true}
		New(h).Approve(context.Background(), "server", "s1", "box", testSite, []string{testItem, other}, testCard())
		if len(h.asked) != 1 {
			t.Fatalf("a fill one rule does not cover asked %d cards", len(h.asked))
		}
	})
	t.Run("a turn the user did not send", func(t *testing.T) {
		h := newFakeHost(t)
		fs := h.secrets.(*fakeSecrets)
		fs.covered = map[[3]string]bool{{testItem, testSite, "box"}: true}
		New(h).Approve(context.Background(), "server", "s1", "box", testSite, []string{testItem}, testCard())
		if len(h.asked) != 1 || len(fs.asked) != 0 {
			t.Fatalf("outside a user's turn: %d cards, rules asked %q", len(h.asked), fs.asked)
		}
	})
}

func TestApproveAsksOnTheFillCard(t *testing.T) {
	card := testCard()
	raw, _ := json.Marshal(card)
	for _, c := range []struct {
		name, lang, site                 string
		card                             proto.SecretHandoffInput
		title, summary, always           string
		wantTitle, wantSummary, wantAlso string
	}{
		{"a page, in English", "en", testSite, card, "assistant-secret_fill.title", "assistant-secret_fill.summary", "assistant-secret_fill.always",
			"Fill secrets into a website", "The browser on Box fills 2 secrets into login.example.com. Approve on iPhone or the web.",
			"skips this card for these items on login.example.com on Box, in conversations you start yourself"},
		{"an app, in Japanese", "ja", "app://com.example.signin", proto.SecretHandoffInput{Agent: "Example Sign In", MachineName: "Box",
			App: "Example Sign In", AppID: "com.example.SignIn", Variables: card.Variables},
			"assistant-secret_fill.title_app", "assistant-secret_fill.summary_app", "assistant-secret_fill.always_app", "", "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newFakeHost(t)
			h.SetHello(assistantwire.Hello{SecretHandoffGate: true, Locale: c.lang})
			h.ownerWait, h.cardWait = 3*time.Hour, 90*time.Second+time.Millisecond
			h.answer = proto.Resolution{Allow: new(bool)}
			before := time.Now().UTC()
			New(h).Approve(context.Background(), "server", "s1", "box", c.site, []string{testItem}, c.card)
			if len(h.asked) != 1 {
				t.Fatalf("%d cards", len(h.asked))
			}
			got := h.asked[0]
			if !regexp.MustCompile(`^ix_[0-9a-f]{12}$`).MatchString(got.ID) || got.CreatedAt.Before(before) || got.CreatedAt.Location() != time.UTC ||
				!got.ExpiresAt.Equal(got.CreatedAt.Add(3*time.Hour)) {
				t.Fatalf("id %q, created %v, expires %v", got.ID, got.CreatedAt, got.ExpiresAt)
			}
			l := i18n.Lang(c.lang).Or(i18n.Default)
			words := i18n.Args{"count": 2, "site": strings.TrimPrefix(c.site, "https://"), "app": c.card.App, "machine": "Box"}
			input, _ := json.Marshal(c.card)
			want := proto.Interaction{ID: got.ID, MachineID: "server", SessionID: "s1", SessionTitle: "Persona", Kind: proto.IxPermission,
				ToolName: proto.SecretHandoffTool, ToolInput: input, ToolTitle: i18n.T(l, c.title), Summary: i18n.T(l, c.summary, words),
				AlwaysLabel: i18n.T(l, c.always, words), CreatedAt: got.CreatedAt, ExpiresAt: got.ExpiresAt, SeenTTLSeconds: 91}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("card\n%+v\nwant\n%+v", got, want)
			}
			if c.wantTitle != "" && (got.ToolTitle != c.wantTitle || got.Summary != c.wantSummary || got.AlwaysLabel != c.wantAlso) {
				t.Fatalf("texts %q / %q / %q", got.ToolTitle, got.Summary, got.AlwaysLabel)
			}
			if c.lang == "ja" && got.ToolTitle == i18n.T(i18n.Default, c.title) {
				t.Fatalf("the card is not in the user's language: %q", got.ToolTitle)
			}
			if strings.Contains(string(got.ToolInput), "op://") || c.lang == "en" && string(got.ToolInput) != string(raw) {
				t.Fatalf("the card's input is not the card: %s", got.ToolInput)
			}
		})
	}
}

func TestApproveByAVouchedDevice(t *testing.T) {
	const unknownItem = "zz://Nobody/Item"
	t.Run("with Always", func(t *testing.T) {
		h := newFakeHost(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		h.onAsk = cancel // the caller is gone by the time the rules are kept: they are kept anyway
		h.answer, h.claim = proto.Resolution{Allow: ptr(true), Always: true}, fakeClaim{"phone-1", true, true}
		by, answer, err := New(h).Approve(ctx, "server", "s1", "box", testSite, []string{testItem, unknownItem}, testCard())
		if by != "device:phone-1" || answer != "" || err != nil {
			t.Fatalf("Approve = %q, %q, %v", by, answer, err)
		}
		id := h.asked[0].ID
		if !slices.Equal(h.calls, []string{"turn server/s1", "ask " + id, "claim " + id, "push " + id}) {
			t.Fatalf("calls %q", h.calls)
		}
		fs := h.secrets.(*fakeSecrets)
		want := [][]extmgr.HandoffRule{extmgr.FillRules([]string{testItem}, testSite, "box", "example-vault", "device:phone-1", h.asked[0].CreatedAt)}
		if !reflect.DeepEqual(fs.added, want) || !reflect.DeepEqual(fs.addedCtx, []error{nil}) {
			t.Fatalf("rules kept %+v (context %v), want %+v", fs.added, fs.addedCtx, want)
		}
		if len(h.Logs()) != 0 {
			t.Fatalf("logged %q", h.Logs())
		}
	})
	t.Run("the claim without Always", func(t *testing.T) {
		h := newFakeHost(t)
		// The claim is what counts: an Always on the answer the card's ask returned keeps no rule.
		h.answer, h.claim = proto.Resolution{Allow: ptr(true), Always: true}, fakeClaim{"phone-1", false, true}
		by, _, _ := New(h).Approve(context.Background(), "server", "s1", "box", testSite, []string{testItem}, testCard())
		if by != "device:phone-1" || len(h.secrets.(*fakeSecrets).added) != 0 {
			t.Fatalf("Approve = %q, rules %+v", by, h.secrets.(*fakeSecrets).added)
		}
	})
	t.Run("rules that cannot be kept", func(t *testing.T) {
		h := newFakeHost(t)
		h.secrets.(*fakeSecrets).addErr = errors.New("disk full")
		h.claim = fakeClaim{"phone-1", true, true}
		by, answer, err := New(h).Approve(context.Background(), "server", "s1", "box", testSite, []string{testItem}, testCard())
		want := []string{"assistant: fill card " + h.asked[0].ID + ": its Always was not kept: disk full"}
		if by != "device:phone-1" || answer != "" || err != nil || !slices.Equal(h.Logs(), want) {
			t.Fatalf("Approve = %q, %q, %v; logged %q", by, answer, err, h.Logs())
		}
	})
}

func TestApproveRefusesWhatNoVouchedDeviceApproved(t *testing.T) {
	const (
		expired  = "The fill card expired unanswered after 10 minutes. The hand-off card stayed pending. Nothing was filled."
		elsewise = "The fill was not approved on iPhone or the web. Nothing was filled."
		declined = "The user declined filling these secrets. Do not retry unless they ask. Nothing was filled."
	)
	for _, c := range []struct {
		name      string
		answer    proto.Resolution
		ownerWait time.Duration
		want      string
	}{
		{"expired", proto.Resolution{Dismiss: true, Reason: proto.DismissedExpired}, time.Hour, expired},
		{"dismissed at its deadline", proto.Resolution{Dismiss: true, Reason: proto.DismissedWithdrawn}, 0, expired},
		{"dismissed in its last second", proto.Resolution{Dismiss: true, Reason: proto.DismissedWithdrawn}, 500 * time.Millisecond, expired},
		{"withdrawn before its deadline", proto.Resolution{Dismiss: true, Reason: proto.DismissedWithdrawn}, time.Hour, declined},
		{"approved, not through the hub", proto.Resolution{Allow: ptr(true), Always: true}, time.Hour, elsewise},
		{"declined", proto.Resolution{Allow: ptr(false)}, time.Hour, declined},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newFakeHost(t)
			h.answer, h.ownerWait = c.answer, c.ownerWait
			by, answer, err := New(h).Approve(context.Background(), "server", "s1", "box", testSite, []string{testItem}, testCard())
			if by != "" || answer != c.want || err != nil {
				t.Fatalf("Approve = %q, %q, %v\nwant answer %q", by, answer, err, c.want)
			}
			if len(h.secrets.(*fakeSecrets).added) != 0 {
				t.Fatalf("rules kept: %+v", h.secrets.(*fakeSecrets).added)
			}
			if c.want == expired && (len(h.waited) != 1 || h.waited[0] < 0 || h.waited[0] > time.Minute) {
				t.Fatalf("waited %v", h.waited)
			}
			if c.want != expired && len(h.waited) != 0 {
				t.Fatalf("the expired words were read: %v", h.waited)
			}
		})
	}
}

func TestApproveTakesTheClaimAndThePushWhenTheAskFails(t *testing.T) {
	h := newFakeHost(t)
	h.askErr = errors.New("the hub is gone")
	h.claim = fakeClaim{"phone-1", true, true}
	by, answer, err := New(h).Approve(context.Background(), "server", "s1", "box", testSite, []string{testItem}, testCard())
	if by != "" || answer != "" || errText(err) != "the hub is gone" {
		t.Fatalf("Approve = %q, %q, %v", by, answer, err)
	}
	id := h.asked[0].ID
	if !slices.Equal(h.calls, []string{"turn server/s1", "ask " + id, "claim " + id, "push " + id}) || len(h.secrets.(*fakeSecrets).added) != 0 {
		t.Fatalf("calls %q, rules %+v", h.calls, h.secrets.(*fakeSecrets).added)
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func ptr[T any](v T) *T { return &v }
