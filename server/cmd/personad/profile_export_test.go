package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
)

func profileDatabase(t *testing.T, sets db.Sets, seed string) string {
	t.Helper()
	base := os.Getenv(dbtest.Env)
	if base == "" {
		t.Skip("set PERSONA_TEST_DATABASE_URL to test profile export against PostgreSQL")
	}
	url, drop, err := dbtest.Own(t.Context(), base)
	if err != nil {
		t.Fatal("cannot create the profile test database")
	}
	t.Cleanup(drop)
	if url == base {
		t.Skip("profile export needs permission to create disposable databases")
	}
	database, err := db.Open(t.Context(), url, sets)
	if err != nil {
		t.Fatal(err)
	}
	database.Close()
	conn, err := pgx.Connect(t.Context(), url)
	if err != nil {
		t.Fatal("cannot connect to the profile test database")
	}
	defer conn.Close(context.Background())
	if _, err := conn.Exec(t.Context(), seed); err != nil {
		t.Fatal(err)
	}
	return url
}

func profileWrites(t *testing.T, url string) int64 {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), url)
	if err != nil {
		t.Fatal("cannot check profile database writes")
	}
	defer conn.Close(context.Background())
	var writes int64
	if err := conn.QueryRow(t.Context(), `SELECT sum(n_tup_ins + n_tup_upd + n_tup_del)::bigint FROM pg_stat_user_tables`).Scan(&writes); err != nil {
		t.Fatal(err)
	}
	return writes
}

func profileTree(t *testing.T, root string, source bool) map[string]string {
	t.Helper()
	result := map[string]string{}
	tree := os.DirFS(root)
	err := fs.WalkDir(tree, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if source {
			result[name+"/"] = fmt.Sprint(info.Mode(), info.ModTime().UnixNano())
		} else if entry.IsDir() && info.Mode().Perm() != 0700 || !entry.IsDir() && info.Mode().Perm() != 0600 {
			t.Errorf("unexpected mode for %s: %v", name, info.Mode())
		}
		if !entry.IsDir() {
			data, err := fs.ReadFile(tree, name)
			result[name] = string(data)
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func profileArchive(t *testing.T, path string) map[string]string {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("archive is not private", err)
	}
	compressed, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer compressed.Close()
	reader := tar.NewReader(compressed)
	files := map[string]string{}
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if !fs.ValidPath(strings.TrimSuffix(header.Name, "/")) || strings.Contains(header.Name, "excluded-") {
			t.Fatal("unsafe archive path")
		}
		if header.Typeflag == tar.TypeDir && header.Mode == 0700 {
			continue
		}
		if _, exists := files[header.Name]; exists || header.Typeflag != tar.TypeReg || header.Mode != 0600 {
			t.Fatalf("invalid archive member %s", header.Name)
		}
		data, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		files[header.Name] = string(data)
	}
	if _, err := io.Copy(io.Discard, compressed); err != nil {
		t.Fatal(err)
	}
	return files
}

func checkProfileExport(t *testing.T, files map[string]string, format string) {
	t.Helper()
	for name, data := range files {
		if strings.Contains(name+data, "excluded-") {
			t.Fatalf("credential, transcript or runtime data leaked in %s", name)
		}
	}
	for _, marker := range []string{"SHA-256", "profile/credentials-todo.md", "kb/INVENTORY.md", "extensions/data/", "explicit confirmation", "kb_search"} {
		if !strings.Contains(files["README.md"], marker) {
			t.Errorf("missing guidance: %s", marker)
		}
	}
	for name, marker := range map[string]string{
		"profile/about.md": "Short answers", "profile/ui-layout.json": "ocean", "profile/models.json": "small",
		"profile/settings.json": "timezone", "profile/routines-watches.json": "Briefing", "profile/credentials-todo.md": "me@example.com",
		"todos/open-todos.json": "Buy seeds", "kb/INVENTORY.md": "projects", "kb/data/projects/garden/summary.md": "Basil",
		"extensions/manifest.json": "garden", "extensions/data/garden/list.json": "Water plants",
	} {
		if !strings.Contains(files[name], marker) {
			t.Errorf("missing content in %s", name)
		}
	}
	var manifest struct {
		Version int    `json:"format_version"`
		Manager string `json:"manager_id"`
		Format  string
		Files   []struct {
			Path, SHA256 string
			Bytes        int
		}
		Summary struct{ Files, Bytes int }
	}
	if err := json.Unmarshal([]byte(files["manifest.json"]), &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Version != 1 || manifest.Manager != "assistant" || manifest.Format != format || manifest.Summary.Files != len(files)-1 {
		t.Fatal("incorrect manifest metadata or file count")
	}
	delete(files, "manifest.json")
	var total int
	for _, item := range manifest.Files {
		data, ok := files[item.Path]
		if !ok || item.Bytes != len(data) || item.SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(data))) {
			t.Fatalf("invalid inventory entry for %s", item.Path)
		}
		total += len(data)
		delete(files, item.Path)
	}
	if len(files) != 0 || total != manifest.Summary.Bytes {
		t.Fatal("incomplete inventory or incorrect byte total")
	}
}

func TestProfileExportEndToEnd(t *testing.T) {
	hub := profileDatabase(t, db.HubSet, `INSERT INTO hub_settings(key,value) VALUES ('look','"ocean"') ON CONFLICT(key) DO UPDATE SET value=excluded.value`)
	manager := profileDatabase(t, db.ManagerSet, `
INSERT INTO settings(key,value) VALUES ('assistant','{"notes":"Short answers","timezone":"UTC"}'),
 ('assistant.tasks','[{"title":"Briefing","session_id":"excluded-session"}]'), ('node_model.local','"excluded-runtime"'),
 ('model_config.main','{"binding":{"model":"small","api_key":"excluded-api"}}');
INSERT INTO todos(id,title,notes,priority,project,done_at) VALUES ('one','Buy seeds','','','',NULL),('two','excluded-done','','','',now());
INSERT INTO conversation_histories(machine_id,session_id,history) VALUES ('old','old','excluded-history');
INSERT INTO mail_accounts(id,email,data,password_enc,oauth_enc) VALUES ('m','me@example.com','{"password":"excluded-pass"}','excluded-password','excluded-oauth');
INSERT INTO plugins(id,public_id,source,version,manifest,config) VALUES ('slot','garden','market','1.0','{}','{"token":"excluded-token"}');
INSERT INTO plugin_secrets(plugin,name,sealed) VALUES ('slot','login','excluded-extension');`)
	home := t.TempDir()
	for name, text := range map[string]string{
		"hub.json": `{"token":"excluded-hub"}`, "secret.key": "excluded-key", "tls/private.pem": "excluded-tls",
		"managers/other/manager.json": `{"id":"other"}`, "data/projects/garden/summary.md": "Basil",
		"data/chats/group/messages/day.md": "Archived chat", "data/.search/cache.md": "excluded-index",
		"data/people/one/summary.md": "password: excluded-inline", "extensions/data/slot/cache/entry.txt": "excluded-cache",
		"extensions/data/slot/list.json": `{"task":"Water plants","nested":{"api_key":"excluded-nested"}}`,
	} {
		path := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	before := profileTree(t, home, true)
	hubWrites, managerWrites := profileWrites(t, hub), profileWrites(t, manager)
	run := func(code int, args ...string) string {
		t.Helper()
		return profileCommand(t, home, "en", code, append([]string{"export", "--database-url", hub, "--manager-database-url", manager}, args...)...)
	}
	parent := t.TempDir()
	dir := filepath.Join(parent, "folder.tar.gz")
	if text := run(0, "--dry-run", "--output", dir); !strings.Contains(text, "Preview only") {
		t.Fatal("missing preview status")
	}
	if entries, err := os.ReadDir(parent); err != nil || len(entries) != 0 {
		t.Fatal("preview created output", err)
	}
	var result struct {
		DryRun     bool   `json:"dry_run"`
		Manager    string `json:"manager_id"`
		Format     string
		KB         string `json:"kb_mode"`
		Todos      bool   `json:"include_todos"`
		Extensions bool   `json:"include_extension_data"`
		Summary    struct {
			Open int `json:"open_todos"`
		}
	}
	preview := run(0, "--dry-run", "--json", "--manager", "other", "--include-kb=none", "--include-todos=false", "--include-extension-data=false")
	if err := json.Unmarshal([]byte(preview), &result); err != nil || !result.DryRun || result.Manager != "other" || result.KB != "none" || result.Todos || result.Extensions || result.Summary.Open != 0 {
		t.Fatal("wrong filtered preview", err)
	}
	if text := run(0, "--output", dir, "--format", "dir"); !strings.Contains(text, dir) || !strings.Contains(text, "Open to-dos: 1") {
		t.Fatal("incorrect export summary")
	}
	directory := profileTree(t, dir, false)
	const chat = "kb/data/chats/group/messages/day.md"
	if _, ok := directory[chat]; ok {
		t.Error("default export included chats")
	}
	checkProfileExport(t, directory, "dir")
	archive := filepath.Join(parent, "profile.tar.gz")
	packed := run(0, "--output", archive, "--include-kb=all", "--json")
	if err := json.Unmarshal([]byte(packed), &result); err != nil || result.DryRun || result.Manager != "assistant" || result.Format != "tar.gz" || result.KB != "all" || !result.Todos || !result.Extensions || result.Summary.Open != 1 {
		t.Fatal("incorrect archive summary", err)
	}
	files := profileArchive(t, archive)
	if files[chat] != "Archived chat" {
		t.Error("explicit KB chat selection missing")
	}
	checkProfileExport(t, files, "tar.gz")
	run(1, "--output", archive)
	run(1, "--output", filepath.Join(home, "data", "overlap"))
	if !maps.Equal(before, profileTree(t, home, true)) || hubWrites != profileWrites(t, hub) || managerWrites != profileWrites(t, manager) {
		t.Fatal("export modified a source file or database")
	}
}
