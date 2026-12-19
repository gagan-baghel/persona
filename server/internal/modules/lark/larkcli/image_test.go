package larkcli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDownloadImageBoundedAndPrivate(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "output-path")
	bin := filepath.Join(dir, "cli")
	script := `#!/bin/sh
while [ "$#" -gt 0 ]; do
 if [ "$1" = --output ]; then shift; output="$1"; fi
 shift
done
printf '%s' "$output" > "$IMAGE_TEST_LOG"
printf 'example' > "$output"
printf '{"ok":true}'
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("IMAGE_TEST_LOG", log)
	r := NewRunner(bin, "", 0)
	for _, limit := range []int64{10, 3} {
		data, err := r.DownloadImage(t.Context(), "om_example", "img_example", limit)
		if limit == 10 && (err != nil || string(data) != "example") {
			t.Fatalf("%q %v", data, err)
		}
		if limit == 3 && err == nil {
			t.Fatal("oversize accepted")
		}
		out, _ := os.ReadFile(log)
		if _, err := os.Stat(string(out)); !os.IsNotExist(err) {
			t.Fatal("temporary image not removed")
		}
	}
	for _, key := range []string{"img_../bad", "https://example.com/image", "--token"} {
		if _, err := r.DownloadImage(t.Context(), "om_example", key, 10); err == nil {
			t.Fatal("invalid key accepted", key)
		}
	}
	out, _ := os.ReadFile(log)
	if !strings.Contains(string(out), "persona-message-image-") {
		t.Fatal("not private temporary output")
	}
}
