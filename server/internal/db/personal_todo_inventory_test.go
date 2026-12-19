package db_test

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extmgr/storage"
)

// Measure independent personal evidence alongside the A-P01 projection.
// A captured task contributes personal data even when marked ScheduleOnly.
// A task with only a deadline stays with its execution history.
func personalTodoInventory(t *testing.T, d *db.DB) ([]string, []string) {
	t.Helper()
	ctx := t.Context()
	rows, err := d.ListTodos(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	fields, err := d.PersonalTodoDetails(ctx, ids)
	if err != nil {
		t.Fatal(err)
	}
	work, err := taskapp.PersonalTodoExecution(ctx, d, ids)
	if err != nil {
		t.Fatal(err)
	}
	var projections []string
	err = d.QueryRow(ctx, `SELECT ARRAY(SELECT todo_id FROM todo_appointments WHERE todo_id IS NOT NULL)`).Scan(&projections)
	if err != nil {
		t.Fatal(err)
	}
	var problems []string
	personal := []string{}
	for _, row := range rows {
		_, captured := fields[row.ID]
		class := taskapp.ClassifyTodo(row, captured, work[row.ID])
		switch {
		case slices.Contains(projections, row.ID):
			if captured || class.HasTask() || !class.HasPersonal() {
				problems = append(problems, "todo_appointments: conflicting projection "+row.ID)
			}
		case !class.HasPersonal():
			if captured {
				problems = append(problems, "pt_items: system row "+row.ID)
			}
		case !class.HasTask() || captured || row.ItemType == db.ItemTypePersonal:
			personal = append(personal, row.ID)
		}
	}
	var conflicts []string
	err = d.QueryRow(ctx, `SELECT ARRAY(
		SELECT format('todo_imports: %s/%s has uncertain owner %s', source, external_id, todo_id)
		FROM todo_imports WHERE todo_id IS NOT NULL AND NOT (todo_id = ANY($1::text[]))
		UNION ALL SELECT format('pt_handoff_receipts: %s/%s has uncertain owner', todo_id, op)
		FROM pt_handoff_receipts WHERE NOT (todo_id = ANY($1))
		UNION ALL SELECT format('todo_imports: %s/%s has an invalid fingerprint', source, external_id)
		FROM todo_imports WHERE fingerprint !~ '^[0-9a-f]{16}([.][0-9a-f]{16}){2}$'
		UNION ALL SELECT format('task_links: %s has %s confirmed targets', external_ref, count(*))
		FROM task_links WHERE kind = $2 AND state = $3 AND external_ref <> task_id
		GROUP BY external_ref HAVING count(*) > 1
		UNION ALL SELECT format('task_links: %s has uncertain source %s', task_id, external_ref)
		FROM task_links WHERE kind = $2 AND state = $3 AND external_ref <> task_id AND NOT (external_ref = ANY($1))
		UNION ALL SELECT format('todo_appointments: %s has mismatched projection %s', binding, projected_todo_id)
		FROM todo_appointments WHERE todo_id <> projected_todo_id)`, personal, db.PersonalTodoLinkKind, db.TaskLinkStateConfirmed).Scan(&conflicts)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(personal)
	return personal, append(problems, conflicts...)
}

// Shared by the source inventory and the page encoding probe.
const personalTodoRecords = `WITH records(kind, owner, payload) AS (
		SELECT 'todos', id, to_jsonb(t) FROM todos t WHERE id = ANY($1)
		UNION ALL SELECT 'pt_items', todo_id, to_jsonb(p) FROM pt_items p WHERE todo_id = ANY($1)
		UNION ALL SELECT 'pt_handoff_receipts', todo_id || '/' || op, to_jsonb(h) FROM pt_handoff_receipts h
		UNION ALL SELECT 'todo_imports', external_id, to_jsonb(i) FROM todo_imports i
		UNION ALL SELECT 'todo_source_keys', source_key, to_jsonb(s) FROM todo_source_keys s
			WHERE todo_id = ANY($1) OR NOT EXISTS (SELECT FROM todos WHERE id = s.todo_id)
		UNION ALL SELECT 'todo_category_assignments', todo_id, to_jsonb(c) FROM todo_category_assignments c WHERE todo_id = ANY($1)
		UNION ALL SELECT 'assistant_external_bindings', todo_target, to_jsonb(b) FROM assistant_external_bindings b WHERE todo_target = ANY($1)
		UNION ALL SELECT 'todo_images', todo_id, to_jsonb(i) - 'data' FROM todo_images i WHERE todo_id = ANY($1)
	)`

// Estimate one entry per source row in UTF-8 JSON. Keep tombstones and
// operation receipts even when no current item or display history shows them.
// Count image bytes separately. Encoded bytes omit keys and envelope overhead.
func personalTodoCapacity(t *testing.T, d *db.DB, ids []string) (map[string]int, []string) {
	t.Helper()
	var counts map[string]int
	var data, encoded, receipts, blobs, largest int
	var problems []string
	err := d.QueryRow(t.Context(), personalTodoRecords+`, sizes AS (
		SELECT kind, owner, octet_length(payload::text) AS bytes FROM records
	), images AS (
		SELECT octet_length(data) AS bytes FROM todo_images WHERE todo_id = ANY($1)
	)
	SELECT (SELECT jsonb_object_agg(kind, n) FROM (SELECT kind, count(*) n FROM sizes GROUP BY kind) s),
		COALESCE(sum(bytes), 0) + (SELECT COALESCE(sum(bytes), 0) FROM images),
		COALESCE(sum(4 * ((bytes + 2) / 3)), 0) + (SELECT COALESCE(sum(4 * ((bytes + 2) / 3)), 0) FROM images),
		(SELECT count(*) FROM pt_items p, jsonb_object_keys(p.material_receipts) WHERE todo_id = ANY($1)),
		(SELECT count(*) FROM images), COALESCE(max(bytes), 0),
		ARRAY(SELECT format('%s/%s: value bytes %s > %s', kind, owner, bytes, $2::int) FROM sizes WHERE bytes > $2)
	FROM sizes`, ids, storage.ValueMost).Scan(&counts, &data, &encoded, &receipts, &blobs, &largest, &problems)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("source rows %v, largest value %d of %d bytes", counts, largest, storage.ValueMost)
	entries := 0
	for _, n := range counts {
		entries += n
	}
	receipts += counts["pt_handoff_receipts"] + counts["todo_imports"] + counts["todo_source_keys"]
	for _, limit := range []struct {
		name     string
		got, max int
	}{
		{"entries", entries, storage.EntriesMost}, {"data bytes", data, storage.DataMost},
		{"encoded bytes", encoded, storage.DocumentMost}, {"blobs", blobs, storage.BlobsMost},
		{"receipts", receipts, storage.ReceiptsMost},
	} {
		t.Logf("%s: %d of %d", limit.name, limit.got, limit.max)
		if limit.got > limit.max {
			problems = append(problems, fmt.Sprintf("%s: %d > %d", limit.name, limit.got, limit.max))
		}
	}
	return counts, problems
}

func TestPersonalTodoInventory(t *testing.T) {
	d := db.TodoInventoryReader(t, `
		INSERT INTO todos(id, title, item_type, due_at, created_at, updated_at) VALUES
			('source', 'Read', 'personal', NULL, 'epoch', 'epoch'), ('target', 'Summarize', 'task', NULL, 'epoch', 'epoch'),
			('deadline', 'Review', 'task', 'epoch', 'epoch', 'epoch'), ('mixed', 'Notes', 'task', NULL, 'epoch', 'epoch'),
			('visit', 'Visit', 'personal', 'epoch', 'epoch', 'epoch'), ('legacy', 'Pack', NULL, NULL, 'epoch', 'epoch'),
			('todo_ask_item', 'Question', NULL, NULL, 'epoch', 'epoch'), ('agent', 'Execute', NULL, NULL, 'epoch', 'epoch');
		INSERT INTO todo_agents(todo_id, machine_id, session_id) VALUES ('agent','box','session');
		INSERT INTO pt_items(todo_id, checklist, material_receipts) VALUES
			('source','[{"id":"step","title":"Read"}]','{"doc":{"url":"https://example.com/report","canonical_ref":"doc"}}'),
			('mixed','[{"id":"step","title":"Read"}]','{}');
		INSERT INTO pt_handoff_receipts(todo_id,op,machine_id,session_id,kind,title,recorded_at) VALUES
			('source','00000000-0000-4000-8000-000000000001','box','first','agent','Read','epoch'),
			('source','00000000-0000-4000-8000-000000000002','box','second','agent','Read',NULL);
		INSERT INTO task_links(id, task_id, kind, external_ref, created_at, updated_at)
			VALUES ('link','target','personal_todo','source','epoch','epoch');
		INSERT INTO todo_category_assignments(todo_id,category_source) VALUES ('legacy','manual');
		INSERT INTO assistant_external_bindings(external_ref,target_kind,target_id) VALUES
			('{"provider":"example"}','todo','source'), ('{"provider":"example"}','todo','target');
		INSERT INTO todo_images(todo_id,id,position,mime,width,height,data) VALUES
			('legacy','photo',0,'image/png',1,1,'abc'), ('target','other',0,'image/png',1,1,'def');
		INSERT INTO todo_source_keys(scope,source,source_key,todo_id) VALUES ('owner','example','old','removed'), ('owner','example','task','target');
		INSERT INTO todo_appointments(installation,installed_at,external_ref,binding,approval_id,todo_id,projected_todo_id,title,due_at,updated_at)
			VALUES ('slot','epoch','visit','binding','approval','visit','visit','Visit','epoch','epoch');
		INSERT INTO appointment_call_receipts(binding,due_at,approval_id,outcome)
			VALUES ('binding','epoch','approval','quiet');`)
	ids, problems := personalTodoInventory(t, d)
	if !slices.Equal(ids, []string{"legacy", "mixed", "source"}) || len(problems) != 0 {
		t.Fatalf("personal candidates %v, unresolved %v", ids, problems)
	}
	counts, problems := personalTodoCapacity(t, d, ids)
	want := map[string]int{"todos": 3, "pt_items": 2, "pt_handoff_receipts": 2, "todo_category_assignments": 1,
		"assistant_external_bindings": 1, "todo_images": 1, "todo_source_keys": 1}
	if !maps.Equal(counts, want) || len(problems) != 0 {
		t.Errorf("source rows %v, want %v, unresolved %v", counts, want, problems)
	}
	// Execution and call evidence stays with the task or booking.
	var owners []string
	err := d.QueryRow(t.Context(), `SELECT ARRAY(
		SELECT external_ref || ' delegated to ' || task_id FROM task_links WHERE kind = $1 AND state = $2
		UNION ALL SELECT a.binding || ' owns ' || r.outcome FROM todo_appointments a
			JOIN appointment_call_receipts r USING (binding,due_at,approval_id)
		UNION ALL SELECT todo_id || ' to ' || session_id || CASE WHEN recorded_at IS NULL THEN ' pending' ELSE ' recorded' END
			FROM pt_handoff_receipts)`, db.PersonalTodoLinkKind, db.TaskLinkStateConfirmed).Scan(&owners)
	slices.Sort(owners)
	if err != nil || !slices.Equal(owners, []string{"binding owns quiet", "source delegated to target", "source to first recorded", "source to second pending"}) {
		t.Errorf("link and receipt owners = %v, %v", owners, err)
	}
}

func TestTodoImportInventory(t *testing.T) {
	const fingerprint = "0123456789abcdef.0123456789abcdef.0123456789abcdef"
	d := db.TodoInventoryReader(t, `
		INSERT INTO todos(id,title,created_at,updated_at) VALUES ('item','Pack','epoch','epoch');
		INSERT INTO todo_imports(source,external_id,todo_id,fingerprint,created_at,updated_at) VALUES
			('reminders','live','item','`+fingerprint+`','epoch','epoch'),
			('reminders','deleted',NULL,'`+fingerprint+`','epoch','epoch');`)
	for external, id := range map[string]string{"live": "item", "deleted": ""} {
		got, seen, err := d.GetTodoImport(t.Context(), db.TodoImportSourceReminders, external)
		if err != nil || !seen || got.TodoID != id || got.Fingerprint != fingerprint {
			t.Errorf("reminders/%s: want seen with owner %q and original fingerprint, got %+v, %t, %v", external, id, got, seen, err)
		}
	}
	ids, problems := personalTodoInventory(t, d)
	counts, excess := personalTodoCapacity(t, d, ids)
	if counts["todos"] != 1 || counts["todo_imports"] != 2 || len(problems)+len(excess) != 0 {
		t.Errorf("live items and retained import keys: %v, %v, %v", counts, problems, excess)
	}
}

func TestPersonalTodoUnclassifiedHistory(t *testing.T) {
	d := db.TodoInventoryReader(t, `
		INSERT INTO todos(id,title,item_type) VALUES ('ask:old','Question',NULL), ('one','First','task'), ('two','Second','task'), ('item','Pack',NULL);
		INSERT INTO pt_items(todo_id) VALUES ('ask:old');
		INSERT INTO todo_imports(source,external_id,todo_id,fingerprint,created_at,updated_at)
			VALUES ('reminders','old','one','broken','epoch','epoch');
		INSERT INTO task_links(id,task_id,kind,external_ref,created_at,updated_at) VALUES
			('a','one','personal_todo','item','epoch','epoch'), ('b','two','personal_todo','item','epoch','epoch'),
			('c','two','personal_todo','missing','epoch','epoch');
		INSERT INTO pt_handoff_receipts(todo_id,op,machine_id,session_id,kind,title)
			VALUES ('one','00000000-0000-4000-8000-000000000001','box','session','agent','Read');
		INSERT INTO todo_appointments(installation,installed_at,external_ref,binding,approval_id,todo_id,projected_todo_id)
			VALUES ('slot','epoch','visit','binding','approval','two','other');`)
	_, problems := personalTodoInventory(t, d)
	slices.Sort(problems)
	want := []string{
		"pt_handoff_receipts: one/00000000-0000-4000-8000-000000000001 has uncertain owner",
		"pt_items: system row ask:old",
		"task_links: item has 2 confirmed targets",
		"task_links: two has uncertain source missing",
		"todo_appointments: binding has mismatched projection other",
		"todo_appointments: conflicting projection two",
		"todo_imports: reminders/old has an invalid fingerprint",
		"todo_imports: reminders/old has uncertain owner one",
	}
	if !slices.Equal(problems, want) {
		t.Errorf("unclassified history = %v, want %v", problems, want)
	}
}

func TestPersonalTodoCapacityDiagnostics(t *testing.T) {
	d := db.TodoInventoryReader(t, `
		INSERT INTO todos(id,title,notes,created_at,updated_at) VALUES ('large','Read',repeat('x',65536),'epoch','epoch');
		INSERT INTO pt_items(todo_id,section,material_receipts)
			VALUES ('large',repeat(chr(233),33000),'{"doc":{"url":"https://example.com"}}');
		INSERT INTO pt_handoff_receipts(todo_id,op,machine_id,session_id,kind,title)
			SELECT 'large', md5(n::text)::uuid, 'box', 'session', 'agent', repeat('x',37000) FROM generate_series(1,256) n;
		INSERT INTO todo_images(todo_id,id,position,mime,width,height,data)
			SELECT 'large', n::text, n, 'image/png', 1, 1, 'abc' FROM generate_series(1,33) n;`)
	_, problems := personalTodoCapacity(t, d, []string{"large"})
	diagnostics := strings.Join(problems, "\n")
	for _, want := range []string{"todos/large: value bytes", "pt_items/large: value bytes", "> 65536",
		"entries: 291 > 256", "data bytes:", "> 8388608", "encoded bytes:", "> 12582912",
		"blobs: 33 > 32", "receipts: 257 > 256"} {
		if !strings.Contains(diagnostics, want) {
			t.Errorf("missing %q in capacity diagnostics %v", want, problems)
		}
	}
}
