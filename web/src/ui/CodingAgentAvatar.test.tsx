import { beforeAll, afterEach, describe, expect, it } from "vitest";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { renderToStaticMarkup } from "react-dom/server";
import { setAgentEngineBadgeShown, setAgentIconBackdrop } from "../lib/agent-avatar-style";
import {
  codingAgentAvatarLabel,
  KNOWN_HOSTING_ENGINES,
  resolveCodingAgentAvatar,
  resolveHostingEngine,
  resolveModelVendorMark,
  type CodingAgentAvatarSession,
} from "../lib/coding-agent-avatar";
import { avatarParts, CodingAgentAvatar } from "./CodingAgentAvatar";
import { HostingEngineBadge } from "./coding-agent-avatar-parts";
import { AgentDeviceMark } from "../views/shell/chat/ChatView";
import type { Session } from "../lib/types";

// the tables an avatar draws its mark and badge with come in a chunk of their own (#18057): in before these render
beforeAll(() => avatarParts.load());
afterEach(() => {
  setAgentIconBackdrop("none");
  setAgentEngineBadgeShown(true);
});

describe("coding-agent-avatar resolvers", () => {
  it("maps model identifiers (including vendor-prefixed gateway IDs) to bundled vendor marks", () => {
    expect(resolveModelVendorMark("claude-opus-5-5")).toEqual({ id: "claude", label: "Claude" });
    expect(resolveModelVendorMark("anthropic/claude-sonnet-4-6[1m]")).toEqual({ id: "claude", label: "Claude" });
    expect(resolveModelVendorMark("gpt-5.4")).toEqual({ id: "codex", label: "OpenAI" });
    expect(resolveModelVendorMark("o3-mini")).toEqual({ id: "codex", label: "OpenAI" });
    expect(resolveModelVendorMark("openai/codex-mini")).toEqual({ id: "codex", label: "OpenAI" });
    expect(resolveModelVendorMark("gemini-2.5-pro")).toEqual({ id: "gemini", label: "Gemini" });
    expect(resolveModelVendorMark("google-antigravity/gemini-4-argon:high")).toEqual({ id: "gemini", label: "Gemini" });
    expect(resolveModelVendorMark("deepseek-r1")).toEqual({ id: "dsh", label: "DeepSeek" });
    expect(resolveModelVendorMark("moonshot/kimi-k2")).toEqual({ id: "kimi", label: "Kimi" });
    expect(resolveModelVendorMark("xai/grok-3")).toEqual({ id: "grok", label: "Grok" });
    expect(resolveModelVendorMark("glm-4.7")).toBeUndefined();
    expect(resolveModelVendorMark("")).toBeUndefined();
  });

  it("keeps known coding agents fixed across model switches and falls back to model vendor only when agent is unknown", () => {
    expect(resolveCodingAgentAvatar({ agent: "claude", model: "claude-opus-5-5" }).mark).toBe("claude");
    expect(resolveCodingAgentAvatar({ agent: "codex", model: "gpt-5.4" }).mark).toBe("codex");
    expect(resolveCodingAgentAvatar({ agent: "agy", model: "gemini-3-pro" }).mark).toBe("agy");
    expect(resolveCodingAgentAvatar({ agent: "gemini", model: "gemini-2.5-pro" }).mark).toBe("gemini");
    expect(resolveCodingAgentAvatar({ agent: "cursor", model: "claude-sonnet-4-6" }).mark).toBe("cursor");
    expect(resolveCodingAgentAvatar({ agent: "pi", model: "gpt-5" }).mark).toBe("pi");
    expect(resolveCodingAgentAvatar({ agent: "traex", model: "claude-sonnet-4-6" }).mark).toBe("trae");
    expect(resolveCodingAgentAvatar({ agent: "opencode" }).mark).toBe("opencode");
    expect(resolveCodingAgentAvatar({ agent: "paseo", launcher: "cursor", agent_label: "Cursor" }).mark).toBe("cursor");
    expect(resolveCodingAgentAvatar({ agent: "paseo", launcher: "traecli", agent_label: "TRAE CLI" }).mark).toBe("trae");

    // Switching models inside Claude Code or Codex never swaps the Agent's own icon or name (Principle 5).
    const proxiedClaude = resolveCodingAgentAvatar({ agent: "claude", model: "deepseek-r1" });
    expect(proxiedClaude.mark).toBe("claude");
    expect(proxiedClaude.label).toBe("Claude Code");

    const proxiedCodex = resolveCodingAgentAvatar({ agent: "codex", model: "deepseek-r1" });
    expect(proxiedCodex.mark).toBe("codex");
    expect(proxiedCodex.label).toBe("Codex");

    const antigravityDesktop = resolveCodingAgentAvatar({
      agent: "antigravity-desktop",
      agent_label: "Antigravity Desktop",
      model: "gemini-4-neon-xhigh",
    });
    expect(antigravityDesktop.mark).toBe("agy");
    expect(antigravityDesktop.label).toBe("Antigravity Desktop");

    // Unmarked custom harness running a recognized model uses the model vendor's mark.
    const customWithModel = resolveCodingAgentAvatar({ agent: "my-cli", agent_label: "My CLI", model: "kimi-k2" });
    expect(customWithModel.mark).toBe("kimi");
    expect(customWithModel.label).toBe("Kimi");
  });

  it("resolves summary rows without launcher using agent, agent_label, model, and host", () => {
    const paseoClaude = resolveCodingAgentAvatar({ agent: "paseo", agent_label: "Claude Code", host: "paseo" });
    expect(paseoClaude.mark).toBe("claude");
    expect(paseoClaude.label).toBe("Claude Code");
    expect(resolveHostingEngine({ agent: "paseo", agent_label: "Claude Code", host: "paseo" })?.id).toBe("paseo");

    const paseoCursor = resolveCodingAgentAvatar({ agent: "paseo", agent_label: "Cursor", host: "paseo" });
    expect(paseoCursor.mark).toBe("cursor");
    expect(paseoCursor.label).toBe("Cursor");

    const paseoModel = resolveCodingAgentAvatar({ agent: "paseo", model: "gpt-5.4", host: "paseo" });
    expect(paseoModel.mark).toBe("codex");
    expect(paseoModel.label).toBe("OpenAI");

    const orcaSummary = { agent: "claude", model: "claude-opus-5-5", host: "orca" };
    expect(resolveCodingAgentAvatar(orcaSummary).mark).toBe("claude");
    expect(resolveHostingEngine(orcaSummary)?.id).toBe("orca");
  });

  it("degrades unknown agents and models gracefully to a single uppercase letter", () => {
    const unknown = resolveCodingAgentAvatar({ agent: "acme-bot", agent_label: "Acme Bot", model: "internal-v2" });
    expect(unknown.mark).toBeNull();
    expect(unknown.letter).toBe("A");
    expect(unknown.label).toBe("Acme Bot");

    const omp = resolveCodingAgentAvatar({ agent: "omp" });
    expect(omp.mark).toBeNull();
    expect(omp.letter).toBe("O");

    const blank = resolveCodingAgentAvatar({ agent: "paseo", launcher: "???" });
    expect(blank.mark).toBeNull();
    expect(blank.letter).toBe("?");

    const barePaseo = resolveCodingAgentAvatar({ agent: "paseo" });
    expect(barePaseo.mark).toBeNull();
    expect(barePaseo.label).toBe("Agent");
    expect(barePaseo.letter).toBe("A");
  });

  it("resolves hosting engines from host, space_kind, pane_id, and runtime source_instance_id", () => {
    for (const id of KNOWN_HOSTING_ENGINES) {
      const resolved = resolveHostingEngine({ host: id });
      expect(resolved?.id).toBe(id);
      expect(resolved?.kind).toBe(id);
      expect(resolved?.name.length).toBeGreaterThan(0);
    }
    expect(resolveHostingEngine({ space_kind: "orca" })?.id).toBe("orca");
    expect(resolveHostingEngine({ pane_id: "orca:w1:p2" })?.id).toBe("orca");
    expect(resolveHostingEngine({ pane_id: "w9:p1" })?.id).toBe("herdr");
    expect(resolveHostingEngine({ pane_id: "herdr-core:t1" })?.id).toBe("herdr-core");
    expect(resolveHostingEngine({ source_kind: "runtime", source_instance_id: "orca" })?.id).toBe("orca");
    // Standalone desktop chats or historical rows without a host show no engine badge.
    expect(resolveHostingEngine({ space_kind: "codex_app" })).toBeNull();
    expect(resolveHostingEngine({})).toBeNull();

    // Unknown/future host identifier falls back cleanly to a custom letter badge.
    const custom = resolveHostingEngine({ host: "nebula" });
    expect(custom).toEqual({ id: "nebula", kind: "custom", name: "nebula", letter: "N" });
  });

  it("formats combined avatar + hosting engine labels cleanly", () => {
    const avatar = resolveCodingAgentAvatar({ agent: "claude", model: "claude-opus-5-5" });
    const orca = resolveHostingEngine({ host: "orca" });
    expect(codingAgentAvatarLabel(avatar, orca)).toBe("Claude Code · Orca");
    expect(codingAgentAvatarLabel(avatar, null)).toBe("Claude Code");
  });
});

describe("CodingAgentAvatar & HostingEngineBadge rendering", () => {
  it("renders a bare colored Agent mark without circular disc and a bottom-right cutout engine badge", () => {
    const session: CodingAgentAvatarSession = { agent: "claude", model: "claude-opus-5-5", host: "orca" };
    const html = renderToStaticMarkup(<CodingAgentAvatar session={session} size={28} />);
    expect(html).toContain('data-coding-agent-avatar="claude"');
    expect(html).toContain('data-hosting-engine="orca"');
    expect(html).toContain('data-agent-mark="claude"');
    expect(html).toContain('data-engine-badge="orca"');
    expect(html).toContain('aria-label="Claude Code · Orca"');
    expect(html).toContain('title="Claude Code · Orca"');
    expect(html).toContain("width:28px;height:28px");
    // No circular well disc around the mark.
    expect(html).not.toContain("bg-surface text-ink shadow-hairline");
    // Engine badge sits at bottom-right with a cutout drop-shadow halo and CSS token mask color.
    expect(html).toMatch(/data-engine-badge="orca"[^>]*class="[^"]*-right-1 -bottom-0\.5/);
    expect(html).toContain("var(--engine-orca)");
    expect(html).toContain("drop-shadow");
    // Does not draw the CLI </> sub-badge inside the avatar so it never collides with the engine badge.
    expect(html).not.toContain('data-agent-badge="cli"');
  });

  it("renders distinct vector silhouettes for every known hosting engine and a letter fallback for custom hosts", () => {
    const svgs = KNOWN_HOSTING_ENGINES.map((id) => {
      const engine = resolveHostingEngine({ host: id })!;
      return renderToStaticMarkup(<HostingEngineBadge engine={engine} size={14} />);
    });
    expect(new Set(svgs).size).toBe(KNOWN_HOSTING_ENGINES.length);

    const customHtml = renderToStaticMarkup(
      <HostingEngineBadge engine={resolveHostingEngine({ host: "zephyr" })!} size={14} />,
    );
    expect(customHtml).toContain('data-engine-badge="zephyr"');
    expect(customHtml).toContain('data-engine-kind="custom"');
    expect(customHtml).toContain("color:var(--engine-custom)");
    expect(customHtml).toContain(">Z</span>");
  });

  it("places live status at top-right outside role=img so screen readers announce both avatar and status", () => {
    const html = renderToStaticMarkup(
      <CodingAgentAvatar
        session={{ agent: "codex", model: "gpt-5.4", host: "herdr" }}
        size={28}
        ring="canvas"
        status={{ state: "needs_you" }}
      />,
    );
    expect(html).toMatch(/data-avatar-status="needs_you"[^>]*class="[^"]*-top-0\.5 -right-0\.5/);
    expect(html).toMatch(/data-engine-badge="herdr"[^>]*class="[^"]*-right-1 -bottom-0\.5/);
    expect(html).toContain("ring-canvas");
    // The outer wrapper must NOT carry role="img", otherwise ARIA hides the nested StatusMark from screen readers.
    expect(html).toContain('<span title="Codex · herdr" data-coding-agent-avatar="codex"');
    expect(html).not.toMatch(/<span[^>]*role="img"[^>]*data-coding-agent-avatar/);
    expect(html).not.toMatch(/<span[^>]*data-coding-agent-avatar[^>]*role="img"/);
    // Both the avatar disc and the sibling StatusMark expose distinct role="img" accessible names.
    const imgLabels = [...html.matchAll(/role="img"[^>]*aria-label="([^"]+)"/g)].map((m) => m[1]);
    expect(imgLabels).toHaveLength(2);
    expect(imgLabels[0]).toBe("Codex · herdr");
    expect(imgLabels[1].length).toBeGreaterThan(0);
    // Verify the avatar's role="img" span closes before data-avatar-status begins (sibling, not ancestor).
    const avatarImgClose = html.indexOf("</span><span data-avatar-status=");
    expect(avatarImgClose).toBeGreaterThan(0);
  });

  it("renders a clean single-letter fallback for unknown agents", () => {
    const html = renderToStaticMarkup(
      <CodingAgentAvatar session={{ agent: "mystery-agent", agent_label: "Mystery", host: "t3code" }} size={40} />,
    );
    expect(html).toContain('data-coding-agent-avatar="letter"');
    expect(html).toContain('data-agent-mark="letter"');
    expect(html).toContain(">M</span>");
    expect(html).toContain('data-engine-badge="t3code"');
    expect(html).toContain('aria-label="Mystery · T3 Code"');
  });

  it("preserves AgentDeviceMark semantics while showing the hosting engine badge and combined label when hosted", () => {
    const hosted = {
      machine_id: "m1",
      session_id: "s1",
      title: "Refactor auth",
      cwd: "/work/app",
      status: "idle",
      state: "idle",
      agent: "agy",
      model: "gemini-3-pro",
      host: "paseo",
    } as Session;
    const html = renderToStaticMarkup(<AgentDeviceMark session={hosted} machineName="Workstation" />);
    expect(html).toContain('data-agent-device="online"');
    expect(html).toContain('data-coding-agent-avatar="agy"');
    expect(html).toContain('data-engine-badge="paseo"');
    expect(html).toContain("data-agent-remote");
    expect(html).toContain("Antigravity CLI · Paseo");
  });

  it("uses compact badge tucking at sidebar scale and balanced default markSize for larger avatars", () => {
    const compact = renderToStaticMarkup(
      <CodingAgentAvatar session={{ agent: "claude", host: "orca" }} size={16} markSize={15} />,
    );
    expect(compact).toContain("width:16px;height:16px");
    expect(compact).toContain("width:15px;height:15px");
    expect(compact).toMatch(/data-engine-badge="orca"[^>]*class="[^"]*-right-0\.5 -bottom-0\.5/);
    expect(compact).toMatch(/data-engine-badge="orca"[^>]*style="width:8px;height:8px/);

    const feed = renderToStaticMarkup(
      <CodingAgentAvatar session={{ agent: "codex", host: "herdr" }} size={40} />,
    );
    expect(feed).toContain("width:40px;height:40px");
    expect(feed).toContain("width:34px;height:34px");
    expect(feed).toMatch(/data-engine-badge="herdr"[^>]*style="width:16px;height:16px/);
  });

  it("ships compact monochrome cutout marks for Orca, Herdr, Herdr App, T3 Code, Paseo, Cindy, and Tern as external mask SVGs", () => {
    const readEngine = (name: string) => readFileSync(fileURLToPath(new URL(`./engines/${name}.svg`, import.meta.url)), "utf8");
    const orca = readEngine("orca");
    const herdr = readEngine("herdr");
    const herdrCore = readEngine("herdr-core");
    const t3 = readEngine("t3code");
    const paseo = readEngine("paseo");
    const cindy = readEngine("cindy");
    const tern = readEngine("tern");
    for (const svg of [orca, herdr, herdrCore, t3, paseo, cindy, tern]) {
      expect(svg).toContain("<path ");
      expect(svg).toContain("#000");
      expect(svg).not.toContain("<circle");
      expect(svg.length).toBeLessThan(4096);
    }
    expect(herdr).not.toBe(herdrCore);
    // Official Herdr ram silhouette (not the old H-bar placeholder) and framed Herdr App tile.
    expect(herdr).toContain("M2794 3710");
    expect(herdrCore).toContain("M2794 3710");
    expect(herdrCore).toContain("clipPath");
    // Official Cindy mascot + `>` silhouette (evenodd cutout) and official Tern wings + cursor mark.
    expect(cindy).toContain('fill-rule="evenodd"');
    expect(cindy).toContain("M18.163 3.549");
    expect(tern).toContain("M1.75 5.5c2.4-1.05");
    expect(tern).toContain("M5.75 12.25h4.5");
  });

  it("supports optional circular backdrop and hides the hosting engine badge when disabled in preferences", () => {
    setAgentIconBackdrop("circle");
    const withCircle = renderToStaticMarkup(
      <CodingAgentAvatar session={{ agent: "claude", host: "orca" }} size={40} markSize={40} />,
    );
    expect(withCircle).toContain('data-avatar-backdrop="circle"');
    expect(withCircle).toContain("rounded-full bg-surface shadow-hairline");
    expect(withCircle).toContain('width:29px;height:29px');
    expect(withCircle).toContain('data-engine-badge="orca"');

    setAgentEngineBadgeShown(false);
    const noBadge = renderToStaticMarkup(
      <CodingAgentAvatar session={{ agent: "claude", host: "orca" }} size={28} />,
    );
    expect(noBadge).not.toContain("data-engine-badge");
    expect(noBadge).not.toContain("data-hosting-engine");
    expect(noBadge).toContain('aria-label="Claude Code"');
  });
});
