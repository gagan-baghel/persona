package memoryapp

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

type qaInsert struct {
	extension string
	ids       []string
	row       proto.AssistantMemoryDelivery
}

type qaDeliveryStore struct {
	inserts   []qaInsert
	deleted   []time.Time
	queryExt  string
	query     proto.AssistantMemoryDeliveriesParams
	rows      []proto.AssistantMemoryDelivery
	insertErr error
}

func (s *qaDeliveryStore) InsertAssistantMemoryDelivery(_ context.Context, extensionID string, entryIDs []string, row proto.AssistantMemoryDelivery) error {
	if s.insertErr != nil {
		return s.insertErr
	}
	s.inserts = append(s.inserts, qaInsert{extension: extensionID, ids: append([]string(nil), entryIDs...), row: row})
	return nil
}

func (s *qaDeliveryStore) ListAssistantMemoryDeliveries(_ context.Context, extensionID string, p proto.AssistantMemoryDeliveriesParams) ([]proto.AssistantMemoryDelivery, error) {
	s.queryExt, s.query = extensionID, p
	return s.rows, nil
}

func (s *qaDeliveryStore) DeleteAssistantMemoryDeliveriesBefore(_ context.Context, before time.Time) error {
	s.deleted = append(s.deleted, before)
	return nil
}

func TestRecordDeliveriesStoresOnlyIDsAndMetadata(t *testing.T) {
	st := &qaDeliveryStore{}
	at := time.Date(2026, 12, 7, 18, 0, 0, 0, time.UTC)
	row := proto.AssistantMemoryDelivery{DeliveredAt: at, ConversationID: "qa-conversation", Actor: "main", Space: "qa-space", Project: "qa-project", Scene: "standing"}
	secret := "qa-secret-entry-body-that-must-never-be-stored"
	entries := []proto.AssistantEntry{
		{ID: proto.AssistantEntryID(ExtensionEntryIDPrefix + "qa-b"), Text: secret, MemoryExtension: "qa-memory"},
		{ID: proto.AssistantEntryID(ExtensionEntryIDPrefix + "qa-a"), Text: secret, MemoryExtension: "qa-memory"},
		{ID: proto.AssistantEntryID(ExtensionEntryIDPrefix + "qa-no-source"), Text: secret},
		{ID: "qa-ledger-entry", Text: secret, MemoryExtension: "qa-memory"},
	}
	if err := RecordDeliveries(context.Background(), st, row, entries); err != nil {
		t.Fatal(err)
	}
	if len(st.inserts) != 1 {
		t.Fatalf("inserts = %d, want 1", len(st.inserts))
	}
	in := st.inserts[0]
	if in.extension != "qa-memory" || strings.Join(in.ids, ",") != "qa-a,qa-b" {
		t.Fatalf("insert = %q %v", in.extension, in.ids)
	}
	if in.row.ConversationID != "qa-conversation" || in.row.Actor != "main" || in.row.Space != "qa-space" ||
		in.row.Project != "qa-project" || in.row.Scene != "standing" || !in.row.DeliveredAt.Equal(at) {
		t.Fatalf("row metadata = %+v", in.row)
	}
	encoded, _ := json.Marshal(in.row)
	if strings.Contains(string(encoded), secret) || strings.Contains(string(encoded), "qa-secret") {
		t.Fatalf("journal row contains entry text: %s", encoded)
	}
	if len(st.deleted) != 1 || !st.deleted[0].Equal(at.AddDate(0, 0, -DeliveryRetentionDays)) {
		t.Fatalf("retention cutoff = %v", st.deleted)
	}
}

func TestRecordDeliveriesChunksLargeRounds(t *testing.T) {
	st := &qaDeliveryStore{}
	entries := make([]proto.AssistantEntry, 0, deliveryInsertChunk+1)
	for i := range deliveryInsertChunk + 1 {
		entries = append(entries, proto.AssistantEntry{
			ID:              proto.AssistantEntryID(ExtensionEntryIDPrefix + "qa-" + strconv.Itoa(i)),
			MemoryExtension: "qa-memory",
		})
	}
	if err := RecordDeliveries(context.Background(), st, proto.AssistantMemoryDelivery{DeliveredAt: qaNow}, entries); err != nil {
		t.Fatal(err)
	}
	if len(st.inserts) != 2 || len(st.inserts[0].ids) != deliveryInsertChunk || len(st.inserts[1].ids) != 1 {
		t.Fatalf("chunks = %d (%d, %d)", len(st.inserts), len(st.inserts[0].ids), len(st.inserts[1].ids))
	}
}

func TestValidateDeliveryParams(t *testing.T) {
	since := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	until := since.Add(24 * time.Hour)
	valid := func() proto.AssistantMemoryDeliveriesParams {
		return proto.AssistantMemoryDeliveriesParams{EntryIDs: []proto.AssistantMemoryEntryID{"qa-entry-1"}, Since: since}
	}
	cases := []struct {
		name    string
		mutate  func(*proto.AssistantMemoryDeliveriesParams)
		wantErr bool
	}{
		{"valid and default limit", func(p *proto.AssistantMemoryDeliveriesParams) {}, false},
		{"empty ids", func(p *proto.AssistantMemoryDeliveriesParams) { p.EntryIDs = nil }, true},
		{"too many ids", func(p *proto.AssistantMemoryDeliveriesParams) {
			p.EntryIDs = make([]proto.AssistantMemoryEntryID, deliveryQueryIDsMost+1)
		}, true},
		{"invalid id", func(p *proto.AssistantMemoryDeliveriesParams) {
			p.EntryIDs = []proto.AssistantMemoryEntryID{"bad id with spaces"}
		}, true},
		{"missing since", func(p *proto.AssistantMemoryDeliveriesParams) { p.Since = time.Time{} }, true},
		{"until before since", func(p *proto.AssistantMemoryDeliveriesParams) { p.Until = since }, true},
		{"valid until", func(p *proto.AssistantMemoryDeliveriesParams) { p.Until = until }, false},
		{"limit too large", func(p *proto.AssistantMemoryDeliveriesParams) { p.Limit = deliveryQueryLimitMost + 1 }, true},
		{"negative limit", func(p *proto.AssistantMemoryDeliveriesParams) { p.Limit = -1 }, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := valid()
			tc.mutate(&p)
			err := ValidateDeliveryParams(&p)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if err == nil && p.Limit != 100 && tc.name == "valid and default limit" {
				t.Fatalf("default limit = %d", p.Limit)
			}
		})
	}
}

func TestQueryDeliveriesUsesCallerExtension(t *testing.T) {
	st := &qaDeliveryStore{rows: []proto.AssistantMemoryDelivery{{ConversationID: "qa-conversation"}}}
	p := proto.AssistantMemoryDeliveriesParams{EntryIDs: []proto.AssistantMemoryEntryID{"qa-entry"}, Since: qaNow.Add(-time.Hour)}
	out, err := QueryDeliveries(context.Background(), st, "qa-memory", p)
	if err != nil {
		t.Fatal(err)
	}
	if st.queryExt != "qa-memory" {
		t.Fatalf("queried extension = %q", st.queryExt)
	}
	if len(out.Deliveries) != 1 || out.RetentionDays != DeliveryRetentionDays {
		t.Fatalf("result = %+v", out)
	}
	if _, err := QueryDeliveries(context.Background(), st, "", p); err == nil {
		t.Fatal("empty caller extension was accepted")
	}
	if _, err := QueryDeliveries(context.Background(), nil, "qa-memory", p); err == nil {
		t.Fatal("nil store was accepted")
	}
}

func TestRecordDeliveriesReturnsStoreError(t *testing.T) {
	want := errors.New("qa insert failed")
	st := &qaDeliveryStore{insertErr: want}
	err := RecordDeliveries(context.Background(), st, proto.AssistantMemoryDelivery{DeliveredAt: qaNow}, []proto.AssistantEntry{
		{ID: proto.AssistantEntryID(ExtensionEntryIDPrefix + "qa-a"), MemoryExtension: "qa-memory"},
	})
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, want %v", err, want)
	}
}
