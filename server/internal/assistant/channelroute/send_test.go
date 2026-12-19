package channelroute_test

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/channelimages"
	"github.com/nwverse/persona/server/internal/assistant/channelroute"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/remoteimage"
)

func pictureFetcher(fetched *[]string) func(context.Context, string, string, int) (*remoteimage.Image, error) {
	return func(_ context.Context, caller, address string, size int) (*remoteimage.Image, error) {
		*fetched = append(*fetched, fmt.Sprintf("%s %s %d", caller, address, size))
		switch {
		case strings.Contains(address, "/missing"):
			return nil, &remoteimage.Error{Code: remoteimage.CodeFetchFailed, Status: 502, Detail: "gone"}
		case strings.Contains(address, "/heic"):
			return &remoteimage.Image{Type: "image/heic", Data: []byte("heic")}, nil
		case strings.Contains(address, "/big") && size >= 2048:
			return &remoteimage.Image{Type: "image/jpeg", Data: bytes.Repeat([]byte{1}, channel.ImageMost+1)}, nil
		}
		return &remoteimage.Image{Type: "image/jpeg", Data: []byte("jpeg:" + address + fmt.Sprint(size))}, nil
	}
}

func sendPictures(t *testing.T, text, kind string, imagesOut, fetchImages bool) ([]map[string]any, []string) {
	t.Helper()
	var sends []map[string]any
	var fetched []string
	collect := func(text string) (string, []channel.Blob) {
		get := pictureFetcher(&fetched)
		if !fetchImages {
			get = nil
		}
		return channelimages.Collect(t.Context(), "examplechat", text, "zh-Hans", channelimages.Root{}, nil, get, t.Logf)
	}
	view := channel.View{ID: "examplechat", Capabilities: channel.Capabilities{MaxText: 3500, ImagesOut: imagesOut}}
	reply := channel.SendParams{Text: text, Kind: kind, ReplyTo: "m1", Ref: "run-1"}
	if err := channelroute.SendPieces(view, reply, proto.ToneCardRef{}, collect, func(params map[string]any) error {
		sends = append(sends, params)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return sends, fetched
}

func TestChannelAnswerSendsItsPictures(t *testing.T) {
	answer := strings.Join([]string{
		"结论：图在下面。",
		"",
		"![图表](https://pics.example/chart.png)",
		"",
		"![坏的](https://pics.example/missing.png) ![苹果格式](https://pics.example/heic.heic)",
		"",
		"```md",
		"![代码里的](https://pics.example/code.png)",
		"```",
		"行内 ![内联](https://pics.example/inline.png) 留着",
	}, "\n")
	got, fetched := sendPictures(t, answer, channel.OutAnswer, true, true)
	if len(got) != 1 {
		t.Fatalf("sent %d messages", len(got))
	}
	pics, _ := got[0]["images"].([]channel.Blob)
	if len(pics) != 1 || pics[0].MIME != "image/jpeg" || string(pics[0].Data) != "jpeg:https://pics.example/chart.png2048" {
		t.Fatalf("sent pictures %+v", pics)
	}
	text := got[0]["text"].(string)
	for _, want := range []string{
		"结论：图在下面。",
		i18n.T("zh-Hans", "assistant-channels_plugin.image_link", i18n.Args{"alt": i18n.Verbatim("坏的"), "url": i18n.Verbatim("https://pics.example/missing.png")}),
		i18n.T("zh-Hans", "assistant-channels_plugin.image_link", i18n.Args{"alt": i18n.Verbatim("苹果格式"), "url": i18n.Verbatim("https://pics.example/heic.heic")}),
		"![代码里的](https://pics.example/code.png)",
		"行内 ![内联](https://pics.example/inline.png) 留着",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("text lost %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "chart.png") || strings.Contains(text, "\n\n\n") {
		t.Errorf("text:\n%s", text)
	}
	for _, fetch := range fetched {
		if strings.Contains(fetch, "code.png") || strings.Contains(fetch, "inline.png") || !strings.HasPrefix(fetch, "channel:examplechat ") {
			t.Errorf("fetched %q", fetch)
		}
	}
}

func TestChannelAnswerKeepsPicturesAsTextWithoutImagesOut(t *testing.T) {
	answer := "看图\n\n![图表](https://pics.example/chart.png)\n\n![本机](/Users/me/.persona/assistant/chart.png)"
	for _, tc := range []struct {
		imagesOut bool
		kind      string
	}{
		{false, channel.OutAnswer},
		{true, channel.OutNote},
	} {
		got, fetched := sendPictures(t, answer, tc.kind, tc.imagesOut, true)
		if len(got) != 1 || got[0]["text"] != answer || got[0]["images"] != nil || len(fetched) != 0 {
			t.Fatalf("sent %v, fetched %v", got, fetched)
		}
	}
}

func TestChannelAnswerPictureLimits(t *testing.T) {
	lines := []string{"![大图](https://pics.example/big.jpg)"}
	for index := range channel.ImagesMost {
		lines = append(lines, fmt.Sprintf("![第%d张](https://pics.example/%d.png)", index, index))
	}
	got, fetched := sendPictures(t, strings.Join(lines, "\n"), channel.OutPush, true, true)
	if len(got) != 1 {
		t.Fatalf("sent %d messages", len(got))
	}
	pics, _ := got[0]["images"].([]channel.Blob)
	if len(pics) != channel.ImagesMost || string(pics[0].Data) != "jpeg:https://pics.example/big.jpg1024" {
		t.Fatalf("sent %d pictures with unexpected first image", len(pics))
	}
	last := fmt.Sprintf("https://pics.example/%d.png", channel.ImagesMost-1)
	if text := got[0]["text"].(string); !strings.Contains(text, last) || strings.Contains(text, "big.jpg") {
		t.Fatalf("text %q", text)
	}
	if len(fetched) != channel.ImagesMost+1 {
		t.Fatalf("fetched %v", fetched)
	}
	got, _ = sendPictures(t, "![只有图](https://pics.example/only.png)", channel.OutAnswer, true, true)
	if len(got) != 1 || got[0]["text"] != "" || len(got[0]["images"].([]channel.Blob)) != 1 {
		t.Fatalf("sent %v", got)
	}
}

func TestChannelAnswerNamesEveryPictureWhenNoneIsSent(t *testing.T) {
	answer := "看图\n\n![坏的](https://pics.example/missing.png)\n\n完"
	link := i18n.T("zh-Hans", "assistant-channels_plugin.image_link", i18n.Args{"alt": i18n.Verbatim("坏的"), "url": i18n.Verbatim("https://pics.example/missing.png")})
	for _, fetchImages := range []bool{true, false} {
		got, _ := sendPictures(t, answer, channel.OutAnswer, true, fetchImages)
		if len(got) != 1 || got[0]["images"] != nil || got[0]["text"] != "看图\n\n"+link+"\n\n完" {
			t.Fatalf("sent %v with fetcher available=%t", got, fetchImages)
		}
	}
}
