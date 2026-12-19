package botcodec

import (
	"bytes"
	"mime/multipart"
	"path"
	"strings"
	"unicode"
)

// ImageUpload builds the multipart body and matching content type. The bot
// supplies the extension it detected from the image bytes.
func ImageUpload(filename, ext string, data []byte) ([]byte, string, error) {
	safeName := sanitizeUploadImageName(filename, ext)
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if err := form.WriteField("image_type", "message"); err != nil {
		return nil, "", err
	}
	part, err := form.CreateFormFile("image", safeName)
	if err != nil {
		return nil, "", err
	}
	if _, err := part.Write(data); err != nil {
		return nil, "", err
	}
	if err := form.Close(); err != nil {
		return nil, "", err
	}
	return body.Bytes(), form.FormDataContentType(), nil
}

func sanitizeUploadImageName(raw, ext string) string {
	base := path.Base(strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/"))
	base = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) || r == '"' || r == '/' || r == '\\' {
			return -1
		}
		return r
	}, base)
	stem := strings.TrimSuffix(base, path.Ext(base))
	stem = strings.Trim(strings.TrimSpace(stem), ".")
	if stem == "" {
		stem = "evidence"
	}
	if runes := []rune(stem); len(runes) > 48 {
		stem = string(runes[:48])
	}
	return stem + ext
}
