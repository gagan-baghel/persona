package nodecmd

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"testing"
)

func TestJPEGDigest(t *testing.T) {
	// Synthetic gradients and their quality-85 JPEGs, shared with the companion tests.
	data, err := os.ReadFile("../../../integrations/antigravity/test/fixtures/jpeg-echo.json")
	if err != nil {
		t.Fatal(err)
	}
	var samples []struct{ Mime, Data, JPEG string }
	if err := json.Unmarshal(data, &samples); err != nil {
		t.Fatal(err)
	}
	for _, sample := range samples {
		src, err := base64.StdEncoding.DecodeString(sample.Data)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := jpegDigest([]string{sample.Mime}, bytes.NewReader(src), &out); err != nil {
			t.Fatal(err)
		}
		want := fmt.Sprintf("%x", sha256.Sum256([]byte("image/jpeg\x00"+sample.JPEG)))
		if out.String() != want {
			t.Errorf("%s digest = %q, want %q", sample.Mime, out.String(), want)
		}
		for _, bad := range [][]byte{src[:10], []byte("invalid")} {
			out.Reset()
			if err := jpegDigest([]string{sample.Mime}, bytes.NewReader(bad), &out); err == nil || out.Len() != 0 {
				t.Fatal("invalid input produced a digest")
			}
		}
		out.Reset()
		if err := jpegDigest([]string{"image/jpeg"}, bytes.NewReader(src), &out); err == nil || out.Len() != 0 {
			t.Fatal("incorrect MIME accepted")
		}
	}
}
