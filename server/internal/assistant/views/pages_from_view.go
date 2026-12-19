package views

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/db"
)

// pageFromCard copies the definition returned by one versioned read. The page
// has its own subsequent versions and actions, starting with its owner's Keep.
func (c *Component) pageFromCard(ctx context.Context, pages PageStore, views ViewStore, caller PageCaller, raw json.RawMessage) (*wire.View, json.RawMessage, error) {
	var source struct {
		ID      string `json:"id"`
		Version int64  `json:"version"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&source); err != nil {
		return nil, nil, fmt.Errorf("from_view: provide the live card's id and displayed version: %w", err)
	}
	if !strings.HasPrefix(source.ID, "view_") || source.Version < 1 {
		return nil, nil, errors.New("from_view: provide the id from view_show and the positive version of the card to copy")
	}
	row, err := views.AssistantView(ctx, caller.session, source.ID)
	if errors.Is(err, db.ErrAssistantViewNotFound) || err == nil && (row == nil || !c.host.SameMachine(row.MachineID, caller.machine)) {
		return nil, nil, errors.New("not_found: no such live card in this conversation on this machine")
	}
	if err != nil {
		return nil, nil, err
	}
	if row.Version != source.Version {
		return nil, nil, errors.New("version_conflict: the source card changed; use view_get and review its current contents before drafting")
	}
	// Draft offers also receive view_ IDs. A settled offer can be entirely
	// read-only, so checking for reserved action IDs alone would miss it.
	if _, err := pages.AssistantPageByOffer(ctx, source.ID); err == nil {
		return nil, nil, errors.New("from_view: this card is a dashboard offer; use page get to read the dashboard")
	} else if !errors.Is(err, db.ErrAssistantPageNotFound) {
		return nil, nil, err
	}
	v, stored, err := parsePageView(row.View)
	if err != nil {
		return nil, nil, fmt.Errorf("from_view: %w", err)
	}
	return v, stored, nil
}

// ReadViewHTML extracts the first HTML component body and view title from a version-checked
// live view card in the calling conversation on machine.
func (c *Component) ReadViewHTML(ctx context.Context, machine, conversation, id string, version int64) (string, string, error) {
	if !strings.HasPrefix(id, "view_") || version < 1 {
		return "", "", errors.New("from_view: provide a view_ id and positive version")
	}
	st, err := c.ViewsStore()
	if err != nil {
		return "", "", err
	}
	row, err := st.AssistantView(ctx, conversation, id)
	if errors.Is(err, db.ErrAssistantViewNotFound) || (err == nil && (row == nil || !c.host.SameMachine(row.MachineID, machine))) {
		return "", "", errors.New("not_found: no such live card in this conversation on this machine")
	}
	if err != nil {
		return "", "", err
	}
	if row.Version != version {
		return "", "", errors.New("version_conflict: the source card changed; inspect its latest version first")
	}
	var v wire.View
	if err := json.Unmarshal(row.View, &v); err != nil {
		return "", "", fmt.Errorf("from_view: decode card: %w", err)
	}
	for _, sec := range v.Sections {
		for _, item := range sec.Items {
			if item.Type == wire.ComponentHtml && strings.TrimSpace(item.Html) != "" {
				return item.Html, v.Title, nil
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(v.Pages)) {
		page := v.Pages[name]
		for _, sec := range page.Sections {
			for _, item := range sec.Items {
				if item.Type == wire.ComponentHtml && strings.TrimSpace(item.Html) != "" {
					return item.Html, v.Title, nil
				}
			}
		}
	}
	return "", "", errors.New("from_view: source card does not contain an HTML component")
}
