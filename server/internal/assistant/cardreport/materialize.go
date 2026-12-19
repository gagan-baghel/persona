package cardreport

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/localreport"
	"github.com/nwverse/persona/server/internal/db"
)

// Materialize reads every local report reference in links (and the optional legacy link),
// persists its bytes under the task, and replaces the local reference with a hub report page
// URL. A deterministic read/containment failure returns an error and changes nothing. The same
// local file referenced twice is stored once. store/base/roots are host-provided; roots is the
// ordered allow-list and is used as given (the caller may append the conventional ~/.scratch).
func Materialize(ctx context.Context, st Store, base string, roots []string, todoID string, links *[]Link, legacy *string) error {
	if links == nil {
		return nil
	}
	hasLocal := false
	for i := range *links {
		if IsLocal((*links)[i].URL) {
			hasLocal = true
			break
		}
	}
	if !hasLocal && legacy != nil && IsLocal(*legacy) {
		hasLocal = true
	}
	if !hasLocal {
		return nil
	}
	if st == nil {
		return fmt.Errorf("local report links require persistent task storage; pass a public http(s) report URL instead")
	}
	if strings.TrimSpace(base) == "" {
		return fmt.Errorf("the hub web address is not configured, so a local report cannot be turned into a link; set the hub public URL or pass a public http(s) report URL")
	}
	if len(roots) == 0 {
		return fmt.Errorf("no local report root is configured; pass a public http(s) report URL instead")
	}
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	localURL := map[string]string{}
	materializeOne := func(raw string) (string, error) {
		local, absPath, code := Classify(raw)
		if !local {
			return "", fmt.Errorf("%s", FixEnglish(code))
		}
		if u, ok := localURL[absPath]; ok {
			return u, nil
		}
		name, data, readCode, err := readLocal(absPath, roots)
		if err != nil {
			return "", fmt.Errorf("report link rejected (%s): %s", readCode, FixEnglish(readCode))
		}
		id := "rpt_" + randomID(12)
		mime := MIMEFor(name)
		if err := st.PutTodoReport(ctx, db.TodoReport{TodoID: todoID, ID: id, Name: name, Mime: mime, Data: data, Size: len(data)}); err != nil {
			return "", err
		}
		u := base + ReportPagePath(todoID, id)
		localURL[absPath] = u
		return u, nil
	}
	for i := range *links {
		if !IsLocal((*links)[i].URL) {
			continue
		}
		u, err := materializeOne((*links)[i].URL)
		if err != nil {
			return fmt.Errorf("links[%d]: %w", i, err)
		}
		(*links)[i].URL = u
	}
	if legacy != nil && IsLocal(*legacy) {
		u, err := materializeOne(*legacy)
		if err != nil {
			return fmt.Errorf("link: %w", err)
		}
		*legacy = u
	}
	return nil
}

// readLocal tries each allowed root in order. It does not pre-filter lexically: a home
// directory can be a symlink alias (e.g. /home/<u> -> /data00/home/<u>), and localreport.Read
// resolves both the root and the path aliases before the os.Root containment check. A missing
// file moves to the next root; the first deterministic rejection (containment/type/size) is
// remembered and returned once no root can read the file.
func readLocal(absPath string, roots []string) (name string, data []byte, code string, err error) {
	var deterministicCode string
	var deterministicErr error
	for _, root := range roots {
		rel, b, c, rerr := localreport.Read(root, absPath)
		if rerr == nil {
			return sanitizeName(filepath.Base(rel)), b, "", nil
		}
		if c == CodeNotFound {
			continue
		}
		// invalid_path from one root can simply mean the path is not under it; keep the most
		// specific deterministic failure in case no other root matches.
		if deterministicCode == "" || c != CodePath {
			deterministicCode, deterministicErr = c, rerr
		}
	}
	if deterministicCode != "" {
		return "", nil, deterministicCode, deterministicErr
	}
	return "", nil, CodeNotFound, fmt.Errorf("report file was not found in any allowed root")
}

func sanitizeName(name string) string {
	name = strings.TrimSpace(name)
	name = strings.ReplaceAll(name, "/", "_")
	if name == "" || name == "." {
		return "report.md"
	}
	return name
}

func randomID(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
