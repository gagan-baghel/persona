package larkcli

import (
	"encoding/json"
	"github.com/nwverse/persona/server/internal/connectorwire"
	adapter "github.com/nwverse/persona/server/internal/modules/lark/larkcli"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMessageImageSourceProjections(t *testing.T) {
	for _, raw := range []string{`{"image_key":"img_example"}`, `"{\"image_key\":\"img_example\"}"`, `"[Image: img_example]"`} {
		m := adapter.Message{MessageID: "om_example", MsgType: "image", Content: json.RawMessage(raw)}
		got := messageImage(m)
		if len(got) != 1 || got[0].Ref != "om_example/img_example" || got[0].Kind != "image" {
			t.Fatalf("%s: %+v", raw, got)
		}
		m.Deleted = true
		if len(messageImage(m)) != 0 {
			t.Fatal("deleted image advertised")
		}
	}
	for _, raw := range []string{`{"image_key":"https://example.com/image"}`, `"[Image: img_../../secret]"`, `"[Image: img_example] extra"`, `"image"`} {
		if got := messageImage(adapter.Message{MessageID: "om_example", MsgType: "image", Content: json.RawMessage(raw)}); len(got) != 0 {
			t.Fatalf("unsafe media: %+v", got)
		}
	}
}

func TestMediaVerifiesMessageResourceBeforeDownload(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "cli")
	log := filepath.Join(dir, "download")
	script := `#!/bin/sh
if [ "$2" = +messages-mget ]; then
 printf '%s' '{"messages":[{"message_id":"om_example","chat_id":"oc_example","chat_type":"p2p","msg_type":"image","content":{"image_key":"img_example"}}]}'
 exit 0
fi
if [ "$2" = +messages-resources-download ]; then
 printf called >> "$IMAGE_DOWNLOAD_LOG"
 while [ "$#" -gt 0 ]; do
  if [ "$1" = --output ]; then shift; output="$1"; fi
  shift
 done
 printf '\211PNG\r\n\032\nexample' > "$output"
 printf '{"ok":true}'
 exit 0
fi
exit 1
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("IMAGE_DOWNLOAD_LOG", log)
	c := NewWithRunner(adapter.NewRunner(bin, "", 0))
	for _, ref := range []string{"om_example/img_other", "om_example/../../secret", "https://example.com"} {
		if _, err := c.Media(t.Context(), ref); err == nil {
			t.Fatal("unverified resource accepted", ref)
		}
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatal("invalid reference triggered download")
	}
	got, err := c.Media(t.Context(), "om_example/img_example")
	if err != nil || got.Mime != "image/png" || len(got.Data) == 0 {
		t.Fatalf("%+v %v", got, err)
	}
	c.inboxExcludeDirectChats = true
	if _, err := c.Media(t.Context(), "om_example/img_example"); err == nil {
		t.Fatal("excluded chat exposed")
	}
	calls, _ := os.ReadFile(log)
	if string(calls) != "called" {
		t.Fatal("excluded chat triggered another download")
	}
}

func TestThreadProjectsImageInsteadOfPlaceholder(t *testing.T) {
	c := testConnector(t, "inbox_followup")
	path := filepath.Join(t.TempDir(), "messages.json")
	if err := os.WriteFile(path, []byte(`{"messages":[{"message_id":"om_example","chat_id":"oc_example_dm","msg_type":"image","content":"[Image: img_example]"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LARKCLI_FAKE_CONTEXT", path)
	page, err := c.Thread(t.Context(), "larkcli:chat:oc_example_dm", "", 10)
	if err != nil || len(page.Messages) != 1 {
		t.Fatalf("%+v %v", page, err)
	}
	m := page.Messages[0]
	if m.Text != "" || len(m.Media) != 1 || m.Media[0].Ref != "om_example/img_example" {
		t.Fatalf("placeholder survived: %+v", m)
	}
}

func TestInboxRestoresRetainedImagePreviewOnUpgrade(t *testing.T) {
	store := &inboxStateStore{}
	seed := inboxTestConnector(t, "inbox")
	seed.SetStateStore(store)
	if _, err := seed.Poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	var saved persistedInboxThings
	if err := json.Unmarshal(store.raw[inboxThingsKey], &saved); err != nil {
		t.Fatal(err)
	}
	const thread = "larkcli:chat:oc_legacy"
	saved.Things[thread] = connectorwire.InboxThing{Thread: thread, Last: "om_legacy", Preview: "[Image: img_legacy]"}
	saved.Things["text"] = connectorwire.InboxThing{Thread: "text", Last: "om_text", Preview: "An ordinary message"}
	raw, err := json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	store.raw[inboxThingsKey] = raw
	c := inboxTestConnector(t, "inbox")
	c.SetStateStore(store)
	log := filepath.Join(t.TempDir(), "calls")
	t.Setenv("LARKCLI_FAKE_LOG", log)
	// All source moves are already seen: only the retained media upgrade can emit a change.
	if moved, err := c.Poll(t.Context()); err != nil || !moved {
		t.Fatalf("upgrade moved=%v err=%v", moved, err)
	}
	got := inboxThings(t, c)[thread]
	if got.Last != "om_legacy" || len(got.PreviewMedia) != 1 || got.PreviewMedia[0].Ref != "om_legacy/img_legacy" {
		t.Fatalf("retained image not upgraded: %+v", got)
	}
	var persisted persistedInboxThings
	if err := json.Unmarshal(store.raw[inboxThingsKey], &persisted); err != nil {
		t.Fatal(err)
	}
	if len(persisted.Things[thread].PreviewMedia) != 1 || len(persisted.Things["text"].PreviewMedia) != 0 {
		t.Fatal("upgrade not persisted or text became media")
	}
	if moved, err := c.Poll(t.Context()); err != nil || moved {
		t.Fatalf("same media re-emitted: moved=%v err=%v", moved, err)
	}
	calls, _ := os.ReadFile(log)
	if strings.Contains(string(calls), "+messages-mget") || strings.Contains(string(calls), "+messages-resources-download") {
		t.Fatal("upgrade read or downloaded historical messages")
	}
}

func TestMediaEnforcesChatModeAndIsGroupVisibility(t *testing.T) {
	cases := []struct {
		name           string
		msgJSON        string
		invalidManaged bool
		wantAllowed    bool
	}{
		{
			name:        "group chat_type with p2p chat_mode is excluded",
			msgJSON:     `{"message_id":"om_case","chat_id":"oc_case","chat_type":"group","chat_mode":"p2p","msg_type":"image","content":{"image_key":"img_case"}}`,
			wantAllowed: false,
		},
		{
			name:        "group chat_type with is_group false is excluded",
			msgJSON:     `{"message_id":"om_case","chat_id":"oc_case","chat_type":"group","is_group":false,"msg_type":"image","content":{"image_key":"img_case"}}`,
			wantAllowed: false,
		},
		{
			name:        "private chat_type with group chat_mode is allowed",
			msgJSON:     `{"message_id":"om_case","chat_id":"oc_case","chat_type":"private","chat_mode":"group","msg_type":"image","content":{"image_key":"img_case"}}`,
			wantAllowed: true,
		},
		{
			name:        "private chat_type with is_group true is allowed",
			msgJSON:     `{"message_id":"om_case","chat_id":"oc_case","chat_type":"private","is_group":true,"msg_type":"image","content":{"image_key":"img_case"}}`,
			wantAllowed: true,
		},
		{
			name:           "invalid managed visibility still rejects group image",
			msgJSON:        `{"message_id":"om_case","chat_id":"oc_case","chat_type":"group","chat_mode":"group","is_group":true,"msg_type":"image","content":{"image_key":"img_case"}}`,
			invalidManaged: true,
			wantAllowed:    false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			bin := filepath.Join(dir, "cli")
			log := filepath.Join(dir, "download")
			script := `#!/bin/sh
if [ "$2" = +messages-mget ]; then
 printf '{"messages":[%s]}' "$TEST_MSG_JSON"
 exit 0
fi
if [ "$2" = +messages-resources-download ]; then
 printf called >> "$IMAGE_DOWNLOAD_LOG"
 while [ "$#" -gt 0 ]; do
  if [ "$1" = --output ]; then shift; output="$1"; fi
  shift
 done
 printf '\211PNG\r\n\032\nexample' > "$output"
 printf '{"ok":true}'
 exit 0
fi
exit 1
`
			if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("TEST_MSG_JSON", tc.msgJSON)
			t.Setenv("IMAGE_DOWNLOAD_LOG", log)
			c := NewWithRunner(adapter.NewRunner(bin, "", 0))
			c.inboxExcludeDirectChats = true
			c.managedInboxVisibilityInvalid = tc.invalidManaged

			got, err := c.Media(t.Context(), "om_case/img_case")
			if tc.wantAllowed {
				if err != nil || got.Mime != "image/png" || len(got.Data) == 0 {
					t.Fatalf("expected private group image to be allowed, got media=%+v err=%v", got, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "image unavailable") {
				t.Fatalf("expected image unavailable error, got media=%+v err=%v", got, err)
			}
			if _, statErr := os.Stat(log); !os.IsNotExist(statErr) {
				t.Fatal("excluded media still triggered DownloadImage")
			}
		})
	}
}
