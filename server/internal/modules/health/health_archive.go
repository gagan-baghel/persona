package health

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lazyre"
)

// The Health archive's routes (docs/assistant/health-archive.md, #18137): the phone uploads raw HealthKit samples in
// batches with its full credential; the owner and any credential the hub let through with health.archive.read read
// them. The hub has checked the scope on the route (extwire.ScopeHealthArchiveRead); this side checks the role.

const healthArchiveKey = "health.archive"

// Limits of one batch (the contract's "Uploading a batch").
const (
	archiveMaxItems   = 5000
	archiveMaxGzip    = 4 << 20
	archiveMaxDecoded = 24 << 20
	archiveMaxLimit   = 2000
	archiveDefLimit   = 500
	archiveMaxRefs    = 1000
	archiveMaxText    = 256
)

// archiveIDPattern is a batch's or a stream's id; archiveUUIDPattern a HealthKit UUID in either case.
var (
	archiveIDPattern   = lazyre.New(`^[A-Za-z0-9_-]{1,64}$`)
	archiveUUIDPattern = intakeUUIDPattern
)

func (s *Service) archiveRoutes(handle func(string, http.HandlerFunc)) {
	handle("POST /api/v1/assistant/health/archive/batches", s.postArchiveBatch)
	handle("GET /api/v1/assistant/health/archive/batches/{id}", s.getArchiveBatch)
	handle("GET /api/v1/assistant/health/archive/changes", s.getArchiveChanges)
	handle("GET /api/v1/assistant/health/archive/samples", s.getArchiveSamples)
	handle("GET /api/v1/assistant/health/archive/status", s.getArchiveStatus)
	handle("GET /api/v1/assistant/health/archive/settings", s.getArchiveSettings)
	handle("PUT /api/v1/assistant/health/archive/settings", s.putArchiveSettings)
}

// archiveReader: a full credential, or one the hub let through on a read route because it holds health.archive.read
// (a scoped device token or an extension). Read-only and answer-only devices are refused.
func archiveReader(w http.ResponseWriter, r *http.Request) bool {
	if fullRole(r) {
		return true
	}
	if role, ok := singleRole(r); ok {
		switch role {
		case "scoped", "extension":
			return true
		}
	}
	archiveForbidden(w)
	return false
}

func archiveWriter(w http.ResponseWriter, r *http.Request) bool {
	if fullRole(r) {
		return true
	}
	archiveForbidden(w)
	return false
}

func archiveForbidden(w http.ResponseWriter) {
	apierr.WriteCode(w, http.StatusForbidden, "permission_denied", i18n.Err("assistant-health_archive.forbidden"))
}

func archiveUnavailable(w http.ResponseWriter) {
	apierr.Write(w, http.StatusServiceUnavailable, i18n.Err("assistant-health_archive.unavailable"))
}

func archiveBadQuery(w http.ResponseWriter) {
	apierr.WriteCode(w, http.StatusBadRequest, "invalid_health_archive_query", i18n.Err("assistant-health_archive.invalid_query"))
}

func (s *Service) archiveStore(w http.ResponseWriter) healthArchiveStore {
	st := s.h.ArchiveStore()
	if st == nil {
		archiveUnavailable(w)
	}
	return st
}

// archiveSettings is the owner's switch; off until they turn it on.
func (s *Service) archiveSettings(ctx context.Context) (assistantwire.HealthArchiveSettings, error) {
	var v assistantwire.HealthArchiveSettings
	st := s.store()
	if st == nil {
		return v, errors.New("no settings store")
	}
	_, err := st.Setting(ctx, healthArchiveKey, &v)
	return v, err
}

func (s *Service) getArchiveSettings(w http.ResponseWriter, r *http.Request) {
	if !archiveReader(w, r) {
		return
	}
	v, err := s.archiveSettings(r.Context())
	if err != nil {
		archiveUnavailable(w)
		return
	}
	intakeJSON(w, v)
}

// putArchiveSettings switches the archive at the revision the caller read: 409 with the current state when it moved.
func (s *Service) putArchiveSettings(w http.ResponseWriter, r *http.Request) {
	if !archiveWriter(w, r) {
		return
	}
	var payload *struct {
		Enabled  *bool  `json:"enabled"`
		Revision *int64 `json:"revision"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&payload); err != nil || payload == nil || payload.Enabled == nil || payload.Revision == nil || *payload.Revision < 0 {
		apierr.WriteCode(w, http.StatusBadRequest, "invalid_health_archive_settings", i18n.Err("assistant-health_archive.invalid_settings"))
		return
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		apierr.WriteCode(w, http.StatusBadRequest, "invalid_health_archive_settings", i18n.Err("assistant-health_archive.invalid_settings"))
		return
	}
	req := assistantwire.HealthArchiveSettings{Enabled: *payload.Enabled, Revision: *payload.Revision}
	s.archiveMu.Lock()
	defer s.archiveMu.Unlock()
	cur, err := s.archiveSettings(r.Context())
	if err != nil {
		archiveUnavailable(w)
		return
	}
	if req.Revision != cur.Revision {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(struct {
			Error    string                              `json:"error"`
			Code     string                              `json:"code"`
			Settings assistantwire.HealthArchiveSettings `json:"settings"`
		}{i18n.Err("assistant-health_archive.conflict").Error(), "revision_conflict", cur})
		return
	}
	if req.Enabled != cur.Enabled {
		cur.Enabled, cur.Revision = req.Enabled, cur.Revision+1
		if err := s.store().PutSetting(r.Context(), healthArchiveKey, cur); err != nil {
			archiveUnavailable(w)
			return
		}
		s.logf("health archive: switched %s (revision %d)", map[bool]string{true: "on", false: "off"}[cur.Enabled], cur.Revision)
	}
	intakeJSON(w, cur)
}

// readArchiveBody is the request's body, decoded from gzip when it says so, within the batch limits.
func readArchiveBody(w http.ResponseWriter, r *http.Request) ([]byte, int) {
	switch enc := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Encoding"))); enc {
	case "", "identity":
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, archiveMaxDecoded))
		if err != nil {
			return nil, archiveReadStatus(err)
		}
		return b, 0
	case "gzip":
		zr, err := gzip.NewReader(http.MaxBytesReader(w, r.Body, archiveMaxGzip))
		if err != nil {
			return nil, archiveReadStatus(err)
		}
		defer zr.Close()
		b, err := io.ReadAll(io.LimitReader(zr, archiveMaxDecoded+1))
		if err != nil {
			return nil, archiveReadStatus(err)
		}
		if len(b) > archiveMaxDecoded {
			return nil, http.StatusRequestEntityTooLarge
		}
		return b, 0
	default:
		return nil, http.StatusUnsupportedMediaType
	}
}

func archiveReadStatus(err error) int {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusBadRequest
}

func (s *Service) postArchiveBatch(w http.ResponseWriter, r *http.Request) {
	if !archiveWriter(w, r) {
		return
	}
	body, status := readArchiveBody(w, r)
	if status != 0 {
		apierr.WriteCode(w, status, "invalid_health_archive_batch", i18n.Err("assistant-health_archive.invalid_batch"))
		return
	}
	var b assistantwire.HealthArchiveBatch
	if err := json.Unmarshal(body, &b); err != nil || validArchiveBatch(b, time.Now()) != nil {
		apierr.WriteCode(w, http.StatusBadRequest, "invalid_health_archive_batch", i18n.Err("assistant-health_archive.invalid_batch"))
		return
	}
	settings, err := s.archiveSettings(r.Context())
	if err != nil {
		archiveUnavailable(w)
		return
	}
	if !settings.Enabled {
		apierr.WriteCode(w, http.StatusConflict, "health_archive_disabled", i18n.Err("assistant-health_archive.disabled"))
		return
	}
	st := s.archiveStore(w)
	if st == nil {
		return
	}
	res, err := st.HealthArchiveWrite(r.Context(), b, time.Now())
	if err != nil {
		s.logf("health archive: batch of %d %s samples: %v", len(b.Samples), b.Of, err) // never a value
		archiveUnavailable(w)
		return
	}
	intakeJSON(w, res)
}

var errArchiveBatch = errors.New("health archive: invalid batch")

// validArchiveBatch checks a batch's shape. Type and kind names need only be well formed: there is no allow-list.
func validArchiveBatch(b assistantwire.HealthArchiveBatch, now time.Time) error {
	if b.V != assistantwire.HealthArchiveBatchVersion || !archiveIDPattern.MatchString(string(b.Batch)) ||
		!archiveIDPattern.MatchString(string(b.Stream.Install)) || !b.Trigger.Valid() || !b.Phase.Valid() || !b.Of.Valid() ||
		!b.Class.Valid() || b.Generation < 0 || len(b.Samples)+len(b.Deleted) > archiveMaxItems ||
		len(b.Sources) > archiveMaxRefs || len(b.Devices) > archiveMaxRefs || len(b.Anchor) > 64<<10 ||
		!archiveTexts(b.Stream.TimeZone, b.Stream.DeviceModel, b.Stream.OSVersion, b.Stream.AppVersion) {
		return errArchiveBatch
	}
	for _, src := range b.Sources {
		if !archiveTexts(string(src.BundleID), src.Name, src.Version) {
			return errArchiveBatch
		}
	}
	for _, d := range b.Devices {
		if !archiveTexts(d.Name, d.Model, d.Hardware, string(d.ProductType)) {
			return errArchiveBatch
		}
	}
	earliest, latest := time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC), now.Add(24*time.Hour)
	for _, s := range b.Samples {
		start, end := s.Start.Time(), s.End.Time()
		if !archiveUUIDPattern.MatchString(string(s.UUID)) || s.Start.IsZero() || s.End.IsZero() || end.Before(start) ||
			start.Before(earliest) || end.After(latest) || s.Value != nil && (math.IsNaN(*s.Value) || math.IsInf(*s.Value, 0)) ||
			!archiveTexts(s.TZ, s.ValueLabel, s.Unit) || !archiveIndex(s.Source, len(b.Sources)) || !archiveIndex(s.Device, len(b.Devices)) ||
			len(s.Associations) > archiveMaxRefs {
			return errArchiveBatch
		}
		for _, a := range s.Associations {
			if !archiveUUIDPattern.MatchString(string(a.UUID)) || a.Of != "" && !a.Of.Valid() {
				return errArchiveBatch
			}
		}
	}
	for _, u := range b.Deleted {
		if !archiveUUIDPattern.MatchString(string(u)) {
			return errArchiveBatch
		}
	}
	return nil
}

func archiveTexts(texts ...string) bool {
	for _, t := range texts {
		if len(t) > archiveMaxText {
			return false
		}
	}
	return true
}

func archiveIndex(i *int, n int) bool { return i == nil || *i >= 0 && *i < n }

func (s *Service) getArchiveBatch(w http.ResponseWriter, r *http.Request) {
	if !archiveReader(w, r) {
		return
	}
	id := r.PathValue("id")
	if !archiveIDPattern.MatchString(id) {
		archiveBadQuery(w)
		return
	}
	st := s.archiveStore(w)
	if st == nil {
		return
	}
	v, ok, err := st.HealthArchiveBatchStatus(r.Context(), assistantwire.HealthArchiveBatchID(id))
	if err != nil {
		archiveUnavailable(w)
		return
	}
	if !ok {
		apierr.Write(w, http.StatusNotFound, i18n.Err("assistant-health_archive.not_found"))
		return
	}
	intakeJSON(w, v)
}

func archiveLimit(r *http.Request) (int, bool) {
	n, ok := intakeQueryInt(r, "limit", archiveDefLimit, 1, archiveMaxLimit)
	return int(n), ok
}

func (s *Service) getArchiveChanges(w http.ResponseWriter, r *http.Request) {
	if !archiveReader(w, r) {
		return
	}
	after, a := intakeQueryInt(r, "after", 0, 0, math.MaxInt64)
	limit, b := archiveLimit(r)
	var types []assistantwire.HealthArchiveSampleType
	if q := r.URL.Query(); q.Has("types") {
		raw := q.Get("types")
		if raw == "" {
			b = false
		} else {
			for _, t := range strings.Split(raw, ",") {
				v := assistantwire.HealthArchiveSampleType(strings.TrimSpace(t))
				if !v.Valid() || len(types) >= 200 {
					b = false
					break
				}
				types = append(types, v)
			}
		}
	}
	if !a || !b {
		archiveBadQuery(w)
		return
	}
	st := s.archiveStore(w)
	if st == nil {
		return
	}
	page, err := st.HealthArchiveChanges(r.Context(), assistantwire.HealthArchiveSeq(after), limit, types)
	if err != nil {
		archiveUnavailable(w)
		return
	}
	intakeJSON(w, page)
}

func archiveTimeParam(r *http.Request, name string) (time.Time, bool) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return time.Time{}, true
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	return t.UTC(), err == nil
}

func (s *Service) getArchiveSamples(w http.ResponseWriter, r *http.Request) {
	if !archiveReader(w, r) {
		return
	}
	q := r.URL.Query()
	of := assistantwire.HealthArchiveSampleType(q.Get("type"))
	from, a := archiveTimeParam(r, "start")
	until, b := archiveTimeParam(r, "end")
	limit, c := archiveLimit(r)
	deleted, err := false, error(nil)
	if q.Has("include_deleted") {
		deleted, err = strconv.ParseBool(q.Get("include_deleted"))
	}
	_, _, cursorOK := assistantwire.ParseHealthArchiveCursor(q.Get("cursor"))
	if !of.Valid() || !a || !b || !c || err != nil || !from.IsZero() && !until.IsZero() && !from.Before(until) || q.Get("cursor") != "" && !cursorOK {
		archiveBadQuery(w)
		return
	}
	st := s.archiveStore(w)
	if st == nil {
		return
	}
	page, err := st.HealthArchiveSamples(r.Context(), assistantwire.HealthArchiveSampleQuery{Of: of, From: from, Until: until,
		Cursor: q.Get("cursor"), Limit: limit, IncludeDeleted: deleted})
	if err != nil {
		archiveUnavailable(w)
		return
	}
	intakeJSON(w, page)
}

func (s *Service) getArchiveStatus(w http.ResponseWriter, r *http.Request) {
	if !archiveReader(w, r) {
		return
	}
	settings, err := s.archiveSettings(r.Context())
	if err != nil {
		archiveUnavailable(w)
		return
	}
	st := s.archiveStore(w)
	if st == nil {
		return
	}
	v, err := st.HealthArchiveStatus(r.Context())
	if err != nil {
		archiveUnavailable(w)
		return
	}
	v.Enabled, v.Revision = settings.Enabled, settings.Revision
	intakeJSON(w, v)
}
