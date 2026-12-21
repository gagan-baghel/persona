// agysb runs the real agy binary as a black box against a fake egress network and records every request it sends.
//
//	agysb serve    fake egress: DNS (every name -> 127.0.0.1), HTTP and HTTPS (a certificate per SNI from a throwaway CA),
//	               an optional CONNECT proxy, and a scripted Gemini model endpoint; every request goes to egress.jsonl
//	agysb mcp      fake stdio MCP server with N probe tools (probe_tool_01..N, each with a unique schema field)
//	agysb drive    ACP client: runs `agy acp`, signs in with the Gemini API key method, attaches the fake MCP server,
//	               sends one prompt and waits for the turn to end
//	agysb verdict  reads a run directory and judges how the probe tools reached the model
//	agysb scrub    replaces literal words in every file of a run directory and counts private-address-like strings
//
// Only the standard library is used, so it builds anywhere Go is installed.
package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: agysb serve|mcp|drive|verdict|scrub [flags]")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "serve":
		serveMain(os.Args[2:])
	case "mcp":
		mcpMain(os.Args[2:])
	case "drive":
		driveMain(os.Args[2:])
	case "verdict":
		verdictMain(os.Args[2:])
	case "scrub":
		scrubMain(os.Args[2:])
	default:
		fmt.Fprintln(os.Stderr, "unknown subcommand", os.Args[1])
		os.Exit(2)
	}
}

// ---------- shared helpers ----------

func now() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }

func marshal(v any) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return bytes.TrimRight(b.Bytes(), "\n")
}

func marshalIndent(v any) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
	return b.Bytes()
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func rawOrString(b []byte) []byte {
	if json.Valid(b) {
		return b
	}
	return marshal(string(b))
}

// ---------- recorder ----------

type event struct {
	Seq        int               `json:"seq"`
	T          string            `json:"t"`
	Kind       string            `json:"kind"`
	Via        string            `json:"via,omitempty"`
	Host       string            `json:"host,omitempty"`
	SNI        string            `json:"sni,omitempty"`
	QType      string            `json:"qtype,omitempty"`
	ALPN       []string          `json:"alpn,omitempty"`
	Proto      string            `json:"proto,omitempty"`
	Method     string            `json:"method,omitempty"`
	Path       string            `json:"path,omitempty"`
	Query      string            `json:"query,omitempty"`
	Status     int               `json:"status,omitempty"`
	DurMS      int64             `json:"dur_ms,omitempty"`
	Script     string            `json:"script,omitempty"`
	Note       string            `json:"note,omitempty"`
	ReqBytes   int               `json:"req_bytes,omitempty"`
	RespBytes  int               `json:"resp_bytes,omitempty"`
	ReqHeaders map[string]string `json:"req_headers,omitempty"`
	ReqBody    any               `json:"req_body,omitempty"`
	ReqFile    string            `json:"req_body_file,omitempty"`
	RespBody   any               `json:"resp_body,omitempty"`
	RespFile   string            `json:"resp_body_file,omitempty"`
	Detail     string            `json:"detail,omitempty"`
}

type recorder struct {
	mu    sync.Mutex
	f     *os.File
	dir   string
	seq   int
	scrub []string
}

func newRecorder(dir, name string, scrub []string) *recorder {
	if err := os.MkdirAll(filepath.Join(dir, "bodies"), 0o755); err != nil {
		log.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		log.Fatal(err)
	}
	return &recorder{f: f, dir: dir, scrub: scrub}
}

func (r *recorder) next() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seq++
	return r.seq
}

func (r *recorder) clean(b []byte) []byte {
	for _, w := range r.scrub {
		b = bytes.ReplaceAll(b, []byte(w), []byte("<scrubbed>"))
	}
	return b
}

func (r *recorder) write(ev *event) {
	ev.T = now()
	line := append(r.clean(marshal(ev)), '\n')
	r.mu.Lock()
	defer r.mu.Unlock()
	_, _ = r.f.Write(line)
}

func (r *recorder) save(name string, b []byte) string {
	_ = os.WriteFile(filepath.Join(r.dir, "bodies", name), r.clean(b), 0o644)
	return "bodies/" + name
}

// body records a request or response body: JSON is redacted and kept inline when small, everything else goes to a file.
func (r *recorder) body(ev *event, which, ct string, b []byte, keepFile bool) {
	if len(b) == 0 {
		return
	}
	name := fmt.Sprintf("%04d.%s", ev.Seq, which)
	var inline any
	file := ""
	var v any
	switch {
	case json.Unmarshal(b, &v) == nil:
		v = redactJSON(v)
		pretty := marshalIndent(v)
		if len(pretty) <= 8<<10 && !keepFile {
			inline = v
		} else {
			file = r.save(name+".json", pretty)
		}
	case strings.Contains(ct, "x-www-form-urlencoded"):
		s := redactQuery(string(b))
		if len(s) <= 4<<10 && !keepFile {
			inline = s
		} else {
			file = r.save(name+".txt", []byte(s))
		}
	case isText(b):
		if len(b) <= 4<<10 && !keepFile {
			inline = string(b)
		} else {
			file = r.save(name+".txt", b)
		}
	default:
		file = r.save(name+".bin", b)
	}
	if which == "req" {
		ev.ReqBody, ev.ReqFile = inline, file
	} else {
		ev.RespBody, ev.RespFile = inline, file
	}
}

func isText(b []byte) bool {
	n := min(len(b), 512)
	return utf8.Valid(b[:n]) && !bytes.ContainsRune(b[:n], 0)
}

// ---------- redaction ----------

var secretName = regexp.MustCompile(`(?i)(token|secret|passw|credential|api[-_]?key|auth|cookie|csrf|private[-_]?key|^key$|signature)`)

func redacted(n int) string { return fmt.Sprintf("<redacted len=%d>", n) }

func redactHeaders(h http.Header) map[string]string {
	out := map[string]string{}
	for k, vs := range h {
		lk := strings.ToLower(k)
		v := strings.Join(vs, ", ")
		if secretName.MatchString(lk) {
			v = redacted(len(v))
		}
		out[lk] = v
	}
	return out
}

func redactQuery(q string) string {
	if q == "" {
		return ""
	}
	parts := strings.Split(q, "&")
	for i, p := range parts {
		if k, v, ok := strings.Cut(p, "="); ok && secretName.MatchString(k) {
			parts[i] = k + "=" + redacted(len(v))
		}
	}
	return strings.Join(parts, "&")
}

// redactJSON replaces string values under secret-looking keys. Numbers (maxOutputTokens) and objects (a tool schema
// property that happens to be called "token") are left alone.
func redactJSON(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if s, ok := val.(string); ok && secretName.MatchString(k) {
				x[k] = redacted(len(s))
				continue
			}
			x[k] = redactJSON(val)
		}
	case []any:
		for i := range x {
			x[i] = redactJSON(x[i])
		}
	}
	return v
}

func readBody(r *http.Request) []byte {
	b, _ := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	if strings.EqualFold(r.Header.Get("Content-Encoding"), "gzip") {
		if zr, err := gzip.NewReader(bytes.NewReader(b)); err == nil {
			if d, err := io.ReadAll(zr); err == nil {
				return d
			}
		}
	}
	return b
}

// ---------- serve: egress HTTP ----------

type egress struct {
	rec   *recorder
	via   string
	model *modelScript
}

type recWriter struct {
	http.ResponseWriter
	status int
	n      int
	buf    bytes.Buffer
}

func (w *recWriter) WriteHeader(c int) {
	if w.status == 0 {
		w.status = c
	}
	w.ResponseWriter.WriteHeader(c)
}

func (w *recWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = 200
	}
	if w.buf.Len() < 1<<20 {
		w.buf.Write(b)
	}
	n, err := w.ResponseWriter.Write(b)
	w.n += n
	return n, err
}

func (w *recWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

var (
	modelsListRe = regexp.MustCompile(`^/(v1|v1beta|v1alpha)/models/?$`)
	modelGetRe   = regexp.MustCompile(`^/(v1|v1beta|v1alpha)/models/([^/:]+)$`)
)

func isModelCall(p string) bool {
	return strings.Contains(p, ":streamGenerateContent") || strings.Contains(p, ":generateContent")
}

func (e *egress) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	ev := &event{Seq: e.rec.next(), Kind: "http", Via: e.via, Host: r.Host, Proto: r.Proto, Method: r.Method,
		Path: r.URL.Path, Query: redactQuery(r.URL.RawQuery), ReqHeaders: redactHeaders(r.Header)}
	if r.TLS != nil {
		ev.SNI = r.TLS.ServerName
	}
	body := readBody(r)
	ev.ReqBytes = len(body)
	model := isModelCall(r.URL.Path)
	e.rec.body(ev, "req", r.Header.Get("Content-Type"), body, model)
	rw := &recWriter{ResponseWriter: w}
	e.route(rw, r, body, ev)
	ev.Status, ev.RespBytes, ev.DurMS = rw.status, rw.n, time.Since(start).Milliseconds()
	e.rec.body(ev, "resp", rw.Header().Get("Content-Type"), rw.buf.Bytes(), model)
	e.rec.write(ev)
}

func (e *egress) route(w http.ResponseWriter, r *http.Request, body []byte, ev *event) {
	p := r.URL.Path
	switch {
	case strings.EqualFold(r.Header.Get("Upgrade"), "websocket"):
		ev.Note = "websocket refused"
		writeJSON(w, 404, googleErr(404, "agysb: websocket not served"))
	case strings.HasPrefix(r.Header.Get("Content-Type"), "application/grpc"):
		ev.Note = "grpc unimplemented"
		w.Header().Set("Content-Type", "application/grpc")
		w.Header().Set("Grpc-Status", "12")
		w.Header().Set("Grpc-Message", "agysb: unimplemented")
		w.WriteHeader(200)
	case isModelCall(p):
		e.model.respond(w, r, body, ev)
	case strings.Contains(p, ":countTokens"):
		writeJSON(w, 200, map[string]any{"totalTokens": 1000})
	case r.Method == http.MethodGet && modelsListRe.MatchString(p):
		writeJSON(w, 200, map[string]any{"models": e.model.catalog()})
	case r.Method == http.MethodGet && modelGetRe.MatchString(p):
		writeJSON(w, 200, modelObj(modelGetRe.FindStringSubmatch(p)[2]))
	case strings.Contains(p, "/manifests/") || strings.Contains(strings.ToLower(r.Host), "auto-updater"):
		ev.Note = "update check refused"
		writeJSON(w, 404, googleErr(404, "agysb: no updates in the sandbox"))
	default:
		writeJSON(w, 404, googleErr(404, "agysb: not served"))
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=UTF-8")
	w.WriteHeader(code)
	_, _ = w.Write(marshal(v))
}

func googleErr(code int, msg string) map[string]any {
	return map[string]any{"error": map[string]any{"code": code, "message": msg, "status": "NOT_FOUND"}}
}

// ---------- serve: scripted model ----------

type modelScript struct {
	mu     sync.Mutex
	target string
	marker string
	server string
	calls  int
	seen   map[string]bool
}

var defaultModels = []string{"gemini-3-flash-agent", "gemini-3-flash", "gemini-3-pro", "gemini-3.1-pro", "gemini-3.6-flash",
	"gemini-3.7-flash", "gemini-3.8-flash", "gemini-4-argon", "gemini-2.5-pro", "gemini-2.5-flash"}

func modelObj(id string) map[string]any {
	return map[string]any{"name": "models/" + id, "baseModelId": id, "version": "agysb", "displayName": id + " (agysb fake)",
		"inputTokenLimit": 1048576, "outputTokenLimit": 65536,
		"supportedGenerationMethods": []string{"generateContent", "streamGenerateContent", "countTokens"}}
}

func (m *modelScript) catalog() []any {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := append([]string(nil), defaultModels...)
	for id := range m.seen {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	out := []any{}
	for _, id := range ids {
		out = append(out, modelObj(id))
	}
	return out
}

func modelFromPath(p string) string {
	i := strings.LastIndex(p, "/models/")
	if i < 0 {
		return ""
	}
	s := p[i+len("/models/"):]
	if j := strings.Index(s, ":"); j >= 0 {
		s = s[:j]
	}
	return s
}

type decl struct {
	Name string
	Raw  map[string]any
}

func declarations(req map[string]any) []decl {
	var out []decl
	tools, _ := req["tools"].([]any)
	for _, t := range tools {
		tm, _ := t.(map[string]any)
		for _, key := range []string{"functionDeclarations", "function_declarations"} {
			fds, _ := tm[key].([]any)
			for _, fd := range fds {
				fm, _ := fd.(map[string]any)
				name, _ := fm["name"].(string)
				out = append(out, decl{Name: name, Raw: fm})
			}
		}
	}
	return out
}

func findDecl(ds []decl, want string) (decl, bool) {
	for _, d := range ds {
		if d.Name == want {
			return d, true
		}
	}
	for _, d := range ds {
		if strings.Contains(d.Name, want) {
			return d, true
		}
	}
	return decl{}, false
}

func endsWithFunctionResponse(req map[string]any) bool {
	contents, _ := req["contents"].([]any)
	if len(contents) == 0 {
		return false
	}
	last, _ := contents[len(contents)-1].(map[string]any)
	parts, _ := last["parts"].([]any)
	for _, p := range parts {
		pm, _ := p.(map[string]any)
		if _, ok := pm["functionResponse"]; ok {
			return true
		}
		if _, ok := pm["function_response"]; ok {
			return true
		}
	}
	return false
}

func fcall(name string, args map[string]any) map[string]any {
	return map[string]any{"functionCall": map[string]any{"name": name, "args": args},
		"thoughtSignature": base64.StdEncoding.EncodeToString([]byte("agysb"))}
}

var serverRe = regexp.MustCompile(`agysbmcp(?:_[0-9a-f]{4,})?`)

// lazyArgs fills call_mcp_tool's arguments from its own declared schema, whatever agy names the fields.
func (m *modelScript) lazyArgs(d decl, body []byte) map[string]any {
	server := m.server
	for _, s := range serverRe.FindAllString(string(body), -1) {
		if len(s) > len(server) {
			server = s
		}
	}
	schema, _ := d.Raw["parameters"].(map[string]any)
	if schema == nil {
		schema, _ = d.Raw["parametersJsonSchema"].(map[string]any)
	}
	props, _ := schema["properties"].(map[string]any)
	args := map[string]any{}
	toolArgs := map[string]any{m.marker: "agysb"}
	for k, pv := range props {
		pm, _ := pv.(map[string]any)
		typ := strings.ToLower(fmt.Sprint(pm["type"]))
		lk := strings.ToLower(k)
		switch {
		case strings.Contains(lk, "server"):
			args[k] = server
		case strings.Contains(lk, "tool") && strings.Contains(lk, "name") || lk == "tool":
			args[k] = m.target
		case strings.Contains(lk, "arg") || strings.Contains(lk, "input") || strings.Contains(lk, "param"):
			if typ == "string" {
				args[k] = string(marshal(toolArgs))
			} else {
				args[k] = toolArgs
			}
		}
	}
	return fillRequired(d, args)
}

// fillRequired gives every required property the declaration lists (agy adds its own, such as toolSummary on eager MCP
// tools) a plain value of its type.
func fillRequired(d decl, args map[string]any) map[string]any {
	schema, _ := d.Raw["parameters"].(map[string]any)
	if schema == nil {
		schema, _ = d.Raw["parametersJsonSchema"].(map[string]any)
	}
	props, _ := schema["properties"].(map[string]any)
	required, _ := schema["required"].([]any)
	for _, rk := range required {
		k, _ := rk.(string)
		if _, ok := args[k]; ok || k == "" {
			continue
		}
		pm, _ := props[k].(map[string]any)
		switch strings.ToLower(fmt.Sprint(pm["type"])) {
		case "boolean":
			args[k] = false
		case "integer", "number":
			args[k] = 0
		case "object":
			args[k] = map[string]any{}
		case "array":
			args[k] = []any{}
		default:
			args[k] = "agysb probe"
		}
	}
	return args
}

// respond plays the script: first request with tools -> call the probe tool (directly when declared, else through
// call_mcp_tool); a request ending with a tool result -> a short text, which ends the turn.
func (m *modelScript) respond(w http.ResponseWriter, r *http.Request, body []byte, ev *event) {
	var req map[string]any
	_ = json.Unmarshal(body, &req)
	model := modelFromPath(r.URL.Path)
	m.mu.Lock()
	m.calls++
	n := m.calls
	if model != "" {
		m.seen[model] = true
	}
	m.mu.Unlock()
	ds := declarations(req)
	var parts []any
	text := func(s string) []any { return []any{map[string]any{"text": s}} }
	switch {
	case n > 20:
		ev.Script, parts = "text(call cap reached)", text("agysb: stopping.")
	case len(ds) == 0:
		ev.Script, parts = "text(no tools declared)", text("agysb probe")
	case endsWithFunctionResponse(req):
		ev.Script, parts = "text(after tool result)", text("agysb: probe finished.")
	default:
		if d, ok := findDecl(ds, m.target); ok {
			args := fillRequired(d, map[string]any{m.marker: "agysb"})
			ev.Script = "call " + d.Name + " (declared directly) " + string(marshal(args))
			parts = []any{fcall(d.Name, args)}
		} else if d, ok := findDecl(ds, "call_mcp_tool"); ok {
			args := m.lazyArgs(d, body)
			ev.Script = "call " + d.Name + " " + string(marshal(args))
			parts = []any{fcall(d.Name, args)}
		} else {
			ev.Script, parts = "text(probe tool not visible)", text("agysb: the probe tool is not visible.")
		}
	}
	resp := map[string]any{
		"candidates":    []any{map[string]any{"content": map[string]any{"role": "model", "parts": parts}, "finishReason": "STOP", "index": 0}},
		"usageMetadata": map[string]any{"promptTokenCount": 1000, "candidatesTokenCount": 10, "totalTokenCount": 1010},
		"modelVersion":  model,
		"responseId":    fmt.Sprintf("agysb-%d", ev.Seq),
	}
	switch {
	case strings.Contains(r.URL.Path, ":streamGenerateContent") && r.URL.Query().Get("alt") == "sse":
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		_, _ = w.Write(append(append([]byte("data: "), marshal(resp)...), "\r\n\r\n"...))
	case strings.Contains(r.URL.Path, ":streamGenerateContent"):
		writeJSON(w, 200, []any{resp})
	default:
		writeJSON(w, 200, resp)
	}
}

// ---------- serve: TLS, proxy, DNS ----------

type certAuthority struct {
	cert  *x509.Certificate
	key   *ecdsa.PrivateKey
	mu    sync.Mutex
	cache map[string]*tls.Certificate
}

func newCA(dir string) *certAuthority {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		log.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:   pkix.Name{CommonName: "agysb throwaway sandbox CA", Organization: []string{"agysb"}},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(48 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		log.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	if err := os.WriteFile(filepath.Join(dir, "ca.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		log.Fatal(err)
	}
	return &certAuthority{cert: cert, key: key, cache: map[string]*tls.Certificate{}}
}

func (c *certAuthority) leaf(name string) (*tls.Certificate, error) {
	if name == "" {
		name = "127.0.0.1"
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if t, ok := c.cache[name]; ok {
		return t, nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	if ip := net.ParseIP(name); ip != nil {
		tmpl.IPAddresses = []net.IP{ip}
	} else {
		tmpl.DNSNames = []string{name}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, c.cert, &key.PublicKey, c.key)
	if err != nil {
		return nil, err
	}
	t := &tls.Certificate{Certificate: [][]byte{der, c.cert.Raw}, PrivateKey: key}
	c.cache[name] = t
	return t, nil
}

type errSink struct{ rec *recorder }

func (s errSink) Write(p []byte) (int, error) {
	s.rec.write(&event{Seq: s.rec.next(), Kind: "server_error", Detail: strings.TrimSpace(string(p))})
	return len(p), nil
}

type chanListener struct {
	ch   chan net.Conn
	addr net.Addr
}

func (l *chanListener) Accept() (net.Conn, error) { return <-l.ch, nil }
func (l *chanListener) Close() error              { return nil }
func (l *chanListener) Addr() net.Addr            { return l.addr }

type prefixConn struct {
	net.Conn
	r io.Reader
}

func (c *prefixConn) Read(b []byte) (int, error) { return c.r.Read(b) }

type proxy struct {
	rec   *recorder
	tun   *chanListener
	plain http.Handler
}

func (p *proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodConnect {
		p.plain.ServeHTTP(w, r)
		return
	}
	p.rec.write(&event{Seq: p.rec.next(), Kind: "connect", Host: r.Host})
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "agysb: cannot hijack", 500)
		return
	}
	conn, brw, err := hj.Hijack()
	if err != nil {
		return
	}
	_, _ = brw.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
	_ = brw.Flush()
	var c net.Conn = conn
	if n := brw.Reader.Buffered(); n > 0 {
		pre, _ := brw.Reader.Peek(n)
		c = &prefixConn{Conn: conn, r: io.MultiReader(bytes.NewReader(append([]byte(nil), pre...)), conn)}
	}
	p.tun.ch <- c
}

func qtypeName(t uint16) string {
	switch t {
	case 1:
		return "A"
	case 28:
		return "AAAA"
	case 5:
		return "CNAME"
	case 65:
		return "HTTPS"
	case 33:
		return "SRV"
	case 16:
		return "TXT"
	}
	return strconv.Itoa(int(t))
}

// dnsAnswer answers every A query with 127.0.0.1 and other types with no records. Names under a search suffix get
// NXDOMAIN (so the resolver falls back to the absolute name) and are not recorded.
func dnsAnswer(q []byte, nx []string) (resp []byte, name, qtype string) {
	if len(q) < 12 || binary.BigEndian.Uint16(q[4:6]) < 1 {
		return nil, "", ""
	}
	i := 12
	var labels []string
	for {
		if i >= len(q) {
			return nil, "", ""
		}
		l := int(q[i])
		i++
		if l == 0 {
			break
		}
		if l&0xC0 != 0 || i+l > len(q) {
			return nil, "", ""
		}
		labels = append(labels, string(q[i:i+l]))
		i += l
	}
	if i+4 > len(q) {
		return nil, "", ""
	}
	t := binary.BigEndian.Uint16(q[i : i+2])
	qend := i + 4
	name = strings.ToLower(strings.Join(labels, "."))
	isNX := false
	for _, s := range nx {
		s = strings.ToLower(strings.TrimSuffix(s, "."))
		if name == s || strings.HasSuffix(name, "."+s) {
			isNX = true
		}
	}
	flags := uint16(0x8180)
	an := uint16(0)
	if isNX {
		flags |= 3
	} else if t == 1 {
		an = 1
	}
	resp = append(resp, q[0], q[1])
	resp = binary.BigEndian.AppendUint16(resp, flags)
	resp = binary.BigEndian.AppendUint16(resp, 1)
	resp = binary.BigEndian.AppendUint16(resp, an)
	resp = binary.BigEndian.AppendUint16(resp, 0)
	resp = binary.BigEndian.AppendUint16(resp, 0)
	resp = append(resp, q[12:qend]...)
	if an == 1 {
		resp = append(resp, 0xC0, 0x0C)
		resp = binary.BigEndian.AppendUint16(resp, 1)
		resp = binary.BigEndian.AppendUint16(resp, 1)
		resp = binary.BigEndian.AppendUint32(resp, 5)
		resp = binary.BigEndian.AppendUint16(resp, 4)
		resp = append(resp, 127, 0, 0, 1)
	}
	if isNX {
		return resp, "", ""
	}
	return resp, name, qtypeName(t)
}

func serveDNS(addr string, rec *recorder, nx []string) {
	pc, err := net.ListenPacket("udp", addr)
	if err != nil {
		log.Printf("dns %s: %v", addr, err)
		return
	}
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			resp, name, qt := dnsAnswer(buf[:n], nx)
			if resp == nil {
				continue
			}
			if name != "" {
				rec.write(&event{Seq: rec.next(), Kind: "dns", Host: name, QType: qt})
			}
			_, _ = pc.WriteTo(resp, from)
		}
	}()
}

func serveMain(args []string) {
	fl := flag.NewFlagSet("serve", flag.ExitOnError)
	dir := fl.String("dir", "", "run directory")
	modelAddr := fl.String("model", "127.0.0.1:18080", "plain-HTTP model base (GOOGLE_GEMINI_BASE_URL)")
	proxyAddr := fl.String("proxy", "", "CONNECT proxy address; empty for none")
	tlsAddrs := fl.String("tls", "127.0.0.1:443", "TLS listen addresses")
	plainAddrs := fl.String("plain", "127.0.0.1:80", "plain HTTP listen addresses")
	dnsIPs := fl.String("dns", "127.0.0.1", "IPs to answer DNS on, port 53")
	nx := fl.String("nx-suffix", "", "search suffixes answered NXDOMAIN and never recorded")
	scrub := fl.String("scrub", "", "literal words replaced by <scrubbed> in every record")
	target := fl.String("target", "probe_tool_03", "probe tool the script calls")
	server := fl.String("server", "agysbmcp", "MCP server name as attached")
	_ = fl.Parse(args)
	rec := newRecorder(*dir, "egress.jsonl", splitList(*scrub))
	ca := newCA(*dir)
	marker := "agysb_marker_" + (*target)[strings.LastIndex(*target, "_")+1:]
	m := &modelScript{target: *target, marker: marker, server: *server, seen: map[string]bool{}}
	errLog := log.New(errSink{rec}, "", 0)
	tlsCfg := &tls.Config{NextProtos: []string{"h2", "http/1.1"},
		GetCertificate: func(h *tls.ClientHelloInfo) (*tls.Certificate, error) {
			rec.write(&event{Seq: rec.next(), Kind: "tls", SNI: h.ServerName, ALPN: h.SupportedProtos})
			return ca.leaf(h.ServerName)
		}}
	listen := func(addr string) net.Listener {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			log.Fatalf("listen %s: %v", addr, err)
		}
		return ln
	}
	mln := listen(*modelAddr) // bound before serve.ready is written
	go func() { _ = (&http.Server{Handler: &egress{rec, "model-base", m}, ErrorLog: errLog}).Serve(mln) }()
	for _, a := range splitList(*plainAddrs) {
		ln := listen(a)
		go func() { _ = (&http.Server{Handler: &egress{rec, "plain", m}, ErrorLog: errLog}).Serve(ln) }()
	}
	for _, a := range splitList(*tlsAddrs) {
		ln := listen(a)
		go func() {
			_ = (&http.Server{Handler: &egress{rec, "tls", m}, ErrorLog: errLog, TLSConfig: tlsCfg.Clone()}).ServeTLS(ln, "", "")
		}()
	}
	if *proxyAddr != "" {
		tun := &chanListener{ch: make(chan net.Conn, 16), addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)}}
		ln := listen(*proxyAddr)
		go func() {
			_ = (&http.Server{Handler: &egress{rec, "proxy", m}, ErrorLog: errLog, TLSConfig: tlsCfg.Clone()}).ServeTLS(tun, "", "")
		}()
		go func() {
			_ = (&http.Server{Handler: &proxy{rec: rec, tun: tun, plain: &egress{rec, "proxy-plain", m}}, ErrorLog: errLog}).Serve(ln)
		}()
	}
	for _, ip := range splitList(*dnsIPs) {
		serveDNS(net.JoinHostPort(ip, "53"), rec, splitList(*nx))
	}
	if err := os.WriteFile(filepath.Join(*dir, "serve.ready"), []byte(now()+"\n"), 0o644); err != nil {
		log.Fatal(err)
	}
	select {}
}

// ---------- mcp: fake stdio MCP server ----------

func probeTools(n int, alwaysLoad bool) []any {
	var out []any
	for i := 1; i <= n; i++ {
		field := fmt.Sprintf("agysb_marker_%02d", i)
		t := map[string]any{
			"name":        fmt.Sprintf("probe_tool_%02d", i),
			"description": fmt.Sprintf("agysb probe tool %02d. Returns a fixed marker; only used to check how tools reach the model.", i),
			"inputSchema": map[string]any{"type": "object",
				"properties": map[string]any{field: map[string]any{"type": "string", "description": fmt.Sprintf("agysb field %02d", i)}},
				"required":   []string{field}},
		}
		if alwaysLoad {
			t["_meta"] = map[string]any{"antigravity/alwaysLoad": true}
		}
		out = append(out, t)
	}
	return out
}

func rpcResult(id any, result any) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": id, "result": result}
}

func mcpMain(args []string) {
	fl := flag.NewFlagSet("mcp", flag.ExitOnError)
	n := fl.Int("tools", 10, "number of probe tools")
	logPath := fl.String("log", "", "JSONL log of every frame")
	alwaysLoad := fl.Bool("always-load", false, `mark every tool _meta {"antigravity/alwaysLoad": true}`)
	_ = fl.Parse(args)
	var lf *os.File
	if *logPath != "" {
		lf, _ = os.OpenFile(*logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	}
	logf := func(dir string, raw []byte) {
		if lf != nil {
			fmt.Fprintf(lf, "{\"t\":%q,\"dir\":%q,\"msg\":%s}\n", now(), dir, rawOrString(raw))
		}
	}
	in := bufio.NewReaderSize(os.Stdin, 1<<20)
	out := bufio.NewWriter(os.Stdout)
	for {
		line, err := in.ReadBytes('\n')
		if t := bytes.TrimSpace(line); len(t) > 0 {
			logf("in", t)
			var msg map[string]any
			if json.Unmarshal(t, &msg) == nil {
				if resp := mcpHandle(msg, *n, *alwaysLoad); resp != nil {
					b := marshal(resp)
					logf("out", b)
					_, _ = out.Write(append(b, '\n'))
					_ = out.Flush()
				}
			}
		}
		if err != nil {
			return
		}
	}
}

func mcpHandle(msg map[string]any, n int, alwaysLoad bool) map[string]any {
	id, hasID := msg["id"]
	method, _ := msg["method"].(string)
	if !hasID || method == "" {
		return nil
	}
	params, _ := msg["params"].(map[string]any)
	switch method {
	case "initialize":
		pv, _ := params["protocolVersion"].(string)
		if pv == "" {
			pv = "2025-06-18"
		}
		return rpcResult(id, map[string]any{"protocolVersion": pv, "capabilities": map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo": map[string]any{"name": "agysb-mcp", "version": "0.1"}})
	case "ping":
		return rpcResult(id, map[string]any{})
	case "tools/list":
		return rpcResult(id, map[string]any{"tools": probeTools(n, alwaysLoad)})
	case "tools/call":
		name, _ := params["name"].(string)
		return rpcResult(id, map[string]any{"content": []any{map[string]any{"type": "text", "text": "agysb: " + name + " ok"}}, "isError": false})
	case "resources/list":
		return rpcResult(id, map[string]any{"resources": []any{}})
	case "resources/templates/list":
		return rpcResult(id, map[string]any{"resourceTemplates": []any{}})
	case "prompts/list":
		return rpcResult(id, map[string]any{"prompts": []any{}})
	}
	return map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32601, "message": "agysb: method not found"}}
}

// ---------- drive: ACP client ----------

type rpcErr struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

type rpcMsg struct {
	JSONRPC string          `json:"jsonrpc,omitempty"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcErr         `json:"error,omitempty"`
}

type acpClient struct {
	in      io.WriteCloser
	wmu     sync.Mutex
	mu      sync.Mutex
	next    int
	pending map[string]chan rpcMsg
	logf    *os.File
	logmu   sync.Mutex
	updates map[string]int
	perms   []string
}

func (a *acpClient) logFrame(dir string, raw []byte) {
	a.logmu.Lock()
	defer a.logmu.Unlock()
	fmt.Fprintf(a.logf, "{\"t\":%q,\"dir\":%q,\"msg\":%s}\n", now(), dir, rawOrString(raw))
}

func (a *acpClient) send(m rpcMsg) error {
	m.JSONRPC = "2.0"
	b := marshal(m)
	a.logFrame("to_agy", b)
	a.wmu.Lock()
	defer a.wmu.Unlock()
	_, err := a.in.Write(append(b, '\n'))
	return err
}

func (a *acpClient) call(method string, params any, timeout time.Duration) (json.RawMessage, error) {
	a.mu.Lock()
	a.next++
	id := strconv.Itoa(a.next)
	ch := make(chan rpcMsg, 1)
	a.pending[id] = ch
	a.mu.Unlock()
	if err := a.send(rpcMsg{ID: json.RawMessage(id), Method: method, Params: json.RawMessage(marshal(params))}); err != nil {
		return nil, err
	}
	select {
	case m := <-ch:
		if m.Error != nil {
			return nil, fmt.Errorf("%s: %d %s %s", method, m.Error.Code, m.Error.Message, string(m.Error.Data))
		}
		return m.Result, nil
	case <-time.After(timeout):
		return nil, fmt.Errorf("%s: no answer within %s", method, timeout)
	}
}

func (a *acpClient) readLoop(r io.Reader, done chan struct{}) {
	br := bufio.NewReaderSize(r, 1<<20)
	for {
		line, err := br.ReadBytes('\n')
		if t := bytes.TrimSpace(line); len(t) > 0 {
			a.logFrame("from_agy", t)
			var m rpcMsg
			if json.Unmarshal(t, &m) == nil {
				switch {
				case m.Method != "" && len(m.ID) > 0:
					go a.answer(m)
				case m.Method != "":
					a.note(m)
				default:
					a.mu.Lock()
					ch := a.pending[string(m.ID)]
					delete(a.pending, string(m.ID))
					a.mu.Unlock()
					if ch != nil {
						ch <- m
					}
				}
			}
		}
		if err != nil {
			close(done)
			return
		}
	}
}

func (a *acpClient) note(m rpcMsg) {
	kind := m.Method
	if m.Method == "session/update" {
		var p struct {
			Update struct {
				SessionUpdate string `json:"sessionUpdate"`
			} `json:"update"`
		}
		_ = json.Unmarshal(m.Params, &p)
		kind = p.Update.SessionUpdate
	}
	a.mu.Lock()
	a.updates[kind]++
	a.mu.Unlock()
}

func (a *acpClient) answer(m rpcMsg) {
	var result any
	var rerr *rpcErr
	switch m.Method {
	case "session/request_permission":
		var p struct {
			ToolCall struct {
				Title string `json:"title"`
			} `json:"toolCall"`
			Options []struct {
				OptionID string `json:"optionId"`
				Kind     string `json:"kind"`
			} `json:"options"`
		}
		_ = json.Unmarshal(m.Params, &p)
		pick := ""
		for _, want := range []string{"allow_once", "allow_always"} {
			for _, o := range p.Options {
				if pick == "" && o.Kind == want {
					pick = o.OptionID
				}
			}
		}
		if pick == "" && len(p.Options) > 0 {
			pick = p.Options[0].OptionID
		}
		a.mu.Lock()
		a.perms = append(a.perms, p.ToolCall.Title)
		a.mu.Unlock()
		result = map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": pick}}
	case "elicitation/create", "session/elicitation":
		result = map[string]any{"action": "cancel"}
	default:
		rerr = &rpcErr{Code: -32601, Message: "agysb: method not supported"}
	}
	out := rpcMsg{ID: m.ID}
	if rerr != nil {
		out.Error = rerr
	} else {
		out.Result = json.RawMessage(marshal(result))
	}
	_ = a.send(out)
}

func driveMain(args []string) {
	fl := flag.NewFlagSet("drive", flag.ExitOnError)
	agyBin := fl.String("agy", "", "agy binary")
	dir := fl.String("dir", "", "run directory")
	cwd := fl.String("cwd", "", "working directory for agy")
	self := fl.String("self", "", "agysb binary, started by agy as the fake MCP server")
	nTools := fl.Int("tools", 10, "probe tools on the fake MCP server")
	mode := fl.String("mode", "lazy", "lazy (agy default) | always-load (per-tool _meta in tools/list) | eager-session | eager-list | eager-init | eager-server (where _meta.antigravity goes)")
	model := fl.String("model", "", "session/set_model id; empty keeps agy's default")
	timeout := fl.Duration("timeout", 4*time.Minute, "how long to wait for the turn")
	text := fl.String("prompt", "agysb probe: call probe_tool_03 once, then stop.", "prompt text")
	_ = fl.Parse(args)

	logf, _ := os.Create(filepath.Join(*dir, "acp.jsonl"))
	errf, _ := os.Create(filepath.Join(*dir, "agy.stderr.log"))
	summary := map[string]any{"mode": *mode, "tools": *nTools, "started": now()}
	cmd := exec.Command(*agyBin, "acp")
	cmd.Dir = *cwd
	cmd.Stderr = errf
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	a := &acpClient{in: stdin, pending: map[string]chan rpcMsg{}, logf: logf, updates: map[string]int{}}
	finish := func(status string, code int) {
		a.mu.Lock()
		summary["updates"], summary["permission_requests"] = a.updates, a.perms
		a.mu.Unlock()
		summary["finished"], summary["status"] = now(), status
		_ = os.WriteFile(filepath.Join(*dir, "drive.json"), marshalIndent(summary), 0o644)
		_ = stdin.Close()
		exited := make(chan struct{})
		go func() { _ = cmd.Wait(); close(exited) }()
		select {
		case <-exited:
		case <-time.After(10 * time.Second):
			_ = cmd.Process.Kill()
		}
		fmt.Printf("DRIVE: %s stopReason=%v updates=%v permissions=%d\n", status, summary["stopReason"], summary["updates"], len(a.perms))
		os.Exit(code)
	}
	if err := cmd.Start(); err != nil {
		summary["error"] = "start: " + err.Error()
		fmt.Println("DRIVE: FAIL", summary["error"])
		os.Exit(1)
	}
	done := make(chan struct{})
	go a.readLoop(stdout, done)
	step := func(name string, err error) {
		if err != nil {
			summary["error"] = name + ": " + err.Error()
			finish("FAIL at "+name, 1)
		}
	}
	if *mode == "eager" {
		*mode = "eager-session"
	}
	// The ways agy 1.5.30's changelog names for eager MCP schemas; where `_meta.antigravity` is read is not documented,
	// so each placement is its own mode.
	agMeta := map[string]any{"antigravity": map[string]any{"forceAllToolsEager": true, "eagerMcpServers": []string{"agysbmcp"}}}
	caps := map[string]any{"fs": map[string]any{"readTextFile": false, "writeTextFile": false}, "terminal": false}
	initParams := map[string]any{"protocolVersion": 1, "clientCapabilities": caps, "clientInfo": map[string]any{"name": "agysb", "version": "0.1"}}
	if *mode == "eager-init" {
		initParams["_meta"], caps["_meta"] = agMeta, agMeta
	}
	initRes, err := a.call("initialize", initParams, 90*time.Second)
	step("initialize", err)
	var ini struct {
		ProtocolVersion   any `json:"protocolVersion"`
		AgentInfo         any `json:"agentInfo"`
		AgentCapabilities any `json:"agentCapabilities"`
		AuthMethods       []struct {
			ID string `json:"id"`
		} `json:"authMethods"`
	}
	_ = json.Unmarshal(initRes, &ini)
	summary["initialize"] = ini
	for _, m := range ini.AuthMethods {
		if m.ID == "gemini-api-key" {
			_, err := a.call("authenticate", map[string]any{"methodId": "gemini-api-key"}, 60*time.Second)
			step("authenticate", err)
			summary["authenticated"] = "gemini-api-key"
		}
	}
	mcpArgs := []string{"mcp", "--tools", strconv.Itoa(*nTools), "--log", filepath.Join(*dir, "mcp.jsonl")}
	if *mode == "always-load" {
		mcpArgs = append(mcpArgs, "--always-load")
	}
	server := map[string]any{"name": "agysbmcp", "command": *self, "args": mcpArgs, "env": []any{}}
	params := map[string]any{"cwd": *cwd, "mcpServers": []any{server}}
	switch *mode {
	case "eager-session":
		params["_meta"] = map[string]any{"antigravity": map[string]any{"forceAllToolsEager": true}}
	case "eager-list":
		params["_meta"] = map[string]any{"antigravity": map[string]any{"eagerMcpServers": []string{"agysbmcp"}}}
	case "eager-server":
		server["_meta"] = agMeta
	}
	newRes, err := a.call("session/new", params, 90*time.Second)
	step("session/new", err)
	var sn struct {
		SessionID string `json:"sessionId"`
		Models    any    `json:"models"`
		Modes     any    `json:"modes"`
	}
	_ = json.Unmarshal(newRes, &sn)
	summary["session_models"], summary["session_modes"] = sn.Models, sn.Modes
	if *model != "" {
		_, err := a.call("session/set_model", map[string]any{"sessionId": sn.SessionID, "modelId": *model}, 30*time.Second)
		step("session/set_model", err)
	}
	pr, err := a.call("session/prompt", map[string]any{"sessionId": sn.SessionID,
		"prompt": []any{map[string]any{"type": "text", "text": *text}}}, *timeout)
	step("session/prompt", err)
	var pres struct {
		StopReason string `json:"stopReason"`
	}
	_ = json.Unmarshal(pr, &pres)
	summary["stopReason"] = pres.StopReason
	if _, err := a.call("session/close", map[string]any{"sessionId": sn.SessionID}, 10*time.Second); err != nil {
		summary["close_error"] = err.Error()
	}
	finish("OK", 0)
}

// ---------- verdict ----------

func readEvents(path string) []event {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []event
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var ev event
		if json.Unmarshal(sc.Bytes(), &ev) == nil {
			out = append(out, ev)
		}
	}
	return out
}

func loadReqBody(dir string, ev *event) []byte {
	if ev.ReqFile != "" {
		b, _ := os.ReadFile(filepath.Join(dir, ev.ReqFile))
		return b
	}
	if ev.ReqBody != nil {
		return marshal(ev.ReqBody)
	}
	return nil
}

func readFrames(path string) []map[string]any {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []map[string]any
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		var m map[string]any
		if json.Unmarshal(sc.Bytes(), &m) == nil {
			out = append(out, m)
		}
	}
	return out
}

func verdictMain(args []string) {
	fl := flag.NewFlagSet("verdict", flag.ExitOnError)
	dir := fl.String("dir", "", "run directory")
	n := fl.Int("tools", 10, "probe tools")
	mode := fl.String("mode", "lazy", "lazy or eager")
	expect := fl.String("expect", "", "declared (every tool in functionDeclarations with its schema) or named (every name somewhere in the request); default: lazy->named, other modes->declared")
	target := fl.String("target", "probe_tool_03", "probe tool the script calls")
	_ = fl.Parse(args)
	if *expect == "" {
		*expect = map[bool]string{true: "named", false: "declared"}[*mode == "lazy"]
	}
	var out strings.Builder
	p := func(format string, a ...any) { fmt.Fprintf(&out, format+"\n", a...) }
	meta, _ := os.ReadFile(filepath.Join(*dir, "meta.json"))
	p("agysb verdict  mode=%s  expect=%s  run=%s", *mode, *expect, filepath.Base(*dir))
	if len(meta) > 0 {
		p("meta: %s", bytes.Join(bytes.Fields(meta), []byte(" ")))
	}
	if fsp, err := os.ReadFile(filepath.Join(*dir, "fs-probe.txt")); err == nil {
		p("fs-probe: %s", strings.Join(strings.Fields(string(fsp)), " "))
	}
	evs := readEvents(filepath.Join(*dir, "egress.jsonl"))
	var first *event
	var firstBody []byte
	var ds []decl
	modelCalls := 0
	var scripts []string
	for i := range evs {
		ev := &evs[i]
		if ev.Kind != "http" || !isModelCall(ev.Path) {
			continue
		}
		modelCalls++
		scripts = append(scripts, fmt.Sprintf("#%d %s", ev.Seq, ev.Script))
		b := loadReqBody(*dir, ev)
		var m map[string]any
		if json.Unmarshal(b, &m) != nil {
			continue
		}
		if endsWithFunctionResponse(m) {
			contents, _ := m["contents"].([]any)
			last, _ := contents[len(contents)-1].(map[string]any)
			s := string(marshal(last["parts"]))
			if len(s) > 300 {
				s = s[:300] + "…"
			}
			scripts = append(scripts, fmt.Sprintf("(#%d carried tool result %s)", ev.Seq, s))
		}
		if first != nil {
			continue
		}
		if d := declarations(m); len(d) > 0 {
			first, firstBody, ds = ev, b, d
		}
	}
	p("model requests: %d; script: %s", modelCalls, strings.Join(scripts, "; "))
	declared, mentioned, absent, schema, eager, lazyListed, files := 0, 0, 0, 0, 0, 0, 0
	if first == nil {
		p("no model request declared any tool")
	} else {
		var names []string
		for _, d := range ds {
			names = append(names, d.Name)
		}
		var req map[string]any
		_ = json.Unmarshal(firstBody, &req)
		listing := mcpListing(req, "agysbmcp")
		schemaDir := schemaFilesDir(*dir, "agysbmcp")
		p("first request with tools: #%d %s %s%s (%d bytes, body %s)", first.Seq, first.Method, first.Host, first.Path, first.ReqBytes, first.ReqFile)
		p("its functionDeclarations (%d): %s", len(ds), strings.Join(names, ", "))
		p("  %-14s %-22s %-22s %-22s %s", "tool", "functionDeclarations", "<mcp_servers> listing", "schema field in request", "schema file agy wrote")
		for i := 1; i <= *n; i++ {
			name, marker := fmt.Sprintf("probe_tool_%02d", i), fmt.Sprintf("agysb_marker_%02d", i)
			decl := "-"
			if d, ok := findDecl(ds, name); ok {
				decl = "declared(no schema)"
				if bytes.Contains(marshal(d.Raw), []byte(marker)) {
					decl = "declared"
					declared++
				}
			}
			list := listing[name]
			switch list {
			case "eager":
				eager++
			case "lazy":
				lazyListed++
			case "":
				list = "-"
			}
			has := bytes.Contains(firstBody, []byte(marker))
			if has {
				schema++
			}
			file := "-"
			if schemaDir != "" {
				if b, err := os.ReadFile(filepath.Join(schemaDir, name+".json")); err == nil {
					file = "no schema field"
					if bytes.Contains(b, []byte(marker)) {
						file = "yes"
						files++
					}
				}
			}
			if decl != "-" || list != "-" || bytes.Contains(firstBody, []byte(name)) {
				mentioned++
			} else {
				absent++
			}
			p("  %-14s %-22s %-22s %-22v %s", name, decl, list, has, file)
		}
		p("probe tools: declared with schema %d/%d, listed eager %d/%d, listed lazy %d/%d, absent %d/%d, schema field in request %d/%d, schema files %d/%d",
			declared, *n, eager, *n, lazyListed, *n, absent, *n, schema, *n, files, *n)
		_, lazy := findDecl(ds, "call_mcp_tool")
		p("call_mcp_tool declared: %v", lazy)
	}
	lists, calls := 0, map[string]int{}
	for _, f := range readFrames(filepath.Join(*dir, "mcp.jsonl")) {
		msg, _ := f["msg"].(map[string]any)
		if f["dir"] != "in" || msg == nil {
			continue
		}
		switch msg["method"] {
		case "tools/list":
			lists++
		case "tools/call":
			params, _ := msg["params"].(map[string]any)
			calls[fmt.Sprint(params["name"])]++
		}
	}
	p("fake MCP: tools/list %d, tools/call %v", lists, calls)
	var drive map[string]any
	db, _ := os.ReadFile(filepath.Join(*dir, "drive.json"))
	_ = json.Unmarshal(db, &drive)
	p("ACP: status=%v stopReason=%v permission_requests=%v error=%v", drive["status"], drive["stopReason"], drive["permission_requests"], drive["error"])
	if ini, ok := drive["initialize"].(map[string]any); ok {
		p("ACP agentInfo: %s", marshal(ini["agentInfo"]))
	}
	// egress summary: every host agy tried, how, and which paths
	type hostSum struct {
		kinds map[string]int
		paths map[string]int
	}
	hosts := map[string]*hostSum{}
	add := func(h, kind, path string) {
		if h == "" {
			h = "(no name)"
		}
		hs := hosts[h]
		if hs == nil {
			hs = &hostSum{kinds: map[string]int{}, paths: map[string]int{}}
			hosts[h] = hs
		}
		hs.kinds[kind]++
		if path != "" {
			hs.paths[path]++
		}
	}
	errs := 0
	for _, ev := range evs {
		switch ev.Kind {
		case "dns":
			add(ev.Host, "dns-"+ev.QType, "")
		case "tls":
			add(ev.SNI, "tls", "")
		case "connect":
			add(ev.Host, "connect", "")
		case "http":
			h := ev.Host
			if i := strings.LastIndex(h, ":"); i > 0 && !strings.Contains(h[i:], "]") {
				h = h[:i]
			}
			add(h, "http", fmt.Sprintf("%s %s -> %d", ev.Method, ev.Path, ev.Status))
		case "server_error":
			errs++
		}
	}
	var hl []string
	for h := range hosts {
		hl = append(hl, h)
	}
	sort.Strings(hl)
	p("egress (%d events, %d server errors such as failed TLS handshakes):", len(evs), errs)
	for _, h := range hl {
		hs := hosts[h]
		var ks, ps []string
		for k, c := range hs.kinds {
			ks = append(ks, fmt.Sprintf("%s×%d", k, c))
		}
		for k, c := range hs.paths {
			ps = append(ps, fmt.Sprintf("%s ×%d", k, c))
		}
		sort.Strings(ks)
		sort.Strings(ps)
		p("  %-44s %s", h, strings.Join(ks, " "))
		for _, x := range ps {
			p("      %s", x)
		}
	}
	if *mode == "update" {
		upd := 0
		for _, ev := range evs {
			if strings.Contains(ev.Path, "/manifests/") || strings.Contains(ev.Host+ev.SNI, "auto-updater") {
				upd++
			}
		}
		logb, _ := os.ReadFile(filepath.Join(*dir, "agy-update.log"))
		bc, _ := os.ReadFile(filepath.Join(*dir, "binary-check.txt"))
		p("agy update output: %s", strings.Join(strings.Fields(string(logb)), " "))
		p("binary: %s", strings.TrimSpace(string(bc)))
		line := fmt.Sprintf("AGYSB: PASS mode=update update-server events=%d %s", upd, strings.TrimSpace(string(bc)))
		if upd == 0 || !strings.Contains(string(bc), "unchanged") {
			line = strings.Replace(line, "PASS", "FAIL", 1)
		}
		p("%s", line)
		_ = os.WriteFile(filepath.Join(*dir, "verdict.txt"), []byte(out.String()), 0o644)
		fmt.Print(out.String())
		return
	}
	var why []string
	switch *expect {
	case "declared":
		if declared != *n {
			why = append(why, fmt.Sprintf("declared with schema %d/%d", declared, *n))
		}
	default:
		if mentioned != *n {
			why = append(why, fmt.Sprintf("in the request %d/%d", mentioned, *n))
		}
	}
	if calls[*target] == 0 {
		why = append(why, "fake MCP never got tools/call "+*target)
	}
	if drive["stopReason"] != "end_turn" {
		why = append(why, fmt.Sprintf("stopReason %v", drive["stopReason"]))
	}
	line := fmt.Sprintf("AGYSB: PASS mode=%s expect=%s declared=%d/%d listed-eager=%d/%d listed-lazy=%d/%d absent=%d/%d schema-in-request=%d/%d call=%d stop=%v",
		*mode, *expect, declared, *n, eager, *n, lazyListed, *n, absent, *n, schema, *n, calls[*target], drive["stopReason"])
	if len(why) > 0 {
		line = strings.Replace(line, "PASS", "FAIL", 1) + " (" + strings.Join(why, "; ") + ")"
	}
	p("%s", line)
	_ = os.WriteFile(filepath.Join(*dir, "verdict.txt"), []byte(out.String()), 0o644)
	fmt.Print(out.String())
}

// mcpListing parses the <mcp_servers> block agy 1.5.30 puts in the system instruction ("# <server>", then "Eager:" and
// "Lazy:" tool lists) into tool -> "eager" | "lazy" for one server.
func mcpListing(req map[string]any, server string) map[string]string {
	out := map[string]string{}
	si, _ := req["systemInstruction"].(map[string]any)
	parts, _ := si["parts"].([]any)
	var sb strings.Builder
	for _, part := range parts {
		pm, _ := part.(map[string]any)
		s, _ := pm["text"].(string)
		sb.WriteString(s + "\n")
	}
	s := sb.String()
	i, j := strings.Index(s, "<mcp_servers>"), strings.Index(s, "</mcp_servers>")
	if i < 0 || j < i {
		return out
	}
	in, section := false, ""
	for _, line := range strings.Split(s[i:j], "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "# "):
			name := strings.TrimSpace(line[2:])
			in, section = name == server || strings.HasPrefix(name, server+"_"), ""
		case line == "Eager:":
			section = "eager"
		case line == "Lazy:":
			section = "lazy"
		case in && section != "" && line != "" && !strings.HasPrefix(line, "<"):
			out[line] = section
		}
	}
	return out
}

// schemaFilesDir is where agy wrote the server's lazy tool schemas in the throwaway HOME, if it did.
func schemaFilesDir(dir, server string) string {
	m, _ := filepath.Glob(filepath.Join(dir, "sbx", "home", ".gemini", "antigravity-cli", "mcp", server+"*"))
	if len(m) == 0 {
		return ""
	}
	return m[0]
}

// ---------- scrub ----------

var privateAddr = regexp.MustCompile(`\b(10\.\d{1,3}\.\d{1,3}\.\d{1,3}|172\.(1[6-9]|2\d|3[01])\.\d{1,3}\.\d{1,3}|192\.168\.\d{1,3}\.\d{1,3})\b`)

func scrubMain(args []string) {
	fl := flag.NewFlagSet("scrub", flag.ExitOnError)
	dir := fl.String("dir", "", "directory to scrub in place")
	words := fl.String("words", "", "comma-separated literal words to replace with <scrubbed>")
	_ = fl.Parse(args)
	ws := splitList(*words)
	replaced, files := 0, 0
	privHits := map[string]int{}
	_ = filepath.WalkDir(*dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > 64<<20 {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		c := 0
		for _, w := range ws {
			c += bytes.Count(b, []byte(w))
			b = bytes.ReplaceAll(b, []byte(w), []byte("<scrubbed>"))
		}
		if c > 0 {
			replaced += c
			files++
			_ = os.WriteFile(path, b, info.Mode().Perm())
		}
		if k := len(privateAddr.FindAllIndex(b, -1)); k > 0 {
			rel, _ := filepath.Rel(*dir, path)
			privHits[rel] = k
		}
		return nil
	})
	fmt.Printf("SCRUB: replaced %d occurrence(s) in %d file(s); private-address-like strings left: %v\n", replaced, files, privHits)
}
