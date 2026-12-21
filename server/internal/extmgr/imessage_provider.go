package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connector/proc"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/imessagewire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// approvedIMessageProvider says rec is the official Messages package: the row of id imessage installed on this
// machine from the official market, verified with the official signing key or a retired one (officialPackage). A
// local upload, a private market's package, an upload or a remote plugin of the same id is never the approved
// provider, even when it carries the id and a node program.
func approvedIMessageProvider(rec extension.Record, specOf func(string) (string, bool)) bool {
	return rec.ID == imessagewire.ID && officialPackage(rec, specOf)
}

// The same source and read-only contract govern registration, the Mac
// program, host RPCs, and direct Inbox admission, including on trimmed builds.
func (h *Manager) approvedIMessageReader(rec extension.Record, m *extension.Manifest) bool {
	return m != nil && approvedIMessageProvider(rec, h.marketSpec) && builtinHandoffShape(imessagewire.ID, m)
}

// Only the compiled registration or a verified market successor owns this slot.
func (h *Manager) trustedIMessageReader(row *extension.Extension) bool {
	return row != nil && row.Record.ID == imessagewire.ID && (row.Record.Source == extension.SourceBuiltin && len(row.Manifest.Connectors()) != 0 ||
		h.approvedIMessageReader(row.Record, row.Manifest))
}

// imessageAIKey is the settings key of "Hand to Persona": absent means on.
const imessageAIKey = "imessage.ai"

func (h *Manager) configureIMessageReader(reader *providerReader) {
	h.rememberIMessageMac(reader.Machine())
	on, err := h.imessageAI(context.Background())
	if err != nil {
		on = false
		h.imessageAIPending.Store(true)
	}
	h.imessageArchive.init(on, h.store)
	reader.SetAI(on)
}

// Visibility can suspend sharing without changing the saved choice.
// Deletion requires the owner to have switched sharing off explicitly.
func (h *Manager) imessageAI(ctx context.Context) (bool, error) {
	if h.inboxVisibilityBlocksSource(imessagewire.ID) {
		return false, nil
	}
	return h.savedIMessageAI(ctx)
}

func (h *Manager) savedIMessageAI(ctx context.Context) (bool, error) {
	if h.store == nil {
		return true, nil
	}
	var on bool
	ok, err := h.store.Setting(ctx, imessageAIKey, &on)
	if err != nil {
		return false, err
	}
	return !ok || on, nil
}

// Background retries must not wait indefinitely behind a settings write.
func (h *Manager) reconcileIMessageAI(ctx context.Context) {
	if !h.imessageAIPending.Load() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	h.imessageStatusReader(ctx)
}

// Retry an uncertain choice against the same reader the status page will use.
func (h *Manager) imessageStatusReader(ctx context.Context) *providerReader {
	if err := h.imessageSettingsMu.lock(ctx); err != nil {
		return nil
	}
	defer h.imessageSettingsMu.unlock()
	reader := h.imessageSurfaceLocked()
	if reader != nil && h.imessageAIPending.Load() {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if on, err := h.imessageAI(ctx); err == nil {
			_ = h.applySavedIMessageAI(ctx, reader, on)
		}
	}
	return reader
}

// Callers hold imessageSettingsMu. Open the archive before sharing and
// close sharing before draining it. Clear a pending retry only on success.
func (h *Manager) applySavedIMessageAI(ctx context.Context, reader *providerReader, on bool) error {
	if on {
		if err := h.imessageArchive.enable(ctx); err != nil {
			return err
		}
		h.setIMessageAI(ctx, reader, true)
	} else {
		h.setIMessageAI(ctx, reader, false)
		if err := h.imessageArchive.disable(ctx); err != nil {
			return err
		}
	}
	h.imessageAIPending.Store(false)
	if on {
		h.kbKick(imessagewire.ID, connector.ScopeChats)
		h.kickInbox()
	}
	return nil
}

func (p *providerReader) matches(machine string, revision time.Time) bool {
	return p != nil && p.machineID == machine && p.revision.Equal(revision)
}

func (h *Manager) applyIMessageProvider(machine string, revision time.Time) {
	reader := h.imessageProvider.Load()
	if reader.matches(machine, revision) {
		h.configureIMessageReader(reader)
		return
	}
	h.imessageArchive.revoke()
	if machine == "" {
		h.replaceIMessageProviderLocked(nil)
		return
	}
	reader = newProviderReader(h, machine, h.machineName(machine))
	reader.revision = revision
	h.configureIMessageReader(reader)
	h.replaceIMessageProviderLocked(reader)
}

func (h *Manager) stopIMessageProviderForShutdown() {
	if err := h.imessageSettingsMu.lock(context.Background()); err != nil {
		return
	}
	defer h.imessageSettingsMu.unlock()
	h.imessageArchive.revoke()
	h.replaceIMessageProviderLocked(nil)
}

// The owner view checks status independently of the connector's sharing switch.
func (h *Manager) imessageProviderMachineOnline(machine string) {
	if err := h.imessageSettingsMu.lock(context.Background()); err != nil {
		return
	}
	defer h.imessageSettingsMu.unlock()
	if p := h.imessageProvider.Load(); p != nil && p.Machine() == machine {
		h.imessageArchive.rotate()
		p.MachineOnline(machine)
	}
}

// replaceIMessageProviderLocked swaps the bridge. Callers hold imessageSettingsMu (applyIMessage / the shutdown and
// machine-online paths); the pointer itself is atomic so lock-free readers never see a torn or half-replaced value.
// The old reader's status loop is stopped so a replaced or removed provider never keeps polling the Mac.
func (h *Manager) replaceIMessageProviderLocked(next *providerReader) {
	if old := h.imessageProvider.Swap(next); old != nil {
		old.stop()
		<-old.done
	}
}

// Both the built-in and its official successor use the same package hold.
const (
	imessageRegimeNone = iota // no connector registered under the id
	imessageRegimePackage
	imessageRegimeOther
	imessageRegimeOutgoing // a proc.Conn whose owner is no longer the current row (a rollback/restart swap in flight)
)

// imessageSwitchRecord is the single derived view of the Messages switch state. It is written only under
// connectorChange(imessage).mu and read lock-free by the content gate, the owner switch and the list presentation.
type imessageSwitchRecord struct {
	regime    int
	known     bool // the stored generic choice G was read and preferences are not unread
	generic   bool // G: the owner's Settings › Connectors choice
	unread    bool // the generic settings record could not be read
	ready     bool // the provider bridge is published (package regime); a non-nil bridge implies the archive fence is initialized
	effective bool // E: the value derived for connector.Registry's switch of id imessage
	hostOff   bool // Registry.off["imessage"] was last written by the package/outgoing derivation and may differ from G
	// visibilityCapable is the live imessage connector's manifest declaring connector.CapInboxVisibility, the
	// positive provider-side term of V. It is sampled from the connector reference during derivation under
	// connectorChange(imessage).mu and published atomically so the lock-free readers can combine it with a live
	// config read in imessageVisibilityBlockedLockFree without calling connector.Registry.Get/All (which take
	// Registry.mu). The capability changes only at registration/replacement, and every such transition re-derives.
	visibilityCapable bool
	// visibilityBlocked is the authoritative V sample at the last derivation (config predicate plus the
	// Registry-backed capability read, taken under ch.mu in the documented lock order). The derived E uses it; the
	// lock-free gate/predicate use the live config plus visibilityCapable so a config change closes the gate before
	// the next reconcile.
	visibilityBlocked bool
}

func (h *Manager) imessageRegimeOf(c connector.Connector) (int, *providerReader) {
	if c == nil {
		return imessageRegimeNone, nil
	}
	if _, ok := c.(*proc.Conn); !ok {
		return imessageRegimeOther, nil
	}
	owner := h.extensions.ownerOf(c)
	if owner == nil || owner.id != imessagewire.ID {
		return imessageRegimeOutgoing, nil
	}
	reg := h.extensions.reg
	// A failed legacy migration advances the write epoch but leaves the
	// committed revision and the original Mac in service.
	row, epoch := reg.SnapshotExactWithSettingsEpoch(owner.id)
	if row == nil || row.Problem != "" || !owner.matchesSettings(reg, row, epoch) {
		return imessageRegimeOutgoing, nil
	}
	if !h.trustedIMessageReader(row) {
		return imessageRegimeOther, nil
	}
	reader := h.imessageProvider.Load()
	if !reader.matches(h.imessageMachine(row), row.Record.UpdatedAt) {
		return imessageRegimePackage, nil
	}
	return imessageRegimePackage, reader
}

// The owner can still read the selected Mac with sharing off. Settings
// writes and deletion keep imessageSettingsMu until the transition finishes.
func (h *Manager) imessageSurface() *providerReader {
	_ = h.imessageSettingsMu.lock(context.Background())
	defer h.imessageSettingsMu.unlock()
	return h.imessageSurfaceLocked()
}

func (h *Manager) imessageSurfaceLocked() *providerReader {
	_, reader := h.imessageRegimeOf(h.connectorByID(imessagewire.ID))
	return reader
}

func (h *Manager) imessageSharingAllowed(c connector.Connector) bool {
	_, reader := h.imessageRegimeOf(c)
	return reader != nil && reader.AI()
}

// imessageHeldBy reports the sharing hold for one published bridge snapshot: its Hand-to-Persona atomic is
// off, or Inbox visibility blocks the imessage source. It reads only the bridge atomic, the manager config and the
// atomically published switch record (the visibility capability bit); it takes no connector-Registry lock and does
// not call Registry.Get/Enabled/All. The authoritative Registry-backed V is sampled only inside the ch.mu-held
// derivation (publishIMessageSwitchLocked).
func (h *Manager) imessageHeldBy(p *providerReader) bool {
	return p != nil && (!p.AI() || h.imessageVisibilityBlockedLockFree())
}

// imessageHeld reports whether the published Messages provider bridge is held (Hand to Persona off or an Inbox
// visibility block). It is the spec-required lock-free slice predicate (id guard plus one atomic bridge snapshot);
// the registry derivation uses the full equation in publishIMessageSwitchLocked.
func (h *Manager) imessageHeld(id string) bool {
	if id != imessagewire.ID {
		return false
	}
	return h.imessageHeldBy(h.imessageProvider.Load())
}

// Restore and commit already know the generic switch. The hold reconciler
// also needs the regime to decide whether to read the saved preference.
func (h *Manager) imessageSwitchLocked(c connector.Connector, generic, unread bool) bool {
	regime, reader := h.imessageRegimeOf(c)
	return h.publishIMessageSwitchLocked(c, regime, reader, generic, unread)
}

// Derive the effective switch from the same connector and reader under
// connectorChange(imessage).mu. Only registration and unread settings
// use StartOff before the switch is available.
//
//	Package:          E = ¬U ∧ G ∧ B≠nil ∧ B.AI ∧ ¬V   (B≠nil implies the archive fence is initialized, I3)
//	Outgoing:         E = false
//	Other/None:       E = ¬U ∧ G
func (h *Manager) publishIMessageSwitchLocked(c connector.Connector, regime int, reader *providerReader, generic, unread bool) bool {
	rec := imessageSwitchRecord{
		regime:            regime,
		known:             !unread,
		generic:           generic && !unread,
		unread:            unread,
		visibilityCapable: imessageConnectorVisibilityCapable(c),
	}
	switch rec.regime {
	case imessageRegimePackage:
		rec.ready = reader != nil
		rec.hostOff = true
		// Authoritative V sampled under ch.mu; inboxVisibilityBlocksSource takes the connector Registry RLock,
		// which the documented lock order allows after connectorChange(imessage).mu. The lock-free readers instead
		// combine the live config with rec.visibilityCapable (imessageVisibilityBlockedLockFree).
		rec.visibilityBlocked = h.inboxVisibilityBlocksSource(imessagewire.ID)
		rec.effective = rec.generic && rec.ready && reader.AI() && !rec.visibilityBlocked
	case imessageRegimeOutgoing:
		if prev := h.imessageSwitch.Load(); prev != nil {
			rec.known, rec.generic = prev.known, prev.generic
			rec.visibilityCapable = prev.visibilityCapable
		}
		rec.hostOff = true
		rec.effective = false
	default:
		rec.effective = rec.generic
	}
	h.storeIMessageSwitchLocked(rec)
	return rec.effective
}

// imessageConnectorVisibilityCapable reports whether the registered connector c's manifest declares the Inbox
// visibility provider capability (the positive term of V). It reads the connector's stable manifest reference and
// takes no Registry lock. The caller holds connectorChange(imessage).mu and received the live connector.
func imessageConnectorVisibilityCapable(c connector.Connector) bool {
	return c != nil && c.Manifest().Has(connector.CapInboxVisibility)
}

// imessageMarkHostOffLocked records that the id's registry switch is entering the package-derived host-off state
// (addExtensionConnector StartOff's the id before registration). It preserves the last known owner choice so a
// rejected registration or rollback can release exactly G without another store read. Callers hold
// connectorChange(imessage).mu.
func (h *Manager) imessageMarkHostOffLocked() {
	rec := imessageSwitchRecord{}
	if prev := h.imessageSwitch.Load(); prev != nil {
		rec = *prev
	}
	rec.hostOff = true
	rec.effective = false
	h.storeIMessageSwitchLocked(rec)
}

func (h *Manager) storeIMessageSwitchLocked(rec imessageSwitchRecord) {
	h.imessageSwitch.Store(&rec)
	if h.imessageSwitchTrace != nil {
		h.imessageSwitchTrace(rec)
	}
}

// connectorSettingsRead carries a settings read the caller already performed (addExtensionConnector reads once
// before the registry mutation) so the reconciler does not read the store a second time under the lock.
type connectorSettingsRead struct {
	cs  connectorSettings
	err error
}

// applyIMessageHold re-derives and applies the effective registry switch of the Messages connector after a
// Hand-to-Persona, visibility, bridge or ownership transition. It takes connectorChange(imessage).mu; AI-path
// callers hold imessageSettingsMu first, preserving the lock order imessageSettingsMu -> connectorChange.mu.
func (h *Manager) applyIMessageHold(ctx context.Context) {
	ch := h.connectorChange(imessagewire.ID)
	ch.mu.Lock()
	defer ch.mu.Unlock()
	h.applyIMessageHoldLocked(ctx, ch, nil)
}

// applyIMessageHoldLocked is the lock-held reconciler. The caller holds ch.mu (applyIMessageHold or a
// registration/removal path that already locked the per-id change lock). read supplies the registration's own
// settings read; nil means the reconciler uses the recorded G or reads the store.
func (h *Manager) applyIMessageHoldLocked(ctx context.Context, ch *connectorChange, read *connectorSettingsRead) {
	const id = imessagewire.ID
	if h.connectors == nil {
		return
	}
	c := h.connectors.Get(id)
	prev := h.imessageSwitch.Load()
	if c == nil {
		// No connector: the content gate fails closed on the missing Package record; keep the owner choice and
		// hostOff marker for the next registration or rollback release.
		rec := imessageSwitchRecord{regime: imessageRegimeNone, effective: false}
		if prev != nil {
			rec.known, rec.generic, rec.hostOff = prev.known, prev.generic, prev.hostOff
		}
		h.storeIMessageSwitchLocked(rec)
		return
	}
	regime, reader := h.imessageRegimeOf(c)
	var generic bool
	switch {
	case regime == imessageRegimeOutgoing:
		// The outgoing connector stays off. Publication preserves the
		// previous owner choice, defaulting to on before the first read.
		generic = true
	case regime == imessageRegimeOther && (prev == nil || !prev.hostOff):
		return
	case read == nil && prev != nil && prev.known && !ch.preferencesUnread:
		generic = prev.generic
	default:
		if read == nil {
			read = &connectorSettingsRead{}
			read.cs, read.err = h.readConnectorSettings(context.WithoutCancel(ctx))
		}
		ch.preferencesUnread = read.err != nil
		if ch.preferencesUnread {
			h.connectors.StartOff(id)
			h.connectorSettingsPending.Store(true)
			h.publishIMessageSwitchLocked(c, regime, reader, false, true)
			return
		}
		generic = h.connectorOn(read.cs, id)
	}
	on := h.publishIMessageSwitchLocked(c, regime, reader, generic, false)
	if h.connectors.Enabled(id) != on {
		if err := h.connectors.SetEnabled(id, on); err != nil {
			h.logf("imessage: switch reconcile: %v", err)
		}
	}
}

// imessageContentHanded is the single-snapshot content gate for nodes.call. It is lock-free apart from atomic
// loads and the config read: one bridge snapshot B (presence and the live Hand-to-Persona AI atomic), the live
// visibility predicate (config plus the record's published capability bit) and one switch record rec carrying the
// Package regime and the derived effective registry switch E (the value the ch.mu-held reconciler applies to
// connector.Registry). It never calls Registry.Get/Enabled/All, so an off AI flip closes the gate at the surface
// atomic before its reconcile can acquire ch.mu (I5), and a visibility config change closes it via the live config
// before the enforce reconcile. connector.list is not a content method and is gated only by the scope check.
func (h *Manager) imessageContentHanded() bool {
	p := h.imessageProvider.Load()
	if p == nil || h.imessageHeldBy(p) {
		return false
	}
	rec := h.imessageSwitch.Load()
	return rec != nil && rec.regime == imessageRegimePackage && rec.ready && rec.effective
}

// Close the sharing gate before any fallible store or archive operation.
// Lock order is imessageSettingsMu then connectorChange(imessage).mu.
func (h *Manager) setIMessageAI(ctx context.Context, s *providerReader, on bool) {
	s.SetAI(on)
	h.applyIMessageHold(context.WithoutCancel(ctx))
}

// imessageContentMethod reports whether method returns conversation content rather than the connector.list status
// read. The Hand-to-Persona hold gates exactly the four content reads the package contract scopes to keep=contacts.
func imessageContentMethod(method string) bool {
	switch method {
	case imessagewire.MethodChats, imessagewire.MethodOlder, imessagewire.MethodChanges, imessagewire.MethodSearch:
		return true
	}
	return false
}

// providerReader serves the owner's unfiltered pages and status for either
// installation. Only the host can perform these reads when sharing is off.
type providerReader struct {
	machineID string
	revision  time.Time
	name      string // the Mac's display name, used in the owner-facing text
	imessagewire.OwnerPages
	call     imessagewire.Caller
	userLang func() i18n.Lang

	mu      sync.Mutex
	status  string // the ReaderState / connectorwire state string for Detail
	errText string // the last rendered failure or the reader's own entry error (Check-time, user language)
	guide   []string
	via     string
	reason  error // the mapped list-call failure, for request-language re-rendering in Detail
	noEntry bool  // the last list had no imessage entry: not_a_mac, re-rendered per request language

	ai   atomic.Bool
	poke chan struct{} // wakes the status loop early (a page read failed, or the Mac connected)
	stop context.CancelFunc
	done chan struct{} // closed when run returns (stopped on replacement/removal or manager shutdown)
}

const (
	providerCheckOK    = 5 * time.Minute
	providerCheckRetry = time.Minute
)

// newProviderReader builds the bridge with the checking state and starts its status loop. The loop's context is
// parented to the manager's Run context (h.ctx, set by Manager.Run) so ending the manager cancels the loop even if
// the bridge is not replaced first; the reader's own cancel (p.stop) stops it on replacement/removal. In tests that
// never call Run h.ctx is nil and the loop lives on context.Background until the test cleanup stops it.
func newProviderReader(h *Manager, machineID, name string) *providerReader {
	parent := h.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	p := &providerReader{
		machineID: machineID,
		name:      name,
		call:      h.imessageCall(machineID),
		userLang:  h.userLang,
		poke:      make(chan struct{}, 1),
		stop:      cancel,
		done:      make(chan struct{}),
		status:    connectorwire.StateError,
		errText: i18n.T(h.userLang(), "hub-imessage.checking",
			i18n.Args{"name": name}),
	}
	p.OwnerPages = imessagewire.NewOwnerPages(p.call, p.pokeCheck)
	p.ai.Store(true) // the stored Hand-to-Persona choice is applied by the caller immediately after construction
	go p.run(ctx)
	return p
}

func (p *providerReader) Machine() string { return p.machineID }

func (p *providerReader) SetAI(on bool) { p.ai.Store(on) }

func (p *providerReader) AI() bool { return p.ai.Load() }

func (p *providerReader) MachineOnline(id string) {
	if id == p.machineID {
		p.pokeCheck()
	}
}

// pokeCheck wakes the status loop if it is waiting; a full poke channel means a wake is already pending.
func (p *providerReader) pokeCheck() {
	select {
	case p.poke <- struct{}{}:
	default:
	}
}

// run checks now and then until stopped: 5 minutes when the status is ok, 1 minute otherwise, and immediately when
// poked by a failed page read or the Mac connecting. It reads status only, never message content.
func (p *providerReader) run(ctx context.Context) {
	defer close(p.done)
	for {
		p.Check(ctx)
		wait := providerCheckOK
		p.mu.Lock()
		if p.status != string(imessagewire.ReaderStateOK) {
			wait = providerCheckRetry
		}
		p.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-p.poke:
		case <-time.After(wait):
		}
	}
}

// Check retains the failure as well as the display text for request-language rendering.
func (p *providerReader) Check(ctx context.Context) {
	var list imessagewire.ReaderList
	err := p.call(ctx, imessagewire.MethodList, map[string]any{}, &list)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.guide, p.via = nil, ""
	p.reason, p.noEntry = nil, false
	if err != nil {
		p.status = connectorwire.StateError
		p.reason = err
		p.errText = p.explain(err, p.userLang())
		return
	}
	for _, entry := range list.Connectors {
		if entry.ID == imessagewire.ReaderID(imessagewire.ID) {
			p.status = string(entry.State)
			p.errText = string(entry.Error)
			p.guide = entry.Guide
			p.via = entry.Via
			return
		}
	}
	p.status = connectorwire.StateNotConfigured
	p.noEntry = true
	p.errText = i18n.T(p.userLang(), "hub-imessage.not_a_mac", i18n.Args{"name": p.name})
}

// Detail localizes host errors per request and preserves the Mac's own guide.
func (p *providerReader) Detail(_ context.Context, lang i18n.Lang) imessagewire.Detail {
	p.mu.Lock()
	defer p.mu.Unlock()
	d := imessagewire.Detail{
		Machine: p.name,
		Status:  p.status,
		Error:   p.errText,
		Guide:   slices.Clone(p.guide),
		Via:     p.via,
		AI:      p.ai.Load(),
	}
	switch {
	case p.status == connectorwire.StateError && p.reason != nil:
		d.Error = p.explain(p.reason, lang)
	case p.status == connectorwire.StateNotConfigured && p.noEntry:
		d.Error = i18n.T(lang, "hub-imessage.not_a_mac", i18n.Args{"name": p.name})
	}
	return d
}

// A sharing hold hides the connector status. Show the owner's last check instead.
func (p *providerReader) lastCheck() (status, errText string, guide []string, via string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.status, p.errText, slices.Clone(p.guide), p.via
}

// Explain is err in the request language for the app; the zh-Hans renderings are byte-equal to the standard connector's
// explanations for the same Mac name.
func (p *providerReader) Explain(err error, lang i18n.Lang) string {
	return p.explain(err, lang)
}

func (p *providerReader) explain(err error, lang i18n.Lang) string {
	nameArgs := i18n.Args{"name": p.name}
	switch {
	case errors.Is(err, imessagewire.ErrOffline):
		return i18n.T(lang, "hub-imessage.offline", nameArgs)
	case errors.Is(err, imessagewire.ErrNodeTooOld):
		return i18n.T(lang, "hub-imessage.node_too_old", nameArgs)
	case errors.Is(err, imessagewire.ErrNoPermission):
		return i18n.T(lang, "hub-imessage.no_permission", nameArgs)
	case errors.Is(err, imessagewire.ErrNoChat):
		return i18n.T(lang, "hub-imessage.no_chat", nameArgs)
	case errors.Is(err, imessagewire.ErrReaderNotRunning):
		return i18n.T(lang, "hub-imessage.reader_starting", nameArgs)
	default:
		return i18n.T(lang, "hub-imessage.read_failed", i18n.Args{"name": p.name, "error": err.Error()})
	}
}

// builtinNodeHandoff reports whether id is one of the built-in programs a package may take over.
func builtinNodeHandoff(id string) bool {
	return id == imessagewire.ID
}

// handsOff reports whether m's node announced id in node.info's builtin_handoffs. An older node omits the additive
// field, so the manager never starts the package's node program there: the node keeps answering through its built-in
// reader and the machine row says its personad is too old.
func (m *Machine) handsOff(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Contains(m.info.BuiltinHandoffs, id)
}

func (h *Manager) authorizeIMessageCall(method string, params json.RawMessage) error {
	if err := imessageNodeCallScope(method, params); err != nil {
		return err
	}
	if imessageContentMethod(method) && !h.imessageContentHanded() {
		return &rpc.Error{Code: imessagewire.CodeNotHanded, Message: "Hand to Persona is off for Messages"}
	}
	return nil
}

// Both installation sources may check status and read contact-scoped pages.
// Only the owner's routes may read all conversations.
func imessageNodeCallScope(method string, params json.RawMessage) error {
	// The authenticated caller and outer machine selection bind the reader.
	// A nested payload cannot supply its own routing or archive identity.
	var p struct{ ID, Source, Machine, Keep string }
	if len(params) != 0 && json.Unmarshal(params, &p) != nil || p.Source != "" || p.Machine != "" || p.ID != "" && p.ID != imessagewire.ID {
		return &rpc.Error{Code: extension.CodePermissionDenied, Message: "nodes.call: invalid Messages reader target"}
	}
	if method == imessagewire.MethodList || imessageContentMethod(method) && p.Keep == imessagewire.KeepContacts {
		return nil
	}
	return &rpc.Error{Code: extension.CodePermissionDenied, Message: "nodes.call: the Messages reader answers only connector.list, and connector.chats/older/changes/search with keep contacts"}
}
