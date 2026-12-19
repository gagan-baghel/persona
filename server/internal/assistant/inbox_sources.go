package assistant

import (
	"context"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/inboxview"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
)

func inboxSourceFilter(q url.Values) (db.InboxSourceFilter, error) {
	filter := db.InboxSourceFilter{Source: strings.TrimSpace(q.Get("source")), SourceLabel: strings.TrimSpace(q.Get("source_label"))}
	return filter, assistantwire.CheckInboxSourceLabel(filter.SourceLabel)
}

func (s *Service) inboxSourceRoutes() {
	s.handle("GET /api/v1/inbox/sources", func(w http.ResponseWriter, r *http.Request) {
		if !s.inboxUp(w, r) {
			return
		}
		options, err := s.inboxSourceOptions(r.Context(), s.requestLang(r))
		if err != nil {
			s.logf("inbox: source options: %v", err)
			apierr.WriteCode(w, http.StatusServiceUnavailable, assistantwire.CodeInboxUnavailable, errInboxUnavailable)
			return
		}
		apierr.WriteJSON(w, assistantwire.InboxSourceOptions{SourceOptions: options})
	})
}

func (s *Service) inboxSourceOptions(ctx context.Context, lang i18n.Lang) ([]assistantwire.InboxSourceChoice, error) {
	seen := make(map[db.InboxSourceLabel]assistantwire.InboxSourceChoice)
	add := func(source, label string) {
		if source == "" {
			return
		}
		key := db.InboxSourceLabel{Source: source, Label: label}
		if _, ok := seen[key]; ok {
			return
		}
		option := assistantwire.InboxSourceChoice{Source: source, SourceLabel: label}
		switch {
		case label != "":
			option.Name = i18n.InboxSourceLabelName(lang, label)
		case source == inboxPostSource:
			option.Name = i18n.T(lang, "assistant-inbox_post.label")
		}
		seen[key] = option
	}
	cfg := s.inboxConfig(ctx)
	for _, option := range cfg.SourceOptions {
		seen[db.InboxSourceLabel{Source: option.Source}] = option
	}
	for _, source := range []string{inboxPostSource, "lark", "mail"} {
		add(source, "")
	}
	for _, source := range cfg.Extensions {
		add(source, "")
	}
	add(inboxPostSource, i18n.InboxScheduledSourceLabel)
	s.inbox.mu.Lock()
	for _, it := range s.inbox.items {
		add(it.Source, "")
		add(it.Source, it.SourceLabel)
	}
	s.inbox.mu.Unlock()
	if st := s.inboxDB(); st != nil {
		sources, err := st.StoredInboxSources(ctx)
		if err != nil {
			return nil, err
		}
		for _, source := range sources {
			add(source, "")
		}
		labels, err := st.StoredInboxSourceLabels(ctx)
		if err != nil {
			return nil, err
		}
		for _, label := range labels {
			add(label.Source, label.Label)
		}
	}
	sc, err := s.schedule().LockedSchedule(ctx)
	if err != nil {
		return nil, err
	}
	for _, task := range sc.Tasks {
		add(inboxPostSource, task.InboxSource)
	}
	sc.Mu.Unlock()
	return slices.SortedFunc(maps.Values(seen), assistantwire.CompareInboxSourceOptions), nil
}

func (s *Service) inboxPresence(r *http.Request) *assistantwire.InboxStoredSources {
	stored, known := s.inboxStoredSources(r.Context())
	if !known {
		return nil
	}
	return &stored
}

// inboxStoredSources reports every built-in source the manager retains, not only the sources in the bounded list.
// Memory covers changes not saved yet; the store also covers completed history memory no longer holds. A failed store
// read makes the answer unknown, never an empty archive, so clients keep their previous source entries visible.
func (s *Service) inboxStoredSources(ctx context.Context) (assistantwire.InboxStoredSources, bool) {
	b := &s.inbox
	b.mu.Lock()
	out, cached := b.listMemo.current.Sources(len(b.items))
	if !cached {
		for _, it := range b.items {
			inboxview.IncludeSource(&out, it.Source)
		}
	}
	b.mu.Unlock()
	if st := s.inboxDB(); st != nil {
		sources, err := st.StoredInboxSources(ctx)
		if err != nil {
			s.logf("inbox: stored sources: %v", err)
			return assistantwire.InboxStoredSources{}, false
		}
		for _, source := range sources {
			inboxview.IncludeSource(&out, source)
		}
	}
	return out, true
}
