//go:build !assistant_shard || assistant_channels_ext

package assistant

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// images is what one channels.send carried as pictures: their types and decoded bytes.
func images(t *testing.T, send map[string]any) []channel.Blob {
	t.Helper()
	raw, _ := json.Marshal(send["images"])
	var out []channel.Blob
	if send["images"] != nil {
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// pngImage is a small PNG that decodes.
func pngImage() []byte {
	var b bytes.Buffer
	_ = png.Encode(&b, image.NewGray(image.Rect(0, 0, 4, 3)))
	return b.Bytes()
}

// localPicturesRig is an assistant of manager id whose channel "examplechat" of kind chat sends pictures, on the
// machine "server" of kind machine with a home of its own, its main conversation running in the directory named dir
// there. It records what channels.send got.
func localPicturesRig(t *testing.T, id, machine string, chat channel.Kind, dir string) (*Service, *fakeHub, func() []map[string]any, string) {
	t.Helper()
	home := t.TempDir()
	f := newFakeHub().withMachine()
	f.settings = &Settings{MachineID: "server", Main: "m1"}
	f.hello.Locale = "zh-Hans"
	f.devices = []Device{{ID: "server", Name: "server", Kind: machine, Home: home, Online: true, Reachable: true}}
	f.sessions["server"] = []proto.Session{{SessionID: "m1", Cwd: filepath.Join(home, ".persona", dir), Assistant: true}}
	var mu sync.Mutex
	var sends []map[string]any
	f.answerApp(AppChannels, ChannelsList, func(json.RawMessage) (any, error) {
		return map[string]any{"channels": []channel.View{{ID: "examplechat", Name: "Example Chat", Kind: chat, Source: channel.SourcePlugin,
			Installed: true, State: channel.StateConnected, Capabilities: channel.Capabilities{Format: channel.FormatPlain, MaxText: 3500,
				Asks: channel.AsksText, Push: true, ImagesOut: true}}}}, nil
	})
	f.answerApp(AppChannels, ChannelsSend, func(p json.RawMessage) (any, error) {
		var m map[string]any
		_ = json.Unmarshal(p, &m)
		mu.Lock()
		defer mu.Unlock()
		sends = append(sends, m)
		return map[string]any{}, nil
	})
	st := &memStore{}
	s := withSettings(t, f, New(Options{Hub: f, Store: func() Store { return st }, Logf: testLogf(t), ID: id}))
	return s, f, func() []map[string]any { mu.Lock(); defer mu.Unlock(); return slices.Clone(sends) }, home
}

// An answer's picture saved in the assistant directory of a computer whose node the manager starts itself (#14462) goes
// as a picture, in a private reply (a chat of no kind, as WeChat's, or a direct one). That is the hub's own machine for
// the built-in manager (a Mac mini running the hub and its managers), and the same computer for another manager there,
// from its own directory only. A conversation on another computer, a group, a topic, a mention in someone else's chat
// and a push name it instead, indented code on the answer's first line stays code, and no node is asked for the file.
func TestChannelAnswerSendsPicturesFromThisComputer(t *testing.T) {
	for _, c := range []struct {
		name, id, machine string
		chat              channel.Kind
		kind              channel.ChatKind
		dir, answer       string
		push, sent        bool
	}{
		{"the built-in manager on the hub's machine", "assistant", "local", channel.KindIM, "", "assistant", "", false, true},
		{"the built-in manager, no id", "", "local", channel.KindIM, "", "assistant", "", false, true},
		{"a direct chat", "assistant", "local", channel.KindIM, channel.ChatKindDirect, "assistant", "", false, true},
		{"another manager on the same computer", "m-0c1fd5", "local", channel.KindIM, "", "assistant-m-0c1fd5", "", false, true},
		{"another manager, the built-in's directory", "m-0c1fd5", "local", channel.KindIM, "", "assistant", "", false, false},
		{"a conversation on another computer", "assistant", "link", channel.KindIM, "", "assistant", "", false, false},
		{"a group", "assistant", "local", channel.KindIM, channel.ChatKindGroup, "assistant", "", false, false},
		{"a topic", "assistant", "local", channel.KindIM, channel.ChatKindTopic, "assistant", "", false, false},
		{"a mention in someone else's chat", "assistant", "local", channel.KindMention, "", "assistant", "", false, false},
		{"a push", "assistant", "local", channel.KindIM, "", "assistant", "", true, false},
		{"indented code first", "assistant", "local", channel.KindIM, "", "assistant", "    ![图表](PATH)\n    cp a b", false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, f, sends, home := localPicturesRig(t, c.id, c.machine, c.chat, c.dir)
			path := filepath.Join(home, ".persona", c.dir, "tmp-img", "chart.png")
			if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.MkdirAll(filepath.Join(home, ".persona", "assistant-m-0c1fd5"), 0o700),
				os.WriteFile(path, pngImage(), 0o600)); err != nil { // both managers' directories
				t.Fatal(err)
			}
			answer, ctx := strings.ReplaceAll(cmp.Or(c.answer, "图在下面。\n\n![图表](PATH)"), "PATH", path), context.Background()
			var err error
			if c.push {
				err = s.channelSend(ctx, "examplechat", "push-1", answer, channel.OutPush, "")
			} else {
				ext := channel.Message{ID: "m1", ChatID: string(c.kind), ChatKind: c.kind}.PluginRunExt(channel.View{Kind: c.chat})
				err = extensionSink{s: s, id: "examplechat"}.answer(ctx, &channel.Run{ID: "r1", MachineID: "server", Ext: ext}, answer, "", 0, false, false, "")
			}
			got := sends()
			if err != nil || len(got) != 1 {
				t.Fatalf("sent %v, %v", got, err)
			}
			pics, text := images(t, got[0]), got[0]["text"]
			link := i18n.T("zh-Hans", "assistant-channels_plugin.image_link", i18n.Args{"alt": i18n.Verbatim("图表"), "url": i18n.Verbatim(path)})
			want := map[bool]string{true: "图在下面。", false: "图在下面。\n\n" + link}[c.sent]
			if c.answer != "" {
				want = answer
			}
			if text != want || c.sent && (len(pics) != 1 || pics[0].MIME != "image/png") || !c.sent && pics != nil {
				t.Fatalf("sent %d pictures, text %q", len(pics), text)
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if i := slices.IndexFunc(f.calls, func(c DeviceCall) bool { return strings.HasPrefix(c.Method, "file.") }); i >= 0 {
				t.Errorf("asked %s of %s", f.calls[i].Method, f.calls[i].Device)
			}
		})
	}
}

// The turn's prompt offers files of the working directory only where an answer's are read: a channel that sends
// pictures, not a mention, a local computer, and a conversation running in the assistant directory (not the health
// space's).
func TestChannelPromptOffersFilesOnlyWhereTheyAreSent(t *testing.T) {
	for _, c := range []struct {
		name, machine string
		chat          channel.Kind
		kind          channel.ChatKind
		dir           string
		want          bool
	}{
		{"the main conversation on the hub's machine", "local", channel.KindIM, "", "assistant", true},
		{"a conversation in the health space", "local", channel.KindIM, "", "health", false},
		{"a conversation on another computer", "link", channel.KindIM, "", "assistant", false},
		{"a group", "local", channel.KindIM, channel.ChatKindGroup, "assistant", false},
		{"a mention in someone else's chat", "local", channel.KindMention, "", "assistant", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, _, _, _ := localPicturesRig(t, "assistant", c.machine, c.chat, c.dir)
			v, _, err := s.pluginChannelNow(context.Background(), "examplechat")
			var turn *preparedChannelTurn
			if err == nil {
				turn, err = s.prepareChannelTurn(context.Background(), threadBindingRef{channel: "examplechat"}, v, channel.Message{ID: "m2", Text: "画个图", Owner: new(true), ChatID: string(c.kind), ChatKind: c.kind})
			}
			if err != nil || turn == nil {
				t.Fatalf("prepareChannelTurn: %+v %v", turn, err)
			}
			text, _ := turn.Send["text"].(string)
			if turn.Start != nil {
				text = turn.Start.Text
			}
			if got := strings.Contains(text, "存到你的工作目录里"); got != c.want || !strings.Contains(text, "画个图") {
				t.Fatalf("offered %v:\n%s", got, text)
			}
		})
	}
}
