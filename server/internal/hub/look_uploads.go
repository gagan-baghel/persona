package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/hub/lookupload"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lookmedia"
)

// Uploaded looks (docs/apple/persona.md "Uploading an image", #2404, #15449): the user makes Persona's avatar from one
// or more still or animated pictures of their own in the apps, optionally with per-state pictures and a theme color,
// and edits or deletes it later. The hub turns the pictures into a format-1 persona package in personas/u-<hex>/, so
// every app that shows packages shows it. Only packages made this way can be edited or deleted here: one placed by
// hand, a built-in one and an extension's are left alone.
//
// The avatar sizes (64–512) are always still (frame 0). Automatic states follow the main picture (animating with it
// when animated, with each state's mark drawn on every frame; automatic offline stays still, frame 0, gray, asleep).
// States with their own picture get the state's mark on every frame unless mark is false (idle has no mark). Unmarked
// generated frames are kept in .edit/ (ignored by persona.go) so PATCH can toggle marks or revert states to automatic
// without storing original uploaded bytes.
//
// The stateless validation, decoding, error mapping, manifest classification and the upload/patch pure planning and
// frame/color merge live in hub/lookupload; this file keeps the HTTP routes, the locks, the existing persona.json and
// .edit byte reads, the disk staging/atomic replacement and the broadcasts.

const (
	lookUploadIDPrefix = "u-"
	lookUploadMaxBody  = 34 << 20 // JSON body: 24 MB of images in base64 (32 MB) plus JSON overhead
	// lookUploadMaxLooks is the root-owned cap the count check enforces; the canonical bound lives with the pure
	// planning rules in lookupload.MaxLooks.
	lookUploadMaxLooks = lookupload.MaxLooks
)

// lookUploadsMu keeps concurrent uploads, edits and deletes from counting or writing the directory at once.
var lookUploadsMu sync.Mutex

// lookSwapMu coordinates directory swaps and removals against concurrent package walks (os.DirFS opens directory
// handles across multiple syscalls, so removing a swapped-out old directory while a walk holds an open dirfd to it
// would otherwise produce an empty directory read). Only the short rename/swap+remove step takes the write lock.
var lookSwapMu sync.RWMutex

// lookUploadCrop is the JSON crop rectangle on POST and PATCH /api/v1/looks/uploads.
type lookUploadCrop struct {
	X    int `json:"x"`
	Y    int `json:"y"`
	Side int `json:"side"`
}

func (c *lookUploadCrop) toMedia() *lookmedia.Crop {
	if c == nil {
		return nil
	}
	v := lookmedia.NewCrop(c.X, c.Y, c.Side)
	return &v
}

// lookUploadStateInput is one state entry in POST or PATCH /api/v1/looks/uploads.
type lookUploadStateInput struct {
	Image *string         `json:"image,omitempty"`
	Crop  *lookUploadCrop `json:"crop,omitempty"`
	Mark  *bool           `json:"mark,omitempty"`
	Auto  *bool           `json:"auto,omitempty"`
}

// lookUploadRequest is POST /api/v1/looks/uploads's body.
type lookUploadRequest struct {
	Name     string                          `json:"name"`
	Subtitle string                          `json:"subtitle"`
	Image    string                          `json:"image"`
	Crop     *lookUploadCrop                 `json:"crop,omitempty"`
	States   map[string]lookUploadStateInput `json:"states,omitempty"`
	Color    string                          `json:"color,omitempty"`
	Choose   bool                            `json:"choose"`
}

// lookPatchResponse is PATCH /api/v1/looks/uploads/{id}'s response body.
type lookPatchResponse struct {
	Look lookView `json:"look"`
}

// personasChangedEvent notifies connected clients that the personas / looks list changed.
type personasChangedEvent struct {
	Type string `json:"type"`
}

// lookPatchRequest is PATCH /api/v1/looks/uploads/{id}'s body.
type lookPatchRequest struct {
	Name     *string                         `json:"name,omitempty"`
	Subtitle *string                         `json:"subtitle,omitempty"`
	Image    *string                         `json:"image,omitempty"`
	Crop     *lookUploadCrop                 `json:"crop,omitempty"`
	States   map[string]lookUploadStateInput `json:"states,omitempty"`
	Color    *string                         `json:"color,omitempty"`
}

func (h *Hub) lookUploadRoutes(api *http.ServeMux) {
	api.HandleFunc("POST /api/v1/looks/uploads", func(w http.ResponseWriter, r *http.Request) {
		var body lookUploadRequest
		if err := decodeJSONBody(w, r, &body, lookUploadMaxBody); err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				writeLookUploadErr(w, lookupload.NewRefusal(http.StatusRequestEntityTooLarge, "too_large", i18n.Args{"mb": lookupload.MaxTotalImageMB}))
				return
			}
			writeBodyErr(w, err, err)
			return
		}
		view, cur, err := h.uploadLook(r.Context(), body)
		if err != nil {
			writeLookUploadErr(w, err)
			return
		}
		out := map[string]any{"look": view}
		if cur != nil {
			out["current"] = cur
		}
		writeJSON(w, out)
	})
	api.HandleFunc("PATCH /api/v1/looks/uploads/{id}", func(w http.ResponseWriter, r *http.Request) {
		var body lookPatchRequest
		if err := decodeJSONBody(w, r, &body, lookUploadMaxBody); err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				writeLookUploadErr(w, lookupload.NewRefusal(http.StatusRequestEntityTooLarge, "too_large", i18n.Args{"mb": lookupload.MaxTotalImageMB}))
				return
			}
			writeBodyErr(w, err, err)
			return
		}
		view, err := h.patchUploadedLook(r.Context(), r.PathValue("id"), body)
		if err != nil {
			writeLookUploadErr(w, err)
			return
		}
		writeJSON(w, lookPatchResponse{Look: view})
	})
	api.HandleFunc("DELETE /api/v1/looks/uploads/{id}", func(w http.ResponseWriter, r *http.Request) {
		cur, err := h.deleteUploadedLook(r.Context(), r.PathValue("id"))
		if err != nil {
			writeLookUploadErr(w, err)
			return
		}
		writeJSON(w, map[string]any{"current": cur})
	})
}

func writeLookUploadErr(w http.ResponseWriter, err error) {
	if refusal := lookupload.AsRefusal(err); refusal != nil {
		writeErrCode(w, refusal.Status(), refusal.Code(), refusal.Err())
		return
	}
	writeErr(w, http.StatusInternalServerError, err)
}

// uploadLook makes a package from the uploaded picture(s), and chooses it when asked. It returns the new look as
// GET /api/v1/looks lists it, and the choice when it chose it.
func (h *Hub) uploadLook(ctx context.Context, req lookUploadRequest) (lookView, *lookCurrent, error) {
	states := make(map[string]lookupload.StateInput, len(req.States))
	for st, in := range req.States {
		states[st] = lookupload.NewStateInput(in.Image, in.Crop.toMedia(), in.Mark, in.Auto)
	}
	plan, err := lookupload.PlanUpload(lookupload.NewUploadInput(
		req.Name, req.Subtitle, req.Image, req.Crop.toMedia(), states, req.Color), personaStates)
	if err != nil {
		return lookView{}, nil, err
	}

	lookUploadsMu.Lock()
	defer lookUploadsMu.Unlock()
	if n := h.uploadedLookCount(); n >= lookUploadMaxLooks {
		return lookView{}, nil, lookupload.NewRefusal(http.StatusConflict, "too_many", i18n.Args{"max": lookUploadMaxLooks})
	}
	id, err := h.newUploadID()
	if err != nil {
		return lookView{}, nil, err
	}
	files, err := lookupload.BuildFiles(personaStates, personaFormat, extension.DefaultLook, id, plan.Name(), plan.Subtitle(),
		plan.MainFrames(), plan.OwnStates(), plan.ColorMode(), plan.ChosenColor(), time.Now().UTC().Truncate(time.Second))
	if err != nil {
		return lookView{}, nil, err
	}
	if err := h.writeUploadedLook(id, files); err != nil {
		return lookView{}, nil, err
	}
	h.logf("look %s uploaded (%s)", id, plan.Name())
	h.broadcast(map[string]any{"type": "personas"})
	h.meshTouch()

	looks := h.looks()
	var view lookView
	for _, v := range looks {
		if v.ID == id {
			view = v
		}
	}
	if view.ID == "" { // written but not listed: it would never show, so it is not kept either
		_ = os.RemoveAll(filepath.Join(h.personasDir(), id))
		return lookView{}, nil, fmt.Errorf("look %s was written but does not check out", id)
	}
	if !req.Choose || h.store == nil {
		return view, nil, nil
	}
	cur, err := h.chooseLook(ctx, id, looks)
	if err != nil {
		return view, nil, err
	}
	return view, &cur, nil
}

// patchUploadedLook edits an existing uploaded look in place (keeping its id, changing rev, swapping atomically).
func (h *Hub) patchUploadedLook(ctx context.Context, id string, req lookPatchRequest) (lookView, error) {
	if !personaIDPattern.MatchString(id) {
		return lookView{}, lookupload.NewRefusal(http.StatusNotFound, "not_found")
	}
	if req.Crop != nil && req.Image == nil {
		return lookView{}, lookupload.NewRefusal(http.StatusBadRequest, "bad_fields")
	}
	if req.Name == nil && req.Subtitle == nil && req.Image == nil && req.Color == nil && len(req.States) == 0 {
		return lookView{}, lookupload.NewRefusal(http.StatusBadRequest, "bad_fields")
	}

	states := make(map[string]lookupload.StateInput, len(req.States))
	for st, in := range req.States {
		states[st] = lookupload.NewStateInput(in.Image, in.Crop.toMedia(), in.Mark, in.Auto)
	}
	// Validate inputs that do not depend on disk state and enforce byte budgets before decoding.
	plan, err := lookupload.PreparePatch(lookupload.NewPatchInput(
		req.Name, req.Subtitle, req.Image, req.Crop.toMedia(), states, req.Color), personaStates)
	if err != nil {
		return lookView{}, err
	}

	// Check existence/ownership after the pure validation so invalid ids still fail fast on bad inputs while a
	// client's mark-only update still gets the 404/409 semantics.
	lookUploadsMu.Lock()
	defer lookUploadsMu.Unlock()

	dir := filepath.Join(h.personasDir(), id)
	rawManifest, err := os.ReadFile(filepath.Join(dir, "persona.json"))
	if errors.Is(err, os.ErrNotExist) {
		// Check if it is a built-in or extension look (exists in looks list, but not an uploaded dir).
		if h.hasNonUploadedLook(id) {
			return lookView{}, lookupload.NewRefusal(http.StatusConflict, "not_uploaded")
		}
		return lookView{}, lookupload.NewRefusal(http.StatusNotFound, "not_found")
	} else if err != nil {
		return lookView{}, err
	}
	var existing lookupload.Manifest
	if err := json.Unmarshal(rawManifest, &existing); err != nil || existing.Source().Kind() != lookupload.Kind {
		return lookView{}, lookupload.NewRefusal(http.StatusConflict, "not_uploaded")
	}

	// Validate mark-only toggles against existing own states before heavy image decoding.
	if err := plan.CheckMarks(existing); err != nil {
		return lookView{}, err
	}

	readFile := func(rel string) ([]byte, error) {
		return os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
	}
	files, nextName, err := plan.Build(personaStates, personaFormat, extension.DefaultLook, id, existing, readFile, time.Now())
	if err != nil {
		return lookView{}, err
	}

	if err := h.replaceUploadedLook(id, files); err != nil {
		return lookView{}, err
	}
	h.logf("look %s updated (%s)", id, nextName)
	h.broadcast(personasChangedEvent{Type: "personas"})
	h.meshTouch()

	looks := h.looks()
	for _, v := range looks {
		if v.ID == id {
			return v, nil
		}
	}
	return lookView{}, fmt.Errorf("look %s was updated but does not check out", id)
}

func (h *Hub) hasNonUploadedLook(id string) bool {
	for _, p := range h.personaPackages() {
		if p.id == id {
			return !lookupload.IsUploadedManifest(p.raw)
		}
	}
	return false
}

// deleteUploadedLook deletes a package the hub made from an upload. When it was the chosen look, the default is chosen.
func (h *Hub) deleteUploadedLook(ctx context.Context, id string) (lookCurrent, error) {
	if !personaIDPattern.MatchString(id) {
		return lookCurrent{}, lookupload.NewRefusal(http.StatusNotFound, "not_found")
	}
	lookUploadsMu.Lock()
	defer lookUploadsMu.Unlock()
	dir := filepath.Join(h.personasDir(), id)
	raw, err := os.ReadFile(filepath.Join(dir, "persona.json"))
	if errors.Is(err, os.ErrNotExist) {
		return lookCurrent{}, lookupload.NewRefusal(http.StatusNotFound, "not_found")
	} else if err != nil {
		return lookCurrent{}, err
	}
	if !lookupload.IsUploadedManifest(raw) {
		return lookCurrent{}, lookupload.NewRefusal(http.StatusConflict, "not_uploaded")
	}
	// Out of the list in one step (the hub skips dot directories), then off the disk.
	gone := filepath.Join(h.personasDir(), "."+id+".gone-"+randomHex(4))
	lookSwapMu.Lock()
	err = os.Rename(dir, gone)
	var removeErr error
	if err == nil {
		removeErr = os.RemoveAll(gone)
	}
	lookSwapMu.Unlock()
	if err != nil {
		return lookCurrent{}, err
	}
	if removeErr != nil {
		h.logf("look %s: remove %s: %v", id, gone, removeErr)
	}
	h.logf("look %s deleted", id)
	h.broadcast(map[string]any{"type": "personas"})
	h.meshTouch()

	looks := h.looks()
	chosen, err := h.lookChoice(ctx)
	if err != nil {
		return lookCurrent{}, err
	}
	if chosen != nil && chosen.ID == id {
		return h.chooseLook(ctx, extension.DefaultLook, looks)
	}
	return lookCurrentOf(chosen, looks), nil
}

// uploadedLookCount counts the packages in personas/ the hub made from uploads.
func (h *Hub) uploadedLookCount() int {
	entries, err := os.ReadDir(h.personasDir())
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), lookUploadIDPrefix) {
			continue
		}
		if raw, err := os.ReadFile(filepath.Join(h.personasDir(), e.Name(), "persona.json")); err == nil && lookupload.IsUploadedManifest(raw) {
			n++
		}
	}
	return n
}

func (h *Hub) newUploadID() (string, error) {
	for range 8 {
		id := lookUploadIDPrefix + randomHex(4)
		if _, err := os.Lstat(filepath.Join(h.personasDir(), id)); errors.Is(err, os.ErrNotExist) && !extension.ReservedLookID(id) {
			return id, nil
		}
	}
	return "", errors.New("no free look id")
}

// stageUploadedLook writes files into a dot directory beside the packages and validates it with openPersona.
func (h *Hub) stageUploadedLook(id string, files map[string][]byte) (string, error) {
	root := h.personasDir()
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(root, "."+id+".new-")
	if err != nil {
		return "", err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(tmp)
		}
	}()
	for name, b := range files {
		p := filepath.Join(tmp, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return "", err
		}
		if err := os.WriteFile(p, b, 0o600); err != nil {
			return "", err
		}
	}
	if _, err := openPersona(os.DirFS(tmp), id); err != nil {
		return "", fmt.Errorf("the package made from the upload does not check out: %w", err)
	}
	ok = true
	return tmp, nil
}

// writeUploadedLook writes the package beside the others under a dot name (the hub skips those) and moves it into place
// in one step, so no list ever has half of it.
func (h *Hub) writeUploadedLook(id string, files map[string][]byte) error {
	tmp, err := h.stageUploadedLook(id, files)
	if err != nil {
		return err
	}
	lookSwapMu.Lock()
	err = os.Rename(tmp, filepath.Join(h.personasDir(), id))
	lookSwapMu.Unlock()
	if err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	return nil
}

// replaceUploadedLook writes the edited package beside the old one under a dot name, validates it, atomically swaps
// the directories so concurrent readers always see either the old or new package, and deletes the replaced directory.
func (h *Hub) replaceUploadedLook(id string, files map[string][]byte) error {
	tmp, err := h.stageUploadedLook(id, files)
	if err != nil {
		return err
	}
	lookSwapMu.Lock()
	err = swapLookDirs(tmp, filepath.Join(h.personasDir(), id))
	_ = os.RemoveAll(tmp)
	lookSwapMu.Unlock()
	return err
}
