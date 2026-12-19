// @vitest-environment jsdom
import { expect, it, vi } from "vitest";
import fixture from "../../../spec/fixtures/task-repositories/contract.json";
import linkValidation from "../../../spec/fixtures/task-repositories/link-validation.json";
import { parseRepository } from "./repository-identity";
import { cleanRepositoryDraft, createTodoWithRepositories, isCustomProvider, isExtensionProvider, isNodeAdapterProvider, loadRepositoryCatalog, loadRepositoryProviders, previewRepository, repositoryDraft, repositoryDuplicateLink, repositoryLinkKindLabel, repositoryLinkTitle, repositoryLinkView, repositoryProviderName, repositoryRelativePath, repositoryRequestContext, repositorySource, saveRepository, validRepositoryAlias, validRepositoryBinding, validRepositoryDraft, validRepositoryIdentity, validRepositorySet, validRequestedRef, validTaskRepositoryLink, type RepositoryBinding, type RepositoryProvider, type RepositorySaveInput, type RequestedRef, type TaskRepository, type TaskRepositorySet } from "./task-repositories";
import { credentialOwner } from "./api";

it("shares alias, layout and typed-ref fixtures with the manager", () => {
  for (const alias of fixture.aliases.valid) expect(validRepositoryAlias(alias), alias).toBe(true);
  for (const alias of fixture.aliases.invalid) expect(validRepositoryAlias(alias), alias).toBe(false);
  for (const ref of fixture.refs) expect(validRequestedRef(ref as RequestedRef)).toBe(true);
  expect(repositoryRelativePath("root", "", 1)).toBe(".");
  expect(repositoryRelativePath("root", "", 2)).toBeUndefined();
  expect(repositoryRelativePath("container", "web", 1)).toBe("web");
});

it("preserves typed refs and numeric string links when round-tripping a saved repository", () => {
  const row = { repo_id: "web", requested_ref: fixture.refs[3], links: [{ kind: "pull_request", number: "9007199254740993", canonical_url: "https://github.com/example/web/pull/9007199254740993" }] } as TaskRepository;
  expect(repositoryDraft([row])[0]).toMatchObject({ requested_ref: fixture.refs[3], links: [{ kind: "pull_request", number: "9007199254740993" }] });
  expect(cleanRepositoryDraft([{ repo_id: "web", links: [{ url: "  https://github.com/example/web/pull/7  " }, { url: "" }] }])[0].links).toEqual([{ url: "https://github.com/example/web/pull/7" }]);
});

const github = { provider: "github", instance_url: "https://github.com", path: "example/web", canonical_url: "https://github.com/example/web" };
const gitlab = { provider: "gitlab", instance_url: "https://gitlab.example.com", path: "team/api", canonical_url: "https://gitlab.example.com/team/api" };
const referenceIdentity = {
  provider: "reference", instance_url: "https://code.example.test", path: "Team/App", canonical_url: "https://code.example.test/Team/App",
};
const legacyBinding = { ...gitlab, id: "repo_legacy", verified_at: "2026-11-12T00:00:00Z" };
const referenceBinding: RepositoryBinding = {
  ...referenceIdentity, id: "repo_ref", name: "App", verification_status: "unverified", agent_check_url: "https://checks.example.test/runs/7#result",
};

it("loads legacy catalogs and accepts mixed catalogs only in the advertised reference view", async () => {
  const legacy = { manager: "assistant", catalog_revision: 1, repositories: [legacyBinding] };
  const mixed = {
    ...legacy, supports_repository_references: true,
    repositories: [{ ...legacyBinding, verification_status: "verified" }, referenceBinding],
  };
  const response = (body: unknown) => new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } });
  const fetchMock = vi.fn().mockResolvedValueOnce(response(legacy)).mockResolvedValueOnce(response(mixed)).mockResolvedValueOnce(response(mixed));
  vi.stubGlobal("fetch", fetchMock);
  try {
    const context = repositoryRequestContext("assistant", credentialOwner(), () => true);
    await expect(loadRepositoryCatalog(context, true)).resolves.toEqual(legacy);
    await expect(loadRepositoryCatalog(context, true)).resolves.toEqual(mixed);
    await expect(loadRepositoryCatalog(context)).rejects.toThrow("Invalid repository catalog response");
    expect(fetchMock.mock.calls.map(([url]) => url)).toEqual([
      "/api/v1/assistant/repositories?include_references=true", "/api/v1/assistant/repositories?include_references=true", "/api/v1/assistant/repositories",
    ]);
  } finally {
    vi.unstubAllGlobals();
  }
});

it("validates one repository verification state and a safe evidence link", () => {
  expect(validRepositoryBinding(legacyBinding)).toBe(true);
  expect(validRepositoryBinding(referenceBinding, true)).toBe(true);
  expect(validRepositoryBinding(referenceBinding)).toBe(false);
  expect(validRepositoryBinding({ ...referenceBinding, verified_at: legacyBinding.verified_at }, true)).toBe(false);
  expect(validRepositoryBinding({ ...legacyBinding, verification_status: "verified", verified_at: undefined }, true)).toBe(false);
  expect(validRepositoryBinding({ ...referenceBinding, verification_status: undefined }, true)).toBe(false);
  for (const link of ["javascript:alert(1)", "https://user:secret@checks.example.test/runs/7", "//checks.example.test/"]) {
    expect(validRepositoryBinding({ ...referenceBinding, agent_check_url: link }, true)).toBe(false);
  }
});

it("passes explicit reference mode and optional Agent evidence to preview and ID-scoped save", async () => {
  const input: RepositorySaveInput = {
    url: "ssh://git@code.example.test:2222/Team/App.git", save_mode: "reference", agent_check_url: referenceBinding.agent_check_url,
  };
  const preview = { identity: referenceIdentity, name: "App", agent_check_url: referenceBinding.agent_check_url };
  const fetchMock = vi.fn().mockImplementation((path: string) => Promise.resolve(new Response(JSON.stringify({
    manager: "assistant", ...(path.endsWith("/preview") ? preview : { repository: referenceBinding }),
  }), { headers: { "Content-Type": "application/json" } })));
  vi.stubGlobal("fetch", fetchMock);
  try {
    const context = repositoryRequestContext("assistant", credentialOwner(), () => true);
    await expect(previewRepository(context, input)).resolves.toMatchObject(preview);
    await expect(saveRepository(context, input, referenceBinding.id)).resolves.toEqual(referenceBinding);
    expect(fetchMock.mock.calls.map(([path, init]) => [path, init.method, JSON.parse(init.body)])).toEqual([
      ["/api/v1/assistant/repositories/preview", "POST", input],
      ["/api/v1/assistant/repositories/repo_ref", "PUT", input],
    ]);
  } finally {
    vi.unstubAllGlobals();
  }
});

it("reads a pasted issue or PR URL only when it belongs to the saved repository", () => {
  expect(repositoryLinkView(github, { url: "https://github.com/example/web/pull/7" })).toEqual({ kind: "pull_request", number: "7", url: "https://github.com/example/web/pull/7", label: "PR #7" });
  expect(repositoryLinkView(github, { url: "https://github.com/example/web/issues/12" })).toMatchObject({ kind: "issue", number: "12", label: "#12" });
  // Another repository, another host, another scheme, credentials, a query, a bare query, a fragment, a deeper path, an
  // escaped number or a non-number: all refused.
  const credentials = "https://user:pw" + "@github.com/example/web/pull/7";
  for (const url of ["https://github.com/example/docs/pull/7", "https://gitlab.com/example/web/pull/7",
    credentials, "https://github.com/example/web/pull/7?x=1", "https://github.com/example/web/pull/7?",
    "https://github.com/example/web/pull/7#c", "https://github.com/example/web/pull/%37",
    "https://api.github.com/repos/example/web/pull/7", "https://github.com/example/web/PULL/7",
    "https://github.com/example/web/pull/7/files", "https://github.com/example/web/pull/", "https://github.com/example/web/pull/07",
    "https://github.com/example/web/pull/0", "https://github.com/example/web", "not a url", ""]) {
    expect(repositoryLinkView(github, { url }), url).toBeNull();
  }
});

it("accepts the public HTTP aliases and repository case the server accepts", () => {
  expect(repositoryLinkView(github, { url: "http://github.com/example/web/pull/7" })).toMatchObject({ kind: "pull_request", number: "7" });
  expect(repositoryLinkView(github, { url: "http://www.github.com/Example/Web/issues/12" })).toMatchObject({ kind: "issue", number: "12" });
  expect(repositoryLinkView(github, { url: "HTTPS://github.com/example/web/pull/7" })).toMatchObject({ kind: "pull_request", number: "7" });
  expect(repositoryLinkView(github, { url: "HtTp://github.com/Example/Web/issues/12" })).toMatchObject({ kind: "issue", number: "12" });
  expect(repositoryLinkView(github, { url: "SSH://github.com/example/web.git" })).toBeNull();
  // Public instances share one HTTPS identity; a self-hosted instance keeps the scheme it was saved with.
  expect(repositoryLinkView(gitlab, { url: "http://gitlab.example.com/team/api/-/issues/9" })).toBeNull();
  const http = { ...gitlab, instance_url: "http://gitlab.example.com", canonical_url: "http://gitlab.example.com/team/api" };
  expect(repositoryLinkView(http, { url: "http://gitlab.example.com/Team/API/-/issues/9" })).toMatchObject({ kind: "issue", number: "9" });
  expect(repositoryLinkView(http, { url: "https://gitlab.example.com/team/api/-/issues/9" })).toBeNull();
  expect(repositoryLinkView(gitlab, { url: "https://gitlab.example.com:8443/team/api/-/issues/9" })).toBeNull();
  expect(repositoryLinkView(gitlab, { url: "https://gitlab.example.com/team/other/-/issues/9" })).toBeNull();
});

it("reads saved kind and number for GitHub and GitLab, keeping the number a string", () => {
  expect(repositoryLinkView(gitlab, { kind: "pull_request", number: "9" })).toEqual({ kind: "pull_request", number: "9", url: "https://gitlab.example.com/team/api/-/merge_requests/9", label: "MR !9" });
  expect(repositoryLinkView(gitlab, { kind: "issue", number: "9" })).toMatchObject({ url: "https://gitlab.example.com/team/api/-/issues/9", label: "#9" });
  expect(repositoryLinkView(gitlab, { url: "https://gitlab.example.com/team/api/-/merge_requests/9007199254740993" })).toMatchObject({ number: "9007199254740993" });
  expect(repositoryLinkView(github, { kind: "issue", number: "0" })).toBeNull();
  expect(repositoryLinkView({ ...github, provider: "bitbucket" }, { kind: "issue", number: "1" })).toBeNull();
});

it("carries a full source title on the exact saved link, never onto another repository or number", () => {
  const link = { kind: "pull_request" as const, number: "7", canonical_url: "https://github.com/example/web/pull/7", title: "  Fix the login redirect  " };
  expect(repositoryLinkView(github, link)).toEqual({ kind: "pull_request", number: "7", url: "https://github.com/example/web/pull/7", label: "PR #7", title: "Fix the login redirect" });
  const elsewhere = { ...link, canonical_url: "https://github.com/example/docs/pull/7" };
  expect(repositoryLinkView(github, elsewhere)).toBeNull();
  expect(repositoryLinkView(github, { ...link, title: "two\nlines" })).toEqual({ kind: "pull_request", number: "7", url: "https://github.com/example/web/pull/7", label: "PR #7" });
});

it("accepts the same title bounds as the server and keeps titles through a draft round trip", () => {
  expect(repositoryLinkTitle("  A title  ")).toBe("A title");
  expect(repositoryLinkTitle("x".repeat(1024))).toHaveLength(1024);
  expect(repositoryLinkTitle("x".repeat(1025))).toBeUndefined();
  expect(repositoryLinkTitle("é".repeat(512))).toHaveLength(512);
  expect(repositoryLinkTitle("é".repeat(513))).toBeUndefined();
  expect(repositoryLinkTitle("a\u0000b")).toBeUndefined();
  expect(repositoryLinkTitle("   ")).toBeUndefined();
  const row = { repo_id: "web", requested_ref: { kind: "default" }, links: [
    { kind: "pull_request", number: "7", canonical_url: "https://github.com/example/web/pull/7", title: "Fix the redirect" },
    { kind: "issue", number: "8", canonical_url: "https://github.com/example/web/issues/8", title: "Reported crash" },
  ] } as TaskRepository;
  expect(repositoryDraft([row])[0].links).toEqual([
    { kind: "pull_request", number: "7", title: "Fix the redirect" },
    { kind: "issue", number: "8", title: "Reported crash" },
  ]);
  expect(cleanRepositoryDraft([{ repo_id: "web", links: [
    { kind: "pull_request", number: "7", title: "  Fix the redirect  " },
    { url: "https://github.com/example/web/issues/8", title: "Reported crash" },
    { kind: "issue", number: "9", title: "x".repeat(1025) },
  ] }])[0].links).toEqual([
    { kind: "pull_request", number: "7", title: "Fix the redirect" },
    { url: "https://github.com/example/web/issues/8", title: "Reported crash" },
    { kind: "issue", number: "9" },
  ]);
});

it("validates source refs and the whole draft with the server's rules", () => {
  expect(validRequestedRef(undefined)).toBe(true);
  expect(validRequestedRef({ kind: "default" } as RequestedRef)).toBe(true);
  expect(validRequestedRef({ kind: "default", value: "" } as unknown as RequestedRef)).toBe(true);
  expect(validRequestedRef({ kind: "default", value: "main" } as unknown as RequestedRef)).toBe(false);
  for (const ref of [
    { kind: "branch", value: "main" }, { kind: "tag", value: "v1.0" }, { kind: "ref", value: "refs/heads/main" },
    { kind: "branch", value: "x".repeat(1024) }, { kind: "commit", value: "a".repeat(40) }, { kind: "commit", value: "b".repeat(64) },
  ] as RequestedRef[]) expect(validRequestedRef(ref), JSON.stringify(ref)).toBe(true);
  for (const ref of [
    { kind: "branch", value: "" }, { kind: "branch", value: "@" }, { kind: "branch", value: "-x" }, { kind: "branch", value: "a b" },
    { kind: "branch", value: "a~b" }, { kind: "branch", value: "a^b" }, { kind: "branch", value: "a:b" }, { kind: "branch", value: "a?b" },
    { kind: "branch", value: "a*b" }, { kind: "branch", value: "a[b" }, { kind: "branch", value: "a\\b" }, { kind: "branch", value: "a..b" },
    { kind: "branch", value: "a@{b" }, { kind: "branch", value: "a." }, { kind: "branch", value: "a//b" }, { kind: "branch", value: "a/.b" },
    { kind: "branch", value: "a/b.lock" }, { kind: "branch", value: "x".repeat(1025) }, { kind: "ref", value: "main" },
    { kind: "commit", value: "a".repeat(39) }, { kind: "commit", value: "g".repeat(40) }, { kind: "other", value: "main" },
  ] as RequestedRef[]) expect(validRequestedRef(ref), JSON.stringify(ref)).toBe(false);
  expect(validRepositoryDraft([])).toBe(true);
  expect(validRepositoryDraft([{ repo_id: "web", requested_ref: { kind: "branch", value: "main" } }])).toBe(true);
  expect(validRepositoryDraft([{ repo_id: "web", requested_ref: { kind: "default" } }, { repo_id: "web", requested_ref: { kind: "default" } }])).toBe(false);
  expect(validRepositoryDraft([{ repo_id: "web", directory_alias: "Web" }, { repo_id: "docs", directory_alias: "web" }])).toBe(false);
  expect(validRepositoryDraft([{ repo_id: "web", directory_alias: "bad/alias" }])).toBe(false);
  expect(validRepositoryDraft([{ repo_id: "web", requested_ref: { kind: "branch", value: "" } }])).toBe(false);
  expect(validRepositoryDraft(Array.from({ length: 21 }, (_, i) => ({ repo_id: `r${i}`, requested_ref: { kind: "default" as const } })))).toBe(false);
});

it("refuses an invalid repository draft before any creation request", async () => {
  const fetchMock = vi.fn();
  vi.stubGlobal("fetch", fetchMock);
  const context = repositoryRequestContext("assistant", "owner", () => true);
  const identities = new Map([["web", github]]);
  await expect(createTodoWithRepositories(context, "Title", "", undefined, {
    catalog_revision: 1,
    repositories: [{ repo_id: "web", requested_ref: { kind: "branch", value: "" } }],
  }, identities)).rejects.toThrow("Invalid repository association draft");
  expect(fetchMock).not.toHaveBeenCalled();
  vi.unstubAllGlobals();
});

it("rejects a duplicate link by normalized repository, kind and number without losing either title", async () => {
  const identities = new Map([["web", github]]);
  const links = [
    { kind: "issue" as const, number: "7", title: "Structured title" },
    { url: "http://github.com/Example/Web/issues/7", title: "Alias title" },
  ];
  expect(repositoryDuplicateLink([{ repo_id: "web", links }], identities)).toBe(true);
  expect(validRepositoryDraft([{ repo_id: "web", links }], identities)).toBe(false);
  // Validation is read-only: both entries and their metadata stay for the user to correct.
  expect(links).toEqual([
    { kind: "issue", number: "7", title: "Structured title" },
    { url: "http://github.com/Example/Web/issues/7", title: "Alias title" },
  ]);
  // Same number with another kind or in another repository is legitimate.
  expect(validRepositoryDraft([{ repo_id: "web", links: [
    { kind: "issue", number: "7" }, { kind: "pull_request", number: "7" },
  ] }], identities)).toBe(true);
  expect(validRepositoryDraft([
    { repo_id: "web", links: [{ kind: "issue", number: "7" }] },
    { repo_id: "api", links: [{ kind: "issue", number: "7" }] },
  ], new Map([["web", github], ["api", gitlab]]))).toBe(true);
  const fetchMock = vi.fn();
  vi.stubGlobal("fetch", fetchMock);
  const context = repositoryRequestContext("assistant", "owner", () => true);
  await expect(createTodoWithRepositories(context, "Title", "", undefined, {
    catalog_revision: 1,
    repositories: [{ repo_id: "web", requested_ref: { kind: "default" }, links }],
  }, identities)).rejects.toThrow("Invalid repository association draft");
  expect(fetchMock).not.toHaveBeenCalled();
  vi.unstubAllGlobals();
});

it("fails closed for a URL draft without identity context and never posts", async () => {
  const duplicate = [
    { kind: "issue" as const, number: "7", title: "Structured title" },
    { url: "http://github.com/Example/Web/issues/7", title: "Alias title" },
  ];
  expect(validRepositoryDraft([{ repo_id: "web", requested_ref: { kind: "default" }, links: duplicate }])).toBe(false);
  expect(validRepositoryDraft([{ repo_id: "web", requested_ref: { kind: "default" }, links: [{ kind: "issue", number: "7" }] }])).toBe(true);
  expect(validRepositoryDraft([])).toBe(true);
  const fetchMock = vi.fn();
  vi.stubGlobal("fetch", fetchMock);
  const context = repositoryRequestContext("assistant", credentialOwner(), () => true);
  const call = createTodoWithRepositories as unknown as (...args: unknown[]) => Promise<{ id: string }>;
  await expect(call(context, "Title", "", undefined, {
    catalog_revision: 1,
    repositories: [{ repo_id: "web", requested_ref: { kind: "default" }, links: duplicate }],
  })).rejects.toThrow("Invalid repository association draft");
  expect(fetchMock).not.toHaveBeenCalled();
  vi.unstubAllGlobals();
});

it("creates exactly once after a duplicate is corrected, keeping the chosen title", async () => {
  const fetchMock = vi.fn(async (_url: RequestInfo | URL, _init?: RequestInit) => new Response(JSON.stringify({ todo: { id: "t1", title: "Title" } }), { status: 200, headers: { "Content-Type": "application/json" } }));
  vi.stubGlobal("fetch", fetchMock);
  const context = repositoryRequestContext("assistant", credentialOwner(), () => true);
  const identities = new Map([["web", github]]);
  const duplicate = [
    { kind: "issue" as const, number: "7", title: "Keep this title" },
    { url: "http://github.com/Example/Web/issues/7", title: "Other title" },
  ];
  await expect(createTodoWithRepositories(context, "Title", "", undefined, {
    catalog_revision: 1,
    repositories: [{ repo_id: "web", requested_ref: { kind: "default" }, links: duplicate }],
  }, identities)).rejects.toThrow("Invalid repository association draft");
  expect(fetchMock).not.toHaveBeenCalled();
  // The user removes the alias entry; the surviving structured link keeps its title and sends one atomic POST.
  const pending = createTodoWithRepositories(context, "Title", "", undefined, {
    catalog_revision: 1,
    repositories: [{ repo_id: "web", requested_ref: { kind: "default" }, links: [duplicate[0]] }],
  }, identities);
  expect(fetchMock).toHaveBeenCalledTimes(1);
  const body = JSON.parse(fetchMock.mock.calls[0][1]!.body as string);
  expect(body.repository_bindings.repositories[0].links).toEqual([{ kind: "issue", number: "7", title: "Keep this title" }]);
  await expect(pending).resolves.toMatchObject({ id: "t1" });
  vi.unstubAllGlobals();
});

it("shares normalized link validation and duplicate cases with the manager", () => {
  for (const item of linkValidation) {
    const identity = parseRepository(item.repository_url, item.provider);
    expect(identity, item.name).toBeTruthy();
    const links = item.links as import("./task-repositories").RepositoryLinkInput[];
    const views = links.map((link) => repositoryLinkView(identity!, link));
    const rows = [{ repo_id: "repo", requested_ref: { kind: "default" as const }, links }];
    const identities = new Map([["repo", identity!]]);
    if (item.valid) {
      expect(views.every(Boolean), item.name).toBe(true);
      expect(views.map((view) => view ? {
        kind: view.kind, number: view.number, canonical_url: view.url, ...(view.title ? { title: view.title } : {}),
      } : null), item.name).toEqual(item.expected);
      expect(validRepositoryDraft(rows, identities), item.name).toBe(true);
      expect(repositoryDuplicateLink(rows, identities), item.name).toBe(false);
    } else {
      expect(views.some((view) => view === null) || repositoryDuplicateLink(rows, identities), item.name).toBe(true);
      expect(validRepositoryDraft(rows, identities), item.name).toBe(false);
    }
  }
});

it("validates a saved response's link against the repository it claims", () => {
  const link = { kind: "pull_request" as const, number: "7", canonical_url: "https://github.com/example/web/pull/7", title: "Fix the redirect" };
  const envelope = (links: TaskRepositorySet["repositories"][number]["links"]): TaskRepositorySet => ({ schema_version: 1, manager: "assistant", todo_id: "todo", revision: 1,
    repositories: [{ repo_id: "web", requested_ref: { kind: "default" }, source_snapshot: { identity: github, clone_url: github.canonical_url, transport_origin: "canonical_default", catalog_revision: 1 }, links }] });
  expect(validTaskRepositoryLink(github, link)).toBe(true);
  expect(validRepositorySet(envelope([link]), "assistant", "todo")).toBe(true);
  expect(validTaskRepositoryLink(github, { ...link, canonical_url: "https://github.com/example/docs/pull/7" })).toBe(false);
  expect(validRepositorySet(envelope([{ ...link, canonical_url: "https://github.com/example/docs/pull/7" }]), "assistant", "todo")).toBe(false);
  expect(validRepositorySet(envelope([{ ...link, title: "bad\u0000title" }]), "assistant", "todo")).toBe(false);
  expect(validRepositorySet(envelope([{ ...link, title: " padded " }]), "assistant", "todo")).toBe(false);
});

// An extension repository on a placeholder host.
const acme = { provider: "ext:acme-code/acme", instance_url: "https://code.acme.test", path: "acme-code/acme", canonical_url: "https://code.acme.test/acme-code/acme" };
const acmeLink = { kind: "pull_request" as const, number: "12", canonical_url: "https://code.acme.test/acme-code/acme/reviews/12", title: "Fix the build" };
const acmeEnvelope = (row: Omit<Partial<TaskRepository>, "source_snapshot"> & { source_snapshot?: Partial<TaskRepository["source_snapshot"]> }): TaskRepositorySet => ({ schema_version: 1, manager: "assistant", todo_id: "todo", revision: 1,
  repositories: [{ repo_id: "acme", requested_ref: { kind: "default" }, links: [acmeLink], ...row,
    source_snapshot: { identity: acme, clone_url: acme.canonical_url, transport_origin: "canonical_default", catalog_revision: 1, ...row.source_snapshot } }] });

it("validates distinct pending extension links without guessing their kind or number", () => {
  const identities = new Map([["acme", acme]]);
  const first = { url: acme.canonical_url + "/reviews/13", title: "First review" };
  const second = { url: acme.canonical_url + "/issues/14", title: "Second issue" };
  const rows = [{ repo_id: "acme", links: [first, second] }];
  expect(validRepositoryDraft(rows, identities)).toBe(true);
  expect(repositoryDuplicateLink(rows, identities)).toBe(false);
  expect(validRepositoryDraft([{ repo_id: "acme", links: [first, { ...first }] }], identities)).toBe(false);
  expect(repositoryDuplicateLink([{ repo_id: "acme", links: [first, { ...first }] }], identities)).toBe(true);
});

it("uses saved extension links to detect an address and structured identity naming the same link", () => {
  const identities = new Map([["acme", acme]]);
  const snapshots = acmeEnvelope({ provider_state: "off" }).repositories;
  const rows = repositoryDraft(snapshots);
  expect(validRepositoryDraft(rows, identities, snapshots)).toBe(true);
  rows[0].links!.push({ url: acmeLink.canonical_url, title: "Keep this draft title" });
  expect(repositoryDuplicateLink(rows, identities, snapshots)).toBe(true);
  expect(validRepositoryDraft(rows, identities, snapshots)).toBe(false);
  expect(rows[0].links).toHaveLength(2);
  expect(rows[0].links![1].title).toBe("Keep this draft title");
});

it("accepts an extension's identity only as an https instance with a well-formed source id", () => {
  expect(validRepositoryIdentity(acme)).toBe(true);
  expect(validRepositoryIdentity({ ...acme, instance_url: "https://code.acme.test:8443", canonical_url: "https://code.acme.test:8443/acme-code/acme" })).toBe(true);
  for (const provider of ["ext:Acme/acme", "ext:acme", "ext:acme/", "ext:-acme/acme", "ext:acme/acme/extra", `ext:${"a".repeat(33)}/acme`, "bitbucket"]) {
    expect(validRepositoryIdentity({ ...acme, provider }), provider).toBe(false);
  }
  expect(validRepositoryIdentity({ ...acme, instance_url: "http://code.acme.test", canonical_url: "http://code.acme.test/acme-code/acme" })).toBe(false);
  expect(validRepositoryIdentity({ ...acme, canonical_url: "https://code.acme.test/acme-code/other" })).toBe(false);
  // GitHub and GitLab keep today's rule, self-hosted http included.
  expect(validRepositoryIdentity({ ...gitlab, instance_url: "http://gitlab.example.com", canonical_url: "http://gitlab.example.com/team/api" })).toBe(true);
  // Generic Git forge identities validate for self-hosted MR/PR links.
  const generic = { provider: "git", instance_url: "https://git.example.com", path: "team/app", canonical_url: "https://git.example.com/team/app" };
  expect(validRepositoryIdentity(generic)).toBe(true);
  const mrLink = { kind: "pull_request" as const, number: "881", canonical_url: "https://git.example.com/team/app/merge_requests/881", title: "Fix parser" };
  const pullsLink = { kind: "pull_request" as const, number: "42", canonical_url: "https://git.example.com/team/app/pulls/42" };
  expect(validTaskRepositoryLink(generic, mrLink)).toBe(true);
  expect(validTaskRepositoryLink(generic, pullsLink)).toBe(true);
  expect(validTaskRepositoryLink(generic, { ...mrLink, canonical_url: "https://git.example.com/team/app/merge_requests/881?tab=diff" })).toBe(false);
  expect(validTaskRepositoryLink(generic, { ...mrLink, canonical_url: "https://git.example.com/team/other/merge_requests/881" })).toBe(false);
  expect(repositoryLinkView(generic, mrLink)).toEqual({ kind: "pull_request", number: "881", url: mrLink.canonical_url, label: "MR !881", title: "Fix parser" });
  expect(repositoryLinkView(generic, pullsLink)).toEqual({ kind: "pull_request", number: "42", url: pullsLink.canonical_url, label: "PR #42" });
  expect(repositoryLinkView(generic, { kind: "pull_request", number: "881" }, [mrLink])).toEqual({ kind: "pull_request", number: "881", url: mrLink.canonical_url, label: "MR !881", title: "Fix parser" });
});

it("reads an extension's saved link by its stored address only, strictly under the repository's", () => {
  expect(validTaskRepositoryLink(acme, acmeLink)).toBe(true);
  expect(repositoryLinkView(acme, acmeLink)).toEqual({ kind: "pull_request", number: "12", url: acmeLink.canonical_url, label: "#12", title: "Fix the build" });
  const credentials = "https://user:pw" + "@code.acme.test/acme-code/acme/reviews/12";
  for (const canonical_url of ["https://code.other.test/acme-code/acme/reviews/12", "http://code.acme.test/acme-code/acme/reviews/12", credentials,
    "https://code.acme.test/acme-code/acme/reviews/12?x=1", "https://code.acme.test/acme-code/acme/reviews/12#c", "https://code.acme.test/acme-code/acme-other/reviews/12",
    "https://code.acme.test/acme-code/acme", "https://code.acme.test/acme-code/acme/", "https://code.acme.test/acme-code/acme/../other/12", "https://code.acme.test/acme-code/acme/a%2Fb"]) {
    expect(validTaskRepositoryLink(acme, { ...acmeLink, canonical_url }), canonical_url).toBe(false);
    expect(repositoryLinkView(acme, { ...acmeLink, canonical_url }), canonical_url).toBeNull();
  }
  for (const number of ["0", "012", "1".repeat(21), "12a"]) expect(validTaskRepositoryLink(acme, { ...acmeLink, number }), number).toBe(false);
  expect(validTaskRepositoryLink(acme, { ...acmeLink, kind: "merge_request" as "pull_request" })).toBe(false);
  // GitHub's layout never applies to an extension's repository, nor an extension's address to GitHub's.
  expect(validTaskRepositoryLink(acme, { ...acmeLink, canonical_url: "https://code.acme.test/acme-code/acme/pull/12" })).toBe(true);
  expect(validTaskRepositoryLink(github, { ...acmeLink, canonical_url: "https://github.com/example/web/reviews/12" })).toBe(false);
});

it("keeps a pasted address under an extension's repository pending, and draws a draft's kind and number from its saved link", () => {
  expect(repositoryLinkView(acme, { url: " https://code.acme.test/acme-code/acme/reviews/13 " }, [acmeLink])).toEqual({ pending: true, url: "https://code.acme.test/acme-code/acme/reviews/13", label: "https://code.acme.test/acme-code/acme/reviews/13" });
  // The address of a link the to-do has is that link (the manager keeps it without asking the source).
  expect(repositoryLinkView(acme, { url: acmeLink.canonical_url }, [acmeLink])).toMatchObject({ kind: "pull_request", number: "12", url: acmeLink.canonical_url });
  for (const url of ["https://code.other.test/acme-code/acme/reviews/13", "http://code.acme.test/acme-code/acme/reviews/13", "https://code.acme.test/acme-code/acme/reviews/13?x=1",
    "https://code.acme.test/acme-code/acme/reviews/13#c", "https://code.acme.test/acme-code/sibling/reviews/13", "https://code.acme.test/acme-code/acme", "https://u" + "@code.acme.test/acme-code/acme/1", "not a url", ""]) {
    expect(repositoryLinkView(acme, { url }, [acmeLink]), url).toBeNull();
  }
  // A draft keeps kind + number only (repositoryDraft); its address and title come from the saved link it names.
  expect(repositoryLinkView(acme, { kind: "pull_request", number: "12" }, [acmeLink])).toEqual({ kind: "pull_request", number: "12", url: acmeLink.canonical_url, label: "#12", title: "Fix the build" });
  expect(repositoryLinkView(acme, { kind: "issue", number: "12" }, [acmeLink])).toBeNull();
  expect(repositoryLinkView(acme, { kind: "pull_request", number: "12" })).toBeNull();
  expect(repositoryDraft(acmeEnvelope({}).repositories)[0].links).toEqual([{ kind: "pull_request", number: "12", title: "Fix the build" }]);
});

it("validates an extension row's saved name, source state and link words on reads", () => {
  expect(validRepositorySet(acmeEnvelope({ provider_state: "missing", link_kinds: [{ kind: "pull_request", label: "MR" }], source_snapshot: { provider_name: "Acme Code" } }), "assistant", "todo")).toBe(true);
  expect(validRepositorySet(acmeEnvelope({ source_snapshot: { provider_name: "x".repeat(80) } }), "assistant", "todo")).toBe(true);
  expect(validRepositorySet(acmeEnvelope({ source_snapshot: { provider_name: "x".repeat(81) } }), "assistant", "todo")).toBe(false);
  expect(validRepositorySet(acmeEnvelope({ provider_state: "starting" as "off" }), "assistant", "todo")).toBe(false);
  for (const link_kinds of [[{ kind: "merge_request", label: "MR" }], [{ kind: "pull_request", label: "" }], [{ kind: "pull_request", label: "x".repeat(25) }], "MR"]) {
    expect(validRepositorySet(acmeEnvelope({ link_kinds: link_kinds as TaskRepository["link_kinds"] }), "assistant", "todo"), JSON.stringify(link_kinds)).toBe(false);
  }
  expect(validRepositorySet(acmeEnvelope({ links: [{ ...acmeLink, canonical_url: "https://code.acme.test/acme-code/other/reviews/12" }] }), "assistant", "todo")).toBe(false);
  // A row cloned from the address its source answered says so; only an extension's row can.
  expect(validRepositorySet(acmeEnvelope({ source_snapshot: { transport_origin: "provider", clone_url: "ssh://git@code.acme.test/acme-code/acme.git" } }), "assistant", "todo")).toBe(true);
  expect(validRepositorySet(acmeEnvelope({ source_snapshot: { transport_origin: "elsewhere" as "provider" } }), "assistant", "todo")).toBe(false);
});

it("finds a saved repository's source under its own id, else through its extension's rename by contribution and host", () => {
  const renamed = { id: "ext:acme-code-new/acme", name: "Acme Code", builtin: false, hosts: ["code.acme.test"], state: "available" as const };
  const builtin = { id: "gitlab", name: "GitLab", builtin: true, hosts: ["gitlab.com"], state: "available" as const };
  expect(repositorySource(acme, [builtin, { ...renamed, id: acme.provider }])?.id).toBe(acme.provider);
  expect(repositorySource(acme, [builtin, renamed])).toBe(renamed);
  // Another contribution, another host or no list at all is not it.
  expect(repositorySource(acme, [{ ...renamed, id: "ext:acme-code-new/other" }])).toBeUndefined();
  expect(repositorySource(acme, [{ ...renamed, hosts: ["code.other.test"] }])).toBeUndefined();
  expect(repositorySource(acme, undefined)).toBeUndefined();
  expect(repositorySource({ provider: "gitlab", instance_url: "https://gitlab.com" }, [builtin])).toBe(builtin);
  expect(repositorySource({ provider: "github", instance_url: "https://github.com" }, [builtin])).toBeUndefined();
});

it("names a source by its live name, else its saved name, never by its raw id", () => {
  const live = [{ id: acme.provider, name: "Acme Code", builtin: false, hosts: ["code.acme.test"], state: "available" as const }];
  expect(repositoryProviderName(acme.provider, live, "Old name")).toBe("Acme Code");
  expect(repositoryProviderName(acme.provider, [], "Old name")).toBe("Old name");
  expect(repositoryProviderName(acme.provider)).toBeUndefined();
  expect(repositoryProviderName("github")).toBe("GitHub");
  expect(repositoryLinkKindLabel("pull_request", [{ kind: "pull_request", label: "MR" }])).toBe("MR");
  expect(repositoryLinkKindLabel("issue", [{ kind: "pull_request", label: "MR" }])).toBeUndefined();
});

it("recognizes node adapter providers and validates their metadata, identities, links and sets", async () => {
  for (const id of ["node:acme-code", "node:a", "node:code_1", `node:${"a".repeat(32)}`]) {
    expect(isNodeAdapterProvider(id), id).toBe(true);
    expect(isCustomProvider(id), id).toBe(true);
    expect(isExtensionProvider(id), id).toBe(false);
  }
  for (const id of ["node:", "node:Acme", "node:-acme", "node:_acme", "node:acme/code", `node:${"a".repeat(33)}`, "github", "ext:acme-code/acme"]) {
    expect(isNodeAdapterProvider(id), id).toBe(false);
  }
  expect(isCustomProvider("ext:acme-code/acme")).toBe(true);
  expect(isCustomProvider("github")).toBe(false);

  const nodeProvider: RepositoryProvider = {
    id: "node:acme-code",
    name: "Acme Code",
    builtin: false,
    hosts: ["code.example.com"],
    state: "available",
    source_kind: "node_adapter",
    machines: ["workstation-a", "workstation-b"],
    link_kinds: [{ kind: "pull_request", label: "MR" }, { kind: "issue", label: "Issue" }],
  };
  const nodeIdentity = {
    provider: "node:acme-code",
    instance_url: "https://code.example.com",
    path: "team/app",
    canonical_url: "https://code.example.com/team/app",
  };
  const nodeLink = {
    kind: "pull_request" as const,
    number: "42",
    canonical_url: "https://code.example.com/team/app/merge_requests/42",
    title: "Fix worker timeout",
  };
  const nodeBinding: RepositoryBinding = {
    ...nodeIdentity,
    id: "repo_node_acme",
    name: "Team App",
    provider_name: "Acme Code",
    verification_status: "verified",
    verified_at: "2026-12-04T08:00:00Z",
  };

  expect(validRepositoryIdentity(nodeIdentity)).toBe(true);
  expect(validRepositoryIdentity({ ...nodeIdentity, instance_url: "http://code.example.com", canonical_url: "http://code.example.com/team/app" })).toBe(false);
  expect(validRepositoryBinding(nodeBinding)).toBe(true);
  expect(validTaskRepositoryLink(nodeIdentity, nodeLink)).toBe(true);
  expect(repositoryLinkView(nodeIdentity, nodeLink)).toEqual({
    kind: "pull_request", number: "42", url: nodeLink.canonical_url, label: "#42", title: "Fix worker timeout",
  });
  expect(repositoryLinkView(nodeIdentity, { url: `${nodeIdentity.canonical_url}/merge_requests/99` }, [nodeLink])).toEqual({
    pending: true, url: `${nodeIdentity.canonical_url}/merge_requests/99`, label: `${nodeIdentity.canonical_url}/merge_requests/99`,
  });
  expect(repositoryLinkView(nodeIdentity, { kind: "pull_request", number: "42" }, [nodeLink])).toEqual({
    kind: "pull_request", number: "42", url: nodeLink.canonical_url, label: "#42", title: "Fix worker timeout",
  });

  const nodeSet: TaskRepositorySet = {
    schema_version: 1,
    manager: "assistant",
    todo_id: "todo",
    revision: 1,
    repositories: [{
      repo_id: "repo_node_acme",
      requested_ref: { kind: "default" },
      source_snapshot: {
        identity: nodeIdentity,
        clone_url: "ssh://git@code.example.com/team/app.git",
        transport_origin: "provider",
        catalog_revision: 2,
        provider_name: "Acme Code",
      },
      links: [nodeLink],
      provider_state: "available",
      link_kinds: [{ kind: "pull_request", label: "Review" }],
    }],
  };
  expect(validRepositorySet(nodeSet, "assistant", "todo")).toBe(true);
  expect(repositorySource(nodeIdentity, [nodeProvider])).toBe(nodeProvider);
  expect(repositorySource(nodeIdentity, [])).toBeUndefined();
  expect(repositoryProviderName(nodeIdentity.provider, [nodeProvider], "Old Name")).toBe("Acme Code");
  expect(repositoryProviderName(nodeIdentity.provider, [], "Old Name")).toBe("Old Name");
  expect(repositoryProviderName(nodeIdentity.provider)).toBeUndefined();
  expect(repositoryLinkKindLabel("pull_request", nodeSet.repositories[0].link_kinds)).toBe("Review");

  const identities = new Map([["repo_node_acme", nodeIdentity]]);
  const draftRows = repositoryDraft(nodeSet.repositories);
  expect(validRepositoryDraft(draftRows, identities, nodeSet.repositories)).toBe(true);
  draftRows[0].links!.push({ url: nodeLink.canonical_url });
  expect(repositoryDuplicateLink(draftRows, identities, nodeSet.repositories)).toBe(true);
  expect(validRepositoryDraft(draftRows, identities, nodeSet.repositories)).toBe(false);

  const response = (body: unknown) => new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } });
  const builtin = { id: "github", name: "GitHub", builtin: true, hosts: ["github.com"], state: "available", source_kind: "builtin" };
  const extProvider = { id: "ext:acme-code/acme", name: "Acme Ext", builtin: false, hosts: ["ext.example.com"], state: "available", source_kind: "extension" };
  const fetchMock = vi.fn()
    .mockResolvedValueOnce(response({ manager: "assistant", providers: [builtin, nodeProvider, extProvider] }))
    .mockResolvedValueOnce(response({ manager: "assistant", providers: [builtin, { ...nodeProvider, source_kind: "unknown" }] }))
    .mockResolvedValueOnce(response({ manager: "assistant", providers: [builtin, { ...nodeProvider, machines: ["workstation-a", ""] }] }));
  vi.stubGlobal("fetch", fetchMock);
  try {
    const context = repositoryRequestContext("assistant", credentialOwner(), () => true);
    await expect(loadRepositoryProviders(context)).resolves.toEqual([builtin, nodeProvider, extProvider]);
    await expect(loadRepositoryProviders(context)).rejects.toThrow("Invalid repository providers response");
    await expect(loadRepositoryProviders(context)).rejects.toThrow("Invalid repository providers response");
  } finally {
    vi.unstubAllGlobals();
  }
});

it("preserves link roles through draft round-trips", () => {
  const row = {
    repo_id: "web",
    requested_ref: { kind: "default" as const },
    links: [
      { kind: "pull_request" as const, number: "7", canonical_url: "https://github.com/example/web/pull/7", role: "delivery" as const },
      { kind: "issue" as const, number: "8", canonical_url: "https://github.com/example/web/issues/8", role: "reference" as const },
    ],
  } as TaskRepository;
  const draft = repositoryDraft([row]);
  expect(draft[0].links).toEqual([
    { kind: "pull_request", number: "7", role: "delivery" },
    { kind: "issue", number: "8", role: "reference" },
  ]);
  expect(cleanRepositoryDraft(draft)[0].links).toEqual([
    { kind: "pull_request", number: "7", role: "delivery" },
    { kind: "issue", number: "8", role: "reference" },
  ]);
});
