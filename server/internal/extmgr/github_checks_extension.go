package extmgr

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connector/serve"
	"github.com/nwverse/persona/server/internal/githubwire"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/netproxy"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func githubChecksPublicHost(c connector.Connector) bool {
	hosts := c.Manifest().Hosts
	return len(hosts) == 1 && strings.EqualFold(hosts[0], "github.com")
}

type githubReader struct {
	conn   connector.Connector
	status connector.Status
	proxy  string
}

// Registration already enforces trustedGitHub. All public reads require an
// enabled account on github.com. A rate limit delays reads without signing out.
func (h *Manager) publicGitHub(ctx context.Context) (githubReader, bool) {
	if !h.ready(ctx) || h.connectors == nil || !h.connectors.Enabled(githubwire.ID) {
		return githubReader{}, false
	}
	c := h.connectors.Get(githubwire.ID)
	if _, ok := connector.As[connector.Accounts](c); !ok || !githubChecksPublicHost(c) {
		return githubReader{}, false
	}
	host, proxy := h.githubExtensionSettings()
	if host != "" && !strings.EqualFold(host, "github.com") {
		return githubReader{}, false
	}
	status := connector.StatusOf(ctx, c)
	connected := status.State == connector.StateOK || status.State == connector.StateRateLimited
	return githubReader{conn: c, status: status, proxy: proxy}, connected
}

// A distinct read tool opts an extension into the snapshot contract. The old
// github_checks tool returns human prose and logs and is never interpreted here.
const githubSnapshotTool = "github_ci_snapshot_v1"

var githubSnapshotHead = lazyre.New(`^[0-9a-fA-F]{40,64}$`)

type githubSnapshotV1 struct {
	Version   int    `json:"version"`
	Host      string `json:"host"`
	Repo      string `json:"repo"`
	Number    int    `json:"number"`
	Head      string `json:"head"`
	HeadAfter string `json:"head_after"`
	Complete  bool   `json:"complete"`
	CheckRuns []struct {
		ID         int64  `json:"id"`
		Name       string `json:"name"`
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
	} `json:"check_runs"`
	Statuses []struct {
		Context string `json:"context"`
		State   string `json:"state"`
	} `json:"statuses"`
}

// PRChecks accepts only the versioned snapshot from the active connector.
func (h *Manager) PRChecks(ctx context.Context, repo string, number int) (githubwire.PRCheckSnapshot, time.Time, bool, error) {
	reader, ok := h.publicGitHub(ctx)
	if !ok || number <= 0 || !githubwire.ValidRepo(repo) {
		return githubwire.PRCheckSnapshot{}, time.Time{}, false, nil
	}
	if reader.status.State == connector.StateRateLimited {
		return githubwire.PRCheckSnapshot{}, cmp.Or(reader.status.RateLimitReset, time.Now().Add(time.Hour)), true, nil
	}
	tools, ok := connector.As[connector.ReadTools](reader.conn)
	if !ok || !slices.ContainsFunc(tools.Tools(), func(t proto.Tool) bool { return t.Name == githubSnapshotTool }) {
		return githubwire.PRCheckSnapshot{}, time.Time{}, false, nil
	}
	args, _ := json.Marshal(map[string]any{"repo": repo, "number": number})
	text, err := tools.Call(ctx, githubSnapshotTool, args)
	reset := connector.StatusOf(ctx, reader.conn).RateLimitReset
	if err != nil {
		if !reset.IsZero() {
			return githubwire.PRCheckSnapshot{}, reset, true, nil
		}
		var re *rpc.Error
		if errors.As(err, &re) && re.Code == proto.ToolErrorRateLimited {
			var data struct {
				RetryAfter float64 `json:"retry_after"`
			}
			_ = json.Unmarshal(re.Data, &data)
			delay := time.Hour
			if data.RetryAfter > 0 && data.RetryAfter < 1e9 {
				delay = time.Duration(data.RetryAfter * float64(time.Second))
			}
			return githubwire.PRCheckSnapshot{}, time.Now().Add(delay), true, nil
		}
		message := strings.ToLower(err.Error())
		if strings.Contains(message, "rate limit") || strings.Contains(message, "429") {
			return githubwire.PRCheckSnapshot{}, time.Now().Add(time.Hour), true, nil
		}
		return githubwire.PRCheckSnapshot{}, time.Time{}, true, err
	}
	result, ok := parseGitHubSnapshot(text, repo, number)
	if !ok {
		return githubwire.PRCheckSnapshot{}, time.Time{}, false, nil
	}
	return result, reset, true, nil
}

func parseGitHubSnapshot(text, repo string, number int) (githubwire.PRCheckSnapshot, bool) {
	var snapshot githubSnapshotV1
	if len(text) > 256*1024 {
		return githubwire.PRCheckSnapshot{}, false
	}
	decoder := json.NewDecoder(bytes.NewBufferString(text))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&snapshot) != nil || decoder.Decode(new(any)) != io.EOF || snapshot.Version != 1 ||
		!strings.EqualFold(snapshot.Host, "github.com") || !strings.EqualFold(snapshot.Repo, repo) || snapshot.Number != number ||
		!snapshot.Complete || !githubSnapshotHead.MatchString(snapshot.Head) || snapshot.Head != snapshot.HeadAfter ||
		snapshot.CheckRuns == nil || snapshot.Statuses == nil || len(snapshot.CheckRuns)+len(snapshot.Statuses) > 1000 {
		return githubwire.PRCheckSnapshot{}, false
	}
	result := githubwire.PRCheckSnapshot{Head: snapshot.Head}
	seenRuns, seenStatuses := map[int64]bool{}, map[string]bool{}
	for _, check := range snapshot.CheckRuns {
		if check.ID <= 0 || seenRuns[check.ID] || check.Name == "" || len(check.Name) > 500 {
			return githubwire.PRCheckSnapshot{}, false
		}
		seenRuns[check.ID] = true
		result.AddRun(check.ID, check.Name, check.Status, check.Conclusion)
	}
	for _, status := range snapshot.Statuses {
		if status.Context == "" || len(status.Context) > 500 || seenStatuses[status.Context] {
			return githubwire.PRCheckSnapshot{}, false
		}
		seenStatuses[status.Context] = true
		result.AddStatus(status.Context, status.State)
	}
	result.Finish()
	return result, true
}

// GitHubConnected uses only cached connector status and local settings.
func (h *Manager) GitHubConnected(ctx context.Context) bool {
	_, ok := h.publicGitHub(ctx)
	return ok
}

// Older market packages expose only prose tools. Keep their REST credentials
// private to this manager and invalidate on 401, sign-in changes or handoff.
type githubExtREST struct {
	mu         sync.Mutex
	auth       githubAuth
	revision   uint64
	token      string
	proxy      string
	targetHost string
	client     *http.Client
	apiRoot    string // empty => "https://api.github.com"; tests override
}

// githubAuthReader is implemented by *proc.Conn (and test doubles) to report the extension's live auth source.
type githubAuthReader interface {
	Auth(ctx context.Context) (serve.AuthView, error)
}

func (h *Manager) clearGitHubExtToken() {
	h.invalidateGitHubExtToken("")
}

// A late 401 may invalidate only the token used for that request.
func (h *Manager) invalidateGitHubExtToken(rejected string) {
	h.githubExt.mu.Lock()
	if rejected == "" || h.githubExt.token == rejected {
		h.githubExt.auth, h.githubExt.token = githubAuth{}, ""
		h.githubExt.revision++
	}
	h.githubExt.mu.Unlock()
}

// Saved settings take precedence over legacy defaults even when cleared.
func (h *Manager) githubExtensionSettings() (host, proxy string) {
	if p := h.githubInstallation(); p != nil {
		saved, _ := h.extensions.reg.ConfigSnapshot(p)
		var cfg struct{ Host, Proxy string }
		if json.Unmarshal(saved, &cfg) != nil {
			return "", ""
		}
		return strings.TrimSpace(cfg.Host), strings.TrimSpace(cfg.Proxy)
	}
	if h.cfg != nil && h.cfg.GitHub != nil {
		return strings.TrimSpace(h.cfg.GitHub.Auth.Host), strings.TrimSpace(h.cfg.GitHub.Proxy)
	}
	return "", ""
}

// The live account view can be unavailable while the program restarts.
// The saved choice still controls credential delivery in either case.
func (h *Manager) githubExtensionAuth(ctx context.Context, c connector.Connector) serve.AuthView {
	if ar, ok := c.(githubAuthReader); ok {
		if av, err := ar.Auth(ctx); err == nil && av.Source != "" {
			return av
		}
	}
	a, _ := h.githubChoice(ctx)
	return serve.AuthView{Source: a.Source, Machine: a.Machine}
}

func (h *Manager) githubExtToken(ctx context.Context, auth githubAuth, forceRefresh bool) (tok string, cached, hasCred bool, err error) {
	for {
		h.githubExt.mu.Lock()
		revision := h.githubExt.revision
		if !forceRefresh && h.githubExt.token != "" && h.githubExt.auth == auth {
			tok = h.githubExt.token
			h.githubExt.mu.Unlock()
			return tok, true, true, nil
		}
		h.githubExt.mu.Unlock()

		tok, err = h.readGitHubExtToken(ctx, auth)
		if err != nil || tok == "" {
			return "", false, err != nil, err
		}
		h.githubExt.mu.Lock()
		if revision == h.githubExt.revision {
			h.githubExt.auth, h.githubExt.token = auth, tok
			h.githubExt.mu.Unlock()
			return tok, false, true, nil
		}
		h.githubExt.mu.Unlock()
		// A concurrent secret write invalidated this read. Reopen the sealed
		// row, but never request another credential from a deselected machine.
		if auth.Source != githubwire.SourceDevice {
			return "", false, false, nil
		}
	}
}

func (h *Manager) readGitHubExtToken(ctx context.Context, auth githubAuth) (string, error) {
	switch {
	case auth.Source == githubwire.SourceMachine && auth.Machine != "":
		tok, err := h.ghTokenFor(ctx, auth.Machine, "github.com")
		var denied *rpc.Error
		if errors.As(err, &denied) && denied.Code == serve.CodeNotPermitted {
			return "", nil
		}
		return tok, err
	case auth.Source == githubwire.SourceDevice:
		// A live extension can lag the owner's saved choice while SetAuth is in flight.
		if selected, _ := h.githubChoice(ctx); selected.Source != githubwire.SourceDevice {
			return "", nil
		}
		raw, err := h.secretsFor(githubwire.ID).Load(ctx)
		if err != nil {
			if errors.Is(err, errNoDatabase) {
				return "", nil
			}
			return "", err
		}
		if len(raw) == 0 {
			return "", nil
		}
		var sec struct {
			Host  string `json:"host"`
			Token string `json:"token"`
		}
		if err := json.Unmarshal(raw, &sec); err != nil {
			return "", fmt.Errorf("invalid stored GitHub credential: %w", err)
		}
		if sec.Host != "" && !strings.EqualFold(sec.Host, "github.com") {
			return "", nil
		}
		return strings.TrimSpace(sec.Token), nil
	default:
		return "", nil
	}
}

func (h *Manager) githubExtClient(proxy, apiRoot string) (*http.Client, error) {
	parsed, err := url.Parse(apiRoot)
	if err != nil || parsed.Host == "" {
		return nil, fmt.Errorf("invalid GitHub API root")
	}
	targetHost := parsed.Host

	h.githubExt.mu.Lock()
	if h.githubExt.client != nil && h.githubExt.proxy == proxy && h.githubExt.targetHost == targetHost {
		cl := h.githubExt.client
		h.githubExt.mu.Unlock()
		return cl, nil
	}
	h.githubExt.mu.Unlock()

	cl, err := netproxy.Egress{Proxy: proxy}.HTTPClient(30 * time.Second)
	if err != nil {
		return nil, err
	}
	cl.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 || req.URL.Scheme != parsed.Scheme || !strings.EqualFold(req.URL.Host, targetHost) {
			return http.ErrUseLastResponse
		}
		return nil
	}

	h.githubExt.mu.Lock()
	h.githubExt.proxy, h.githubExt.targetHost, h.githubExt.client = proxy, targetHost, cl
	h.githubExt.mu.Unlock()
	return cl, nil
}

func (h *Manager) githubExtAPIRoot() string {
	h.githubExt.mu.Lock()
	root := h.githubExt.apiRoot
	h.githubExt.mu.Unlock()
	return strings.TrimRight(cmp.Or(root, "https://api.github.com"), "/")
}

// GitHubGet keeps REST reads available to deploy checks and PR follow-ups
// with older market packages that advertise only human-readable tools.
func (h *Manager) GitHubGet(ctx context.Context, path string, out any) (bool, error) {
	reader, ok := h.publicGitHub(ctx)
	if !ok {
		return false, nil
	}
	if reader.status.State == connector.StateRateLimited {
		detail := githubwire.Scrub(cmp.Or(strings.TrimSpace(reader.status.Error), "rate limit"))
		return true, fmt.Errorf("GitHub GET %s: 429 rate limited (%s)", path, detail)
	}
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.ContainsAny(path, "\r\n") {
		return true, fmt.Errorf("GitHub GET: invalid path %q", path)
	}
	view := h.githubExtensionAuth(ctx, reader.conn)
	if err := ctx.Err(); err != nil {
		return true, fmt.Errorf("GitHub GET %s: %s", path, githubwire.Scrub(err.Error()))
	}
	auth := githubAuth{Source: view.Source, Machine: view.Machine}
	apiRoot := h.githubExtAPIRoot()
	client, err := h.githubExtClient(reader.proxy, apiRoot)
	if err != nil {
		return true, fmt.Errorf("GitHub GET %s: invalid proxy: %v", path, err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		tok, cached, hasCred, err := h.githubExtToken(ctx, auth, attempt > 0)
		if err != nil {
			return true, fmt.Errorf("GitHub GET %s: %s", path, githubwire.Scrub(err.Error()))
		}
		if !hasCred {
			return false, nil
		}
		code, err := readGitHubREST(ctx, client, apiRoot, path, tok, out)
		if code == http.StatusUnauthorized {
			h.invalidateGitHubExtToken(tok)
			if attempt == 0 && cached {
				continue
			}
		}
		return true, err
	}
	return true, fmt.Errorf("GitHub GET %s: 401 token is not valid", path)
}

// Login probes also target enterprise hosts, so only public REST reads
// supply the GitHub API version and media type.
func githubGET(ctx context.Context, client *http.Client, endpoint, token string, headers map[string]string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	return client.Do(req)
}

func readGitHubREST(ctx context.Context, client *http.Client, apiRoot, path, tok string, out any) (int, error) {
	resp, err := githubGET(ctx, client, apiRoot+path, tok, map[string]string{
		"Accept":               "application/vnd.github+json",
		"X-GitHub-Api-Version": "2022-11-28",
		"User-Agent":           "persona-hub",
	})
	if err != nil {
		return 0, fmt.Errorf("GitHub GET %s: %s", path, githubwire.Scrub(err.Error()))
	}
	defer resp.Body.Close()
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode >= 300 {
		var e struct{ Message string }
		_ = json.Unmarshal(raw, &e)
		message := strings.TrimSpace(e.Message)
		if resp.StatusCode == http.StatusUnauthorized {
			message = cmp.Or(message, "token is not valid")
		}
		return resp.StatusCode, fmt.Errorf("GitHub GET %s: %d %s", path, resp.StatusCode, githubwire.Scrub(message))
	}
	if readErr != nil {
		return resp.StatusCode, fmt.Errorf("GitHub GET %s: read response: %s", path, githubwire.Scrub(readErr.Error()))
	}
	if b, ok := out.(*[]byte); ok {
		*b = raw
	} else if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return resp.StatusCode, fmt.Errorf("GitHub GET %s: %v", path, err)
		}
	}
	return resp.StatusCode, nil
}
