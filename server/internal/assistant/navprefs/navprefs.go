// Package navprefs is the shape of the user's navigation record: the page the apps open on, how the sidebar's pages
// are arranged and how Overview is (docs/protocol/protocol.md "Navigation"). It is the shape alone — the types the
// record decodes into and what the manager checks before it stores one. Its HTTP adapter is navprefshttp.
//
//persona:layer library
package navprefs

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/lazyre"
)

// Record is the navigation projection. A PUT changes only the fields it carries.
type Record struct {
	// Start is the page the apps open on: "" for the default (the main conversation), else a page's key as the web's
	// sidebar names it (`home`, `inbox`, `todos`, …, or `p:<extension>/<page>` for an extension's nav_page).
	Start *string `json:"start,omitempty"`
	// Pages is the sidebar's arrangement, as the web keeps it (web/src/lib/sidebar-pages.ts): a page's key as for Start.
	Pages          *Pages   `json:"pages,omitempty"`
	SidebarOmitted []string `json:"sidebar_omitted,omitzero"`
	// Overview is Overview's extension cards and its own sections as the user arranged them, as the web keeps it
	// (web/src/lib/overview-cards.ts). An empty list explicitly restores the original defaults. Keep it distinct
	// from a missing arrangement so reconnect cannot re-import an old layout or opt into newly added Core entries.
	Overview *[]OverviewPlace `json:"overview,omitempty"`
	// Tabs are the pages pinned to a phone's tab bar (#24479), in order: page keys as for Start. One list for all the
	// user's devices; each takes from the front the pages it has, up to its own room, and skips (keeps) the rest. An
	// empty list is every pin taken off, not "never chosen". Top level, not in Pages: every app writes Pages whole and
	// keeps only the fields it knows, so a field there would be dropped by the next reorder anywhere.
	Tabs *[]string `json:"tabs,omitempty"`
}

// TabsMost: pages pinned to a tab bar. A phone shows two; the rest wait for a device with room or the page.
const TabsMost = 8

// CheckTabs says what in tabs is not of the shape the apps write: page keys as for Start, each once.
func CheckTabs(tabs []string) error {
	if len(tabs) > TabsMost {
		return fmt.Errorf("tabs: at most %d pages", TabsMost)
	}
	seen := make(map[string]bool, len(tabs))
	for _, k := range tabs {
		if k == "" || !ValidStartPage(k) {
			return fmt.Errorf("tabs: %q is not a page's key", k)
		}
		if seen[k] {
			return fmt.Errorf("tabs: %s more than once", k)
		}
		seen[k] = true
	}
	return nil
}

// Check says what a PUT's body is not of the shape the apps write, and that it carries a field at all: the manager
// answers 400 with it (docs/protocol/protocol.md "Navigation").
func (r Record) Check() error {
	if !r.HasLegacyFields() && r.SidebarOmitted == nil {
		return errors.New("start, pages, sidebar_omitted, overview or tabs is required")
	}
	if r.Start != nil && !ValidStartPage(*r.Start) {
		return errors.New("start must be empty, a page's key or p:<extension>/<page>")
	}
	if r.Pages != nil {
		if err := r.Pages.Check(); err != nil {
			return err
		}
	}
	if err := checkSidebarOmitted(r.SidebarOmitted); err != nil {
		return err
	}
	if r.Overview != nil {
		if err := CheckOverview(*r.Overview); err != nil {
			return err
		}
	}
	if r.Tabs != nil {
		return CheckTabs(*r.Tabs)
	}
	return nil
}

func (r Record) HasLegacyFields() bool {
	return r.Start != nil || r.Pages != nil || r.Overview != nil || r.Tabs != nil
}

// Apply stores the fields supplied by the writer and returns those fields for the broadcast. Overview keeps the
// sections a list of only cards does not name (KeepSections).
func (r *Record) Apply(body Record) Record {
	if body.Start != nil {
		r.Start = body.Start
	}
	if body.Pages != nil {
		if body.SidebarOmitted == nil && r.Pages != nil && len(r.SidebarOmitted) != 0 {
			body.Pages = keepOmittedPlaces(*r.Pages, *body.Pages, r.SidebarOmitted)
		}
		r.Pages = body.Pages
	}
	if body.SidebarOmitted != nil {
		body.SidebarOmitted = ProjectSidebarOmitted(body.SidebarOmitted)
		r.SidebarOmitted = body.SidebarOmitted
	}
	if body.Overview != nil {
		var stored []OverviewPlace
		if r.Overview != nil {
			stored = *r.Overview
		}
		kept := KeepSections(stored, *body.Overview)
		body.Overview = &kept
		r.Overview = body.Overview
	}
	if body.Tabs != nil {
		r.Tabs = body.Tabs
	}
	return body
}

// OverviewPlace is one of Overview's cards (an extension's overview_card, docs/extensions/extensions.md "UI slots") as
// the user placed it: the extension's id and the card's, whether it is hidden, and its width: half a row ("" or "half",
// the default) or the whole row ("full"). Or one of Overview's own sections (#10905): its id in Section, whether it
// is hidden, and nothing else. Which cards and sections there are is the apps' business: one the list names that is
// not there now is passed over. New Core entries stay hidden until chosen (web/src/lib/overview-cards.ts).
type OverviewPlace struct {
	Extension string `json:"extension,omitempty"`
	ID        string `json:"id,omitempty"`
	Section   string `json:"section,omitempty"`
	Hidden    bool   `json:"hidden,omitempty"`
	Span      string `json:"span,omitempty"`
}

// OverviewMost: cards and sections in the list, as many as the sidebar's pages.
const OverviewMost = PagesMost

// overviewSection is a section's id: the web's (needs_you, in_progress, …) and, so a newer web's is kept, any of that shape.
var overviewSection = lazyre.New(`^[a-z][a-z0-9_]{0,31}$`)

// The reserved Dashboard owner only emits cards for pages explicitly added to Overview
// (views/pages_overview.go). Keep the exact pair across edits without relaxing extension IDs.
var dashboardCard = lazyre.New(`^g_[0-9a-f]{16}$`)

func validOverviewCard(owner, id string) bool {
	if owner == "-pages" {
		return dashboardCard.MatchString(id)
	}
	return extension.ValidID(owner) && extension.ValidID(id)
}

// CheckOverview says what in cards is not of the shape the apps write: a card's ids as an extension's and a UI
// contribution's (extension.ValidID) and a width of "half" or "full"; a section's id of its shape and no card's fields;
// each card and section once.
func CheckOverview(cards []OverviewPlace) error {
	if len(cards) > OverviewMost {
		return fmt.Errorf("overview: at most %d cards and sections", OverviewMost)
	}
	seen := make(map[string]bool, len(cards))
	for _, c := range cards {
		k := c.Extension + "/" + c.ID
		switch {
		case c.Section != "":
			if !overviewSection.MatchString(c.Section) || c.Extension != "" || c.ID != "" || c.Span != "" {
				return fmt.Errorf("overview: %q is not one of Overview's sections", c.Section)
			}
			k = c.Section // a card's key has a "/"
		case !validOverviewCard(c.Extension, c.ID):
			return fmt.Errorf("overview: %q / %q is not an extension's card", c.Extension, c.ID)
		case c.Span != "" && c.Span != "half" && c.Span != "full":
			return fmt.Errorf("overview: a card's span is half or full, not %q", c.Span)
		}
		if seen[k] {
			return fmt.Errorf("overview: %s more than once", k)
		}
		seen[k] = true
	}
	return nil
}

// KeepSections is what a change to list leaves of Overview: list, unless it names cards and no section while the stored
// one names sections. Such a list comes from an app that does not know the sections (#9745's web): the sections stay
// where they are, the cards take the stored cards' places in list's order, and one the stored list did not have goes
// after the last of them (none: where the cards are by default, last, under the sections, #11147). An empty list
// (Reset) is taken as it is, as is one that would hold more than the most there may be.
func KeepSections(stored, list []OverviewPlace) []OverviewPlace {
	if len(list) == 0 || slices.ContainsFunc(list, func(c OverviewPlace) bool { return c.Section != "" }) ||
		!slices.ContainsFunc(stored, func(c OverviewPlace) bool { return c.Section != "" }) {
		return list
	}
	out := make([]OverviewPlace, 0, len(stored)+len(list))
	next, after := 0, -1
	for _, c := range stored {
		if c.Section == "" {
			if next == len(list) {
				continue
			}
			c, next = list[next], next+1
			after = len(out) + 1
		}
		out = append(out, c)
	}
	if after < 0 {
		after = len(out)
	}
	out = slices.Insert(out, after, list[next:]...)
	if len(out) > OverviewMost {
		return list
	}
	return out
}

// Pages: the pages in the user's order; those switched into the list or put under More; the groups in their
// order ("" is the built-in Pages group, a user's own is "u:<id>", any other an extension's nav_page group) with the
// title the user gave (none: the group's own); the group a page was moved to; and the extensions' groups removed.
type Pages struct {
	Order  []string `json:"order"`
	Shown  []string `json:"shown"`
	Hidden []string `json:"hidden"`
	// More is an explicit visibility choice for the More entry. Nil and true leave it shown.
	More    *bool             `json:"more,omitempty"`
	Groups  []Group           `json:"groups,omitempty"`
	Assign  map[string]string `json:"assign,omitempty"`
	Removed []string          `json:"removed,omitempty"`
}

type Group struct {
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
}

const (
	PagesMost  = 256 // keys in each list, pages moved to a group
	GroupsMost = 32
)

var sidebarGroupID = lazyre.New(`^(?:u:[a-z0-9]{1,16}|[a-z][a-z0-9-]{0,31})$`)

func validGroupID(id string) bool { return id == "" || sidebarGroupID.MatchString(id) }

// Check says what in p is not of the shape the apps write.
func (p *Pages) Check() error {
	for _, list := range [][]string{p.Order, p.Shown, p.Hidden} {
		if len(list) > PagesMost {
			return fmt.Errorf("pages: at most %d keys in a list", PagesMost)
		}
		for _, k := range list {
			if k == "" || !ValidStartPage(k) {
				return fmt.Errorf("pages: %q is not a page's key", k)
			}
		}
	}
	if len(p.Groups) > GroupsMost || len(p.Removed) > GroupsMost {
		return fmt.Errorf("pages: at most %d groups", GroupsMost)
	}
	seen := map[string]bool{}
	for _, g := range p.Groups {
		n := utf8.RuneCountInString(strings.TrimSpace(g.Title))
		if !validGroupID(g.ID) || seen[g.ID] || n > 40 || (strings.HasPrefix(g.ID, "u:") && n == 0) {
			return fmt.Errorf("pages: group %q: a group's id once, and its title at most 40 characters (a user's group has one)", g.ID)
		}
		seen[g.ID] = true
	}
	for _, id := range p.Removed {
		if id == "" || strings.HasPrefix(id, "u:") || !validGroupID(id) {
			return fmt.Errorf("pages: %q is not an extension's group", id)
		}
	}
	if len(p.Assign) > PagesMost {
		return fmt.Errorf("pages: at most %d pages moved to a group", PagesMost)
	}
	for k, id := range p.Assign {
		if k == "" || !ValidStartPage(k) || !validGroupID(id) {
			return fmt.Errorf("pages: %q in group %q", k, id)
		}
	}
	return nil
}

// startPagePattern is a start page's shape: a built-in page's key, or an extension page's `p:<extension>/<page>`. Which
// pages there are is the apps' business (an extension's page comes and goes): an app opens on the default for a key it
// does not know or a page that is not there.
var startPagePattern = lazyre.New(`^(?:[a-z][a-z0-9-]{0,63}|p:[^/\x00-\x20\x7f]{1,128}/[^/\x00-\x20\x7f]{1,128})$`)

func ValidStartPage(s string) bool { return s == "" || startPagePattern.MatchString(s) }
