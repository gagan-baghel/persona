package health

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
)

type catalogRelease struct {
	version, url, sha256 string
	downloadBytes        int64
	unpackedLimit        int64
	entryLimit           int
}

// Update these values together after inspecting the pinned archive, license and mapping.
var freeExerciseDB = catalogRelease{
	version:       "583f22e9361376e76762d4bb95129254717a6cb5",
	url:           "https://codeload.github.com/yuhonas/free-exercise-db/tar.gz/583f22e9361376e76762d4bb95129254717a6cb5",
	sha256:        "5be4161681ee05f7b6c7d18d1c94cefeb04ab1612f69cb1c882f8ffc45453162",
	downloadBytes: 99776481,
	unpackedLimit: 104 << 20,
	entryLimit:    3600,
}

const (
	catalogIndexLimit = 2 << 20
	catalogImageLimit = 1 << 20
	catalogEntryLimit = 1000
)

var (
	catalogEntryID = lazyre.New(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,159}$`)
	catalogVersion = lazyre.New(`^[a-f0-9]{40}$`)
	errCatalogPack = errors.New("invalid exercise library archive")
	errCatalogDisk = errors.New("insufficient space for exercise library")
)

type catalogExercise struct {
	ID           string   `json:"id"`
	Equipment    string   `json:"equipment"`
	Primary      []string `json:"primaryMuscles"`
	Secondary    []string `json:"secondaryMuscles"`
	Instructions []string `json:"instructions"`
	Images       []string `json:"images"`
}

// The built-in key identifies a movement. Only reviewed upstream equivalents are mapped.
var offlineExerciseIDs = map[string]string{
	"machine_incline_chest_press":       "Leverage_Incline_Chest_Press",
	"dumbbell_incline_bench_press":      "Incline_Dumbbell_Press",
	"barbell_incline_bench_press":       "Barbell_Incline_Bench_Press_-_Medium_Grip",
	"barbell_bench_press":               "Barbell_Bench_Press_-_Medium_Grip",
	"dumbbell_bench_press":              "Dumbbell_Bench_Press",
	"barbell_close_grip_bench_press":    "Close-Grip_Barbell_Bench_Press",
	"dumbbell_neutral_grip_bench_press": "Dumbbell_Bench_Press_with_Neutral_Grip",
	"machine_seated_triceps_dip":        "Dip_Machine",
	"cable_triceps_pushdown":            "Triceps_Pushdown_-_Rope_Attachment",
	"cable_lat_pulldown":                "Wide-Grip_Lat_Pulldown",
	"cable_close_grip_lat_pulldown":     "Close-Grip_Front_Lat_Pulldown",
	"cable_underhand_lat_pulldown":      "Underhand_Cable_Pulldowns",
	"cable_v_bar_lat_pulldown":          "V-Bar_Pulldown",
	"cable_seated_row":                  "Seated_Cable_Rows",
	"machine_leg_press":                 "Leg_Press",
	"machine_seated_leg_curl":           "Seated_Leg_Curl",
	"machine_hip_adduction":             "Thigh_Adductor",
	"cable_single_arm_lateral_raise":    "Standing_Low-Pulley_Deltoid_Raise",
	"dumbbell_lateral_raise":            "Side_Lateral_Raise",
	"machine_chest_fly":                 "Butterfly",
	"barbell_back_squat":                "Barbell_Squat",
}

type installedCatalog struct {
	version string
	entries map[string]catalogExercise
	matches map[string]string
	images  map[string][sha256.Size]byte
}

func downloadCatalog(ctx context.Context, client *http.Client, release catalogRelease, freeBytes func(string) (int64, bool), file *os.File, root string, verifying func()) (*installedCatalog, error) {
	if free, known := freeBytes(root); known && free < release.downloadBytes+release.unpackedLimit {
		return nil, errCatalogDisk
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, release.url, nil)
	if err != nil {
		return nil, errCatalogPack
	}
	req.Header.Set("Accept-Encoding", "identity")
	res, err := client.Do(req)
	if err != nil {
		return nil, errCatalogPack
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, errCatalogPack
	}
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(res.Body, release.downloadBytes+1))
	if err != nil || n != release.downloadBytes {
		return nil, errCatalogPack
	}
	verifying()
	if hex.EncodeToString(hash.Sum(nil)) != release.sha256 {
		return nil, errCatalogPack
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return unpackCatalog(ctx, file, root, release)
}

func unpackCatalog(ctx context.Context, src io.Reader, directory string, release catalogRelease) (*installedCatalog, error) {
	gz, err := gzip.NewReader(src)
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	expanded := &io.LimitedReader{R: gz, N: release.unpackedLimit + 1}
	archive := tar.NewReader(expanded)
	prefix := "free-exercise-db-" + release.version
	left := release.unpackedLimit
	images := make(map[string][sha256.Size]byte)
	seen := make(map[string]bool)
	for count := 0; ; count++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		header, err := archive.Next()
		if err == io.EOF && expanded.N > 0 {
			break
		}
		if err != nil || count >= release.entryLimit || header.Size < 0 || header.Size > left {
			return nil, errCatalogPack
		}
		left -= header.Size
		if count == 0 && header.Typeflag == tar.TypeXGlobalHeader && header.Name == "pax_global_header" &&
			header.PAXRecords["comment"] == release.version {
			continue // Git archives carry the pinned commit in the global PAX header.
		}
		name := strings.TrimSuffix(header.Name, "/")
		if !fs.ValidPath(name) || strings.ContainsAny(name, "\\:") || name != prefix && !strings.HasPrefix(name, prefix+"/") || seen[name] {
			return nil, errCatalogPack
		}
		seen[name] = true
		input := strings.TrimPrefix(name, prefix+"/")
		output, limit := catalogArchiveFile(input)
		if output == "" {
			continue // Ignore source files and the upstream website's symlink.
		}
		if header.Typeflag != tar.TypeReg || header.Size == 0 || header.Size > limit {
			return nil, errCatalogPack
		}
		data, err := io.ReadAll(archive)
		if err != nil {
			return nil, err
		}
		if err := root.MkdirAll(filepath.FromSlash(path.Dir(output)), 0700); err != nil {
			return nil, err
		}
		if err := root.WriteFile(filepath.FromSlash(output), data, 0600); err != nil {
			return nil, err
		}
		if ref, ok := strings.CutPrefix(output, "images/"); ok {
			images[ref] = sha256.Sum256(data)
		}
	}
	license, err := root.ReadFile("UNLICENSE")
	if err != nil || !strings.HasPrefix(string(license), "This is free and unencumbered software released into the public domain.") {
		return nil, errCatalogPack
	}
	digests, err := json.Marshal(images)
	if err != nil {
		return nil, err
	}
	if err := root.WriteFile("images.json", digests, 0600); err != nil {
		return nil, err
	}
	matches, err := json.Marshal(offlineExerciseIDs)
	if err != nil {
		return nil, err
	}
	if err := root.WriteFile("matches.json", matches, 0600); err != nil {
		return nil, err
	}
	return readInstalledCatalog(root, release.version)
}

// Only these regular files have destinations. No path from the JSON index is used to extract an archive member.
func catalogArchiveFile(name string) (string, int64) {
	switch name {
	case "LICENSE.md":
		return "UNLICENSE", 8192
	case "dist/exercises.json":
		return "exercises.json", catalogIndexLimit
	default:
		if ref, ok := strings.CutPrefix(name, "exercises/"); ok && validCatalogImage(ref) {
			return "images/" + ref, catalogImageLimit
		}
		return "", 0
	}
}

func validCatalogImage(ref string) bool {
	id, file, ok := strings.Cut(ref, "/")
	return ok && catalogEntryID.MatchString(id) && (file == "0.jpg" || file == "1.jpg")
}

func readInstalledCatalog(root *os.Root, version string) (*installedCatalog, error) {
	raw, err := readCatalogFile(root, "exercises.json", catalogIndexLimit)
	if err != nil {
		return nil, err
	}
	var entries []catalogExercise
	if json.Unmarshal(raw, &entries) != nil || len(entries) == 0 || len(entries) > catalogEntryLimit {
		return nil, errCatalogPack
	}
	raw, err = readCatalogFile(root, "images.json", catalogIndexLimit)
	if err != nil {
		return nil, err
	}
	pack := &installedCatalog{version: version, entries: make(map[string]catalogExercise)}
	if json.Unmarshal(raw, &pack.images) != nil || len(pack.images) > 2*catalogEntryLimit {
		return nil, errCatalogPack
	}
	for _, entry := range entries {
		if _, duplicate := pack.entries[entry.ID]; duplicate || !catalogEntryID.MatchString(entry.ID) || !validCatalogExercise(entry, pack.images) {
			return nil, errCatalogPack
		}
		pack.entries[entry.ID] = entry
	}
	raw, err = readCatalogFile(root, "matches.json", catalogIndexLimit)
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(raw, &pack.matches) != nil || len(pack.matches) > catalogEntryLimit {
		return nil, errCatalogPack
	}
	if version == freeExerciseDB.version {
		// The pinned archive already contains these assets. Apply the current reviewed
		// mappings after an upgrade without redownloading or rewriting the installed pack.
		pack.matches = offlineExerciseIDs
	}
	return pack, nil
}

func validCatalogExercise(entry catalogExercise, images map[string][sha256.Size]byte) bool {
	if len(entry.Instructions) > 32 || len(entry.Equipment) > 120 || len(entry.Primary)+len(entry.Secondary) > 32 {
		return false
	}
	for _, step := range entry.Instructions {
		if len(step) > 2048 {
			return false
		}
	}
	if len(entry.Images) == 0 {
		return true
	}
	if len(entry.Images) != 2 || entry.Images[0] != entry.ID+"/0.jpg" || entry.Images[1] != entry.ID+"/1.jpg" {
		return false
	}
	for _, ref := range entry.Images {
		if _, ok := images[ref]; !ok {
			return false
		}
	}
	return true
}

func readCatalogFile(root *os.Root, name string, limit int64) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errCatalogPack
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if int64(len(data)) > limit {
		return nil, errCatalogPack
	}
	return data, err
}
