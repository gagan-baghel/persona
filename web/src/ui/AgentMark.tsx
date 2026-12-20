// The mark of the agent that runs in a row, a header, a pane or a launcher (#3391): drawn as the owner publishes it, like
// BrandMark (CLAUDE.md: brand marks are not redrawn), in a fixed box so a column of rows lines up, centred, at the share
// of the box its shape takes. Next to the state dot, never in its place. The one-color marks are templates drawn in
// the text color, so they read in light and dark and in a selected button; Claude keeps its coral (Anthropic's mark is
// coral on neutral). An agent with no mark of its own (a compatible CLI, a runtime, whatever else herdr reports) draws its first
// letter on a plain tile of the same box.
//
// Where each mark comes from (also in THIRD_PARTY_NOTICES.md). Simple Icons (SI) releases the files under CC0; the
// marks stay their owners' trademarks and are shown only to say which agent a row is, or which product a personal
// Agents account drives where the provider is that product's own agent (views/agents/account-groups.tsx, #16248: Claude
// Duet and Gemini Tasks); other products draw their own letter.
//   claude    SI 16.36.0 `claude.svg` (source claude.ai), coral #D97757 as in apple/…/Brands/brand-claude
//   codex     OpenAI Blossom, github.com/openai/openai-cookbook `chatgpt-blossom-black.svg`, as apple/…/Brands/brand-openai
//   opencode  SI `opencode.svg`; source github.com/anomalyco/opencode packages/identity/mark.svg (the project is MIT)
//   cursor    SI `cursor.svg`; source cursor.com/brand
//   gemini    Lobe Icons `gemini-color.svg`; source gemini.google.com
//   pi        SI `pi.svg`; source pi.dev/favicon.svg (no licence text found)
//   trae      SI `trae.svg`; source trae.ai (TRAE artwork in light/dark green, used for TRAE and TRAE CLI)
//   grok      Lobe Icons 1.104.0 Grok monochrome mark
//   agy       Lobe Icons `antigravity-color.svg` (radial-gradient adaptation)
//   dsh, kimi, copilot  SI 16.36.0 DeepSeek (#4D6BFE official blue), Kimi and GitHub Copilot marks
// viewBoxes of opencode, cursor and trae are cropped to the glyph (CLAUDE.md: assets carry no padding); nothing else is changed.
import { t } from "../i18n";
import { agentLetter, agentName, isMarked, markId, sessionAgent, type AgentSurface, type MarkedAgent } from "../lib/agent-kind";
import { lookupDriver } from "../lib/driver-store";
import { safeWebURL } from "../lib/format";
import type { DriverDescriptorWire } from "../lib/types";
import { cx } from "./atoms";
import { Icon } from "./icons";
import { useMarkFailed } from "./mark-file";
import claudeMark from "./brands/claude.svg?no-inline";
import codexMark from "./brands/codex.svg?no-inline";
import cursorMark from "./brands/cursor.svg?no-inline";
import geminiMark from "./brands/gemini.svg?no-inline";
import opencodeMark from "./brands/opencode.svg?no-inline";
import piMark from "./brands/pi.svg?no-inline";
import traeMark from "./brands/trae.svg?no-inline";
import grokMark from "./brands/grok.svg?no-inline";
import agyMark from "./brands/agy.svg?no-inline";
import dshMark from "./brands/dsh.svg?no-inline";
import kimiMark from "./brands/kimi.svg?no-inline";
import copilotMark from "./brands/copilot.svg?no-inline";

// `fit`: the share of the box the mark is drawn at. Round and full-bleed shapes fill it; a square or a tall one is
// pulled in so it does not look bigger than its neighbours (iOS: `Theme.Brand.optical`).
const MARKS: Record<MarkedAgent, { src: string; template?: boolean; fit: number; color?: string }> = {
  claude: { src: claudeMark, fit: 1 },
  codex: { src: codexMark, template: true, fit: 1 },
  opencode: { src: opencodeMark, template: true, fit: 0.88 },
  pi: { src: piMark, template: true, fit: 0.88 },
  gemini: { src: geminiMark, fit: 1 },
  cursor: { src: cursorMark, template: true, fit: 0.92 },
  trae: { src: traeMark, template: true, fit: 0.92, color: "var(--brand-trae)" },
  grok: { src: grokMark, template: true, fit: 1 },
  agy: { src: agyMark, fit: 1 },
  dsh: { src: dshMark, fit: 1 },
  kimi: { src: kimiMark, template: true, fit: 0.88 },
  copilot: { src: copilotMark, template: true, fit: 1 },
};

/** The file an agent's mark is drawn from (ui/mark-file.ts watches it load). */
export const agentMarkFile = (id: MarkedAgent): string => MARKS[id].src;

/**
 * `agent` is what the node reports ("" is Claude Code); `label` the runtime's own name for an agent the app does not
 * know, whose mark is drawn when it names an agent that has one (a Paseo provider named "Cursor", markId); `surface`
 * the client it runs in (#6390): the command line's mark carries a </> badge on its lower right, the desktop app's
 * none. `size` is the box. The mark says what it is (role=img, "Claude Code, command line"); `decorative` for a place
 * that names the agent in text right beside it.
 */
const ACCENT_RE = /^(?:var\(--[a-z0-9-]+\)|#[0-9a-fA-F]{3}(?:[0-9a-fA-F]{3})?(?:[0-9a-fA-F]{2})?)$/;

function descriptorIconSrc(icon: DriverDescriptorWire["icon"]): string | undefined {
  const p = icon?.path?.trim();
  if (!p) return undefined;
  if (icon?.kind === "url") return safeWebURL(p, true);
  if (icon?.kind === "extension" && /^\/(?!\/)[^\u0000-\u001f\u007f\\]*$/.test(p) && !p.split("/").includes("..")) return p;
  return undefined;
}

export function AgentMark({ agent, label, surface, size = 14, decorative, className, remote, driver }: { agent?: string; label?: string; surface?: AgentSurface; size?: number; decorative?: boolean; className?: string; /** It runs on another computer: a signal arc at the mark's upper right (RemoteSignal). */ remote?: boolean; /** Optional live driver descriptor; overrides static lookup when provided. */ driver?: DriverDescriptorWire }) {
  const desc = driver ?? (agent ? lookupDriver(agent) : undefined);
  const customIconSrc = descriptorIconSrc(desc?.icon);
  const rawAccent = desc?.brand?.accent?.trim();
  const brandAccent = rawAccent && ACCENT_RE.test(rawAccent) ? rawAccent : undefined;
  const brandGlyph = desc?.brand?.glyph?.trim();
  const id = markId(agent, label, desc);
  const marked = !customIconSrc && isMarked(id);
  // a mark is a file of its own (ui/mark-file.ts): one that cannot load draws the letter, as an agent without a mark does
  const broken = useMarkFailed(customIconSrc ?? (marked ? MARKS[id].src : undefined));
  const agentNamed = agentName(agent, label, desc);
  const name = markName(id, agent, label, surface, desc);
  const a11y = decorative ? { "aria-hidden": true as const } : { role: "img" as const, "aria-label": name };
  const box = cx("relative inline-flex shrink-0 items-center justify-center", className ?? "text-ink-2");
  const badge = (
    <>
      {surface === "cli" && <CliBadge size={size} />}
      {remote && <RemoteSignal size={size} />}
    </>
  );
  if (customIconSrc && !broken) {
    return (
      <span {...a11y} data-agent-mark={desc?.family || id || "driver"} data-agent-surface={surface} className={box} style={{ width: size, height: size }}>
        <img src={customIconSrc} alt="" aria-hidden width={size} height={size} style={{ width: size, height: size, objectFit: "contain" }} />
        {badge}
      </span>
    );
  }
  if (!marked || broken) {
    const letter = brandGlyph && Array.from(brandGlyph).length <= 2 ? brandGlyph : agentLetter(agentNamed);
    return (
      <span {...a11y} data-agent-mark="letter" data-agent-surface={surface} className={box} style={{ width: size, height: size }}>
        <span
          aria-hidden
          className="flex items-center justify-center bg-inset font-semibold leading-none"
          style={{
            width: Math.round(size * 0.92),
            height: Math.round(size * 0.92),
            borderRadius: Math.max(3, Math.round(size * 0.28)),
            fontSize: Math.max(8, Math.round(size * 0.6)),
            ...(brandAccent ? { color: brandAccent } : {}),
          }}
        >
          {letter}
        </span>
        {badge}
      </span>
    );
  }
  const { src, template, fit, color } = MARKS[id];
  const resolvedColor = template ? (brandAccent ?? color) : color;
  const px = Math.round(size * fit);
  const mask = `url("${src}") center / contain no-repeat`;
  return (
    <span {...a11y} data-agent-mark={id} data-agent-surface={surface} className={box} style={{ width: size, height: size }}>
      {template ? (
        <span
          aria-hidden
          className={resolvedColor ? "block" : "block bg-current"}
          style={{ width: px, height: px, backgroundColor: resolvedColor, mask, WebkitMask: mask }}
        />
      ) : (
        <img src={src} alt="" aria-hidden width={px} height={px} style={{ width: px, height: px }} />
      )}
      {badge}
    </span>
  );
}

/**
 * The command line's badge (#6390): </> on a small tile at the mark's lower right, the page's colour around it so it
 * reads on any row (selected, hovered). The tile is about 60% of the mark, the glyph drawn as strokes so it stays sharp
 * down to the 13 px launcher marks.
 */
function CliBadge({ size }: { size: number }) {
  const side = Math.max(8, Math.round(size * 0.62));
  return (
    <span
      aria-hidden
      data-agent-badge="cli"
      className="absolute flex items-center justify-center rounded-[3px] bg-ink text-page ring-1 ring-page"
      style={{ width: side, height: side, right: -Math.round(side * 0.35), bottom: -Math.round(side * 0.3) }}
    >
      <Icon name="code-xml" size={side - 2} />
    </span>
  );
}

/**
 * "On another computer" (#5421, cindy's RemoteSignalOverlay, the same mark its header and sidebar draw for an Agent that
 * runs elsewhere): arcs and a dot off the mark's upper right corner, in the mark's text color. It overhangs the box
 * without taking room, so a mark with it lines up with one without.
 */
export function RemoteSignal({ size }: { size: number }) {
  // the library's remote-signal: its dot at (5, 19) of the 24 grid, put on the mark's upper right corner
  const side = Math.round(size * 0.55);
  return (
    <span
      aria-hidden
      data-agent-remote
      className="pointer-events-none absolute"
      style={{ left: 0.9 * size - (side * 5) / 24, top: 0.1 * size - (side * 19) / 24, width: side, height: side }}
    >
      <Icon name="remote-signal" size={side} className="block" />
    </span>
  );
}

/** What a mark says it is: the agent's name, with the client it runs in ("Codex, command line"). */
function markName(id: string, agent?: string, label?: string, surface?: AgentSurface, desc?: DriverDescriptorWire): string {
  const fallback = isMarked(id) ? t(`agent-mark.${id}`) : undefined;
  const named = agentName(agent, label?.trim() || fallback, desc);
  return surface ? t("agent-mark.with_surface", { agent: named, surface: t(`agent-mark.surface_${surface}`) }) : named;
}

/** What a session's mark says it is (SessionMark's accessible name), for a place that names it along with more. */
export function sessionMarkName(s: Parameters<typeof sessionAgent>[0] & { driver?: DriverDescriptorWire }): string {
  const { agent, label, surface } = sessionAgent(s);
  const desc = s.driver ?? (agent ? lookupDriver(agent) : undefined);
  return markName(markId(agent, label, desc), agent, label, surface, desc);
}

/** The mark of a session's agent. */
export function SessionMark({ s, ...rest }: { s: Parameters<typeof sessionAgent>[0] & { driver?: DriverDescriptorWire } } & Omit<Parameters<typeof AgentMark>[0], "agent" | "label" | "surface" | "driver">) {
  return <AgentMark {...sessionAgent(s)} driver={s.driver} {...rest} />;
}
