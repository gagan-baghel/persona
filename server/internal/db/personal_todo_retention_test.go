package db_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr/storage"
)

const todoRetentionSQL = `
	INSERT INTO todo_imports(source,external_id,todo_id,fingerprint,created_at,updated_at)
	VALUES ('reminders','deleted',NULL,'0123456789abcdef.0123456789abcdef.0123456789abcdef','epoch','epoch');
	INSERT INTO todo_source_keys(scope,source,source_key,todo_id) VALUES ('owner','example','deleted','removed');
	INSERT INTO todo_category_assignments(todo_id,category_source) VALUES ('item-00001','manual');
	INSERT INTO todos(id,title,item_type,created_at,updated_at) VALUES ('execution','Summarize','task','epoch','epoch');
	INSERT INTO todo_images(todo_id,id,position,mime,width,height,data) VALUES
		('execution','photo',0,'image/png',1,1,'other'),('item-00001','photo',0,'image/png',1,1,repeat('a',65537)::bytea);
	INSERT INTO task_links(id,task_id,kind,external_ref,created_at,updated_at)
		VALUES ('link','execution','personal_todo','item-00001','epoch','epoch');
	INSERT INTO todo_decisions(id,todo_id,question,choice,created_at) VALUES ('decision','execution','Format','Brief','epoch');
	INSERT INTO todo_context_handoffs(id,operation_id,todo_id,summary) VALUES ('handoff','op','execution','Draft ready');
	INSERT INTO prepared_approvals(interaction_id,created_at,expires_at,family,tool_name,idempotency_token,state,envelope)
		VALUES ('approval','epoch','infinity','appointment','call','unique','pending','{"binding":"booking"}');
	INSERT INTO todo_appointments(installation,installed_at,external_ref,binding,approval_id,projected_todo_id,title,due_at,updated_at)
		VALUES ('calendar','epoch','visit','booking','approval','','Visit','epoch','epoch');
	INSERT INTO appointment_call_receipts(binding,due_at,approval_id,outcome) VALUES ('booking','epoch','approval','quiet');`

// Require the actual linked records, including a standalone booking without
// a todo_id. A deleted join partner must fail even if the task still exists.
func independentHistory(t *testing.T, d *db.DB) string {
	t.Helper()
	var snapshot string
	err := d.QueryRow(t.Context(), `SELECT jsonb_build_array(t,i,l,c,h,p,a,r)::text
		FROM todos t JOIN todo_images i ON i.todo_id=t.id JOIN task_links l ON l.task_id=t.id
		JOIN todo_decisions c ON c.todo_id=t.id JOIN todo_context_handoffs h ON h.todo_id=t.id
		CROSS JOIN todo_appointments a JOIN prepared_approvals p ON p.interaction_id=a.approval_id
		JOIN appointment_call_receipts r ON r.binding=a.binding AND r.approval_id=a.approval_id
		WHERE t.id='execution' AND l.external_ref='item-00001' AND a.todo_id IS NULL AND a.projected_todo_id=''`).Scan(&snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func installTodoArchive(t *testing.T, reg *extension.Registry, dir string) storage.Scope {
	t.Helper()
	preview, err := reg.Preview(t.Context(), dir, "")
	if err != nil {
		t.Fatal(err)
	}
	p, err := reg.Install(t.Context(), preview.ID, preview.Digest, "owner")
	if err != nil {
		t.Fatal(err)
	}
	r := p.Record
	return storage.Scope{Plugin: r.StorageKey(), PublicID: r.ID, InstalledAt: r.InstalledAt, UpdatedAt: r.UpdatedAt, Run: "fixture", Start: true, Granted: r.Granted.Storage}
}

func TestPersonalTodoStorageRetention(t *testing.T) {
	for _, action := range []string{"restore", "purge", "purge-generation"} {
		t.Run(action, func(t *testing.T) {
			ctx := t.Context()
			url := db.TodoInventoryDatabase(t, fmt.Sprintf(todoHistorySQL, 320)+todoRetentionSQL)
			d := todoStorageDB(t, url)
			before := independentHistory(t, d)
			h := readTodoHistory(t, d)
			if len(h.rows) != 322 || len(h.images) != 1 || h.images[0].TodoID != "item-00001" {
				t.Fatal("incorrect history ownership")
			}
			root, dir := t.TempDir(), t.TempDir()
			const manifest = `{"manifest_version":1,"id":"fixture-checklist","version":"1.0.0","name":"Checklist",
				"permissions":{"storage":{"patterns":["state/*","media/*"],"blobs":true}},
				"contributes":{"providers":[{"id":"fixture","name":"Archive","base_url":"https://provider.example.com"}]}}`
			if err := os.WriteFile(filepath.Join(dir, extension.ManifestFile), []byte(manifest), 0600); err != nil {
				t.Fatal(err)
			}
			reg := extension.NewRegistry(root, d, nil, 202611100000)
			scope := installTodoArchive(t, reg, dir)
			h.importInto(t, d, scope, storage.ValueMost)
			if err := reg.Uninstall(ctx, scope.PublicID, true, "owner"); err != nil {
				t.Fatal(err)
			}
			d.Close()
			d = todoStorageDB(t, url)
			reg = extension.NewRegistry(root, d, nil, 202611100000)
			if err := reg.Load(ctx); err != nil {
				t.Fatal(err)
			}
			owner := storage.Scope{Owner: true, PublicID: scope.PublicID, InstalledAt: scope.InstalledAt}
			spaces, err := d.RetainedExtensionStorage(ctx, owner)
			if err != nil || len(spaces) != 1 || spaces[0].Generation.UnixMicro() != scope.InstalledAt.UnixMicro() || spaces[0].Bytes == 0 || reg.Get(scope.PublicID) != nil {
				t.Fatalf("expected one detached space: %v, %v", spaces, err)
			}
			source := spaces[0].ID
			switch action {
			case "restore":
				fresh := installTodoArchive(t, reg, dir)
				initial := todoJSON(t, storage.NewState())
				_, err := d.ExtensionStorage(ctx, fresh, initial, func(data json.RawMessage, _ string) (json.RawMessage, any, bool, error) {
					return data, nil, false, nil
				})
				if err != nil {
					t.Fatal(err)
				}
				todoHistory{}.verify(t, d, fresh)
				restore := func() error {
					return d.RestoreExtensionStorage(ctx, fresh, source, "request", "fingerprint", initial, func(raw json.RawMessage, _ string) (json.RawMessage, any, bool, error) {
						var state storage.State
						if err := json.Unmarshal(raw, &state); err != nil {
							return nil, nil, false, err
						}
						if err := state.Validate(); err != nil {
							return nil, nil, false, err
						}
						state.ReplaceRun("")
						clear(state.Receipts)
						return todoJSON(t, state), nil, true, nil
					})
				}
				if err := restore(); !errors.Is(err, storage.ErrDenied) {
					t.Fatalf("restore without owner: %v", err)
				}
				fresh.Owner = true
				for range 2 {
					if err := restore(); err != nil {
						t.Fatal(err)
					}
				}
				h.verify(t, d, fresh)
			case "purge":
				if err := reg.PurgeRetained(ctx, scope.PublicID, "owner"); err != nil {
					t.Fatal(err)
				}
			case "purge-generation":
				for _, want := range []bool{true, false} {
					got, err := reg.PurgeRetainedSpace(ctx, owner, source, "owner")
					if err != nil || got != want {
						t.Fatalf("purge: %t, %v", got, err)
					}
				}
			}
			if left, err := d.RetainedExtensionStorage(ctx, owner); err != nil || len(left) != 0 {
				t.Fatalf("retained after %s: %v, %v", action, left, err)
			}
			if action != "restore" {
				var left int
				if err := d.QueryRow(ctx, `SELECT count(*) FROM extension_storage_spaces WHERE extension_key=$1`, scope.PublicID).Scan(&left); err != nil || left != 0 {
					t.Fatalf("archive still present after purge: %d spaces, %v", left, err)
				}
			}
			if after := independentHistory(t, d); after != before || !reflect.DeepEqual(readTodoHistory(t, d), h) {
				t.Fatal("source or independent history changed")
			}
		})
	}
}
