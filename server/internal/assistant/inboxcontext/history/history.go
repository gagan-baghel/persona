package history

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/larkfamily"
	"github.com/nwverse/persona/server/internal/assistant/outboundvoice"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/kb"
)

const (
	// PersonaTagPrefix marks history lines attributed to a Persona-originated send.
	PersonaTagPrefix = "[Sent by Persona"

	sentSlack      = 2 * time.Minute
	clippedMinRune = 500
)

// Sends holds structured sent_as_user ledger rows scoped to one conversation,
// indexed by canonical MessageRef for ID-first attribution and style exclusion.
// The zero value represents a readable empty ledger.
type Sends struct {
	rows         []connectorwire.SentAsUser
	allByRef     map[string][]connectorwire.SentAsUser
	attribByRef  map[string][]connectorwire.SentAsUser
	recalledRefs map[string]bool
	styleFloor   time.Time
	styleUnsafe  bool
	unread       bool
}

// NewSends indexes structured ledger rows for one conversation. When read is false
// (ledger unavailable), Factual ExtraHistory remains available untagged from KB while
// owner style extraction and peer-lexicon tightening fail closed.
func NewSends(rows []connectorwire.SentAsUser, read bool) Sends {
	return NewSendsWithPolicy(rows, read, time.Time{}, read)
}

// NewSendsWithPolicy indexes structured ledger rows along with the ledger-retention
// style floor and safety policy (matching ownerstyle's sent_ledger_days / manager.json checks).
func NewSendsWithPolicy(rows []connectorwire.SentAsUser, read bool, styleFloor time.Time, styleSafe bool) Sends {
	if !read {
		return Sends{unread: true, styleUnsafe: true}
	}
	s := Sends{
		styleFloor:  styleFloor,
		styleUnsafe: !styleSafe,
	}
	if len(rows) == 0 {
		return s
	}
	copied := slices.Clone(rows)
	allByRef := make(map[string][]connectorwire.SentAsUser, len(copied))
	attribByRef := make(map[string][]connectorwire.SentAsUser, len(copied))
	var recalledRefs map[string]bool
	for _, row := range copied {
		ref := CanonicalSentRef(row)
		if ref == "" {
			continue
		}
		allByRef[ref] = append(allByRef[ref], row)
		if row.RecalledAt != nil {
			if recalledRefs == nil {
				recalledRefs = map[string]bool{}
			}
			recalledRefs[ref] = true
		}
		if IsPersonaAttributedSend(row) {
			attribByRef[ref] = append(attribByRef[ref], row)
		}
	}
	s.rows = copied
	s.allByRef = allByRef
	s.attribByRef = attribByRef
	s.recalledRefs = recalledRefs
	return s
}

// Unread reports whether the sent_as_user ledger could not be read.
func (s Sends) Unread() bool { return s.unread }

// Entry is one chronological conversation turn from either a KB day archive
// (with receipt identity when available) or an unarchived delivered Persona send.
type Entry struct {
	day        string
	clock      string
	at         time.Time
	minute     time.Time
	sender     string
	text       string
	personaTag string
	identity   kb.MessageIdentity
	knownID    bool
	sentBy     string
	fromLedger bool
	dstRepeat  bool
}

// Day returns the archive calendar day ("YYYY-MM-DD").
func (e Entry) Day() string { return e.day }

// Clock returns the local wall-clock time ("HH:MM").
func (e Entry) Clock() string { return e.clock }

// Sender returns the raw archive sender label (empty for supplemental ledger entries).
func (e Entry) Sender() string { return e.sender }

// Text returns the message body.
func (e Entry) Text() string { return e.text }

// PersonaTag returns the non-empty "[Sent by Persona · ...]" label when attributed by provenance ID.
func (e Entry) PersonaTag() string { return e.personaTag }

// FromLedger reports whether this entry was merged from an unarchived sent_as_user row.
func (e Entry) FromLedger() bool { return e.fromLedger }

// ReadResult carries chronologically ordered conversation entries and chat metadata
// for ID-first fallback owner style filtering.
type ReadResult struct {
	entries       []Entry
	chat          *kb.Chat
	dayReadFailed bool
}

// Entries returns the merged chronological entries for the conversation window.
func (r ReadResult) Entries() []Entry { return r.entries }

// OwnerStyleEligible reports whether e is a pure human-typed owner message suitable
// for fallback owner style samples. It fails closed whenever the ledger, retention policy,
// or archive day could not be read, on ambiguous/non-owner receipts, on messages older than
// the ledger retention floor, on DST repeated minutes without receipt timestamps, or when
// matched by ID (Pass 1) or narrow ±2m fallback (Pass 2).
func (r ReadResult) OwnerStyleEligible(e Entry, sends Sends, isOwnerSender func(string) bool) bool {
	if sends.unread || sends.styleUnsafe || r.dayReadFailed || e.fromLedger || e.sentBy != "" {
		return false
	}
	if e.knownID {
		if !e.identity.Mine || e.identity.Ambiguous {
			return false
		}
	} else if isOwnerSender == nil || !isOwnerSender(e.sender) {
		return false
	}
	if e.identity.At.IsZero() && e.dstRepeat {
		return false
	}
	if !sends.styleFloor.IsZero() {
		ts := e.minute
		if !e.identity.At.IsZero() {
			ts = e.identity.At
		}
		if ts.IsZero() || ts.Before(sends.styleFloor) {
			return false
		}
	}
	return !sends.matchedForOwnerStyle(r.chat, e.identity, e.minute, e.text)
}

// IsPersonaLine reports whether a formatted history line carries a Persona provenance tag
// in its speaker slot (after optional list/timestamp prefixes, never matching quoted body text).
func IsPersonaLine(line string) bool {
	l := strings.TrimSpace(line)
	if rest, ok := strings.CutPrefix(l, "- "); ok {
		l = strings.TrimSpace(rest)
	}
	if strings.HasPrefix(l, "[") && !strings.HasPrefix(l, PersonaTagPrefix) {
		if closeIdx := strings.IndexByte(l, ']'); closeIdx > 0 && closeIdx < 24 && isTimestampBracket(l[1:closeIdx]) {
			l = strings.TrimSpace(l[closeIdx+1:])
		}
	}
	if len(l) >= 11 && isISODay(l[:10]) && l[10] == ' ' {
		l = strings.TrimSpace(l[11:])
	} else if len(l) >= 6 && isMonthDay(l[:5]) && l[5] == ' ' {
		l = strings.TrimSpace(l[6:])
	}
	if len(l) >= 6 && isClock(l[:5]) && l[5] == ' ' {
		l = strings.TrimSpace(l[6:])
	}
	return strings.HasPrefix(l, PersonaTagPrefix)
}

// CanonicalSentRef returns the canonical archive-comparable message ref for row,
// matching ownerstyle and kbsent conventions (GitHub "c"/"r" prefixes; trimmed ref otherwise).
func CanonicalSentRef(row connectorwire.SentAsUser) string {
	ref := strings.TrimSpace(row.MessageRef)
	if ref == "" {
		return ""
	}
	if row.Connector == "github" {
		switch row.Action {
		case "github_comment":
			return "c" + ref
		case "github_review":
			return "r" + ref
		default:
			return ""
		}
	}
	return ref
}

// IsPersonaAttributedSend reports whether row is a delivered Persona-authored or bot-identity
// send eligible for "[Sent by Persona · ...]" provenance attribution in factual history.
func IsPersonaAttributedSend(row connectorwire.SentAsUser) bool {
	if !isDeliveredSend(row) {
		return false
	}
	return outboundvoice.LedgerAuthored(row).ByModel() || outboundvoice.IsBotIdentitySend(row)
}

// FormatPersonaTag formats the explicit provenance label for a Persona-sent message.
func FormatPersonaTag(row connectorwire.SentAsUser) string {
	origin := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '[' || r == ']' || r == ':' || r == '：' { // i18n-ignore: sanitize speaker delimiters from origin tag
			return -1
		}
		return r
	}, strings.TrimSpace(string(row.OriginKind)))
	origin = strings.TrimSpace(origin)
	if origin == "" {
		origin = "persona"
	}
	identity := "user"
	if outboundvoice.IsBotIdentitySend(row) {
		identity = "bot"
	}
	if row.RecalledAt != nil {
		return PersonaTagPrefix + " · " + origin + " · " + identity + " · recalled]"
	}
	return PersonaTagPrefix + " · " + origin + " · " + identity + "]"
}

// ReadChatHistory reads same-chat KB archive days newest-first via Engine.DayWithIdentity
// within [since, until] up to maxReadBytes, attributes KB messages matching delivered
// Persona sends by canonical MessageRef ID, and merges unarchived delivered Persona sends
// with non-empty MessageRef chronologically without text-guessing or duplication.
func ReadChatHistory(
	e *kb.Engine,
	chat *kb.Chat,
	since, until time.Time,
	fallbackLoc *time.Location,
	maxReadBytes int,
	sends Sends,
) ReadResult {
	if e == nil || e.Store == nil || chat == nil || chat.ID == "" || until.IsZero() {
		return ReadResult{}
	}
	chatTargets, targetsErr := buildChatTargets(e.Store, chat)
	dayReadFailed := targetsErr != nil

	chatZone := e.Store.Zone()
	if chatZone == nil {
		chatZone = fallbackLoc
	}
	if chatZone == nil {
		chatZone = time.UTC
	}
	haveDayZone := false

	sinceMinute := since.Truncate(time.Minute)
	fromDay := ""
	if !since.IsZero() {
		fromDay = since.UTC().AddDate(0, 0, -1).Format("2006-01-02")
	}
	days := e.Store.Days(chat.ID)

	seenRefs := map[string]bool{}
	var kbRev []Entry
	readBytes := 0
	truncatedByBytes := false
	var oldestKBAt time.Time

	for i := len(days) - 1; i >= 0; i-- {
		day := days[i]
		if _, err := time.Parse("2006-01-02", day); err != nil {
			continue
		}
		if !since.IsZero() && day < fromDay {
			break
		}
		if maxReadBytes > 0 && readBytes >= maxReadBytes {
			truncatedByBytes = true
			break
		}
		msgs, _, _, identity, err := e.DayWithIdentity(chat.ID, day)
		if err != nil {
			if errors.Is(err, kb.ErrNotFound) {
				continue
			}
			dayReadFailed = true
			continue
		}
		zone := identity.Zone
		if zone == nil {
			zone = chatZone
		} else if !haveDayZone {
			chatZone = zone
			haveDayZone = true
		}
		dayChat := identity.Chat
		if dayChat == nil {
			dayChat = chat
		}
		for j := len(msgs) - 1; j >= 0; j-- {
			m := msgs[j]
			at, sender, body, ok := parseDayMessage(m.Text, day, zone)
			if !ok {
				continue
			}
			id, known := identity.Messages[m.N]
			msgAt := at
			if !id.At.IsZero() {
				msgAt = id.At
			}
			if !since.IsZero() && msgAt.Before(sinceMinute) {
				continue
			}
			lineBytes := len(m.Text) + 4
			if maxReadBytes > 0 && len(kbRev) > 0 && readBytes+lineBytes > maxReadBytes {
				readBytes += lineBytes
				truncatedByBytes = true
				break
			}
			readBytes += lineBytes
			if oldestKBAt.IsZero() || msgAt.Before(oldestKBAt) {
				oldestKBAt = msgAt
			}

			ref := strings.TrimSpace(id.Ref)
			if known && !id.Ambiguous && ref != "" {
				seenRefs[ref] = true
			}
			personaTag := ""
			if !sends.unread && known && !id.Ambiguous && ref != "" {
				if row, ok := sends.matchAttributedByRef(dayChat, ref); ok {
					personaTag = FormatPersonaTag(row)
				}
			}
			kbRev = append(kbRev, Entry{
				day:        day,
				clock:      m.Text[:5],
				at:         msgAt,
				minute:     at,
				sender:     sender,
				text:       body,
				personaTag: personaTag,
				identity:   id,
				knownID:    known,
				sentBy:     m.SentBy,
				dstRepeat:  outboundvoice.RepeatedLocalMinute(at, zone),
			})
		}
	}

	slices.Reverse(kbRev)
	kbEntries := kbRev
	entries := kbRev

	// Rule A3: merge delivered, non-recalled unarchived Persona sends carrying a canonical MessageRef.
	addedLedger := false
	if !sends.unread {
		upper := until.Add(sentSlack)
		for _, row := range sends.rows {
			if !IsPersonaAttributedSend(row) {
				continue
			}
			ref := CanonicalSentRef(row)
			if ref == "" || row.RecalledAt != nil || sends.recalledRefs[ref] || seenRefs[ref] {
				continue
			}
			text := strings.TrimSpace(row.Text)
			if text == "" {
				continue
			}
			if !sameRefConnector(chat, row) {
				continue
			}
			if row.Connector == "mail" && !rowDirectlyTargetsChat(chatTargets, row) {
				continue
			}
			if row.At.IsZero() || (!since.IsZero() && row.At.Before(since)) || row.At.After(upper) {
				continue
			}
			if truncatedByBytes && !oldestKBAt.IsZero() && !row.At.After(oldestKBAt) {
				continue
			}
			if hasDisjointNamespaceDuplicateInKB(chat, kbEntries, row, ref) {
				seenRefs[ref] = true
				continue
			}
			seenRefs[ref] = true
			localAt := row.At.In(chatZone)
			entries = append(entries, Entry{
				day:        localAt.Format("2006-01-02"),
				clock:      localAt.Format("15:04"),
				at:         row.At,
				minute:     row.At.Truncate(time.Minute),
				text:       text,
				personaTag: FormatPersonaTag(row),
				fromLedger: true,
			})
			addedLedger = true
		}
	}
	if addedLedger && len(entries) > 1 {
		slices.SortStableFunc(entries, func(a, b Entry) int {
			if a.at.Before(b.at) {
				return -1
			}
			if a.at.After(b.at) {
				return 1
			}
			return 0
		})
	}

	return ReadResult{
		entries:       entries,
		chat:          chat,
		dayReadFailed: dayReadFailed,
	}
}

func (s Sends) matchAttributedByRef(chat *kb.Chat, ref string) (connectorwire.SentAsUser, bool) {
	candidates := s.attribByRef[ref]
	if len(candidates) == 0 {
		return connectorwire.SentAsUser{}, false
	}
	var best connectorwire.SentAsUser
	found := false
	for _, row := range candidates {
		if !sameRefConnector(chat, row) {
			continue
		}
		if !found {
			best = row
			found = true
			continue
		}
		if row.RecalledAt != nil && best.RecalledAt == nil {
			best = row
			continue
		}
		if best.RecalledAt == nil && strings.TrimSpace(string(best.OriginKind)) == "" && strings.TrimSpace(string(row.OriginKind)) != "" {
			best = row
		}
	}
	return best, found
}

func (s Sends) matchedForOwnerStyle(chat *kb.Chat, id kb.MessageIdentity, minute time.Time, body string) bool {
	if len(s.rows) == 0 {
		return false
	}
	chatConn := chatConnector(chat)
	chatMail := chat != nil && (chatConn == "mail" || chat.Source == "mail")

	// Pass 1: exact canonical MessageRef match (excludes Persona sends regardless of text drift;
	// pure human owner-authored sends remain eligible owner-style samples).
	idRef := strings.TrimSpace(id.Ref)
	if idRef != "" {
		for _, row := range s.allByRef[idRef] {
			if outboundvoice.IsOwnerAuthoredHumanSend(row) {
				continue
			}
			if sameRefConnector(chat, row) {
				return true
			}
		}
	}

	// Pass 2: narrow ±2 min fail-closed fallback ONLY when at least one side lacks a ref
	// or namespaces differ (mirroring ownerstyle's Wave E-1 safety).
	bodyKey := outboundvoice.StyleMatchKey(body)
	strippedBodyKey := outboundvoice.StyleMatchKey(outboundvoice.StripStyleAttachments(body))
	if bodyKey == "" && strippedBodyKey == "" {
		return false
	}

	var winStart, winEnd time.Time
	if !id.At.IsZero() {
		winStart = id.At.Add(-sentSlack)
		winEnd = id.At.Add(sentSlack)
	} else {
		winStart = minute.Add(-sentSlack)
		winEnd = minute.Add(time.Minute + sentSlack)
	}

	for _, row := range s.rows {
		if outboundvoice.IsBotIdentitySend(row) || outboundvoice.IsOwnerAuthoredHumanSend(row) {
			continue
		}
		if row.At.Before(winStart) || row.At.After(winEnd) {
			continue
		}
		if !sameRefConnector(chat, row) {
			continue
		}

		rowRef := CanonicalSentRef(row)
		if idRef != "" && rowRef != "" && sameRefNamespace(chatConn, row.Connector, idRef, rowRef) {
			continue
		}

		rowKey := outboundvoice.StyleMatchKey(row.Text)
		if rowKey == "" {
			continue
		}
		if chatMail {
			_, subj := mailMeta(row)
			if mailTextMatches(body, bodyKey, row.Text, rowKey, subj) {
				return true
			}
			continue
		}
		if rowKey == bodyKey || (strippedBodyKey != "" && rowKey == strippedBodyKey) {
			return true
		}
		rowTrim, rowHasEllipsis := outboundvoice.TrimStyleEllipsis(row.Text)
		if rowHasEllipsis || utf8.RuneCountInString(row.Text) >= clippedMinRune {
			rowPrefix := outboundvoice.StyleMatchKey(rowTrim)
			if rowPrefix != "" &&
				(strings.HasPrefix(bodyKey, rowPrefix) || (strippedBodyKey != "" && strings.HasPrefix(strippedBodyKey, rowPrefix))) {
				return true
			}
		}
	}
	return false
}

func isDeliveredSend(row connectorwire.SentAsUser) bool {
	if len(row.LetThrough) == 0 {
		return true
	}
	var through struct {
		Outcome string `json:"outcome"`
	}
	if json.Unmarshal(row.LetThrough, &through) != nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(through.Outcome)) {
	case "", "sent", "already_delivered":
		return true
	default:
		return false
	}
}

// hasDisjointNamespaceDuplicateInKB suppresses duplicate Rule A3 supplemental injection when
// a ledger row's ref namespace is disjoint from the KB chat's archive ID space (for example,
// mail IMAP UID vs RFC 5322 Message-ID, or Lark gateway numeric ID vs larkcli om_* ID) and an
// already-read KB entry matches within ±sentSlack and normalized text. It is used solely for
// Rule A3 deduplication and never guesses attribution on KB entries.
func hasDisjointNamespaceDuplicateInKB(chat *kb.Chat, kbEntries []Entry, row connectorwire.SentAsUser, rowRef string) bool {
	if len(kbEntries) == 0 {
		return false
	}
	chatConn := chatConnector(chat)
	chatMail := chat != nil && (chatConn == "mail" || chat.Source == "mail") || row.Connector == "mail"
	rowKey := outboundvoice.StyleMatchKey(row.Text)
	if rowKey == "" {
		return false
	}
	isBot := outboundvoice.IsBotIdentitySend(row)
	var subj string
	if chatMail {
		_, subj = mailMeta(row)
	}
	rowTrim, rowHasEllipsis := outboundvoice.TrimStyleEllipsis(row.Text)
	rowClipped := rowHasEllipsis || utf8.RuneCountInString(row.Text) >= clippedMinRune
	rowPrefix := ""
	if rowClipped {
		rowPrefix = outboundvoice.StyleMatchKey(rowTrim)
	}

	for _, kbEn := range kbEntries {
		if !isDisjointRefForKBEntry(chat, chatConn, chatMail, row, rowRef, kbEn) {
			continue
		}
		if !isBot && kbEn.knownID && !kbEn.identity.Mine {
			continue
		}
		var winStart, winEnd time.Time
		if !kbEn.identity.At.IsZero() {
			winStart = kbEn.identity.At.Add(-sentSlack)
			winEnd = kbEn.identity.At.Add(sentSlack)
		} else {
			winStart = kbEn.minute.Add(-sentSlack)
			winEnd = kbEn.minute.Add(time.Minute + sentSlack)
		}
		if row.At.Before(winStart) || row.At.After(winEnd) {
			continue
		}
		bodyKey := outboundvoice.StyleMatchKey(kbEn.text)
		strippedBodyKey := outboundvoice.StyleMatchKey(outboundvoice.StripStyleAttachments(kbEn.text))
		if bodyKey == "" && strippedBodyKey == "" {
			continue
		}
		if chatMail {
			if mailTextMatches(kbEn.text, bodyKey, row.Text, rowKey, subj) {
				return true
			}
			continue
		}
		if rowKey == bodyKey || (strippedBodyKey != "" && rowKey == strippedBodyKey) {
			return true
		}
		if rowPrefix != "" &&
			(strings.HasPrefix(bodyKey, rowPrefix) || (strippedBodyKey != "" && strings.HasPrefix(strippedBodyKey, rowPrefix))) {
			return true
		}
	}
	return false
}

func isDisjointRefForKBEntry(chat *kb.Chat, chatConn string, chatMail bool, row connectorwire.SentAsUser, rowRef string, kbEn Entry) bool {
	if chatMail {
		return true
	}
	if (larkfamily.IsSource(chatConn) || (chat != nil && larkfamily.IsSource(chat.Source))) && larkfamily.IsSource(row.Connector) {
		kbRef := strings.TrimSpace(kbEn.identity.Ref)
		if kbRef != "" {
			return !larkfamily.SameRefSpace(kbRef, rowRef)
		}
		if chat != nil && chat.SourceID != "" {
			return larkfamily.IsOpenPlatformID(chat.SourceID) != strings.HasPrefix(rowRef, "om_")
		}
	}
	return false
}

func chatConnector(chat *kb.Chat) string {
	if chat == nil {
		return ""
	}
	if chat.Connector != "" {
		return chat.Connector
	}
	return chat.Source
}

func sameRefConnector(chat *kb.Chat, row connectorwire.SentAsUser) bool {
	if chat == nil || row.Connector == "" {
		return true
	}
	chatConn := chatConnector(chat)
	if chatConn == "" {
		return true
	}
	if (larkfamily.IsSource(chatConn) || larkfamily.IsSource(chat.Source)) && larkfamily.IsSource(row.Connector) {
		return true
	}
	return row.Connector == chatConn
}

func sameRefNamespace(chatConn, rowConn, archiveRef, rowRef string) bool {
	if chatConn == "mail" || rowConn == "mail" {
		return false
	}
	if larkfamily.IsSource(chatConn) && larkfamily.IsSource(rowConn) {
		return larkfamily.SameRefSpace(archiveRef, rowRef)
	}
	return rowConn == "" || chatConn == rowConn
}

func buildChatTargets(store *kb.Store, chat *kb.Chat) (map[string]bool, error) {
	ids := map[string]bool{}
	addChat := func(c *kb.Chat) {
		if c == nil {
			return
		}
		if c.SourceID != "" {
			ids[c.SourceID] = true
			if c.Source == "mail" || chatConnector(c) == "mail" {
				ids[strings.ToLower(c.SourceID)] = true
			}
		}
		if c.ID != "" {
			ids[c.ID] = true
		}
	}
	addChat(chat)
	if store == nil || chat == nil || (!larkfamily.IsSource(chat.Source) && !larkfamily.IsSource(chat.Connector)) {
		return ids, nil
	}
	peers, err := store.CrosswalkPeers(chat.ID)
	if err != nil {
		return ids, err
	}
	for _, peerID := range peers {
		peer, ok, err := store.ChatStrict(peerID)
		if err != nil {
			return ids, err
		}
		if ok && peer != nil && (larkfamily.IsSource(peer.Source) || larkfamily.IsSource(peer.Connector)) {
			addChat(peer)
		}
	}
	return ids, nil
}

func rowTargets(row connectorwire.SentAsUser) []string {
	if len(row.Target) == 0 {
		return nil
	}
	var target map[string]json.RawMessage
	if json.Unmarshal(row.Target, &target) != nil {
		return nil
	}
	var accountID string
	_ = json.Unmarshal(target["account_id"], &accountID)
	accountID = strings.TrimSpace(accountID)

	var out []string
	addTarget := func(value string, emailField bool) {
		value = strings.TrimSpace(value)
		if value == "" {
			return
		}
		out = append(out, value)
		if emailField {
			lower := strings.ToLower(value)
			if lower != value {
				out = append(out, lower)
			}
			if accountID != "" {
				out = append(out, strings.ToLower(accountID)+"-"+lower)
			}
		}
		if chat := larkfamily.Chat(value); chat != "" {
			out = append(out, chat)
		}
	}
	for _, key := range []string{"chat", "thread", "channel", "conversation", "recipient", "to", "cc", "bcc", "ref"} {
		raw, ok := target[key]
		if !ok || len(raw) == 0 {
			continue
		}
		emailField := key == "to" || key == "cc" || key == "bcc" || key == "recipient"
		var single string
		if json.Unmarshal(raw, &single) == nil {
			addTarget(single, emailField)
			continue
		}
		if emailField {
			var list []string
			if json.Unmarshal(raw, &list) == nil {
				for _, item := range list {
					addTarget(item, true)
				}
			}
		}
	}
	return out
}

func rowDirectlyTargetsChat(chatTargets map[string]bool, row connectorwire.SentAsUser) bool {
	if len(row.Target) == 0 {
		return false
	}
	for _, v := range rowTargets(row) {
		if chatTargets[v] {
			return true
		}
	}
	return false
}

func mailMeta(row connectorwire.SentAsUser) (accountID, subject string) {
	if len(row.Target) == 0 {
		return "", ""
	}
	var target struct {
		AccountID string `json:"account_id"`
		Subject   string `json:"subject"`
	}
	if json.Unmarshal(row.Target, &target) != nil {
		return "", ""
	}
	return strings.TrimSpace(target.AccountID), strings.TrimSpace(target.Subject)
}

func stripMailSubjectPrefix(body string) string {
	if !strings.HasPrefix(body, "【") { // i18n-ignore: KB mail archive subject wrapper
		return ""
	}
	_, rest, ok := strings.Cut(body[len("【"):], "】") // i18n-ignore: KB mail archive subject wrapper
	if !ok {
		return ""
	}
	return strings.TrimSpace(rest)
}

func mailTextMatches(body, bodyKey, rowText, rowKey, subject string) bool {
	bodyTrim, bodyClipped := outboundvoice.TrimStyleEllipsis(body)
	bodyTrimKey := outboundvoice.StyleMatchKey(bodyTrim)
	rowTrim, rowHasEllipsis := outboundvoice.TrimStyleEllipsis(rowText)
	rowTrimKey := outboundvoice.StyleMatchKey(rowTrim)
	rowClipped := rowHasEllipsis || utf8.RuneCountInString(rowText) >= clippedMinRune

	matchPair := func(archFull, archTrim, ledFull, ledTrim string) bool {
		if archFull == "" || ledFull == "" {
			return false
		}
		if archFull == ledFull {
			return true
		}
		if bodyClipped && archTrim != "" && strings.HasPrefix(ledFull, archTrim) {
			return true
		}
		if rowClipped && ledTrim != "" {
			if strings.HasPrefix(archFull, ledTrim) {
				return true
			}
			if bodyClipped && archTrim != "" && (strings.HasPrefix(archTrim, ledTrim) || strings.HasPrefix(ledTrim, archTrim)) {
				return true
			}
		}
		return false
	}

	if subject != "" {
		subjPrefix := "【" + subject + "】" // i18n-ignore: KB mail archive subject wrapper
		withSubjFull := outboundvoice.StyleMatchKey(subjPrefix + rowText)
		withSubjTrim := outboundvoice.StyleMatchKey(subjPrefix + rowTrim)
		if matchPair(bodyKey, bodyTrimKey, withSubjFull, withSubjTrim) {
			return true
		}
	}
	if withoutSubj := stripMailSubjectPrefix(body); withoutSubj != "" {
		archNoSubjFull := outboundvoice.StyleMatchKey(withoutSubj)
		archNoSubjTrim, _ := outboundvoice.TrimStyleEllipsis(withoutSubj)
		if matchPair(archNoSubjFull, outboundvoice.StyleMatchKey(archNoSubjTrim), rowKey, rowTrimKey) {
			return true
		}
	}
	return matchPair(bodyKey, bodyTrimKey, rowKey, rowTrimKey)
}

func parseDayMessage(text, day string, zone *time.Location) (time.Time, string, string, bool) {
	if len(text) < 7 || text[5] != ' ' {
		return time.Time{}, "", "", false
	}
	at, err := time.ParseInLocation("2006-01-02 15:04", day+" "+text[:5], zone)
	if err != nil || at.In(zone).Format("2006-01-02 15:04") != day+" "+text[:5] {
		return time.Time{}, "", "", false
	}
	rest := text[6:]
	idxASCII := strings.IndexByte(rest, ':')
	idxFull := strings.Index(rest, "：") // i18n-ignore: CJK speaker separator
	sepIdx, sepLen := -1, 0
	if idxASCII >= 0 && (idxFull < 0 || idxASCII < idxFull) {
		sepIdx, sepLen = idxASCII, 1
	} else if idxFull >= 0 {
		sepIdx, sepLen = idxFull, len("：") // i18n-ignore: CJK speaker separator
	}
	if sepIdx <= 0 {
		return time.Time{}, "", "", false
	}
	sender := strings.TrimSpace(rest[:sepIdx])
	if sender == "" {
		return time.Time{}, "", "", false
	}
	return at, sender, strings.TrimSpace(rest[sepIdx+sepLen:]), true
}

func isDigit(b byte) bool { return b >= '0' && b <= '9' }

func isClock(s string) bool {
	return len(s) == 5 && isDigit(s[0]) && isDigit(s[1]) && s[2] == ':' && isDigit(s[3]) && isDigit(s[4])
}

func isMonthDay(s string) bool {
	return len(s) == 5 && isDigit(s[0]) && isDigit(s[1]) && s[2] == '-' && isDigit(s[3]) && isDigit(s[4])
}

func isISODay(s string) bool {
	return len(s) == 10 && isDigit(s[0]) && isDigit(s[1]) && isDigit(s[2]) && isDigit(s[3]) &&
		s[4] == '-' && isDigit(s[5]) && isDigit(s[6]) && s[7] == '-' && isDigit(s[8]) && isDigit(s[9])
}

func isTimestampBracket(s string) bool {
	if isClock(s) {
		return true
	}
	if len(s) == 11 && isMonthDay(s[:5]) && s[5] == ' ' && isClock(s[6:]) {
		return true
	}
	return len(s) == 16 && isISODay(s[:10]) && s[10] == ' ' && isClock(s[11:])
}
