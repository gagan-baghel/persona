//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/repositorywire"
)

func listNodeAdapter(t *testing.T, s *Service) (repository.ProviderInfo, bool) {
	t.Helper()
	w := placeDo(s, "read", "GET", repoBase+"/providers", "")
	var out struct{ Providers []repository.ProviderInfo }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || len(out.Providers) < 2 ||
		out.Providers[0].SourceKind != repositorywire.ProviderSourceBuiltin {
		t.Fatalf("providers: %d %s", w.Code, w.Body)
	}
	var info repository.ProviderInfo
	for _, p := range out.Providers {
		if p.SourceKind == repositorywire.ProviderSourceNodeAdapter {
			if info.ID != "" || p.ID != adapterProvider {
				t.Fatalf("unexpected adapter listing: %+v", out.Providers)
			}
			info = p
		}
	}
	return info, info.ID != ""
}

func TestNodeRepositoryAdapterInventory(t *testing.T) {
	s, _ := repositoryService(t, ruleStore{&memStore{}})
	a, b := exampleAdapterNode(adapterHost), exampleAdapterNode(adapterHost, "ssh.example.com")
	reserved := exampleAdapterNode(adapterHost, "ssh.github.com")
	invalid := exampleAdapterNode("other.example.com")
	invalid.inventory[0].LinkKinds[0].Kind = "unknown"
	ordinary := exampleAdapterNode(adapterHost)
	ordinary.advertised = false
	warm := exampleAdapterNode(adapterHost)
	warm.connected = time.Time{}
	d := &repositoryAdapterDevices{nodes: map[string]repositoryAdapterNode{
		"computer-b": b, "computer-a": a, "computer-c": reserved, "computer-d": invalid, "computer-e": ordinary, "computer-f": warm,
	}}
	s.devs = d
	wantMachines := []string{"computer-a", "computer-b"}
	if p, ok := listNodeAdapter(t, s); !ok || !slices.Equal(p.Machines, wantMachines) ||
		!slices.Equal(p.Hosts, []string{adapterHost, "ssh.example.com"}) || p.State != repository.ProviderAvailable || p.Builtin {
		t.Fatalf("aggregated provider: %+v", p)
	}
	var scanned []string
	for _, call := range d.takeCalls() {
		if call.method != repositorywire.MethodRepoAdapterInventory {
			t.Fatalf("provider discovery invoked %+v", call)
		}
		scanned = append(scanned, call.machine)
	}
	slices.Sort(scanned)
	if !slices.Equal(scanned, []string{"computer-a", "computer-b", "computer-c", "computer-d"}) {
		t.Fatalf("inventoried computers: %v", scanned)
	}
	if p, ok := listNodeAdapter(t, s); !ok || !slices.Equal(p.Machines, wantMachines) || len(d.takeCalls()) != 0 {
		t.Fatalf("warm inventory: %+v", p)
	}
	// A disconnected computer disappears even while its registration is still fresh.
	a.online = false
	d.set("computer-a", a)
	if p, ok := listNodeAdapter(t, s); !ok || !slices.Equal(p.Machines, []string{"computer-b"}) || len(d.takeCalls()) != 0 {
		t.Fatalf("provider after disconnect: %+v", p)
	}
	b.online = false
	d.set("computer-b", b)
	if p, ok := listNodeAdapter(t, s); ok {
		t.Fatalf("listed an offline or invalid adapter: %+v", p)
	}
	w := placeDo(s, "", "POST", repoBase+"/preview", `{"url":"`+adapterRepo+`","provider":"`+adapterProvider+`"}`)
	if w.Code != 409 || !strings.Contains(w.Body.String(), `"repository_provider_off"`) || len(d.takeCalls()) != 0 {
		t.Fatalf("offline preview: %d %s", w.Code, w.Body)
	}
	w = placeDo(s, "", "POST", repoBase+"/preview", `{"url":"`+adapterRepo+`"}`)
	if w.Code != 409 || !strings.Contains(w.Body.String(), `"repository_provider_off"`) || len(d.takeCalls()) != 0 {
		t.Fatalf("automatic offline preview: %d %s", w.Code, w.Body)
	}
	// A new connection refreshes inventory even within the previous connection's TTL.
	a = exampleAdapterNode("new.example.com")
	a.connected = a.connected.Add(time.Second)
	d.set("computer-a", a)
	if p, ok := listNodeAdapter(t, s); !ok || !slices.Equal(p.Hosts, []string{"new.example.com"}) {
		t.Fatalf("provider after reconnect: %+v", p)
	}
	if calls := d.takeCalls(); len(calls) != 1 || calls[0].machine != "computer-a" || calls[0].method != repositorywire.MethodRepoAdapterInventory {
		t.Fatalf("reconnect calls: %+v", calls)
	}
	s.nodeRepoInventory.ExpireInventory("computer-a")
	if _, ok := listNodeAdapter(t, s); !ok || len(d.takeCalls()) != 1 {
		t.Fatal("expired inventory was not refreshed")
	}
}

func TestNodeRepositoryAdapterRoutingAndAnswerBoundary(t *testing.T) {
	s, _ := repositoryService(t, ruleStore{&memStore{}})
	a, b := exampleAdapterNode(adapterHost), exampleAdapterNode(adapterHost, "other.example.com")
	d := &repositoryAdapterDevices{nodes: map[string]repositoryAdapterNode{"computer-b": b, "computer-a": a}}
	s.devs = d
	registry := s.repositoryRegistry()
	listNodeAdapter(t, s)
	d.takeCalls()
	parse := func(ctx context.Context, want ...string) {
		t.Helper()
		if got, err := registry.Parse(ctx, adapterRepo, adapterProvider); err != nil || got.Identity.Provider != adapterProvider {
			t.Fatalf("parse: %+v, %v", got, err)
		}
		calls := d.takeCalls()
		var machines []string
		for _, call := range calls {
			if call.method != repositorywire.MethodRepoAdapterCall || call.request.Op != repositorywire.AdapterOpRepoGet {
				t.Fatalf("unexpected call: %+v", call)
			}
			machines = append(machines, call.machine)
		}
		if !slices.Equal(machines, want) {
			t.Fatalf("routed to %v, want %v", machines, want)
		}
	}
	parse(context.WithValue(t.Context(), taskRepoMachineKey{}, "computer-b"), "computer-b")
	parse(context.WithValue(withToolCaller(t.Context(), "computer-b", "example-session"), taskRepoMachineKey{}, "computer-a"), "computer-b")
	a.reply = func(repositorywire.AdapterCallRequest) (repositorywire.AdapterCallResponse, error) {
		return repositorywire.AdapterCallResponse{}, apierr.ErrOffline
	}
	d.set("computer-a", a)
	parse(t.Context(), "computer-a", "computer-b")
	// The first computer cannot use the other computer's declared hosts to vouch for a result.
	a.reply = func(repositorywire.AdapterCallRequest) (repositorywire.AdapterCallResponse, error) {
		const other = "https://other.example.com"
		return adapterSuccess(repositorywire.AdapterRepoGetResult{InstanceURL: other, Path: "team/app", CanonicalURL: other + "/team/app"})
	}
	d.set("computer-a", a)
	var answer *repository.AnswerError
	if _, err := registry.Parse(t.Context(), adapterRepo, adapterProvider); !errors.As(err, &answer) {
		t.Fatalf("tampered adapter response: %v", err)
	}
	if calls := d.takeCalls(); len(calls) != 1 || calls[0].machine != "computer-a" {
		t.Fatalf("validation failure retried on other computers: %+v", calls)
	}
	const host = "other.example.com"
	const remote = "https://" + host + "/team/app"
	parsed, err := registry.Parse(withToolCaller(t.Context(), "computer-a", "example-session"), remote, adapterProvider)
	if err != nil || parsed.Identity.CanonicalURL != adapterRepo {
		t.Fatalf("routing an alias through its declaring computer: %+v, %v", parsed, err)
	}
	if calls := d.takeCalls(); len(calls) != 1 || calls[0].machine != "computer-b" {
		t.Fatalf("sent an address to a computer that didn't declare its host: %+v", calls)
	}
}

func TestNodeRepositoryAdapterPreviewSaveAndOfflineEdits(t *testing.T) {
	s, builtinChecks := repositoryService(t, ruleStore{&memStore{}})
	node := exampleAdapterNode(adapterHost)
	d := &repositoryAdapterDevices{nodes: map[string]repositoryAdapterNode{"computer-a": node}}
	s.devs = d
	const body = `{"url":"git@` + adapterHost + `:team/app.git"}`
	w := placeDo(s, "", "POST", repoBase+"/preview", body)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"provider":"`+adapterProvider+`"`) || !strings.Contains(w.Body.String(), adapterRepo) {
		t.Fatalf("preview: %d %s", w.Code, w.Body)
	}
	w = placeDo(s, "", "POST", repoBase, body)
	var result struct{ Repository RepositoryBinding }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Repository.VerifiedAt.IsZero() ||
		!strings.Contains(w.Body.String(), `"verification_status":"verified"`) || result.Repository.ProviderName != "Acme Code" ||
		result.Repository.Name != "Team App" || result.Repository.CanonicalURL != adapterRepo || *builtinChecks != 0 {
		t.Fatalf("save: %d %s (built-in checks: %d)", w.Code, w.Body, *builtinChecks)
	}
	if calls := d.takeCalls(); len(calls) != 3 || calls[0].method != repositorywire.MethodRepoAdapterInventory {
		t.Fatalf("expected one inventory, one preview and one verification, got %+v", calls)
	} else {
		for i, call := range calls[1:] {
			var p repositorywire.AdapterRepoGetParams
			if call.request.Op != repositorywire.AdapterOpRepoGet || json.Unmarshal(call.request.Params, &p) != nil || p.Check != (i == 1) ||
				p.URL != "git@"+adapterHost+":team/app.git" {
				t.Fatalf("repo.get call %d: %s %+v", i, call.request.Op, p)
			}
		}
	}
	node.online = false
	d.set("computer-a", node)
	path := repoBase + "/" + result.Repository.ID
	if w := placeDo(s, "", "GET", repoBase, ""); w.Code != 200 || !strings.Contains(w.Body.String(), result.Repository.ID) {
		t.Fatalf("offline list: %d %s", w.Code, w.Body)
	}
	w = placeDo(s, "", "PUT", path, `{"url":"`+adapterRepo+`","provider":"`+adapterProvider+`","purpose":"Example notes"}`)
	var edited struct{ Repository RepositoryBinding }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &edited) != nil || edited.Repository.Purpose != "Example notes" ||
		!edited.Repository.VerifiedAt.Equal(result.Repository.VerifiedAt) || edited.Repository.CloneURL != result.Repository.CloneURL {
		t.Fatalf("offline edit: %d %s", w.Code, w.Body)
	}
	if w := placeDo(s, "", "DELETE", path, ""); w.Code != 200 || len(d.takeCalls()) != 0 {
		t.Fatalf("offline delete: %d %s", w.Code, w.Body)
	}
}

func TestNodeRepositoryAdapterErrorsDoNotVerify(t *testing.T) {
	s, builtinChecks := repositoryService(t, ruleStore{&memStore{}})
	d := &repositoryAdapterDevices{nodes: make(map[string]repositoryAdapterNode)}
	s.devs = d
	for _, tc := range []struct {
		code repositorywire.AdapterErrorCode
		want string
	}{
		{repositorywire.AdapterErrorNotSignedIn, "provider_not_signed_in"},
		{repositorywire.AdapterErrorNotFound, "provider_not_found"},
		{repositorywire.AdapterErrorRefused, "provider_refused"},
		{repositorywire.AdapterErrorUnsupported, "provider_failed"},
		{repositorywire.AdapterErrorInvalidParams, "provider_failed"},
		{repositorywire.AdapterErrorFailed, "provider_failed"},
	} {
		t.Run(string(tc.code), func(t *testing.T) {
			n := exampleAdapterNode(adapterHost)
			n.reply = func(repositorywire.AdapterCallRequest) (repositorywire.AdapterCallResponse, error) {
				return repositorywire.AdapterCallResponse{Error: &repositorywire.AdapterError{Code: tc.code, Message: "Example source could not answer."}}, nil
			}
			d.set("computer-a", n)
			w := placeDo(s, "", "POST", repoBase, `{"url":"`+adapterRepo+`"}`)
			if w.Code != 422 || !strings.Contains(w.Body.String(), `"repository_`+tc.want+`"`) || strings.Contains(w.Body.String(), "Settings") {
				t.Fatalf("save error: %d %s", w.Code, w.Body)
			}
		})
	}
	if doc, err := s.repositoryDocument(t.Context()); err != nil || len(doc.Repositories) != 0 || *builtinChecks != 0 {
		t.Fatalf("failed verification saved a binding or reached a built-in: %+v, %v", doc, err)
	}
}

func TestTodoRepositoryNodeAdapterResolvesPastedLink(t *testing.T) {
	database := managerDB(t)
	s, _ := repositoryService(t, database)
	node := exampleAdapterNode(adapterHost)
	d := &repositoryAdapterDevices{nodes: map[string]repositoryAdapterNode{"computer-a": node}}
	s.devs = d
	binding := savedRepository(t, s, `{"url":"`+adapterRepo+`","provider":"`+adapterProvider+`"}`)
	d.takeCalls()
	w := placeDo(s, "", "POST", "/api/v1/todos", fmt.Sprintf(`{"title":"Review app","repository_bindings":{"catalog_revision":1,"repositories":[{"repo_id":%q}]}}`, binding.ID))
	var created struct{ Todo Todo }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &created) != nil {
		t.Fatalf("create task: %d %s", w.Code, w.Body)
	}
	path := "/api/v1/todos/" + created.Todo.ID + "/repositories/" + binding.ID + "/links"
	w = placeDo(s, "", "PUT", path, `{"expected_revision":1,"links":[{"url":"`+adapterTaskLink+`"}]}`)
	if w.Code != 200 {
		t.Fatalf("paste link: %d %s", w.Code, w.Body)
	}
	set := todoRepositoriesOf(t, s, created.Todo.ID)
	if row := set.Repositories[0]; row.ProviderState != repository.ProviderAvailable || row.SourceSnapshot.Identity != binding.Identity ||
		len(row.Links) != 1 || row.Links[0].Title != "Review the app" || row.Links[0].CanonicalURL != adapterTaskLink {
		t.Fatalf("stored task link: %+v", set)
	}
	if calls := d.takeCalls(); len(calls) != 1 || calls[0].request.Op != repositorywire.AdapterOpLinkResolve || calls[0].request.AdapterID != adapterID {
		t.Fatalf("paste invoked %+v", calls)
	} else {
		var p repositorywire.AdapterLinkResolveParams
		if err := json.Unmarshal(calls[0].request.Params, &p); err != nil || p.Repo != binding.Identity || p.URL != adapterTaskLink {
			t.Fatalf("link.resolve params: %+v, %v", p, err)
		}
	}
	if got, err := s.repositoryRegistry().Describe(t.Context(), binding.Identity, adapterTaskLink); err != nil || got.Title != "Review the app" || got.State != "open" {
		t.Fatalf("describe: %+v, %v", got, err)
	}
	d.takeCalls()
	forged := node
	forged.reply = func(repositorywire.AdapterCallRequest) (repositorywire.AdapterCallResponse, error) {
		return adapterSuccess(repositorywire.AdapterLinkResolveResult{Kind: repositorywire.AdapterLinkIssue, Number: "3",
			CanonicalURL: "https://other.example.com/team/app/issues/3"})
	}
	d.set("computer-a", forged)
	w = placeDo(s, "", "PUT", path, fmt.Sprintf(`{"expected_revision":%d,"links":[{"kind":"issue","number":"3"}]}`, set.Revision))
	if w.Code != 409 || !strings.Contains(w.Body.String(), `"task_repositories_provider_failed"`) ||
		todoRepositoriesOf(t, s, created.Todo.ID).Revision != set.Revision {
		t.Fatalf("forged link changed the task: %d %s", w.Code, w.Body)
	}
	d.takeCalls()
	node.online = false
	d.set("computer-a", node)
	w = placeDo(s, "", "PUT", path, fmt.Sprintf(`{"expected_revision":%d,"links":[{"kind":"pull_request","number":"12","title":"Updated note"}]}`, set.Revision))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"provider_state":"off"`) ||
		!strings.Contains(w.Body.String(), "Updated note") || len(d.takeCalls()) != 0 {
		t.Fatalf("offline link edit: %d %s", w.Code, w.Body)
	}
}
