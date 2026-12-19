package inboxview

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/textfmt"
)

const (
	groupSummaryMaxRunes = 200
	groupMaxURLBytes     = 2048
	groupMinDefault      = 2
	groupMaxMinItems     = 100
)

var (
	groupURLRe            = lazyre.New(`https?://[^\s<>"\x60]+`)
	errInboxGroupMinItems = i18n.ErrEnglish("inbox-errors.group_min_items", i18n.Args{"max": groupMaxMinItems})
)

// ConnectorGroupURLs collects direct external object URLs from a connector block's URL fields and tags.
func ConnectorGroupURLs(rawURL, openURL string, tags []connector.Tag) []string {
	return []string{rawURL, openURL, ThingTag(tags, connector.TagExternalObject), ThingTag(tags, "mr_url"), ThingTag(tags, "pr_url")}
}

// VisibilityRefUnion retains each contributor once, including contributors of a row merged before.
func VisibilityRefUnion(groups ...[]assistantwire.InboxMergeRef) []assistantwire.InboxMergeRef {
	var out []assistantwire.InboxMergeRef
	seen := map[string]bool{}
	for _, refs := range groups {
		for _, ref := range refs {
			key := ref.Source + "\x00" + ref.ID
			if ref.ID == "" || seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, ref)
		}
	}
	return out
}

// TierRank orders Inbox tiers by urgency: action > fyi > noise > untriaged.
func TierRank(t string) int {
	switch t {
	case "action":
		return 3
	case "fyi":
		return 2
	case "noise":
		return 1
	}
	return 0
}

// GroupQuery captures validated query parameters for GET /api/v1/inbox/groups.
type GroupQuery struct {
	ref         string
	allSources  bool
	includeDone bool
	minItems    int
}

func (q GroupQuery) Ref() string       { return q.ref }
func (q GroupQuery) AllSources() bool  { return q.allSources }
func (q GroupQuery) IncludeDone() bool { return q.includeDone }
func (q GroupQuery) MinItems() int     { return q.minItems }

// ParseGroupQuery parses and bounds GET /api/v1/inbox/groups query parameters.
func ParseGroupQuery(values url.Values) (GroupQuery, error) {
	q := GroupQuery{
		ref:         strings.TrimSpace(values.Get("ref")),
		allSources:  values.Get("sources") == "all",
		includeDone: values.Get("include_done") == "true" || values.Get("include_done") == "1",
		minItems:    groupMinDefault,
	}
	if q.ref != "" {
		q.minItems = 1
	}
	if raw := strings.TrimSpace(values.Get("min_items")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > groupMaxMinItems {
			return GroupQuery{}, errInboxGroupMinItems
		}
		q.minItems = n
	}
	return q, nil
}

// GroupRow captures the lightweight, read-only metadata of one Inbox item for external_ref grouping.
// Full item contexts are deliberately excluded so aggregation never concatenates or clips message bodies.
type GroupRow struct {
	id         assistantwire.ExternalInboxItemID
	source     string
	kind       string
	title      string
	sender     string
	tier       string
	summary    string
	updatedAt  time.Time
	open       bool
	version    assistantwire.TaskInboxVersion
	path       []assistantwire.ExternalRef
	directURLs []string
	texts      []string
}

// NewGroupRow constructs a lightweight GroupRow snapshot for cross-row external_ref aggregation.
func NewGroupRow(
	id assistantwire.ExternalInboxItemID,
	source, kind, title, sender, tier, summary string,
	updatedAt time.Time,
	open bool,
	version assistantwire.TaskInboxVersion,
	path []assistantwire.ExternalRef,
	directURLs, texts []string,
) GroupRow {
	return GroupRow{
		id:         id,
		source:     source,
		kind:       kind,
		title:      textfmt.OneLine(title),
		sender:     textfmt.OneLine(sender),
		tier:       tier,
		summary:    clipGroupRunes(textfmt.OneLine(summary), groupSummaryMaxRunes),
		updatedAt:  updatedAt.UTC(),
		open:       open,
		version:    version,
		path:       path,
		directURLs: directURLs,
		texts:      texts,
	}
}

type normalizedGroupRef struct {
	key      string
	provider assistantwire.ExternalProvider
	kind     assistantwire.ExternalRefKind
}

// NormalizeExternalRefKey normalizes a raw PR, MR, Issue, or external object reference into a canonical grouping key.
func NormalizeExternalRefKey(raw string) (canonical string, provider assistantwire.ExternalProvider, kind assistantwire.ExternalRefKind, ok bool) {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.TrimRight(trimmed, ".,;:!?)]}>\"'，。；：！）》」』") // i18n-ignore: URL punctuation, not displayed text
	if trimmed == "" || len(trimmed) > groupMaxURLBytes {
		return "", "", "", false
	}
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Host == "" {
		return "", "", "", false
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.RawQuery, u.ForceQuery = "", false
	u.Fragment, u.RawFragment = "", ""
	u.Path = strings.TrimRight(u.Path, "/")
	if u.RawPath != "" {
		u.RawPath = strings.TrimRight(u.RawPath, "/")
	}
	if id, link, err := repositorywire.ParseTaskLink(u.String()); err == nil {
		return link.CanonicalURL, assistantwire.ExternalProvider(id.Provider), assistantwire.ExternalRefKind(link.Kind), true
	}
	if u.RawPath != "" {
		return "", "", "", false
	}
	parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	for i := len(parts) - 1; i >= 3; i-- {
		switch strings.ToLower(parts[i-1]) {
		case "merge_requests", "pulls", "pull-requests", "pull":
		default:
			continue
		}
		if _, err := strconv.ParseUint(parts[i], 10, 64); err != nil {
			continue
		}
		if i+1 < len(parts) {
			switch strings.ToLower(parts[i+1]) {
			case "diffs", "diff", "commits", "pipelines", "checks", "changes", "files", "overview", "activity", "notes":
				u.Path = "/" + strings.Join(parts[:i+1], "/")
				if id, link, err := repositorywire.ParseTaskLink(u.String()); err == nil {
					return link.CanonicalURL, assistantwire.ExternalProvider(id.Provider), assistantwire.ExternalRefKind(link.Kind), true
				}
			}
		}
		break
	}
	return "", "", "", false
}

// CanonicalStructuredRef converts an item-level ExternalRef into a canonical grouping key.
// Container-only refs (without an Item.ID) return ok=false so broad chats or repositories are never merged as one matter.
func CanonicalStructuredRef(ref assistantwire.ExternalRef) (canonical string, provider assistantwire.ExternalProvider, kind assistantwire.ExternalRefKind, ok bool) {
	prov := strings.ToLower(strings.TrimSpace(string(ref.Provider)))
	itemID := strings.TrimSpace(string(ref.Item.ID))
	itemKind := strings.ToLower(strings.TrimSpace(string(ref.Item.Kind)))
	containerID := strings.TrimSpace(string(ref.Container.ID))
	containerKind := strings.ToLower(strings.TrimSpace(string(ref.Container.Kind)))
	if prov == "" || itemID == "" {
		return "", "", "", false
	}
	switch prov {
	case "github":
		if containerID != "" {
			if n, err := strconv.ParseUint(itemID, 10, 64); err == nil && n > 0 {
				seg := ""
				switch itemKind {
				case "pull_request", "pull":
					seg = "pull"
				case "issue":
					seg = "issues"
				}
				if seg != "" {
					base := strings.TrimRight(strings.TrimSpace(string(ref.Channel)), "/")
					if base == "" || strings.EqualFold(base, "https://api.github.com") {
						base = "https://github.com"
					}
					if c, p, k, matched := NormalizeExternalRefKey(fmt.Sprintf("%s/%s/%s/%d", base, containerID, seg, n)); matched {
						return c, p, k, true
					}
				}
			}
		}
	case "gitlab":
		if containerID != "" {
			if n, err := strconv.ParseUint(itemID, 10, 64); err == nil && n > 0 {
				seg := ""
				switch itemKind {
				case "pull_request", "merge_request":
					seg = "-/merge_requests"
				case "issue":
					seg = "-/issues"
				}
				if seg != "" {
					base := strings.TrimRight(strings.TrimSpace(string(ref.Channel)), "/")
					if base == "" {
						base = "https://gitlab.com"
					}
					if c, p, k, matched := NormalizeExternalRefKey(fmt.Sprintf("%s/%s/%s/%d", base, containerID, seg, n)); matched {
						return c, p, k, true
					}
				}
			}
		}
	}
	channel := strings.TrimSpace(string(ref.Channel))
	var b strings.Builder
	b.WriteString(prov)
	if channel != "" {
		b.WriteByte(':')
		b.WriteString(strings.ToLower(channel))
	}
	if containerID != "" {
		b.WriteByte('/')
		if containerKind != "" {
			b.WriteString(containerKind)
			b.WriteByte(':')
		}
		b.WriteString(containerID)
	}
	b.WriteByte('/')
	if itemKind != "" {
		b.WriteString(itemKind)
		b.WriteByte(':')
	}
	b.WriteString(itemID)
	return b.String(), assistantwire.ExternalProvider(prov), assistantwire.ExternalRefKind(itemKind), true
}

func extractRowRefs(row GroupRow) []normalizedGroupRef {
	var out []normalizedGroupRef
	seen := map[string]bool{}
	add := func(key string, prov assistantwire.ExternalProvider, kind assistantwire.ExternalRefKind) {
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, normalizedGroupRef{key: key, provider: prov, kind: kind})
	}
	for _, ref := range row.path {
		if key, prov, kind, ok := CanonicalStructuredRef(ref); ok {
			add(key, prov, kind)
		}
	}
	for _, raw := range row.directURLs {
		if key, prov, kind, ok := NormalizeExternalRefKey(raw); ok {
			add(key, prov, kind)
		}
	}
	for _, text := range row.texts {
		if text == "" {
			continue
		}
		for _, raw := range groupURLRe.FindAllString(text, -1) {
			if key, prov, kind, ok := NormalizeExternalRefKey(raw); ok {
				add(key, prov, kind)
			}
		}
	}
	return out
}

// GroupByExternalRef aggregates rows into lightweight read-only groups keyed by normalized external_ref.
// When filterRef is non-empty, only the group matching the normalized (or exact) filterRef is returned.
func GroupByExternalRef(rows []GroupRow, filterRef string, minItems int) []assistantwire.InboxExternalGroup {
	if minItems < 1 {
		minItems = 1
	}
	wantKey := strings.TrimSpace(filterRef)
	if wantKey != "" {
		if norm, _, _, ok := NormalizeExternalRefKey(wantKey); ok {
			wantKey = norm
		}
	}
	type acc struct {
		group   assistantwire.InboxExternalGroup
		seenIDs map[assistantwire.ExternalInboxItemID]bool
	}
	byKey := map[string]*acc{}
	for _, row := range rows {
		for _, ref := range extractRowRefs(row) {
			if wantKey != "" && ref.key != wantKey {
				continue
			}
			a := byKey[ref.key]
			if a == nil {
				a = &acc{
					group: assistantwire.InboxExternalGroup{
						ExternalRef: ref.key,
						Provider:    ref.provider,
						Kind:        ref.kind,
					},
					seenIDs: map[assistantwire.ExternalInboxItemID]bool{},
				}
				byKey[ref.key] = a
			}
			if a.seenIDs[row.id] {
				continue
			}
			a.seenIDs[row.id] = true
			a.group.Count++
			if row.open {
				a.group.OpenCount++
			}
			if TierRank(row.tier) > TierRank(a.group.HighestTier) {
				a.group.HighestTier = row.tier
			}
			if row.updatedAt.After(a.group.LatestAt) {
				a.group.LatestAt = row.updatedAt
			}
			a.group.Members = append(a.group.Members, assistantwire.InboxExternalGroupMember{
				ID:        row.id,
				Source:    row.source,
				Kind:      assistantwire.InboxItemKind(row.kind),
				Title:     row.title,
				Sender:    row.sender,
				Tier:      row.tier,
				Summary:   row.summary,
				UpdatedAt: row.updatedAt,
				Open:      row.open,
				Version:   row.version,
			})
		}
	}
	out := make([]assistantwire.InboxExternalGroup, 0, len(byKey))
	for _, a := range byKey {
		if a.group.Count < minItems {
			continue
		}
		slices.SortFunc(a.group.Members, func(x, y assistantwire.InboxExternalGroupMember) int {
			return CompareListRows(x.UpdatedAt, string(x.ID), y.UpdatedAt, string(y.ID))
		})
		out = append(out, a.group)
	}
	slices.SortFunc(out, func(x, y assistantwire.InboxExternalGroup) int {
		xOpen, yOpen := x.OpenCount > 0, y.OpenCount > 0
		if xOpen != yOpen {
			if xOpen {
				return -1
			}
			return 1
		}
		if c := y.LatestAt.Compare(x.LatestAt); c != 0 {
			return c
		}
		return cmp.Compare(x.ExternalRef, y.ExternalRef)
	})
	return out
}

// MergeItemTarget names one Inbox row and optional optimistic version in a merge request.
type MergeItemTarget struct {
	id      string
	version string
}

func (t MergeItemTarget) ID() string      { return t.id }
func (t MergeItemTarget) Version() string { return t.version }

// DecodeMergeRequest validates a POST /api/v1/inbox/merge body and writes HTTP errors on failure.
func DecodeMergeRequest(w http.ResponseWriter, r *http.Request, maxRows int, errTooMany error) ([]MergeItemTarget, bool) {
	var in struct {
		Items []struct {
			ID      string `json:"id"`
			Version string `json:"version,omitempty"`
		} `json:"items"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		apierr.Write(w, http.StatusBadRequest, err)
		return nil, false
	}
	switch {
	case len(in.Items) < 2:
		apierr.Write(w, http.StatusBadRequest, i18n.ErrEnglish("inbox-errors.merge_too_few_rows"))
		return nil, false
	case len(in.Items) > maxRows:
		apierr.Write(w, http.StatusRequestEntityTooLarge, errTooMany)
		return nil, false
	}
	out := make([]MergeItemTarget, len(in.Items))
	for i, it := range in.Items {
		out[i] = MergeItemTarget{id: it.ID, version: it.Version}
	}
	return out, true
}

// DecodeUnmergeRequest validates a POST /api/v1/inbox/merge/undo body and writes HTTP errors on failure.
func DecodeUnmergeRequest(w http.ResponseWriter, r *http.Request, errMissing error) (string, bool) {
	var in struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil || in.ID == "" {
		apierr.Write(w, http.StatusBadRequest, errMissing)
		return "", false
	}
	return in.ID, true
}

func clipGroupRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	n := 0
	for i := range s {
		if n == maxRunes {
			return strings.TrimSpace(s[:i])
		}
		n++
	}
	return s
}
