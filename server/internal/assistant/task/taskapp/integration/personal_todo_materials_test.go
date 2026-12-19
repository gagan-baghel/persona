package integration_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/kernel"
	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestPersonalTodoFindsMaterialLinksInProse(t *testing.T) {
	title := "Read [design](https://docs.feishu.cn/docx/DocExample?from=chat#heading)"
	notes := "Wiki https://docs.larksuite.com/wiki/WikiExample，" +
		" minutes (https://docs.larkoffice.com/minutes/MinutesExample)。" +
		" Review https://github.com/example/project/pull/7/files)." +
		" MR https://code.example.com/group/project/merge_requests/21?tab=diff&label=(new))." +
		" Skip https://docs.feishu.cn/wiki/space https://feishu.cn.example.com/docx/Fake" +
		" https://example.com/about https://user@example.com/docx/Private"
	receipts, err := taskapp.PersonalTodoMaterials(title, notes, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"https://docs.feishu.cn/docx/DocExample":                                            "https://docs.feishu.cn/docx/DocExample?from=chat#heading",
		"https://docs.larksuite.com/wiki/WikiExample":                                       "https://docs.larksuite.com/wiki/WikiExample",
		"https://docs.larkoffice.com/minutes/MinutesExample":                                "https://docs.larkoffice.com/minutes/MinutesExample",
		"https://github.com/example/project/pull/7/files":                                   "https://github.com/example/project/pull/7/files",
		"https://code.example.com/group/project/merge_requests/21?label=%28new%29&tab=diff": "https://code.example.com/group/project/merge_requests/21?tab=diff&label=(new)",
	}
	got := make(map[string]string, len(receipts))
	for _, receipt := range receipts {
		got[receipt.CanonicalRef] = receipt.URL
		if receipt.ReadRevision != "" || receipt.DigestID != "" || !receipt.VerifiedAt.IsZero() {
			t.Fatalf("discovery claimed a verified read: %+v", receipt)
		}
	}
	if len(receipts) != len(want) || !reflect.DeepEqual(got, want) {
		t.Fatalf("materials = %+v, want %+v", got, want)
	}
	if _, err := taskapp.PersonalTodoMaterialsEdit([]modapi.PersonalTodoMaterialReceipt{{URL: "https://user@example.com/docx/Private"}}); err == nil {
		t.Fatal("a receipt accepted credentials in the URL")
	}
	for _, raw := range []string{`{"receipt":null}`, `{"receipt":[]}`, `{"receipt":1}`, `{"receipt":"receipt"}`} {
		if _, err := taskapp.PersonalTodoMaterials("", "", json.RawMessage(raw)); err == nil || !strings.Contains(err.Error(), "require JSON objects") {
			t.Fatalf("malformed stored receipt %s was not explicitly rejected: %v", raw, err)
		}
	}
}

func TestPersonalTodoMaterialReceiptsMCPRoundTrip(t *testing.T) {
	if !slices.ContainsFunc(kernel.Builtin(), func(module modapi.Module) bool { return module.Info().ID == modapi.PersonalTodosModule }) {
		t.Skip("personal-todos is excluded from this build")
	}
	type personalItemResponse struct {
		Item modapi.PersonalTodo `json:"item"`
	}
	type personalListResponse struct {
		Items []modapi.PersonalTodo `json:"items"`
	}
	database, store := openTerminalTestDB(t)
	mustSeedSetting(t, store.PutSetting(t.Context(), db.ModulesSettingKey, db.ModuleSwitch{Enabled: []string{modapi.PersonalTodosModule}}))
	mustSeedSetting(t, store.PutSetting(t.Context(), "assistant", map[string]any{"main": "owner", "tasks_kernel": true}))
	service := func() *assistant.Service {
		return assistant.New(assistant.Options{
			Hub: inboxHub{}, Store: func() assistant.Store { return store },
			ModulesOff: assistant.ReadModuleSwitch(t.Context(), store, t.Logf),
		})
	}
	todo := func(id assistantwire.TaskID) *db.TodoRow {
		t.Helper()
		row, err := database.GetTodo(t.Context(), id.String())
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	svc := service()
	invoke := func(name, args string) proto.ToolResult {
		t.Helper()
		return svc.Tool(t.Context(), assistant.ToolCall{Name: name, MachineID: "test-machine", SessionID: "owner", Arguments: json.RawMessage(args)})
	}
	call := func(name, args string, out any) string {
		t.Helper()
		result := invoke(name, args)
		if result.IsError || len(result.Content) != 1 {
			t.Fatalf("%s: %+v", name, result)
		}
		raw := result.Content[0].Text
		if err := json.Unmarshal([]byte(raw), out); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return raw
	}
	var created personalItemResponse
	call("personal_todo_create", `{"title":"Review the proposal","notes":"See (https://docs.feishu.cn/wiki/WikiExample). https://github.com/example/project/pull/7",
		"material_receipts":[{"url":"https://docs.feishu.cn/wiki/WikiExample?from=chat","canonical_ref":"https://docs.feishu.cn/docx/DocExample","read_revision":"r1","digest_id":"digest-1","verified_at":"2026-12-11T12:00:00+08:00"}]}`, &created)
	id := string(created.Item.ID)
	if len(created.Item.MaterialReceipts) != 2 || created.Item.MaterialReceipts[0].ReadRevision != "r1" || !created.Item.DoneAt.IsZero() {
		t.Fatalf("created item = %+v", created.Item)
	}
	verifiedAt := created.Item.MaterialReceipts[0].VerifiedAt
	if verifiedAt.IsZero() || verifiedAt.Time() != time.Date(2026, 12, 11, 4, 0, 0, 0, time.UTC) {
		t.Fatalf("verification stamp did not round-trip as UTC: %v", verifiedAt.Time())
	}
	var completed personalItemResponse
	call("personal_todo_complete", `{"id":"`+id+`"}`, &completed)
	if completed.Item.DoneAt.IsZero() {
		t.Fatal("explicit completion was lost")
	}
	completedAt := completed.Item.DoneAt.Time().Truncate(time.Microsecond)

	var initial modapi.PersonalTodoDelegation
	call("personal_todo_delegate", `{"id":"`+id+`"}`, &initial)
	if !reflect.DeepEqual(initial.MaterialReceipts, completed.Item.MaterialReceipts) {
		t.Fatalf("initial delegation = %+v", initial)
	}
	patch := `{"id":"` + id + `","material_receipts":[{"url":"https://docs.feishu.cn/docx/DocExample?from=copy",
		"canonical_ref":"https://docs.feishu.cn/docx/DocExample","read_revision":"r2","digest_id":"digest-2",
		"verified_at":"2026-12-11T05:01:00Z"}]}`
	var updated, replay personalItemResponse
	call("personal_todo_update", patch, &updated)
	call("personal_todo_update", patch, &replay)
	if len(updated.Item.MaterialReceipts) != 2 || updated.Item.MaterialReceipts[0].ReadRevision != "r2" ||
		!reflect.DeepEqual(updated.Item.MaterialReceipts, replay.Item.MaterialReceipts) ||
		!updated.Item.DoneAt.Time().Equal(completedAt) || !replay.Item.DoneAt.Time().Equal(completedAt) {
		t.Fatalf("receipt replay changed checklist or duplicated evidence: %+v %+v", updated.Item, replay.Item)
	}
	bad := `{"id":"` + id + `","material_receipts":[{"url":"https://docs.feishu.cn/wiki/WikiExample"},{"url":"https://docs.feishu.cn/wiki/WikiExample?from=copy"}]}`
	if got := invoke("personal_todo_update", bad); !got.IsError {
		t.Fatalf("duplicate source keys were accepted: %+v", got)
	}
	aliasedBatch := `{"id":"` + id + `","material_receipts":[
		{"url":"https://docs.feishu.cn/wiki/WikiExample","canonical_ref":"https://DOCS.feishu.cn/docx/DocExample?from=copy","read_revision":"r1"},
		{"url":"https://docs.feishu.cn/docx/DocExample","canonical_ref":"https://docs.feishu.cn/docx/DocExample/","read_revision":"r2"}]}`
	var batchUpdated personalItemResponse
	call("personal_todo_update", aliasedBatch, &batchUpdated)
	if !reflect.DeepEqual(batchUpdated.Item.MaterialReceipts, updated.Item.MaterialReceipts) {
		t.Fatalf("aliased batch changed the verified material: %+v", batchUpdated.Item.MaterialReceipts)
	}

	svc = service()
	var listed personalListResponse
	call("personal_todo_list", `{}`, &listed)
	if len(listed.Items) != 1 || !reflect.DeepEqual(listed.Items[0].MaterialReceipts, updated.Item.MaterialReceipts) {
		t.Fatalf("persisted list = %+v", listed.Items)
	}
	var renewed modapi.PersonalTodoDelegation
	call("personal_todo_delegate", `{"id":"`+id+`"}`, &renewed)
	if renewed.TaskID == "" || renewed.TaskID != initial.TaskID ||
		!reflect.DeepEqual(renewed.MaterialReceipts, updated.Item.MaterialReceipts) {
		t.Fatalf("delegation retry lost material or made a new task: %+v", renewed)
	}
	var links assistantwire.TaskLinksReply
	call("task_links", `{"id":"`+renewed.TaskID.String()+`","action":"list"}`, &links)
	if len(links.Links) != 1 || links.Links[0].ExternalRef != id || links.Links[0].Role != "reference" {
		t.Fatalf("delegated links = %+v", links.Links)
	}
	var linked modapi.PersonalTodoDelegation
	if err := json.Unmarshal(links.Links[0].Meta, &linked); err != nil || !reflect.DeepEqual(linked.MaterialReceipts, renewed.MaterialReceipts) {
		t.Fatalf("downstream task link lost receipt fields: %+v, %v", linked, err)
	}
	var retried modapi.PersonalTodoDelegation
	call("personal_todo_delegate", `{"id":"`+id+`"}`, &retried)
	var replayedLinks assistantwire.TaskLinksReply
	call("task_links", `{"id":"`+renewed.TaskID.String()+`","action":"list"}`, &replayedLinks)
	if !reflect.DeepEqual(retried, renewed) || !reflect.DeepEqual(replayedLinks, links) {
		t.Fatalf("delegation with the same receipts changed its result or link: %+v %+v", retried, replayedLinks)
	}
	if task := todo(renewed.TaskID); task.Notes != created.Item.Notes || task.DoneAt != nil {
		t.Fatalf("receipt transfer affected the downstream task's notes or completion: %+v", task)
	}

	var ordinary personalItemResponse
	raw := call("personal_todo_create", `{"title":"Buy apples","notes":"Four apples"}`, &ordinary)
	if strings.Contains(raw, "material_receipts") || !ordinary.Item.DoneAt.IsZero() {
		t.Fatalf("ordinary checklist response = %s", raw)
	}
	var ordinaryTask modapi.PersonalTodoDelegation
	raw = call("personal_todo_delegate", `{"id":"`+string(ordinary.Item.ID)+`"}`, &ordinaryTask)
	if strings.Contains(raw, "material_receipts") || todo(ordinaryTask.TaskID).Notes != "Four apples" {
		t.Fatalf("ordinary delegation response = %s", raw)
	}
}

func TestPersonalTodoMaterialCanonicalBatchOrders(t *testing.T) {
	const wiki = "https://docs.feishu.cn/wiki/WikiExample"
	const doc = "https://docs.feishu.cn/docx/DocExample"
	winner := modapi.PersonalTodoMaterialReceipt{URL: wiki, CanonicalRef: doc, ReadRevision: "r2", DigestID: "digest-2"}
	older := modapi.PersonalTodoMaterialReceipt{URL: doc, CanonicalRef: "https://DOCS.feishu.cn/docx/DocExample/?from=copy", ReadRevision: "r1"}
	padded := winner
	padded.URL = " " + wiki + " "
	padded.ReadRevision = " \nr2\t"
	padded.DigestID = " \tdigest-2\n"
	for _, input := range [][]modapi.PersonalTodoMaterialReceipt{{padded, older}, {older, padded}} {
		raw, err := taskapp.PersonalTodoMaterialsEdit(input)
		if err != nil {
			t.Fatal(err)
		}
		got, err := taskapp.PersonalTodoMaterials("Read "+wiki, "Also at "+doc, raw)
		if err != nil || !reflect.DeepEqual(got, []modapi.PersonalTodoMaterialReceipt{winner}) {
			t.Fatalf("batch starting at %s produced %+v, %v", input[0].URL, got, err)
		}
	}
}

func TestPersonalTodoScheduleOnlyDelegationStoresMaterialReceipts(test *testing.T) {
	if !slices.ContainsFunc(kernel.Builtin(), func(module modapi.Module) bool { return module.Info().ID == modapi.PersonalTodosModule }) {
		test.Skip("personal-todos is excluded from this build")
	}
	ctx := test.Context()
	database, store := openTerminalTestDB(test)
	mustSeedSetting(test, store.PutSetting(ctx, db.ModulesSettingKey, db.ModuleSwitch{Enabled: []string{modapi.PersonalTodosModule}}))
	mustSeedSetting(test, store.PutSetting(ctx, "assistant", map[string]any{"main": "owner", "tasks_kernel": true}))
	const materialURL = "https://docs.feishu.cn/docx/LegacyMaterial"
	sourceIDs := []string{"todo_with_material", "todo_without_material"}
	now := time.Now().UTC()
	for _, id := range sourceIDs {
		row := db.TodoRow{ID: id, Title: "Existing work", ItemType: db.ItemTypePersonal,
			RemindAt: new(now.Add(time.Hour)), CreatedAt: now, UpdatedAt: now}
		if err := database.CreateTodo(ctx, row); err != nil {
			test.Fatal(err)
		}
	}
	repositories, _, err := store.ImportTodoRepositoryLinks(ctx, sourceIDs[0], []string{"https://github.com/example/project/pull/7"}, "explicit")
	if err != nil || len(repositories.Repositories) != 1 || len(repositories.Repositories[0].Links) != 1 {
		test.Fatalf("seed historical repository task signal: %+v, %v", repositories, err)
	}
	if _, err := database.LinkTodoAgent(ctx, sourceIDs[1], "test-machine", "existing-agent", "Existing agent", "", "", "", now); err != nil {
		test.Fatal(err)
	}
	if _, err := database.EditTodo(ctx, sourceIDs[0], db.TodoEdit{PersonalFields: &db.PersonalTodoFieldsEdit{
		MaterialReceipts: json.RawMessage(`{"` + materialURL + `":{"url":"` + materialURL + `","canonical_ref":"` + materialURL + `",
			"read_revision":"r2","digest_id":"digest-2","verified_at":"2026-12-11T08:00:00Z"}}`),
	}}, now); err != nil {
		test.Fatal(err)
	}
	newService := func() *assistant.Service {
		return assistant.New(assistant.Options{
			Hub: inboxHub{}, Store: func() assistant.Store { return store },
			ModulesOff: assistant.ReadModuleSwitch(ctx, store, test.Logf),
		})
	}
	service := newService()
	call := func(name, args string, out any) {
		test.Helper()
		result := service.Tool(ctx, assistant.ToolCall{Name: name, MachineID: "test-machine", SessionID: "owner", Arguments: json.RawMessage(args)})
		if result.IsError || len(result.Content) != 1 {
			test.Fatalf("%s: %+v", name, result)
		}
		if err := json.Unmarshal([]byte(result.Content[0].Text), out); err != nil {
			test.Fatalf("%s: %v", name, err)
		}
	}
	var listed struct {
		Items []modapi.PersonalTodo `json:"items"`
	}
	call("personal_todo_list", `{}`, &listed)
	if len(listed.Items) != 0 {
		test.Fatalf("schedule-only historical items appeared in the personal checklist: %+v", listed.Items)
	}
	for _, id := range sourceIDs {
		var delegated, retried modapi.PersonalTodoDelegation
		args := `{"id":"` + id + `"}`
		call("personal_todo_delegate", args, &delegated)
		call("personal_todo_delegate", args, &retried)
		if delegated.TaskID.String() != id || !reflect.DeepEqual(retried, delegated) {
			test.Fatalf("historical delegation changed its task or receipts: %+v, %+v", delegated, retried)
		}
		links, err := database.TaskLinks().ListForExternalRef(ctx, db.PersonalTodoLinkKind, id, nil)
		if err != nil {
			test.Fatal(err)
		}
		if id == sourceIDs[1] {
			if len(links) != 0 || len(delegated.MaterialReceipts) != 0 {
				test.Fatalf("historical item without material gained a reference or receipt: %+v, %+v", links, delegated)
			}
			continue
		}
		if len(links) != 1 || links[0].TaskID != id || links[0].Role != db.TaskLinkReference() {
			test.Fatalf("historical item lost its task link: %+v", links)
		}
		var linked modapi.PersonalTodoDelegation
		if err := json.Unmarshal(links[0].MetaJSON, &linked); err != nil || !reflect.DeepEqual(linked.MaterialReceipts, delegated.MaterialReceipts) {
			test.Fatalf("stored and returned delegation receipts differ: %+v, %+v, %v", linked, delegated, err)
		}
		if got := linked.MaterialReceipts; len(got) != 1 || got[0].URL != materialURL || got[0].CanonicalRef != materialURL ||
			got[0].ReadRevision != "r2" || got[0].DigestID != "digest-2" || got[0].VerifiedAt.IsZero() {
			test.Fatalf("stored material receipt = %+v", got)
		}
	}
	if rows, err := database.ListTodos(ctx); err != nil || len(rows) != len(sourceIDs) {
		test.Fatalf("historical delegation wrote new work to the ledger: %+v, %v", rows, err)
	}
	sourceID := sourceIDs[0]
	repository := repositories.Repositories[0]
	link := repository.Links[0]
	if _, after, err := store.EditTodoRepositoryLink(ctx, sourceID, repository.RepoID, link.Kind, link.Number, nil); err != nil || len(after.Repositories) != 0 {
		test.Fatalf("remove the final repository task signal: %+v, %v", after, err)
	}
	service = newService()
	call("personal_todo_list", `{}`, &listed)
	if len(listed.Items) != 1 || string(listed.Items[0].ID) != sourceID || listed.Items[0].ScheduleOnly {
		test.Fatalf("released task signal should return source to the checklist: %+v", listed.Items)
	}
	var delegated, retried modapi.PersonalTodoDelegation
	args := `{"id":"` + sourceID + `"}`
	call("personal_todo_delegate", args, &delegated)
	call("personal_todo_delegate", args, &retried)
	links, err := database.TaskLinks().ListForExternalRef(ctx, db.PersonalTodoLinkKind, sourceID, nil)
	if delegated.TaskID == "" || delegated.TaskID.String() == sourceID || !reflect.DeepEqual(delegated, retried) ||
		len(delegated.MaterialReceipts) != 1 || err != nil || len(links) != 1 || links[0].TaskID != delegated.TaskID.String() {
		test.Fatalf("stale self-link diverted new delegation: %+v %+v %+v, %v", delegated, retried, links, err)
	}
}
