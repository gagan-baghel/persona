package botcodec

import (
	"mime"
	"strings"
	"testing"
)

func TestImageUploadBytes(t *testing.T) {
	const png = "\x89PNG\r\n\x1a\n\x00\xff"
	body, contentType, err := ImageUpload("..\\dir\\.a\r\n\"b.bad", ".png", []byte(png))
	if err != nil {
		t.Fatal(err)
	}
	media, params, err := mime.ParseMediaType(contentType)
	if err != nil || media != "multipart/form-data" || params["boundary"] == "" {
		t.Fatalf("content type %q, %v", contentType, err)
	}
	// Only the random boundary varies from one upload to another.
	const want = "--BOUNDARY\r\nContent-Disposition: form-data; name=\"image_type\"\r\n\r\nmessage\r\n" +
		"--BOUNDARY\r\nContent-Disposition: form-data; name=\"image\"; filename=\"ab.png\"\r\n" +
		"Content-Type: application/octet-stream\r\n\r\n" + png + "\r\n--BOUNDARY--\r\n"
	if got := strings.ReplaceAll(string(body), params["boundary"], "BOUNDARY"); got != want {
		t.Fatalf("multipart body = %q, want %q", got, want)
	}
}

func TestImageUploadNames(t *testing.T) {
	for _, tc := range []struct{ raw, ext, want string }{
		{"..", ".gif", "evidence.gif"},
		{" /tmp/path/report.one.png ", ".jpg", "report.one.jpg"},
		{strings.Repeat("é", 50) + ".tmp", ".webp", strings.Repeat("é", 48) + ".webp"},
	} {
		if got := sanitizeUploadImageName(tc.raw, tc.ext); got != tc.want {
			t.Errorf("filename %q = %q, want %q", tc.raw, got, tc.want)
		}
	}
}
