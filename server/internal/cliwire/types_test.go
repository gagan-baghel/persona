package cliwire

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestChatGroupFlagJSONCodec(t *testing.T) {
	for _, tc := range []struct {
		name      string
		in        string
		wantFlag  ChatGroupFlag
		wantVal   bool
		wantSet   bool
		wantJSON  string
		wantReset bool
	}{
		{
			name:     "absent",
			in:       `{"chat_id":"oc_1"}`,
			wantFlag: ChatGroupUnspecified,
			wantJSON: `{"chat_id":"oc_1"}`,
		},
		{
			name:      "null resets to unspecified",
			in:        `{"chat_id":"oc_1","is_group":null}`,
			wantFlag:  ChatGroupUnspecified,
			wantJSON:  `{"chat_id":"oc_1"}`,
			wantReset: true,
		},
		{
			name:     "true",
			in:       `{"chat_id":"oc_1","is_group":true}`,
			wantFlag: ChatGroupTrue,
			wantVal:  true,
			wantSet:  true,
			wantJSON: `{"chat_id":"oc_1","is_group":true}`,
		},
		{
			name:     "false",
			in:       `{"chat_id":"oc_1","is_group":false}`,
			wantFlag: ChatGroupFalse,
			wantVal:  false,
			wantSet:  true,
			wantJSON: `{"chat_id":"oc_1","is_group":false}`,
		},
	} {
		t.Run("chat/"+tc.name, func(t *testing.T) {
			var chat Chat
			if tc.wantReset {
				chat.IsGroup = ChatGroupTrue
			}
			if err := json.Unmarshal([]byte(tc.in), &chat); err != nil {
				t.Fatalf("unmarshal %s: %v", tc.in, err)
			}
			if chat.IsGroup != tc.wantFlag || !chat.IsGroup.Valid() {
				t.Fatalf("IsGroup = %d, want %d", chat.IsGroup, tc.wantFlag)
			}
			if val, set := chat.IsGroup.Bool(); val != tc.wantVal || set != tc.wantSet {
				t.Fatalf("Bool() = (%v, %v), want (%v, %v)", val, set, tc.wantVal, tc.wantSet)
			}
			out, err := json.Marshal(chat)
			if err != nil {
				t.Fatalf("marshal %+v: %v", chat, err)
			}
			if string(out) != tc.wantJSON {
				t.Fatalf("marshal = %s, want %s", out, tc.wantJSON)
			}
		})

		t.Run("message/"+tc.name, func(t *testing.T) {
			msgIn := strings.Replace(tc.in, `"chat_id":"oc_1"`, `"message_id":"om_1","chat_id":"oc_1"`, 1)
			msgWant := strings.Replace(tc.wantJSON, `"chat_id":"oc_1"`, `"message_id":"om_1","sender":{},"chat_id":"oc_1"`, 1)
			var msg Message
			if tc.wantReset {
				msg.IsGroup = ChatGroupFalse
			}
			if err := json.Unmarshal([]byte(msgIn), &msg); err != nil {
				t.Fatalf("unmarshal %s: %v", msgIn, err)
			}
			if msg.IsGroup != tc.wantFlag {
				t.Fatalf("IsGroup = %d, want %d", msg.IsGroup, tc.wantFlag)
			}
			out, err := json.Marshal(msg)
			if err != nil {
				t.Fatalf("marshal %+v: %v", msg, err)
			}
			if string(out) != msgWant {
				t.Fatalf("marshal = %s, want %s", out, msgWant)
			}
		})
	}

	rawNull, err := json.Marshal(ChatGroupUnspecified)
	if err != nil || string(rawNull) != "null" {
		t.Fatalf("standalone unspecified marshal = %s, %v", rawNull, err)
	}

	for _, bad := range []string{
		`{"chat_id":"oc_1","is_group":"true"}`,
		`{"chat_id":"oc_1","is_group":"SECRET-PAYLOAD"}`,
		`{"chat_id":"oc_1","is_group":1}`,
		`{"chat_id":"oc_1","is_group":0}`,
		`{"chat_id":"oc_1","is_group":{}}`,
		`{"chat_id":"oc_1","is_group":[]}`,
	} {
		var chat Chat
		err := json.Unmarshal([]byte(bad), &chat)
		if err == nil {
			t.Fatalf("malformed input %s unexpectedly succeeded: %+v", bad, chat)
		}
		if strings.Contains(err.Error(), "SECRET-PAYLOAD") {
			t.Fatalf("malformed error leaked payload: %v", err)
		}
	}

	var f ChatGroupFlag
	if err := f.UnmarshalJSON([]byte(" true ")); err != nil || f != ChatGroupTrue {
		t.Fatalf("trimmed direct UnmarshalJSON = %d, %v", f, err)
	}

	invalid := ChatGroupFlag(9)
	if invalid.Valid() {
		t.Fatal("out-of-range ChatGroupFlag reported valid")
	}
	if val, set := invalid.Bool(); val || set {
		t.Fatalf("out-of-range Bool() = (%v, %v), want (false, false)", val, set)
	}
	if _, err := json.Marshal(invalid); err == nil {
		t.Fatal("out-of-range ChatGroupFlag marshaled without error")
	}
}
