/** @jsxImportSource @webspatial/react-sdk */
// Lazy-loaded PICO OS 6 WebSpatial 2.0 interactive cockpit demo (`?spatial=1&demo=1`).
// Never loaded in ordinary 2D browsers; implements calm visionOS -> PICO OS 6 ergonomics:
// collapsed leading vertical rail (Inbox / Agents / Fleet / Approvals), single compact bottom pill ornament,
// Cloud Crystal translucent glass, >=60px hit targets, >=16px spacing, >=24px Approve/Deny separation,
// max 1 primary filled CTA per panel, concentric radii, >=17px Medium+ body, zero autoFocus, zero hover spam.
import { useState } from "react";
import { t } from "../i18n";
import { openSpatialScene } from "../lib/spatial";
import { Icon } from "../ui/icons";

type RailTab = "inbox" | "agents" | "fleet" | "approvals";

interface DemoMessage {
  id: string;
  from: "assistant" | "user";
  text: string;
  status?: "processing" | "delivered";
}

interface DemoAgent {
  id: string;
  machineId: string;
  machineName: string;
  title: string;
  runtime: string;
  folder: string;
  state: "needs_you" | "working" | "done";
  summary: string;
  terminalLines: string[];
}

interface DemoApproval {
  id: string;
  kind: "permission" | "plan";
  sessionTitle: string;
  machineName: string;
  summary: string;
  detail: string;
}

interface DemoMachine {
  id: string;
  name: string;
  detail: string;
  online: boolean;
}

const INITIAL_AGENTS: DemoAgent[] = [
  {
    id: "sess-spatial-ui",
    machineId: "studio-workstation",
    machineName: "Studio Workstation",
    title: "Spatial Compose APK",
    runtime: "Claude Code",
    folder: "android/spacepro",
    state: "needs_you",
    summary: "Ready to run release packaging and verify 16 KB ELF page alignment.",
    terminalLines: [
      "$ ./gradlew :spacepro:testDebugUnitTest :spacepro:lintDebug",
      "> Task :spacepro:testDebugUnitTest PASSED (8 tests)",
      "> Task :spacepro:lintDebug PASSED (0 errors)",
      "agent> Waiting for permission approval in Spatial Cockpit...",
    ],
  },
  {
    id: "sess-webspatial-sdk",
    machineId: "laptop-dev",
    machineName: "Mobile Workstation",
    title: "WebSpatial 2.0 Ergonomics",
    runtime: "Codex",
    folder: "web/src/views",
    state: "working",
    summary: "Running bundle budget verification and light/dark glass checks.",
    terminalLines: [
      "$ npm run typecheck && npm run build",
      "vite v7.3.8 building for production...",
      "startup-preload: 2D first-screen impact 0 B",
      "$ _",
    ],
  },
  {
    id: "sess-docs-audit",
    machineId: "studio-workstation",
    machineName: "Studio Workstation",
    title: "Documentation & i18n Audit",
    runtime: "Claude Code",
    folder: "docs/android",
    state: "done",
    summary: "Verified English, Simplified Chinese, and Japanese catalogs.",
    terminalLines: [
      "$ python3 scripts/test/test_doc_paths.py",
      "Ran 21 tests in 2.1s — OK",
      "$ python3 scripts/app/android_i18n_check.py",
      "android i18n: 0 problem(s)",
    ],
  },
];

const INITIAL_FLEET: DemoMachine[] = [
  { id: "studio-workstation", name: "Studio Workstation", detail: "macOS · 2 active agents · Low latency", online: true },
  { id: "laptop-dev", name: "Mobile Workstation", detail: "macOS · 1 active agent · Connected", online: true },
];

const INITIAL_APPROVALS: DemoApproval[] = [
  {
    id: "appr-perm-1",
    kind: "permission",
    sessionTitle: "Spatial Compose APK",
    machineName: "Studio Workstation",
    summary: "Run release APK build and 16 KB alignment check",
    detail: "./gradlew :spacepro:assembleRelease && zipalign -c -P 16 4 spacepro-release-unsigned.apk",
  },
  {
    id: "appr-plan-2",
    kind: "plan",
    sessionTitle: "WebSpatial 2.0 Ergonomics",
    machineName: "Mobile Workstation",
    summary: "Apply Cloud Crystal single-layer glass and 24 px Approve/Deny separation",
    detail: "1. Scope spatial styles strictly under html.is-spatial. 2. Guard autoFocus in headset mode. 3. Verify 2D bundle budget.",
  },
];

function readDemoPopout(): { kind: "agent" | "screen"; id: string } | null {
  if (typeof window === "undefined") return null;
  try {
    const params = new URLSearchParams(window.location.search);
    const kind = params.get("popout");
    if (kind === "agent") {
      return { kind: "agent", id: params.get("agentId") ?? INITIAL_AGENTS[0].id };
    }
    if (kind === "screen") {
      return { kind: "screen", id: params.get("machineId") ?? INITIAL_FLEET[0].id };
    }
  } catch {
    // Ignore malformed query strings.
  }
  return null;
}

function buildDemoPopoutUrl(kind: "agent" | "screen", id: string): string {
  const base = typeof window !== "undefined" ? `${window.location.origin}${window.location.pathname}` : "/";
  const key = kind === "agent" ? "agentId" : "machineId";
  return `${base}?spatial=1&demo=1&popout=${kind}&${key}=${encodeURIComponent(id)}`;
}

export function SpatialCockpitDemo({ onExit }: { onExit: () => void }) {
  const [popout, setPopout] = useState<{ kind: "agent" | "screen"; id: string } | null>(() => readDemoPopout());
  const [screenViewOnly, setScreenViewOnly] = useState(true);
  const [tab, setTab] = useState<RailTab>("inbox");
  const [dark, setDark] = useState<boolean>(() =>
    typeof document !== "undefined" ? document.documentElement.classList.contains("dark") : true,
  );
  const [toolsExpanded, setToolsExpanded] = useState(false);
  const [draft, setDraft] = useState("");
  const [messages, setMessages] = useState<DemoMessage[]>(() => [
    { id: "msg-welcome", from: "assistant", text: t("spatial.inbox_greeting") },
  ]);
  const [approvals, setApprovals] = useState<DemoApproval[]>(INITIAL_APPROVALS);
  const [reviewedPlans, setReviewedPlans] = useState<Record<string, boolean>>({});
  const [lastResolved, setLastResolved] = useState<DemoApproval | null>(null);
  const [inspectedAgentId, setInspectedAgentId] = useState<string | null>(null);
  const [voiceOpen, setVoiceOpen] = useState(false);
  const [toastMsg, setToastMsg] = useState<string | null>(null);

  const inspectedAgent = INITIAL_AGENTS.find((a) => a.id === inspectedAgentId) ?? null;

  const toggleTheme = () => {
    const next = !dark;
    setDark(next);
    document.documentElement.classList.toggle("dark", next);
  };

  const showToast = (msg: string, undoItem: DemoApproval | null = null) => {
    setToastMsg(msg);
    setLastResolved(undoItem);
  };

  const sendPrompt = (text: string) => {
    const clean = text.trim();
    if (!clean) return;
    const id = `user-${Date.now()}`;
    setDraft("");
    setMessages((prev) => [
      ...prev,
      { id, from: "user", text: clean, status: "processing" },
      {
        id: `reply-${Date.now()}`,
        from: "assistant",
        text: t("spatial.inbox_demo_reply", { count: approvals.length }),
        status: "delivered",
      },
    ]);
  };

  const resolveApproval = (item: DemoApproval, approved: boolean) => {
    setApprovals((prev) => prev.filter((a) => a.id !== item.id));
    showToast(
      t(approved ? "spatial.approvals_resolved_allow" : "spatial.approvals_resolved_deny", { title: item.sessionTitle }),
      item,
    );
  };

  const sendQuickChip = (item: DemoApproval, phrase: string) => {
    setApprovals((prev) => prev.filter((a) => a.id !== item.id));
    showToast(t("spatial.approvals_chip_sent", { phrase }), item);
  };

  const undoResolution = () => {
    if (!lastResolved) return;
    setApprovals((prev) => (prev.some((a) => a.id === lastResolved.id) ? prev : [lastResolved, ...prev]));
    setLastResolved(null);
    setToastMsg(null);
  };

  const popOutAgent = (agent: DemoAgent) => {
    const demoUrl = buildDemoPopoutUrl("agent", agent.id);
    setInspectedAgentId(agent.id);
    void openSpatialScene(`persona-demo-agent-${agent.id}`, demoUrl, {
      width: 960,
      height: 680,
      type: "window",
      worldScaling: "dynamic",
      worldAlignment: "gravityAligned",
    });
    showToast(t("spatial.agents_popout_toast", { title: agent.title }));
  };

  const openRemoteScreen = (machine: DemoMachine) => {
    const demoUrl = buildDemoPopoutUrl("screen", machine.id);
    void openSpatialScene(`persona-demo-screen-${machine.id}`, demoUrl, {
      width: 1200,
      height: 720,
      type: "window",
      worldScaling: "dynamic",
      worldAlignment: "gravityAligned",
    });
    showToast(t("spatial.fleet_screen_toast", { name: machine.name }));
  };

  if (popout?.kind === "agent") {
    const agent = INITIAL_AGENTS.find((a) => a.id === popout.id) ?? INITIAL_AGENTS[0];
    return (
      <div className="sp-stage" data-spatial-demo="true" data-spatial-popout="agent">
        <div className="sp-shell-row">
          <section className="sp-window" data-spatial-window enable-xr>
            <header className="sp-header">
              <div className="sp-header-title-group">
                <h1 className="sp-title">{agent.title}</h1>
                <span className="sp-badge">{agent.machineName}</span>
              </div>
              <div className="sp-header-actions">
                <button type="button" className="sp-btn" onClick={() => setPopout(null)}>
                  {t("spatial.agents_close_panel")}
                </button>
              </div>
            </header>
            <div className="sp-body">
              <div className="sp-card-meta">
                {t("spatial.agents_terminal_title")} · {agent.folder}
              </div>
              <pre className="sp-terminal">{agent.terminalLines.join("\n")}</pre>
            </div>
          </section>
        </div>
      </div>
    );
  }

  if (popout?.kind === "screen") {
    const machine = INITIAL_FLEET.find((m) => m.id === popout.id) ?? INITIAL_FLEET[0];
    return (
      <div className="sp-stage" data-spatial-demo="true" data-spatial-popout="screen">
        <div className="sp-shell-row">
          <section className="sp-window" data-spatial-window enable-xr>
            <header className="sp-header">
              <div className="sp-header-title-group">
                <h1 className="sp-title">{machine.name}</h1>
                <span className="sp-badge">{machine.detail}</span>
              </div>
              <div className="sp-header-actions">
                <button
                  type="button"
                  className={screenViewOnly ? "sp-btn" : "sp-btn sp-btn-primary"}
                  onClick={() => setScreenViewOnly((v) => !v)}
                >
                  {t(screenViewOnly ? "spatial.fleet_view_screen" : "spatial.status_demo")}
                </button>
                <button type="button" className="sp-btn" onClick={() => setPopout(null)}>
                  {t("spatial.agents_close_panel")}
                </button>
              </div>
            </header>
            <div className="sp-body">
              <pre className="sp-terminal">
                {`RFB 003.008 · ${machine.name}\nMode: ${screenViewOnly ? "View only" : "Interactive control"}\nOffline spatial display preview — pair a live hub to stream macOS Screen Sharing.`}
              </pre>
            </div>
          </section>
        </div>
      </div>
    );
  }

  const headerTitle =
    tab === "inbox"
      ? t("spatial.inbox_title")
      : tab === "agents"
        ? t("spatial.agents_title")
        : tab === "fleet"
          ? t("spatial.fleet_title")
          : t("spatial.approvals_title");

  return (
    <div className="sp-stage" data-spatial-demo="true">
      {toastMsg && (
        <div className="sp-toast" role="status" data-spatial-toast>
          <span>{toastMsg}</span>
          {lastResolved && (
            <button type="button" className="sp-btn" onClick={undoResolution}>
              {t("spatial.approvals_undo")}
            </button>
          )}
        </div>
      )}

      <div className="sp-shell-row">
        {/* Collapsed leading vertical rail: Inbox / Agents / Fleet / Approvals */}
        <nav className="sp-rail" aria-label="Spatial destinations" data-spatial-rail enable-xr>
          {(
            [
              ["inbox", "home", t("spatial.rail_inbox"), 0],
              ["agents", "terminal", t("spatial.rail_agents"), 0],
              ["fleet", "monitor", t("spatial.rail_fleet"), 0],
              ["approvals", "bell", t("spatial.rail_approvals"), approvals.length],
            ] as const
          ).map(([id, iconName, label, badge]) => (
            <button
              key={id}
              type="button"
              className="sp-rail-btn"
              data-rail-dest={id}
              aria-current={tab === id ? "page" : undefined}
              aria-label={label}
              onClick={() => setTab(id)}
            >
              <Icon name={iconName} size={22} stroke={1.85} />
              <span className="sp-rail-label">{label}</span>
              {badge > 0 && <span className="sp-rail-badge">{badge}</span>}
            </button>
          ))}
        </nav>

        {/* Primary single-layer Cloud Crystal window (single header — zero dual title bars CE-004/CE-012) */}
        <section className="sp-window" data-spatial-window enable-xr>
          <header className="sp-header">
            <div className="sp-header-title-group">
              <h1 className="sp-header-title">{headerTitle}</h1>
              <span className="sp-status-tag">{t("spatial.status_demo")}</span>
            </div>
            <div className="sp-header-actions">
              <button type="button" className="sp-btn" data-spatial-theme-toggle onClick={toggleTheme}>
                {t(dark ? "spatial.toggle_theme_light" : "spatial.toggle_theme_dark")}
              </button>
              <button type="button" className="sp-btn" data-spatial-exit-demo onClick={onExit}>
                {t("spatial.exit_demo")}
              </button>
            </div>
          </header>

          <div className="sp-body">
            {tab === "inbox" && (
              <>
                {messages.map((m) => (
                  <article key={m.id} className="sp-card" data-spatial-message={m.from}>
                    <div className="sp-card-meta">
                      {m.from === "assistant" ? t("spatial.inbox_title") : t("spatial.rail_inbox")}
                      {m.status === "processing" && ` · ${t("spatial.inbox_processing")}`}
                      {m.status === "delivered" && ` · ${t("spatial.inbox_delivered")}`}
                    </div>
                    <div>{m.text}</div>
                  </article>
                ))}

                {/* Super Rule 2: collapsed tool execution by default, manually inspectable on 1 tap */}
                <div className="sp-card">
                  <button
                    type="button"
                    className="sp-btn"
                    data-spatial-tools-toggle
                    aria-expanded={toolsExpanded}
                    onClick={() => setToolsExpanded((v) => !v)}
                  >
                    {t(toolsExpanded ? "spatial.inbox_tools_expanded" : "spatial.inbox_tools_collapsed")}
                  </button>
                  {toolsExpanded && (
                    <div className="sp-card-meta" data-spatial-tools-steps>
                      <div>1. {t("spatial.inbox_tool_step_1")}</div>
                      <div>2. {t("spatial.inbox_tool_step_2")}</div>
                      <div>3. {t("spatial.inbox_tool_step_3")}</div>
                    </div>
                  )}
                </div>

                {/* 1-tap voice / quick-reply chips (zero forced keyboard ambush) */}
                <div className="sp-chip-row" data-spatial-quick-chips>
                  {[
                    t("spatial.inbox_chip_status"),
                    t("spatial.inbox_chip_summary"),
                    t("spatial.inbox_chip_tests"),
                  ].map((chip) => (
                    <button key={chip} type="button" className="sp-btn" onClick={() => sendPrompt(chip)}>
                      {chip}
                    </button>
                  ))}
                </div>

                <form
                  className="sp-composer-row"
                  onSubmit={(e) => {
                    e.preventDefault();
                    sendPrompt(draft);
                  }}
                >
                  <input
                    type="text"
                    className="sp-input"
                    value={draft}
                    onChange={(e) => setDraft(e.target.value)}
                    placeholder={t("spatial.inbox_prompt_placeholder")}
                    aria-label={t("spatial.inbox_prompt_placeholder")}
                  />
                  {/* Single primary filled CTA for the Inbox panel (CE-010/CE-014) */}
                  <button type="submit" className="sp-btn sp-btn-primary" disabled={!draft.trim()}>
                    {t("spatial.inbox_send")}
                  </button>
                </form>
              </>
            )}

            {tab === "agents" &&
              INITIAL_AGENTS.map((agent, index) => (
                <article key={agent.id} className="sp-card" data-spatial-agent={agent.id}>
                  <div className="sp-header-title-group">
                    <h2 className="sp-card-title">{agent.title}</h2>
                    <span className="sp-status-tag">
                      {t(
                        agent.state === "needs_you"
                          ? "spatial.agents_state_needs_you"
                          : agent.state === "working"
                            ? "spatial.agents_state_working"
                            : "spatial.agents_state_done",
                      )}
                    </span>
                  </div>
                  <div className="sp-card-meta">
                    {agent.machineName} · {agent.runtime} · {agent.folder}
                  </div>
                  <div>{agent.summary}</div>
                  <div className="sp-chip-row">
                    {/* Max 1 primary filled CTA per panel: top waiting agent only */}
                    <button
                      type="button"
                      className={index === 0 ? "sp-btn sp-btn-primary" : "sp-btn"}
                      data-spatial-inspect={agent.id}
                      onClick={() => setInspectedAgentId(agent.id)}
                    >
                      {t("spatial.agents_inspect")}
                    </button>
                    <button
                      type="button"
                      className="sp-btn"
                      data-spatial-popout={agent.id}
                      onClick={() => popOutAgent(agent)}
                    >
                      <Icon name="external" size={18} stroke={1.9} />
                      {t("spatial.agents_popout")}
                    </button>
                  </div>
                </article>
              ))}

            {tab === "fleet" &&
              INITIAL_FLEET.map((machine, index) => (
                <article key={machine.id} className="sp-card" data-spatial-machine={machine.id}>
                  <div className="sp-header-title-group">
                    <h2 className="sp-card-title">{machine.name}</h2>
                    <span className="sp-status-tag">{t("spatial.fleet_online")}</span>
                  </div>
                  <div className="sp-card-meta">{machine.detail}</div>
                  <div className="sp-chip-row">
                    <button
                      type="button"
                      className={index === 0 ? "sp-btn sp-btn-primary" : "sp-btn"}
                      data-spatial-screen={machine.id}
                      onClick={() => openRemoteScreen(machine)}
                    >
                      <Icon name="monitor" size={18} stroke={1.9} />
                      {t("spatial.fleet_view_screen")}
                    </button>
                  </div>
                </article>
              ))}

            {tab === "approvals" && (
              <>
                {approvals.length === 0 ? (
                  <div className="sp-card" data-spatial-approvals-empty>
                    {t("spatial.approvals_empty")}
                  </div>
                ) : (
                  approvals.map((item, idx) => {
                    const isPlan = item.kind === "plan";
                    const reviewed = Boolean(reviewedPlans[item.id]);
                    return (
                      <article key={item.id} className="sp-card" data-spatial-approval-card={item.id}>
                        <div className="sp-header-title-group">
                          <span className="sp-status-tag">
                            {t(isPlan ? "spatial.approvals_kind_plan" : "spatial.approvals_kind_permission")}
                          </span>
                          <span className="sp-card-meta">
                            {item.sessionTitle} · {item.machineName}
                          </span>
                        </div>
                        <h2 className="sp-card-title">{item.summary}</h2>
                        <div className="sp-terminal">{item.detail}</div>

                        {/* Voice / 1-tap approval chips */}
                        <div className="sp-chip-row">
                          {[
                            t("spatial.approvals_chip_allow_once"),
                            t("spatial.approvals_chip_diff"),
                            t("spatial.approvals_chip_tests"),
                          ].map((phrase) => (
                            <button
                              key={phrase}
                              type="button"
                              className="sp-btn"
                              onClick={() => sendQuickChip(item, phrase)}
                            >
                              {phrase}
                            </button>
                          ))}
                        </div>

                        {/* Destructive Deny separated by >=24px from primary Approve CTA */}
                        <div className="sp-approval-actions" data-spatial-approval-actions={item.id}>
                          <button
                            type="button"
                            className="sp-btn sp-btn-danger"
                            data-spatial-deny={item.id}
                            onClick={() => resolveApproval(item, false)}
                          >
                            {t("spatial.approvals_deny")}
                          </button>

                          <div className="sp-approval-group">
                            {isPlan && (
                              <button
                                type="button"
                                className="sp-btn"
                                data-spatial-review-plan={item.id}
                                onClick={() => setReviewedPlans((prev) => ({ ...prev, [item.id]: true }))}
                              >
                                {t(reviewed ? "spatial.approvals_plan_reviewed" : "spatial.approvals_mark_plan_read")}
                              </button>
                            )}
                            <button
                              type="button"
                              className={idx === 0 ? "sp-btn sp-btn-primary" : "sp-btn sp-btn-amber"}
                              data-spatial-approve={item.id}
                              disabled={isPlan && !reviewed}
                              onClick={() => resolveApproval(item, true)}
                            >
                              {t(isPlan ? "spatial.approvals_approve" : "spatial.approvals_allow")}
                            </button>
                          </div>
                        </div>
                      </article>
                    );
                  })
                )}
              </>
            )}
          </div>
        </section>

        {/* Companion detached spatial subwindow (side-by-side multi-window + CE-011 close lifecycle) */}
        {inspectedAgent && (
          <aside className="sp-subwindow" data-spatial-subwindow enable-xr aria-label={inspectedAgent.title}>
            <div className="sp-header">
              <div className="sp-header-title-group">
                <h2 className="sp-card-title">{inspectedAgent.title}</h2>
              </div>
              <button
                type="button"
                className="sp-btn"
                data-spatial-subwindow-close
                aria-label={t("spatial.agents_close_panel")}
                onClick={() => setInspectedAgentId(null)}
              >
                <Icon name="x" size={18} stroke={2} />
              </button>
            </div>
            <div className="sp-body">
              <div className="sp-card-meta">
                {t("spatial.agents_terminal_title")} · {inspectedAgent.machineName}
              </div>
              <pre className="sp-terminal">{inspectedAgent.terminalLines.join("\n")}</pre>
              <button
                type="button"
                className="sp-btn sp-btn-primary"
                onClick={() => popOutAgent(inspectedAgent)}
              >
                <Icon name="external" size={18} stroke={1.9} />
                {t("spatial.agents_popout")}
              </button>
            </div>
          </aside>
        )}
      </div>

      {/* Single compact bottom pill ornament (--xr-back: 36) */}
      <div className="sp-bottom-ornament" data-spatial-ornament enable-xr>
        <button
          type="button"
          className="sp-pill-btn"
          data-active={approvals.length > 0 ? "true" : undefined}
          data-caught-up={approvals.length === 0 ? "true" : undefined}
          data-ornament-needs-you
          onClick={() => setTab("approvals")}
        >
          <Icon name="bell" size={18} stroke={1.9} />
          {approvals.length > 0
            ? t("spatial.ornament_needs_you", { count: approvals.length })
            : t("spatial.ornament_caught_up")}
        </button>

        <button
          type="button"
          className="sp-pill-btn"
          data-active={voiceOpen ? "true" : undefined}
          data-ornament-voice
          onClick={() => {
            setVoiceOpen((v) => !v);
            setTab("inbox");
          }}
        >
          <Icon name="mic" size={18} stroke={1.9} />
          {t(voiceOpen ? "spatial.ornament_voice_listening" : "spatial.ornament_voice")}
        </button>

        <button
          type="button"
          className="sp-pill-btn"
          data-ornament-popout
          onClick={() => popOutAgent(INITIAL_AGENTS[0])}
        >
          <Icon name="external" size={18} stroke={1.9} />
          {t("spatial.ornament_multiwindow")}
        </button>
      </div>
    </div>
  );
}
