package extension

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// notificationCategoryCheck runs the notification_categories point's Item validator on one item's JSON.
func notificationCategoryCheck(t *testing.T, raw string) (string, error) {
	t.Helper()
	return Points["notification_categories"].Item(json.RawMessage(raw))
}

// categoriesManifest parses a manifest whose contributes.notification_categories are the given item JSON objects, with
// the given permissions fragment (e.g. `"hub": ["notify"]`). The point is declarative, so no runtime is needed.
func categoriesManifest(t *testing.T, version, permissions string, cats ...string) *Manifest {
	t.Helper()
	doc := `{"manifest_version": 1, "id": "cat-demo", "name": "Cat Demo", "version": "` + version + `"`
	if permissions != "" {
		doc += `, "permissions": {` + permissions + `}`
	}
	doc += `, "contributes": {"notification_categories": [` + strings.Join(cats, ", ") + `]}}`
	m, err := Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v\nmanifest: %s", err, doc)
	}
	return m
}

func notificationCategoriesLineOf(lines []PermissionLine) (PermissionLine, bool) {
	i := -1
	for j, line := range lines {
		if line.Key == "notification_categories" {
			i = j
			break
		}
	}
	if i < 0 {
		return PermissionLine{}, false
	}
	return lines[i], true
}

// The point is registered as declarative version 1 with the typed catalog entry, and the bounds match the schema.
func TestNotificationCategoriesPointRegistered(t *testing.T) {
	if got := PointVersions()["notification_categories"]; got != 1 {
		t.Fatalf("PointVersions()[notification_categories] = %d, want 1", got)
	}
	p := Points["notification_categories"]
	if p.Name != "notification_categories" || p.Namespace != "" || p.Version != 1 || p.NeedsRPC || p.NeedsHTTP {
		t.Fatalf("unexpected point registration: %+v", p)
	}
	if catalogItemTypes["notification_categories"] == nil {
		t.Fatal("notification_categories missing from catalogItemTypes")
	}
	if NotificationCategoryTitleMost != 40 || NotificationCategoriesMost != 16 {
		t.Fatalf("bounds = title %d, items %d; want 40 and 16 (manifest.schema.json)",
			NotificationCategoryTitleMost, NotificationCategoriesMost)
	}
}

// Valid categories (every priority value and an omitted priority) are accepted and decoded in manifest order.
func TestNotificationCategoriesPointAccepted(t *testing.T) {
	fortyTitle := strings.Repeat("x", NotificationCategoryTitleMost)
	for _, raw := range []string{
		`{"id": "reminders", "title": "Reminders", "priority": "P2"}`,
		`{"id": "urgent", "title": "Urgent alerts", "priority": "P0"}`,
		`{"id": "digest", "title": "Morning digest", "priority": "P1"}`,
		`{"id": "quiet", "title": "Background news"}`,
		`{"id": "boundary", "title": "` + fortyTitle + `"}`,
	} {
		id, err := notificationCategoryCheck(t, raw)
		if err != nil {
			t.Errorf("accepted category refused: %s: %v", raw, err)
			continue
		}
		if id == "" {
			t.Errorf("accepted category returned no id: %s", raw)
		}
	}

	m := categoriesManifest(t, "1.0.0", `"hub": ["notify"]`,
		`{"id": "reminders", "title": "Reminders", "priority": "P2"}`,
		`{"id": "digest", "title": "Morning digest"}`)
	items := m.NotificationCategories()
	if len(items) != 2 {
		t.Fatalf("NotificationCategories() = %d items, want 2: %+v", len(items), items)
	}
	if items[0].ID != "reminders" || items[0].Title != "Reminders" || items[0].Priority != wire.NotificationPriorityP2 {
		t.Errorf("first category wrong: %+v", items[0])
	}
	if items[1].Priority != "" {
		t.Errorf("omitted priority must decode as the empty value, got %q", items[1].Priority)
	}
	// The generic contributions list and the contribution PUT resolve ids through Manifest.Items, so the point shows
	// up as notification_categories/<id> with the existing switch (can_disable true for installed, non-read-only
	// packages) without any extmgr-specific wiring.
	if got := m.Items("notification_categories"); !slices.Equal(got, []string{"reminders", "digest"}) {
		t.Errorf("Items(notification_categories) = %v, want [reminders digest]", got)
	}
	if key := ContributionKey("notification_categories", items[0].ID.String()); key != "notification_categories/reminders" {
		t.Errorf("ContributionKey = %q", key)
	}
	if got := NotificationCategoryPriority(items[1]); got != wire.NotificationPriorityP1 {
		t.Errorf("default priority = %q, want P1", got)
	}
	if got := NotificationCategoryPriority(items[0]); got != wire.NotificationPriorityP2 {
		t.Errorf("explicit priority = %q, want P2", got)
	}
}

// Every invalid declaration is refused with an error that names the category (or the unknown field).
func TestNotificationCategoriesPointRejected(t *testing.T) {
	longTitle := strings.Repeat("a", NotificationCategoryTitleMost+1)
	for _, tc := range []struct {
		name string
		raw  string
		want string
	}{
		{"missing title", `{"id": "no-title"}`, "title"},
		{"blank title", `{"id": "blank", "title": "   "}`, "title"},
		{"title 41 characters", `{"id": "long", "title": "` + longTitle + `"}`, "title must have 1 to 40"},
		{"bad priority", `{"id": "bad-prio", "title": "Bad priority", "priority": "P3"}`, `priority "P3"`},
		{"lowercase priority", `{"id": "lower", "title": "Lower", "priority": "p0"}`, `priority "p0"`},
		// The generated string type decodes both explicit "" and null to the zero value; presence is read
		// from the raw object so these are refused like any priority outside the P0/P1/P2 enum.
		{"empty priority", `{"id": "empty-prio", "title": "Empty priority", "priority": ""}`, `priority ""`},
		{"null priority", `{"id": "null-prio", "title": "Null priority", "priority": null}`, `priority ""`},
		{"bad id", `{"id": "Bad_ID", "title": "Bad id"}`, "invalid id"},
		{"unknown field", `{"id": "extra", "title": "Extra", "unexpected": true}`, "unknown field"},
		// encoding/json matches struct tags case-insensitively, so a capitalized alias binds to the real tag. The
		// raw key check is case-sensitive and must reject every alias as additionalProperties:false before the
		// per-field enum/presence checks run — including an alias whose value is itself a valid priority.
		{"case-aliased Priority P3", `{"id": "alias-p3", "title": "Alias P3", "Priority": "P3"}`, `unknown field "Priority"`},
		{"case-aliased Priority valid value", `{"id": "alias-p2", "title": "Alias P2", "Priority": "P2"}`, `unknown field "Priority"`},
		{"case-aliased ID", `{"ID": "alias-id", "title": "Alias ID"}`, `unknown field "ID"`},
		{"case-aliased Title", `{"id": "alias-title", "Title": "Alias Title"}`, `unknown field "Title"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, err := notificationCategoryCheck(t, tc.raw)
			if err == nil {
				t.Fatalf("category accepted, want error containing %q (id=%q)", tc.want, id)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.want)
			}
			if tc.want != "unknown field" && !strings.Contains(err.Error(), "notification_categories") {
				t.Fatalf("error does not name the notification_categories point/item: %q", err.Error())
			}
		})
	}
}

// An invalid present priority is an error: the message must tell the author the value is outside the allowed enum
// ("must be one of"), not contradictorily say the rejected value "is one of" P0/P1/P2 (post-merge Round 3 minor).
func TestNotificationCategoriesPriorityErrorWording(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want string
	}{
		{"out of enum", `{"id": "bad-prio", "title": "Bad priority", "priority": "P3"}`,
			`notification_categories bad-prio: priority "P3" must be one of P0, P1, P2`},
		{"explicit empty", `{"id": "empty-prio", "title": "Empty priority", "priority": ""}`,
			`notification_categories empty-prio: priority "" must be one of P0, P1, P2`},
		{"explicit null", `{"id": "null-prio", "title": "Null priority", "priority": null}`,
			`notification_categories null-prio: priority "" must be one of P0, P1, P2`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := notificationCategoryCheck(t, tc.raw)
			if err == nil {
				t.Fatal("Item validator accepted an invalid present priority")
			}
			if err.Error() != tc.want {
				t.Fatalf("error = %q, want exact %q", err.Error(), tc.want)
			}
		})
	}
}

// The manifest-level admission requires the notify scope (or hub_api); the exact preview refusal names the scope.
func TestNotificationCategoriesScopeRequired(t *testing.T) {
	cat := `{"id": "reminders", "title": "Reminders", "priority": "P2"}`

	noScope := `{"manifest_version": 1, "id": "cat-noscope", "name": "Cat No Scope", "version": "1.0.0",
		"contributes": {"notification_categories": [` + cat + `]}}`
	_, err := Parse([]byte(noScope))
	if err == nil {
		t.Fatal("categories without the notify scope or hub_api must be refused")
	}
	want := "contributes.notification_categories needs the notify scope (permissions.hub: [notify])"
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("refusal %q does not contain the exact scope message %q", err.Error(), want)
	}

	// The named scope is enough: the manifest installs and the categories decode.
	withNotify := categoriesManifest(t, "1.0.0", `"hub": ["notify"]`, cat)
	if got := len(withNotify.NotificationCategories()); got != 1 {
		t.Fatalf("hub [notify] manifest: %d categories, want 1", got)
	}

	// The legacy full-hub token is the other accepted grant.
	withHubAPI := categoriesManifest(t, "1.0.0", `"hub_api": true`, cat)
	if got := len(withHubAPI.NotificationCategories()); got != 1 {
		t.Fatalf("hub_api manifest: %d categories, want 1", got)
	}

	// hub_api combined with named scopes does not issue the full token: token issuance grants only permissions.hub,
	// so the raw HubAPI flag must not admit categories without an explicit notify scope (GPT verifier round 2).
	mixedUnrelated := `{"manifest_version": 1, "id": "cat-mixed-other", "name": "Cat Mixed Other", "version": "1.0.0",
		"permissions": {"hub_api": true, "hub": ["inbox.read"]},
		"contributes": {"notification_categories": [` + cat + `]}}`
	if _, err := Parse([]byte(mixedUnrelated)); err == nil {
		t.Fatal("hub_api plus an unrelated named scope must not admit notification categories without notify")
	} else if !strings.Contains(err.Error(), want) {
		t.Fatalf("mixed hub_api + inbox.read refusal %q does not contain the exact scope message %q", err.Error(), want)
	}
	// The admission fix keys off the effective grant: hub_api with named scopes is not FullHub, so token issuance
	// grants only the named scopes (perm.go FullHub).
	mixedGrant := Permissions{HubAPI: true, Hub: []string{ScopeInboxRead}}
	if mixedGrant.FullHub() {
		t.Fatal("hub_api with named scopes must not be the effective full-hub grant")
	}
	if slices.Contains(mixedGrant.Hub, ScopeNotify) {
		t.Fatal("the unrelated named scope fixture must not include notify")
	}

	// The same mixed shape is accepted when the named scopes include notify: the explicit scope is the real grant.
	mixedNotify := categoriesManifest(t, "1.0.0", `"hub_api": true, "hub": ["notify"]`, cat)
	if got := len(mixedNotify.NotificationCategories()); got != 1 {
		t.Fatalf("hub_api plus hub [notify] manifest: %d categories, want 1", got)
	}

	// A different hub scope does not satisfy the requirement.
	otherScope := `{"manifest_version": 1, "id": "cat-otherscope", "name": "Cat Other Scope", "version": "1.0.0",
		"permissions": {"hub": ["inbox.read"]},
		"contributes": {"notification_categories": [` + cat + `]}}`
	if _, err := Parse([]byte(otherScope)); err == nil ||
		!strings.Contains(err.Error(), "needs the notify scope") {
		t.Fatalf("an unrelated hub scope must not satisfy the category requirement, got %v", err)
	}
}

// The install preview carries a "notification_categories" line in en, zh-Hans and ja with the design's exact title
// and every category title joined by the catalog separator, with no unresolved template.
func TestNotificationCategoriesExplainLine(t *testing.T) {
	m := categoriesManifest(t, "1.0.0", `"hub": ["notify"]`,
		`{"id": "reminders", "title": "Reminder alerts", "priority": "P2"}`,
		`{"id": "digest", "title": "Morning digest"}`)
	pin, err := Parse([]byte(schedulePinManifest))
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		if _, ok := notificationCategoriesLineOf(ExplainWith(l, pin, nil)); ok {
			t.Errorf("%s: notification_categories line must be absent without categories", l)
		}
		line, ok := notificationCategoriesLineOf(ExplainWith(l, m, nil))
		if !ok {
			t.Fatalf("%s: no notification_categories permission line", l)
		}
		if want := i18n.T(l, "extension-permissions.notification_categories_title"); line.Title != want {
			t.Errorf("%s title = %q, want %q", l, line.Title, want)
		}
		if strings.Contains(line.Title+line.Detail, "extension-permissions.") || strings.Contains(line.Detail, "{") {
			t.Errorf("%s: unresolved template in line: %+v", l, line)
		}
		wantDetail := strings.Join([]string{"Reminder alerts", "Morning digest"}, permissionText(l, "list_separator"))
		if line.Detail != wantDetail {
			t.Errorf("%s detail = %q, want %q", l, line.Detail, wantDetail)
		}
	}

	// Lock the design section 14 strings exactly.
	wantTitles := map[i18n.Lang]string{
		i18n.En:     "Sends these kinds of alerts",
		i18n.ZhHans: "会发送这几类提醒",
		i18n.Ja:     "次の種類の通知を送信",
	}
	for l, want := range wantTitles {
		if got := permissionText(l, "notification_categories_title"); got != want {
			t.Errorf("%s catalog title = %q, want %q", l, got, want)
		}
	}
}

// The package's l10n notification_categories.<id> titles localize the preview line through the same chain as the
// other contribution titles; the manifest titles stay untouched.
func TestNotificationCategoriesExplainLineL10n(t *testing.T) {
	m := categoriesManifest(t, "1.0.0", `"hub": ["notify"]`,
		`{"id": "reminders", "title": "Reminder alerts", "priority": "P2"}`)
	ts := Translations{i18n.Ja: &Translation{NotificationCategories: map[string]string{"reminders": "リマインダー"}}}
	line := notificationCategoriesLine(i18n.Ja, ts,
		permissionText(i18n.Ja, "notification_categories_title"), m.NotificationCategories())
	if line.Detail != "リマインダー" {
		t.Fatalf("localized detail = %q, want the translated category title", line.Detail)
	}
	if got := ts.NotificationCategoryTitle(i18n.Ja, "missing", "Own title"); got != "Own title" {
		t.Fatalf("a category without a translation keeps its manifest title: %q", got)
	}
	if got := ts.NotificationCategoryTitle(i18n.ZhHans, "reminders", "Reminder alerts"); got != "Reminder alerts" {
		t.Fatalf("zh-Hans without a zh file falls back to the manifest title (English chain skipped): %q", got)
	}
	if m.NotificationCategories()[0].Title != "Reminder alerts" {
		t.Fatal("building the localized line must not mutate the manifest title")
	}
}

// Categories are shown, not agreed to: adding the point to an otherwise identical manifest leaves the consent digest
// byte-identical, does not flip MorePermissions and adds no AddedWith line.
func TestNotificationCategoriesNotConsented(t *testing.T) {
	withoutDoc := `{"manifest_version": 1, "id": "cat-consent", "name": "Cat Consent", "version": "1.0.0",
		"permissions": {"hub": ["notify"]},
		"contributes": {"browser": [{"id": "side", "name": "Side"}]}}`
	withDoc := `{"manifest_version": 1, "id": "cat-consent", "name": "Cat Consent", "version": "1.1.0",
		"permissions": {"hub": ["notify"]},
		"contributes": {"browser": [{"id": "side", "name": "Side"}],
		"notification_categories": [{"id": "reminders", "title": "Reminders", "priority": "P2"}]}}`
	without, err := Parse([]byte(withoutDoc))
	if err != nil {
		t.Fatal(err)
	}
	with, err := Parse([]byte(withDoc))
	if err != nil {
		t.Fatal(err)
	}
	if Digest(with) != Digest(without) {
		t.Fatalf("categories must not enter the consent digest: %s vs %s", Digest(with), Digest(without))
	}

	old := scheduleInstalled(without)
	if MorePermissions(old, with) {
		t.Fatal("adding notification_categories must not require a new consent (MorePermissions)")
	}
	for _, l := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		if line, ok := notificationCategoriesLineOf(AddedWith(l, without, with, nil)); ok {
			t.Fatalf("%s: categories must not appear in the upgrade Added lines: %+v", l, line)
		}
	}
}

// The manifest admits at most NotificationCategoriesMost categories: sixteen unique valid categories parse,
// seventeen are refused by the list limit even though every item passes its own validator.
func TestNotificationCategoriesCountLimit(t *testing.T) {
	cats := func(n int) []string {
		out := make([]string, n)
		for i := 0; i < n; i++ {
			out[i] = fmt.Sprintf(`{"id": "cat%02d", "title": "Category %02d"}`, i, i)
		}
		return out
	}
	// The fixture ids must each pass the item validator and stay unique for 17 entries.
	ids := map[string]bool{}
	for _, c := range cats(NotificationCategoriesMost + 1) {
		id, err := notificationCategoryCheck(t, c)
		if err != nil {
			t.Fatalf("fixture category must pass the item validator: %v (%s)", err, c)
		}
		if ids[id] {
			t.Fatalf("test fixture produced duplicate id %q", id)
		}
		ids[id] = true
	}

	sixteen := categoriesManifest(t, "1.0.0", `"hub": ["notify"]`, cats(NotificationCategoriesMost)...)
	if got := len(sixteen.NotificationCategories()); got != NotificationCategoriesMost {
		t.Fatalf("sixteen categories: %d, want %d", got, NotificationCategoriesMost)
	}

	seventeen := strings.Join(cats(NotificationCategoriesMost+1), ", ")
	doc := `{"manifest_version": 1, "id": "cat-count", "name": "Cat Count", "version": "1.0.0",
		"permissions": {"hub": ["notify"]},
		"contributes": {"notification_categories": [` + seventeen + `]}}`
	_, err := Parse([]byte(doc))
	if err == nil {
		t.Fatal("seventeen unique valid categories must be refused by the count limit")
	}
	if !strings.Contains(err.Error(), "at most 16 categories") ||
		!strings.Contains(err.Error(), "contributes.notification_categories") {
		t.Fatalf("seventeen-category error must name the count and point, got: %v", err)
	}
}

// The Parse/preview admission gate must refuse a present priority the schema enum does not allow. In particular,
// an explicit empty string and JSON null decode to the same empty Go value as an omitted property; the raw-presence
// check in the Item validator keeps them distinct so they are not silently defaulted to P1.
func TestNotificationCategoriesExplicitInvalidPriorityParse(t *testing.T) {
	for _, tc := range []struct {
		name         string
		priorityJSON string
	}{
		{"empty string", `""`},
		{"null", `null`},
		{"out of enum", `"P3"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := `{"manifest_version": 1, "id": "cat-bad-priority", "name": "Cat Bad Priority", "version": "1.0.0",
				"permissions": {"hub": ["notify"]},
				"contributes": {"notification_categories": [
					{"id": "reminders", "title": "Reminders", "priority": ` + tc.priorityJSON + `}]}}`
			_, err := Parse([]byte(doc))
			if err == nil {
				t.Fatalf("Parse accepted explicit priority %s; want refusal", tc.priorityJSON)
			}
			if !strings.Contains(err.Error(), "priority") || !strings.Contains(err.Error(), "must be one of") || !strings.Contains(err.Error(), "P0, P1, P2") {
				t.Fatalf("Parse error %q must name the invalid priority with the correct 'must be one of' wording and the allowed values", err.Error())
			}
		})
	}

	// The omitted property is still accepted and reads as the P1 default through the typed projection.
	m := categoriesManifest(t, "1.0.0", `"hub": ["notify"]`,
		`{"id": "reminders", "title": "Reminders"}`)
	items := m.NotificationCategories()
	if len(items) != 1 {
		t.Fatalf("omitted-priority manifest: %d categories, want 1", len(items))
	}
	if items[0].Priority != "" {
		t.Fatalf("omitted priority must decode as the empty value, got %q", items[0].Priority)
	}
	if got := NotificationCategoryPriority(items[0]); got != wire.NotificationPriorityP1 {
		t.Fatalf("omitted priority default = %q, want P1", got)
	}
}

// Case-aliased keys must be refused at Manifest Parse admission, not just at the Item validator. Go's JSON decoder
// matches "Priority" to the `priority` tag case-insensitively while the raw presence lookup only sees exact
// "priority", which let an out-of-enum "P3" bypass validation at head 4f3e240506 (GPT verifier blocking finding).
// The schema declares additionalProperties:false with case-sensitive keys, so every alias is rejected even when the
// aliased value itself is a legal priority.
func TestNotificationCategoriesCaseAliasKeysRejectedParse(t *testing.T) {
	for _, tc := range []struct {
		name string
		item string
		key  string
	}{
		{"Priority with out-of-enum value", `{"id": "reminders", "title": "Reminders", "Priority": "P3"}`, `"Priority"`},
		{"Priority with valid value", `{"id": "reminders", "title": "Reminders", "Priority": "P2"}`, `"Priority"`},
		{"ID alias", `{"ID": "reminders", "title": "Reminders", "priority": "P2"}`, `"ID"`},
		{"Title alias", `{"id": "reminders", "Title": "Reminders", "priority": "P2"}`, `"Title"`},
		{"lowercase-folded priority tag variant", `{"id": "reminders", "title": "Reminders", "PRIORITY": "P2"}`, `"PRIORITY"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := `{"manifest_version": 1, "id": "cat-alias", "name": "Cat Alias", "version": "1.0.0",
				"permissions": {"hub": ["notify"]},
				"contributes": {"notification_categories": [` + tc.item + `]}}`
			m, err := Parse([]byte(doc))
			if err == nil {
				t.Fatalf("Parse accepted case-aliased category %s; want an unknown-field refusal (parsed=%+v)", tc.item, m.NotificationCategories())
			}
			if !strings.Contains(err.Error(), "unknown field") {
				t.Fatalf("Parse error %q must report an unknown field", err.Error())
			}
			if !strings.Contains(err.Error(), tc.key) {
				t.Fatalf("Parse error %q must name the aliased key %s", err.Error(), tc.key)
			}
			if !strings.Contains(err.Error(), "contributes.notification_categories") {
				t.Fatalf("Parse error %q must name the notification_categories point", err.Error())
			}
		})
	}

	// The exact lowercase key with an out-of-enum value is still caught by the priority enum check, and the exact
	// lowercase valid manifest still parses: the key gate must not change normal admission.
	badExact := `{"manifest_version": 1, "id": "cat-exact-bad", "name": "Cat Exact Bad", "version": "1.0.0",
		"permissions": {"hub": ["notify"]},
		"contributes": {"notification_categories": [
			{"id": "reminders", "title": "Reminders", "priority": "P3"}]}}`
	if _, err := Parse([]byte(badExact)); err == nil ||
		!strings.Contains(err.Error(), `priority "P3"`) {
		t.Fatalf("exact lowercase priority P3 must still be refused by the enum check, got %v", err)
	}

	goodExact := categoriesManifest(t, "1.0.0", `"hub": ["notify"]`,
		`{"id": "reminders", "title": "Reminders", "priority": "P2"}`)
	if got := goodExact.NotificationCategories(); len(got) != 1 || got[0].Priority != wire.NotificationPriorityP2 {
		t.Fatalf("exact lowercase valid category must still parse, got %+v", goodExact.NotificationCategories())
	}
}
