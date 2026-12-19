package assistantwire

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Every expected value in spec/fixtures/inbox-offers reads into its generated Go type and writes back as the same JSON
// (#19151): the tristate offers keep false, the closed enums keep their values.
func TestInboxOffersSamplesRoundTrip(t *testing.T) {
	samples := map[string]string{"items.json": "InboxItemOffers", "suggestions.json": "InboxSuggestionOffers", "handoff.json": "InboxHandoffOffers"}
	for file, def := range samples {
		raw, err := os.ReadFile(filepath.Join("..", "..", "..", "spec", "fixtures", "inbox-offers", file))
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Cases []struct {
				Name     string                     `json:"name"`
				Expected map[string]json.RawMessage `json:"expected"`
			} `json:"cases"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		for _, c := range doc.Cases {
			for _, sample := range c.Expected {
				v := inboxOffersDefs[def]()
				d := json.NewDecoder(bytes.NewReader(sample))
				d.DisallowUnknownFields()
				if err := d.Decode(v); err != nil {
					t.Fatalf("%s %s: decode into %s: %v", file, c.Name, def, err)
				}
				out, err := json.Marshal(v)
				if err != nil {
					t.Fatal(err)
				}
				var want, got any
				if err := json.Unmarshal(sample, &want); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(out, &got); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(want, got) {
					t.Errorf("%s %s: round trip\n want %s\n got  %s", file, c.Name, sample, out)
				}
			}
		}
	}
}

// An item from a manager before #19151 has no offers: they read as the default, which a client treats as unknown.
func TestInboxOffersAbsentReadAsUnknown(t *testing.T) {
	var o InboxItemOffers
	if err := json.Unmarshal([]byte(`{"id":"x"}`), &o); err != nil {
		t.Fatal(err)
	}
	if !o.CanReply.IsZero() || !o.CanDraft.IsZero() || o.CanReply.Or(true) != true {
		t.Errorf("absent offers read as %+v", o)
	}
	if out, _ := json.Marshal(o); string(out) != `{}` {
		t.Errorf("unknown offers write %s, want nothing", out)
	}
}

func TestInboxConversationOffersAbsentOnOlderManagers(t *testing.T) {
	const old = `{"presets":[],"targets":[],"more":0}`
	var offer InboxHandoffOffers
	if err := json.Unmarshal([]byte(old), &offer); err != nil {
		t.Fatal(err)
	}
	if offer.Conversations != nil || offer.MoreConversations != nil {
		t.Fatalf("absent conversation offers read as %+v", offer)
	}
	if out, err := json.Marshal(offer); err != nil || string(out) != old {
		t.Fatalf("older manager's offers round trip: %s, %v", out, err)
	}
}
