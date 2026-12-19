package hub

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

type archiveNode struct {
	mu           sync.Mutex
	old          bool
	listResp     *proto.ArchiveListResponse
	listErr      error
	entryData    []byte
	entryMime    string
	entryName    string
	entryErr     error
	failAtOffset int64
	chunkLimit   int
	onEntry      func(proto.ArchiveEntryRequest)
	listReqs     []proto.ArchiveListRequest
	entryReqs    []proto.ArchiveEntryRequest
	m            *Machine
	cut          func()
}

func (a *archiveNode) connect(h *Hub) {
	toNode, nodeIn := io.Pipe()
	toHub, hubIn := io.Pipe()
	hubPeer, nodePeer := rpc.New("h", nodeIn), rpc.New("n", hubIn)
	nodePeer.OnRequest = a.handle
	ctx, cancel := context.WithCancel(context.Background())
	go hubPeer.Serve(ctx, toHub)
	go nodePeer.Serve(ctx, toNode)
	a.cut = func() { cancel(); toNode.Close(); toHub.Close(); hubPeer.Close(rpc.ErrClosed) }
	a.m = newMachine(h, MachineConfig{ID: "m1", Name: "box"})
	a.m.peer = hubPeer
	h.byID["m1"] = a.m
}

func (a *archiveNode) handle(_ context.Context, method string, params json.RawMessage) (any, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.old {
		return nil, errors.New("unknown method " + method)
	}
	switch method {
	case proto.MethodFileArchiveList:
		var req proto.ArchiveListRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, err
		}
		a.listReqs = append(a.listReqs, req)
		if a.listErr != nil {
			return nil, a.listErr
		}
		return a.listResp, nil
	case proto.MethodFileArchiveEntry:
		var req proto.ArchiveEntryRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, err
		}
		a.entryReqs = append(a.entryReqs, req)
		hook := a.onEntry
		if hook != nil {
			a.mu.Unlock()
			hook(req)
			a.mu.Lock()
		}
		if a.entryErr != nil {
			return nil, a.entryErr
		}
		if a.failAtOffset > 0 && req.Offset >= a.failAtOffset {
			return nil, &rpc.Error{Code: proto.CodeArchiveTooLarge, Message: "limit exceeded"}
		}
		step := req.Length
		if a.chunkLimit > 0 && (step == 0 || step > a.chunkLimit) {
			step = a.chunkLimit
		}
		end := min(int64(len(a.entryData)), req.Offset+int64(step))
		eof := end >= int64(len(a.entryData))
		var streamID proto.ArchiveStreamID
		if !eof {
			streamID = "st-1"
		}
		name := a.entryName
		if name == "" {
			name = "readme.md"
		}
		mimeType := a.entryMime
		if mimeType == "" {
			mimeType = "text/markdown"
		}
		return proto.ArchiveEntryChunk{
			Path:      "/work/demo.zip",
			Entry:     req.Entry,
			Name:      name,
			Size:      int64(len(a.entryData)),
			SizeKnown: true,
			Mime:      mimeType,
			Modified:  time.Unix(1700000000, 0).UTC(),
			Revision:  "rev-1",
			StreamID:  streamID,
			Offset:    req.Offset,
			Data:      a.entryData[req.Offset:end],
			EOF:       eof,
		}, nil
	default:
		return nil, errors.New("unexpected method " + method)
	}
}

func archiveTestHub(t *testing.T, node *archiveNode) (*Hub, *http.ServeMux) {
	t.Helper()
	h := newTestHub(t)
	node.connect(h)
	t.Cleanup(node.cut)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/machines/{mid}/file/archive", h.withMachine(h.archiveList))
	mux.HandleFunc("GET /api/v1/machines/{mid}/file/archive/entry", h.withMachine(h.archiveEntry))
	return h, mux
}

func TestArchiveFeatureAdvertised(t *testing.T) {
	if !slices.Contains(proto.Features, proto.FeatureFileArchive) {
		t.Fatalf("proto.Features lacks %q", proto.FeatureFileArchive)
	}
}

func TestArchiveListAndErrorMapping(t *testing.T) {
	node := &archiveNode{
		listResp: &proto.ArchiveListResponse{
			Path:          "/work/demo.zip",
			Name:          "demo.zip",
			Format:        "zip",
			Size:          256,
			Revision:      "rev-1",
			Entries:       []proto.ArchiveEntry{{Path: "a.txt", Name: "a.txt", Size: 5, SizeKnown: true}},
			TotalEntries:  1,
			MaxEntryBytes: proto.ArchiveMaxEntryBytes,
		},
	}
	_, mux := archiveTestHub(t, node)

	// Missing path -> 400.
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/machines/m1/file/archive", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing path status = %d, want 400", rec.Code)
	}

	// Happy path.
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/machines/m1/file/archive?path=demo.zip&cwd=/work", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var got proto.ArchiveListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Format != "zip" || len(got.Entries) != 1 || got.Entries[0].Path != "a.txt" {
		t.Fatalf("unexpected list response: %+v", got)
	}

	// Structured archive error mappings.
	errCases := []struct {
		rpcCode    string
		wantStatus int
		lang       string
		wantSubstr string
	}{
		{proto.CodeArchiveUnsupported, http.StatusUnsupportedMediaType, "en", "not supported"},
		{proto.CodeArchiveEncrypted, http.StatusUnprocessableEntity, "zh-Hans", "加密"},
		{proto.CodeArchiveCorrupt, http.StatusUnprocessableEntity, "ja", "破損"},
		{proto.CodeArchiveTooLarge, http.StatusRequestEntityTooLarge, "en", "size limit"},
		{proto.CodeArchiveSymlink, http.StatusUnprocessableEntity, "en", "Symbolic links"},
		{proto.CodeArchiveInvalidEntry, http.StatusBadRequest, "en", "cannot be opened"},
		{proto.CodeNotFound, http.StatusNotFound, "en", ""},
		{proto.CodeFileChanged, http.StatusConflict, "en", ""},
	}
	for _, tc := range errCases {
		node.mu.Lock()
		node.listErr = &rpc.Error{Code: tc.rpcCode, Message: "detail"}
		node.mu.Unlock()
		req := httptest.NewRequest("GET", "/api/v1/machines/m1/file/archive?path=demo.zip", nil)
		req.Header.Set("Accept-Language", tc.lang)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != tc.wantStatus {
			t.Errorf("%s status = %d, want %d (body=%s)", tc.rpcCode, rec.Code, tc.wantStatus, rec.Body.String())
		}
		var body struct {
			Code  string `json:"code"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s invalid json: %v", tc.rpcCode, err)
		}
		if body.Code != tc.rpcCode {
			t.Errorf("%s code = %q, want %q", tc.rpcCode, body.Code, tc.rpcCode)
		}
		if tc.wantSubstr != "" && !strings.Contains(body.Error, tc.wantSubstr) {
			t.Errorf("%s (%s) error = %q, want substring %q", tc.rpcCode, tc.lang, body.Error, tc.wantSubstr)
		}
	}

	// Old node -> 409 node_outdated.
	node.mu.Lock()
	node.listErr = nil
	node.old = true
	node.mu.Unlock()
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/machines/m1/file/archive?path=demo.zip", nil))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), proto.CodeNodeOutdated) {
		t.Fatalf("old node = %d %s, want 409 node_outdated", rec.Code, rec.Body.String())
	}
}

func TestArchiveEntryStreamingAndHeaders(t *testing.T) {
	payload := bytes.Repeat([]byte("0123456789abcdef"), 16) // 256 bytes
	node := &archiveNode{
		entryData:  payload,
		entryMime:  "image/png",
		entryName:  "shot.png",
		chunkLimit: 64, // force 4 chunks
	}
	_, mux := archiveTestHub(t, node)

	// Missing entry -> 400.
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/machines/m1/file/archive/entry?path=demo.zip", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing entry status = %d, want 400", rec.Code)
	}

	// Multi-chunk inline image stream.
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/machines/m1/file/archive/entry?path=demo.zip&cwd=/work&entry=img/shot.png&inline=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("entry status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if !bytes.Equal(rec.Body.Bytes(), payload) {
		t.Fatalf("streamed bytes mismatch: got %d want %d", rec.Body.Len(), len(payload))
	}
	if got := rec.Header().Get("Content-Type"); got != "image/png" {
		t.Fatalf("Content-Type = %q, want image/png", got)
	}
	if got := rec.Header().Get("Content-Disposition"); !strings.HasPrefix(got, "inline;") || !strings.Contains(got, "shot.png") {
		t.Fatalf("Content-Disposition = %q, want inline shot.png", got)
	}
	if got := rec.Header().Get("Content-Security-Policy"); got != "sandbox" {
		t.Fatalf("CSP = %q, want sandbox", got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if len(node.entryReqs) != 4 || node.entryReqs[1].StreamID != "st-1" || node.entryReqs[1].Offset != 64 {
		t.Fatalf("unexpected chunk requests: %+v", node.entryReqs)
	}

	// HTML must never be served inline even when inline=1, and carries CSP sandbox.
	node.mu.Lock()
	node.entryMime = "text/html"
	node.entryName = "index.html"
	node.entryData = []byte("<h1>hi</h1>")
	node.chunkLimit = 1024
	node.mu.Unlock()
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/machines/m1/file/archive/entry?path=demo.zip&entry=index.html&inline=1", nil))
	if !strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("HTML must stay attachment, got %q", rec.Header().Get("Content-Disposition"))
	}
	if rec.Header().Get("Content-Security-Policy") != "sandbox" {
		t.Fatalf("HTML must carry sandbox CSP")
	}

	// PDF inline omits CSP sandbox (matching downloadFile).
	node.mu.Lock()
	node.entryMime = "application/pdf"
	node.entryName = "doc.pdf"
	node.entryData = []byte("%PDF-1.7\n")
	node.mu.Unlock()
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/machines/m1/file/archive/entry?path=demo.zip&entry=doc.pdf&inline=1", nil))
	if !strings.HasPrefix(rec.Header().Get("Content-Disposition"), "inline") || rec.Header().Get("Content-Security-Policy") != "" {
		t.Fatalf("PDF headers = cd:%q csp:%q", rec.Header().Get("Content-Disposition"), rec.Header().Get("Content-Security-Policy"))
	}

	// Mid-stream failure aborts the HTTP response via http.ErrAbortHandler.
	node.mu.Lock()
	node.entryData = payload
	node.chunkLimit = 64
	node.failAtOffset = 64
	node.mu.Unlock()
	var panicked any
	func() {
		defer func() { panicked = recover() }()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/machines/m1/file/archive/entry?path=demo.zip&entry=big.bin", nil))
	}()
	if panicked != http.ErrAbortHandler {
		t.Fatalf("mid-stream error panic = %v, want http.ErrAbortHandler", panicked)
	}
}

func TestArchiveEntryFlushesChunksThroughOuterLayers(t *testing.T) {
	payload := bytes.Repeat([]byte("line-of-archive-text-for-stream\n"), 4) // 128 bytes (2x 64B chunks)
	for _, enc := range []string{"identity", "gzip"} {
		t.Run(enc, func(t *testing.T) {
			secondRequested := make(chan struct{})
			releaseSecond := make(chan struct{})
			var releaseOnce sync.Once
			unblock := func() { releaseOnce.Do(func() { close(releaseSecond) }) }
			t.Cleanup(unblock)

			node := &archiveNode{
				entryData:  payload,
				entryMime:  "text/plain; charset=utf-8",
				entryName:  "log.txt",
				chunkLimit: 64,
				onEntry: func(req proto.ArchiveEntryRequest) {
					if req.Offset == 64 {
						close(secondRequested)
						<-releaseSecond
					}
				},
			}
			h, mux := archiveTestHub(t, node)
			srv := httptest.NewServer(h.outerLayers(jsonRouteErrors(mux)))
			t.Cleanup(srv.Close)

			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/v1/machines/m1/file/archive/entry?path=demo.zip&entry=log.txt", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Accept-Encoding", enc)

			client := &http.Client{Transport: &http.Transport{DisableCompression: true}}
			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("first chunk headers were not flushed before chunk 2 arrived: %v", err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, want 200", resp.StatusCode)
			}

			var reader io.Reader = resp.Body
			if enc == "gzip" {
				if got := resp.Header.Get("Content-Encoding"); got != "gzip" {
					t.Fatalf("Content-Encoding = %q, want gzip", got)
				}
				gz, err := gzip.NewReader(resp.Body)
				if err != nil {
					t.Fatalf("gzip header not flushed with first chunk: %v", err)
				}
				defer gz.Close()
				reader = gz
			}

			// First 64-byte chunk must arrive BEFORE chunk 2 is released on the node.
			first := make([]byte, 64)
			if _, err := io.ReadFull(reader, first); err != nil {
				t.Fatalf("first chunk body was not flushed before chunk 2 arrived: %v", err)
			}
			if !bytes.Equal(first, payload[:64]) {
				t.Fatalf("first chunk = %q, want %q", first, payload[:64])
			}
			select {
			case <-secondRequested:
			case <-ctx.Done():
				t.Fatal("timed out waiting for second chunk request")
			}

			unblock()
			rest, err := io.ReadAll(reader)
			if err != nil {
				t.Fatalf("reading remaining chunks: %v", err)
			}
			if !bytes.Equal(rest, payload[64:]) {
				t.Fatalf("remaining bytes = %q, want %q", rest, payload[64:])
			}
		})
	}
}
