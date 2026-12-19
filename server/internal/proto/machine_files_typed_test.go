package proto

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestMachineFileTypedFieldLocks(t *testing.T) {
	var (
		_ MachineFileRootKind   = MachineFileRoot{}.Kind
		_ MachineFileEntryKind  = MachineFileEntry{}.Kind
		_ MachineFileTargetKind = MachineFileEntry{}.TargetKind
		_ MachineFileCreateKind = MachineFileCreateRequest{}.Kind
		_ MachineFileDeleteKind = MachineFileDeleteResponse{}.Kind

		_ MachineFileRootID   = MachineFileRoot{}.ID
		_ MachineFileUploadID = MachineFileUploadAbortRequest{}.UploadID
		_ MachineFileUploadID = MachineFileUploadBeginResponse{}.UploadID
		_ MachineFileUploadID = MachineFileUploadChunkRequest{}.UploadID
		_ MachineFileUploadID = MachineFileUploadChunkResponse{}.UploadID
		_ MachineFileUploadID = MachineFileUploadEndRequest{}.UploadID
	)
}

func TestMachineFileKindClosedSets(t *testing.T) {
	for _, kind := range MachineFileRootKinds {
		if !kind.Valid() {
			t.Fatalf("MachineFileRootKind(%q).Valid() = false, want true", kind)
		}
	}
	for _, kind := range MachineFileEntryKinds {
		if !kind.Valid() {
			t.Fatalf("MachineFileEntryKind(%q).Valid() = false, want true", kind)
		}
	}
	for _, kind := range MachineFileTargetKinds {
		if !kind.Valid() {
			t.Fatalf("MachineFileTargetKind(%q).Valid() = false, want true", kind)
		}
	}
	for _, kind := range MachineFileCreateKinds {
		if !kind.Valid() {
			t.Fatalf("MachineFileCreateKind(%q).Valid() = false, want true", kind)
		}
	}
	for _, kind := range MachineFileDeleteKinds {
		if !kind.Valid() {
			t.Fatalf("MachineFileDeleteKind(%q).Valid() = false, want true", kind)
		}
	}

	counterexamples := []struct {
		name  string
		valid bool
	}{
		{"root", MachineFileRootKind("future-root").Valid()},
		{"entry", MachineFileEntryKind("future-entry").Valid()},
		{"target", MachineFileTargetKind("future-target").Valid()},
		{"empty target", MachineFileTargetKind("").Valid()},
		{"create", MachineFileCreateKind("future-create").Valid()},
		{"delete", MachineFileDeleteKind("future-delete").Valid()},
	}
	for _, tt := range counterexamples {
		if tt.valid {
			t.Fatalf("%s unknown kind was Valid, want false", tt.name)
		}
	}
}

func TestMachineFileIDValidators(t *testing.T) {
	if MachineFileRootID("").Valid() || MachineFileUploadID("").Valid() {
		t.Fatal("empty machine file IDs were Valid, want false")
	}
	if !MachineFileRootID("home").Valid() || !MachineFileUploadID("upload-1").Valid() {
		t.Fatal("non-empty machine file IDs were invalid, want true")
	}
	if got := MachineFileRootID("home").String(); got != "home" {
		t.Fatalf("MachineFileRootID.String() = %q, want home", got)
	}
	if got := MachineFileUploadID("upload-1").String(); got != "upload-1" {
		t.Fatalf("MachineFileUploadID.String() = %q, want upload-1", got)
	}
}

func TestMachineFileTypedJSONByteRoundTrip(t *testing.T) {
	modTime := time.Date(2026, 12, 2, 3, 4, 5, 0, time.UTC)
	tests := []struct {
		name string
		in   any
		want string
	}{
		{
			name: "root",
			in: MachineFileRoot{
				ID:     "future-root-id",
				Label:  "Root",
				Path:   "/root",
				Kind:   "future-root",
				Exists: true,
			},
			want: `{"id":"future-root-id","label":"Root","path":"/root","kind":"future-root","exists":true}`,
		},
		{
			name: "entry",
			in: MachineFileEntry{
				Name:       "link",
				Path:       "/tmp/link",
				Kind:       "future-entry",
				Size:       42,
				Mode:       "-rw-r--r--",
				Perm:       0o644,
				ModTime:    modTime,
				TargetKind: "future-target",
			},
			want: `{"name":"link","path":"/tmp/link","kind":"future-entry","size":42,"mode":"-rw-r--r--","perm":420,"mtime":"2026-12-02T03:04:05Z","target_kind":"future-target"}`,
		},
		{
			name: "create request",
			in: MachineFileCreateRequest{
				Dir:  "/tmp",
				Name: "future.txt",
				Kind: "future-create",
			},
			want: `{"dir":"/tmp","name":"future.txt","kind":"future-create"}`,
		},
		{
			name: "delete response",
			in: MachineFileDeleteResponse{
				Path:          "/tmp/future.txt",
				CanonicalPath: "/tmp/future.txt",
				Kind:          "future-delete",
				Deleted:       true,
			},
			want: `{"path":"/tmp/future.txt","canonical_path":"/tmp/future.txt","kind":"future-delete","deleted":true}`,
		},
		{
			name: "upload begin response",
			in: MachineFileUploadBeginResponse{
				UploadID:   "upload-1",
				Dir:        "/tmp",
				Name:       "file.bin",
				MaxBytes:   1024,
				ChunkBytes: 256,
			},
			want: `{"upload_id":"upload-1","dir":"/tmp","name":"file.bin","max_bytes":1024,"chunk_bytes":256}`,
		},
		{
			name: "upload chunk request",
			in: MachineFileUploadChunkRequest{
				UploadID: "upload-1",
				Offset:   7,
				Data:     []byte("abc"),
			},
			want: `{"upload_id":"upload-1","offset":7,"data":"YWJj"}`,
		},
		{
			name: "upload chunk response",
			in: MachineFileUploadChunkResponse{
				UploadID: "upload-1",
				Written:  10,
			},
			want: `{"upload_id":"upload-1","written":10}`,
		},
		{
			name: "upload end request",
			in:   MachineFileUploadEndRequest{UploadID: "upload-1"},
			want: `{"upload_id":"upload-1"}`,
		},
		{
			name: "upload abort request",
			in:   MachineFileUploadAbortRequest{UploadID: "upload-1"},
			want: `{"upload_id":"upload-1"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw, err := json.Marshal(tt.in)
			if err != nil {
				t.Fatalf("Marshal() error = %v", err)
			}
			if string(raw) != tt.want {
				t.Fatalf("Marshal() = %s, want %s", raw, tt.want)
			}
			decoded := reflect.New(reflect.TypeOf(tt.in))
			if err := json.Unmarshal(raw, decoded.Interface()); err != nil {
				t.Fatalf("Unmarshal() error = %v", err)
			}
			if !reflect.DeepEqual(decoded.Elem().Interface(), tt.in) {
				t.Fatalf("round trip = %#v, want %#v", decoded.Elem().Interface(), tt.in)
			}
			reencoded, err := json.Marshal(decoded.Interface())
			if err != nil {
				t.Fatalf("second Marshal() error = %v", err)
			}
			if string(reencoded) != tt.want {
				t.Fatalf("second Marshal() = %s, want %s", reencoded, tt.want)
			}
		})
	}
}

func TestMachineFileUnknownKindValuesPassThrough(t *testing.T) {
	var root MachineFileRoot
	if err := json.Unmarshal([]byte(`{"id":"root-1","kind":"future-root"}`), &root); err != nil {
		t.Fatalf("root Unmarshal() error = %v", err)
	}
	if root.Kind != "future-root" || root.Kind.Valid() {
		t.Fatalf("root Kind = %q (valid=%t), want raw future-root", root.Kind, root.Kind.Valid())
	}

	var entry MachineFileEntry
	if err := json.Unmarshal([]byte(`{"kind":"future-entry","target_kind":"future-target"}`), &entry); err != nil {
		t.Fatalf("entry Unmarshal() error = %v", err)
	}
	if entry.Kind != "future-entry" || entry.Kind.Valid() {
		t.Fatalf("entry Kind = %q (valid=%t), want raw future-entry", entry.Kind, entry.Kind.Valid())
	}
	if entry.TargetKind != "future-target" || entry.TargetKind.Valid() {
		t.Fatalf("entry TargetKind = %q (valid=%t), want raw future-target", entry.TargetKind, entry.TargetKind.Valid())
	}

	var create MachineFileCreateRequest
	if err := json.Unmarshal([]byte(`{"dir":"/tmp","name":"x","kind":"future-create"}`), &create); err != nil {
		t.Fatalf("create Unmarshal() error = %v", err)
	}
	if create.Kind != "future-create" || create.Kind.Valid() {
		t.Fatalf("create Kind = %q (valid=%t), want raw future-create", create.Kind, create.Kind.Valid())
	}

	var deleted MachineFileDeleteResponse
	if err := json.Unmarshal([]byte(`{"kind":"future-delete"}`), &deleted); err != nil {
		t.Fatalf("delete Unmarshal() error = %v", err)
	}
	if deleted.Kind != "future-delete" || deleted.Kind.Valid() {
		t.Fatalf("delete Kind = %q (valid=%t), want raw future-delete", deleted.Kind, deleted.Kind.Valid())
	}

	passThroughCases := []struct {
		name string
		in   any
		want string
	}{
		{"root", root, `"kind":"future-root"`},
		{"entry", entry, `"kind":"future-entry"`},
		{"entry target", entry, `"target_kind":"future-target"`},
		{"create", create, `"kind":"future-create"`},
		{"delete", deleted, `"kind":"future-delete"`},
	}
	for _, tt := range passThroughCases {
		raw, err := json.Marshal(tt.in)
		if err != nil {
			t.Fatalf("%s Marshal() error = %v", tt.name, err)
		}
		if !strings.Contains(string(raw), tt.want) {
			t.Fatalf("%s Marshal() = %s, want substring %s", tt.name, raw, tt.want)
		}
	}
}

func TestMachineFileNullPreservesScalarStringSemantics(t *testing.T) {
	// A null field keeps the zero value in a fresh struct. encoding/json also leaves a prefilled
	// scalar string unchanged; the named string-backed types must preserve that existing behavior.
	var freshRoot MachineFileRoot
	if err := json.Unmarshal([]byte(`{"id":null,"kind":null}`), &freshRoot); err != nil {
		t.Fatalf("fresh root Unmarshal(null) error = %v", err)
	}
	if freshRoot.ID != "" || freshRoot.Kind != "" {
		t.Fatalf("fresh root after null = %#v, want zero ID and Kind", freshRoot)
	}

	prefilledRoot := MachineFileRoot{ID: "root-1", Kind: MachineFileRootKindHome}
	if err := json.Unmarshal([]byte(`{"id":null,"kind":null}`), &prefilledRoot); err != nil {
		t.Fatalf("prefilled root Unmarshal(null) error = %v", err)
	}
	if prefilledRoot.ID != "root-1" || prefilledRoot.Kind != MachineFileRootKindHome {
		t.Fatalf("prefilled root after null = %#v, want existing scalar values retained", prefilledRoot)
	}

	var freshEntry MachineFileEntry
	if err := json.Unmarshal([]byte(`{"kind":null,"target_kind":null}`), &freshEntry); err != nil {
		t.Fatalf("fresh entry Unmarshal(null) error = %v", err)
	}
	if freshEntry.Kind != "" || freshEntry.TargetKind != "" {
		t.Fatalf("fresh entry after null = %#v, want zero Kind and TargetKind", freshEntry)
	}

	prefilledEntry := MachineFileEntry{Kind: MachineFileEntryKindFile, TargetKind: MachineFileTargetKindFile}
	if err := json.Unmarshal([]byte(`{"kind":null,"target_kind":null}`), &prefilledEntry); err != nil {
		t.Fatalf("prefilled entry Unmarshal(null) error = %v", err)
	}
	if prefilledEntry.Kind != MachineFileEntryKindFile || prefilledEntry.TargetKind != MachineFileTargetKindFile {
		t.Fatalf("prefilled entry after null = %#v, want existing scalar values retained", prefilledEntry)
	}

	var freshCreate MachineFileCreateRequest
	if err := json.Unmarshal([]byte(`{"kind":null}`), &freshCreate); err != nil {
		t.Fatalf("fresh create Unmarshal(null) error = %v", err)
	}
	if freshCreate.Kind != "" {
		t.Fatalf("fresh create Kind after null = %q, want zero", freshCreate.Kind)
	}
	prefilledCreate := MachineFileCreateRequest{Kind: MachineFileCreateKindFile}
	if err := json.Unmarshal([]byte(`{"kind":null}`), &prefilledCreate); err != nil {
		t.Fatalf("prefilled create Unmarshal(null) error = %v", err)
	}
	if prefilledCreate.Kind != MachineFileCreateKindFile {
		t.Fatalf("prefilled create Kind after null = %q, want file", prefilledCreate.Kind)
	}

	var freshDelete MachineFileDeleteResponse
	if err := json.Unmarshal([]byte(`{"kind":null}`), &freshDelete); err != nil {
		t.Fatalf("fresh delete Unmarshal(null) error = %v", err)
	}
	if freshDelete.Kind != "" {
		t.Fatalf("fresh delete Kind after null = %q, want zero", freshDelete.Kind)
	}
	prefilledDelete := MachineFileDeleteResponse{Kind: MachineFileDeleteKindFile}
	if err := json.Unmarshal([]byte(`{"kind":null}`), &prefilledDelete); err != nil {
		t.Fatalf("prefilled delete Unmarshal(null) error = %v", err)
	}
	if prefilledDelete.Kind != MachineFileDeleteKindFile {
		t.Fatalf("prefilled delete Kind after null = %q, want file", prefilledDelete.Kind)
	}

	uploadNulls := []struct {
		name    string
		prefill any
	}{
		{"begin response", &MachineFileUploadBeginResponse{UploadID: "upload-1"}},
		{"chunk request", &MachineFileUploadChunkRequest{UploadID: "upload-1"}},
		{"chunk response", &MachineFileUploadChunkResponse{UploadID: "upload-1"}},
		{"end request", &MachineFileUploadEndRequest{UploadID: "upload-1"}},
		{"abort request", &MachineFileUploadAbortRequest{UploadID: "upload-1"}},
	}
	for _, tt := range uploadNulls {
		t.Run(tt.name, func(t *testing.T) {
			fresh := reflect.New(reflect.TypeOf(tt.prefill).Elem())
			if err := json.Unmarshal([]byte(`{"upload_id":null}`), fresh.Interface()); err != nil {
				t.Fatalf("fresh Unmarshal(null) error = %v", err)
			}
			freshID := fresh.Elem().FieldByName("UploadID")
			if freshID.String() != "" || freshID.Interface().(MachineFileUploadID).Valid() {
				t.Fatalf("fresh UploadID after null = %q, want zero", freshID.String())
			}

			if err := json.Unmarshal([]byte(`{"upload_id":null}`), tt.prefill); err != nil {
				t.Fatalf("prefilled Unmarshal(null) error = %v", err)
			}
			id := reflect.ValueOf(tt.prefill).Elem().FieldByName("UploadID")
			if id.String() != "upload-1" || !id.Interface().(MachineFileUploadID).Valid() {
				t.Fatalf("prefilled UploadID after null = %q, want upload-1 retained", id.String())
			}
		})
	}
}
