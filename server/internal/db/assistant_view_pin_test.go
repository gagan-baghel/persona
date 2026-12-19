package db

import (
	"context"
	"testing"
	"time"
)

// A pinned card (#23000): it reads back with its pin; a newer pinned card in the same conversation takes the pin from
// it in the same transaction, a new version that says so; another conversation's pin stays; the table refuses an
// unknown pin and a second pinned card in one conversation.
func TestAssistantViewPin(t *testing.T) {
	d, ctx := openViews(t), context.Background()
	at := time.Now().UTC().Truncate(time.Microsecond)
	first, f1 := viewRows("view_progress_a", "main", at)
	first.Pin = AssistantViewPinTop
	other, f2 := viewRows("view_progress_c", "elsewhere", at)
	other.Pin = AssistantViewPinTop
	plain, f3 := viewRows("view_plain", "main", at.Add(time.Second))
	for _, x := range []struct {
		v AssistantViewRow
		f FeedRow
	}{{first, f1}, {other, f2}, {plain, f3}} {
		if err := d.CreateAssistantView(ctx, x.v, x.f); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := d.AssistantView(ctx, "main", first.ID); err != nil || got.Pin != AssistantViewPinTop || got.Version != 1 {
		t.Fatalf("the pinned card: %+v %v", got, err)
	}
	second, f4 := viewRows("view_progress_b", "main", at.Add(2*time.Second))
	second.Pin = AssistantViewPinTop
	if err := d.CreateAssistantView(ctx, second, f4); err != nil {
		t.Fatal(err)
	}
	rows, err := d.AssistantViews(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	pins := map[string]string{}
	versions := map[string]int64{}
	for _, r := range rows {
		pins[r.ID], versions[r.ID] = r.Pin, r.Version
	}
	if pins[first.ID] != "" || versions[first.ID] != 2 || pins[second.ID] != AssistantViewPinTop || pins[plain.ID] != "" || versions[plain.ID] != 1 {
		t.Fatalf("after a newer pinned card: pins %v, versions %v", pins, versions)
	}
	if got, _ := d.AssistantView(ctx, "elsewhere", other.ID); got.Pin != AssistantViewPinTop {
		t.Fatalf("another conversation's pin moved: %+v", got)
	}
	keyed, err := d.AssistantViewsByID(ctx, "main", []string{second.ID})
	if err != nil || len(keyed) != 1 || keyed[0].Pin != AssistantViewPinTop {
		t.Fatalf("read by id: %+v %v", keyed, err)
	}
	bad, f5 := viewRows("view_bad", "main", at.Add(3*time.Second))
	bad.Pin = "bottom"
	if err := d.CreateAssistantView(ctx, bad, f5); err == nil {
		t.Fatal("an unknown pin was stored")
	}
	if _, err := d.pool.Exec(ctx, `UPDATE assistant_views SET pin = 'top' WHERE id = $1`, first.ID); err == nil {
		t.Fatal("a second pinned card in one conversation was stored")
	}
	if _, err := d.pool.Exec(ctx, `UPDATE assistant_views SET pin = 'side' WHERE id = $1`, plain.ID); err == nil {
		t.Fatal("the table took a pin it does not know")
	}
}
