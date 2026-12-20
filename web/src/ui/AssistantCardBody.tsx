// The assistant's card renderer (docs/assistant/assistant-views.md), loaded on demand by ui/AssistantCard.tsx only when
// a reply actually contains a ```persona-view / ```persona-card block or a feed mounts a LiveCard. Keeping this module
// and its static imports (lib/assistant-view.ts, lib/assistant-html.ts, views/extensions/view-sections-lazy.tsx) out of
// the cold first screen reduces first-screen bytes. ViewBody and ExtensionChart still use their registered idle preload.
import { lazy, Suspense, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { assistantView, cardText } from "../lib/assistant-view";
import { assistantCardSummary, blockKey, blockOf, cardKnown, cardTooLarge, checkCard, openTarget, requiresOpenConfirmation } from "../lib/assistant-blocks";
import { hasHtml, HTML_BRIDGE_FEATURE } from "../lib/assistant-html";
import { conversationCards, draftKey, submitAction, updateDraft, useCards, type CardDraft } from "../lib/assistant-views";
import type { AssistantView, ViewAction } from "../lib/extension-wire";
import { fieldValues, readView, withoutLeadingStatus, type UIAction, type UIItem, type UIView } from "../lib/extension-ui";
import { numberProblem } from "../lib/extension-ui-presentation";
import { ExtensionOwnerScope } from "../lib/extension-owner";
import { useLinkManager } from "../lib/manager-choice";
import { hubHas, useStore } from "../lib/store";
import {
  applySetAction,
  evaluateActionValues,
  isForbiddenProtoKey,
  resolvePageBindings,
  validateDataModel,
  type DataModelMap,
} from "../lib/view-expr";
import { INERT, ViewSections } from "../views/extensions/view-sections-lazy";
import { OverlayBoundary } from "../views/LazyOverlay";
import { PinnedCardLook } from "../views/extensions/pinned-look";
import { t } from "../i18n";
import { CardConversation, CardExportMode, CardItem, HtmlRuntime, openTargetOf, VIEWS_FEATURE, type AssistantCardProps } from "./AssistantCard";
import { CardDisplayModal, effectiveCardDisplayMode, type CardDisplayMode } from "./CardDisplayModal";
import { useReplacementFocus } from "./modal-background";
import { Button, cx, Dialog, toast } from "./atoms";
import { Icon } from "./icons";
import "./intelligent-card.css";

/** How deep push goes (docs/assistant/assistant-views.md "Actions and multiple pages"). */
const STACK_MOST = 4;

const HtmlCard = lazy(() => import("./HtmlCard"));

const COMPLEX_VISUAL_TYPES = new Set(["html", "diagram", "matrix_grid", "cell_strip", "formula", "chart", "graph", "scene", "map"]);
const V14_UNIFIED_TYPES = new Set(["control_bar", "diagram", "matrix_grid", "cell_strip", "formula"]);

/** A card's html components run when the runtime may, the hub has the bridge (assistant_html_bridge), and the card is
 *  one the hub keeps (a conversation and a key). Otherwise the whole card is its fallback. */
function useHtmlRuns(keyed: boolean): boolean {
  const verified = useContext(HtmlRuntime);
  const exportMode = useContext(CardExportMode);
  const hubAllows = useStore((s) => hubHas(s.features, HTML_BRIDGE_FEATURE));
  // Export as Image cannot capture opaque-origin iframes; HTML cards degrade to fallback in export, while UI v14 native cards draw live.
  return !exportMode && verified && hubAllows && keyed;
}

function hasComplexVisual(raw: Record<string, unknown>): boolean {
  const sections = Array.isArray(raw.sections) ? raw.sections : [];
  return sections.some(
    (s) => isObject(s) && Array.isArray(s.items) && s.items.some((it) => isObject(it) && typeof it.type === "string" && COMPLEX_VISUAL_TYPES.has(it.type)),
  );
}

function isUnifiedV14Card(raw: Record<string, unknown>): boolean {
  if (hasHtml(raw)) return false;
  if (isObject(raw.model) && Object.keys(raw.model).length > 0) return true;
  const sections = Array.isArray(raw.sections) ? raw.sections : [];
  return sections.some(
    (s) => isObject(s) && Array.isArray(s.items) && s.items.some((it) => isObject(it) && typeof it.type === "string" && V14_UNIFIED_TYPES.has(it.type)),
  );
}

export function AssistantCardBody({ lang, code, fallback, block: knownBlock, pending }: AssistantCardProps) {
  const conversation = useContext(CardConversation);
  const item = useContext(CardItem);
  const tooLarge = cardTooLarge(code);
  const block = knownBlock ?? (lang === "persona-view" && item && !tooLarge ? blockOf(item.text, code) : undefined);
  const htmlRuns = useHtmlRuns(!!conversation && !!block && !!item);
  if (tooLarge || pending || block?.complete === false) {
    return <FallbackCard text={assistantCardSummary(lang, code) || t("ui-assistantcard.unavailable")} />;
  }
  if (lang === "persona-card") return <LegacyCard lang={lang} code={code} fallback={fallback} />;
  const checked = checkCard(code);
  if ("problem" in checked) return checked.fallback ? <FallbackCard text={checked.fallback} /> : <>{fallback}</>;
  // which block of its reply this is: only then can an answer be kept for it
  const fb = String(checked.raw.fallback);
  if (block && block.index >= 3) return <FallbackCard text={fb} />;
  if (hasHtml(checked.raw) && !htmlRuns) return <HtmlFallback text={fb} title={typeof checked.raw.title === "string" ? checked.raw.title : undefined} />;
  return <CardBody raw={checked.raw} conversation={conversation} cardKey={block && item ? blockKey(item.id, block.index) : ""} version={1} source="text" htmlRuns={htmlRuns} />;
}

/** A live card of the feed (kind view): the newest version the hub sent, drawn in place. */
export function LiveCardBody({ conversation, id, first, pinned }: { conversation: string; id: string; first?: AssistantView; pinned?: boolean }) {
  const stored = useCards((s) => conversationCards(conversation, s).views[id]);
  const htmlRuns = useHtmlRuns(!!conversation && !!id);
  const v = stored && (!first || stored.version >= first.version) ? stored : first;
  if (!v) return null;
  const raw = v.view as unknown as Record<string, unknown>;
  const fb = typeof raw.fallback === "string" ? raw.fallback : "";
  if (!cardKnown(raw)) return <FallbackCard text={fb} />;
  if (hasHtml(raw) && !htmlRuns) return <HtmlFallback text={fb} title={typeof raw.title === "string" ? raw.title : undefined} />;
  return <CardBody raw={raw} conversation={conversation} cardKey={v.id} version={v.version} source="live" htmlRuns={htmlRuns} pinned={pinned} />;
}

function LegacyCard({ lang, code, fallback }: { lang: string; code: string; fallback: React.ReactNode }) {
  const view = useMemo(() => assistantView(lang, code), [lang, code]);
  // A card no app draws (an unknown type…) reads as its words, never its JSON; one still being written stays code.
  const words = useMemo(() => (view ? null : cardText(code) ?? assistantCardSummary(lang, code)), [view, lang, code]);
  if (!view) return words ? <FallbackCard text={words} /> : <>{fallback}</>;
  return (
    <div className="card-ui my-3 flex flex-col gap-3 text-meta leading-normal" data-assistant-card={lang}>
      {view.title && <p className="px-1 text-meta font-semibold text-ink">{view.title}</p>}
      <CardSectionsBoundary resetKey={`${lang}\u0000${code}`}><ViewSections view={view} {...INERT} /></CardSectionsBoundary>
    </div>
  );
}

/** A card that cannot be drawn here: its plain-text fallback. */
function FallbackCard({ text }: { text: string }) {
  return (
    <div className="card-ui my-3 rounded-card bg-surface px-4 py-3 shadow-card" data-assistant-card="fallback">
      <p className="text-meta leading-relaxed whitespace-pre-wrap break-words text-ink select-text">{text}</p>
    </div>
  );
}

/** Local error boundary so a malformed card degrades in place without replacing the chat shell. */
function CardSectionsBoundary({ children, resetKey }: { children: ReactNode; resetKey?: unknown }) {
  return (
    <OverlayBoundary open onClose={() => {}} ownNotice resetKey={resetKey} fallback={<FallbackCard text={t("ui-assistantcard.unavailable")} />}>
      {children}
    </OverlayBoundary>
  );
}

/** A card with an html component: the frame says the assistant drew it and that the web shows its words instead. */
function HtmlFallback({ text, title }: { text: string; title?: string }) {
  return (
    <div className="card-ui my-3 overflow-hidden rounded-card bg-surface shadow-card" data-assistant-card="html-fallback">
      <div className="flex items-center gap-2 border-b border-line px-4 py-2 text-submeta text-ink-3">
        <Icon name="read" size={12} className="shrink-0" />
        <span className="min-w-0 flex-1 truncate">{title ? t("ui-assistantcard.html_frame_titled", { title }) : t("ui-assistantcard.html_frame")}</span>
        <span className="shrink-0 truncate">{t("ui-assistantcard.html_not_run")}</span>
      </div>
      <p className="px-4 py-3 text-meta leading-relaxed whitespace-pre-wrap break-words text-ink select-text">{text}</p>
    </div>
  );
}

/** One html component of a card that runs them: nothing while the card's code loads (the first card only), its words for
 *  a component without a key (no bridge). */
function HtmlItem(p: {
  item: UIItem;
  conversation: string;
  cardKey: string;
  version: number;
  page: string;
  fallback: string;
  cardTitle?: string;
  displayMode?: CardDisplayMode;
  intelligentUI?: boolean;
  lane2bEnabled?: boolean;
}) {
  return p.item.key ? <Suspense fallback={null}><HtmlCard {...p} /></Suspense> : <HtmlFallback text={p.fallback} title={p.item.title || p.cardTitle} />;
}

// ── the card ──

/** What one of the card's actions does, read from the card itself (ui actions keep only id, confirm, submit). */
interface CardAction {
  reply?: string;
  open?: string;
  page?: string;
  pop?: boolean;
  set?: Record<string, unknown>;
  rawValues?: Record<string, unknown>;
  confirm?: string;
  submit?: boolean;
}

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null && !Array.isArray(v);

/** Every action of the card, on any page, by id (checkCard made sure each id is there once): an item's, a button's and
 *  those in a row's … menu (the progress card's Undo, docs/assistant/owner-utterances.md "Sorting with Persona"). */
function cardActions(raw: Record<string, unknown>): Map<string, CardAction> {
  const out = new Map<string, CardAction>();
  const pages = [raw, ...Object.values(isObject(raw.pages) ? raw.pages : {})];
  for (const page of pages) {
    for (const s of isObject(page) && Array.isArray(page.sections) ? page.sections : []) {
      for (const it of isObject(s) && Array.isArray(s.items) ? s.items : []) {
        if (!isObject(it)) continue;
        const menu = Array.isArray(it.actions) ? it.actions.map((x) => (isObject(x) ? x.action : undefined)) : [];
        for (const a of [it.action, isObject(it.button) ? it.button.action : undefined, ...menu]) {
          if (!isObject(a) || typeof a.id !== "string") continue;
          const push = isObject(a.push) ? a.push : undefined;
          const setTarget = isObject(a.set) && Object.keys(a.set).length > 0 ? a.set : undefined;
          const rawValues = isObject(a.values) && Object.keys(a.values).length > 0 ? a.values : undefined;
          out.set(a.id, {
            ...(typeof a.reply === "string" && a.reply ? { reply: a.reply } : {}),
            ...(typeof a.open === "string" && a.open ? { open: a.open } : {}),
            ...(push && typeof push.page === "string" ? { page: push.page } : {}),
            ...(a.pop === true ? { pop: true } : {}),
            ...(setTarget ? { set: setTarget } : {}),
            ...(rawValues ? { rawValues } : {}),
            ...(typeof a.confirm === "string" && a.confirm.trim() ? { confirm: a.confirm } : {}),
            ...(a.submit === true ? { submit: true } : {}),
          });
        }
      }
    }
  }
  return out;
}

/** Resolve the active page's bindings against its live model. */
function pageView(page: unknown, html: boolean, model: DataModelMap): { view: UIView | null; elapsedMs: number } {
  if (!isObject(page)) return { view: null, elapsedMs: 0 };
  try {
    const normalized = typeof page.type === "string" ? { sections: [{ items: [page] }] } : page;
    const { resolved, elapsedMs } = resolvePageBindings(normalized, model);
    return { view: readView(resolved, { html }), elapsedMs };
  } catch {
    return { view: null, elapsedMs: 0 };
  }
}

/** The values a reply action sends: explicit evaluated `Action.values` + submit fields + segmented choice. */
function replyValues(
  view: UIView,
  values: Record<string, string>,
  a: UIAction,
  sem: CardAction,
  model: DataModelMap,
  chosen?: { item: UIItem; value: string },
): Record<string, string> {
  const evaluatedActionValues = evaluateActionValues(sem.rawValues, model);
  if (chosen?.item.name) return { ...evaluatedActionValues, [chosen.item.name]: chosen.value };
  if (!sem.submit) return evaluatedActionValues;
  const start = fieldValues(view);
  const out: Record<string, string> = {};
  for (const s of view.sections) for (const it of s.items) if (it.type === "field" && it.name) out[it.name] = values[it.name] ?? start[it.name] ?? "";
  if (view.search && (sem.submit || view.search.action.id === a.id)) out.q = values.q ?? view.search.value ?? "";
  if (view.filter) out[view.filter.name] = values[view.filter.name] ?? view.filter.value ?? view.filter.choices[0]?.value ?? "";
  return { ...out, ...evaluatedActionValues };
}

interface Asking {
  action: UIAction;
  sem: CardAction;
  page: string;
  values: Record<string, string>;
  /** The version the user is confirming: what is sent, whatever comes in meanwhile. */
  version: number;
}

const NO_DRAFT: CardDraft = { values: {}, stack: [] };

export interface CardBodyProps {
  raw: Record<string, unknown>;
  conversation: string;
  cardKey: string;
  version: number;
  source: "text" | "live";
  htmlRuns?: boolean;
  /** Stream protocol 2 read-only lock: blocks persistent `reply`/`open` while keeping local `Action.set` / `control_bar` active. */
  readOnlyLock?: boolean;
  /** Optional local override for `visual_answers_density` (Demo Showcase / tests). */
  densityOverride?: "auto" | "compact" | "text_only";
  /** Optional local override for `intelligent_ui_v1` (Demo Showcase / tests). */
  intelligentUIOverride?: boolean;
  /** Optional local override for `visual_answers_lane2b` (Demo Showcase / tests). */
  lane2bOverride?: boolean;
  /** Optional local reply callback (Demo Showcase preview without calling Hub). */
  onLocalReply?: (payload: { actionId: string; reply: string; values: Record<string, string> }) => void;
  /** Optional observer notified of live `View.model` state and `$expr` evaluation timing. */
  onEvalMetrics?: (metrics: { elapsedMs: number; model: DataModelMap }) => void;
  /** Open as its conversation's pinned card (#23000): the first page leaves out the title and the leading status the
   *  pinned card's count row says, and the sections take the pinned look (views/extensions/pinned-look.ts). */
  pinned?: boolean;
}

export function CardBody({
  raw,
  conversation,
  cardKey,
  version,
  source,
  htmlRuns,
  readOnlyLock = false,
  densityOverride,
  intelligentUIOverride,
  lane2bOverride,
  onLocalReply,
  onEvalMetrics,
  pinned,
}: CardBodyProps) {
  const manager = useLinkManager();
  const exportMode = useContext(CardExportMode);
  const takesAnswers = useStore((s) => hubHas(s.features, VIEWS_FEATURE));
  const storeDensity = useStore((s) => s.assistant?.visual_answers_density ?? "auto");
  const storeIntelligentUI = useStore((s) => s.assistant?.intelligent_ui_v1 === true);
  const density = densityOverride ?? storeDensity;
  const intelligentUI = intelligentUIOverride ?? storeIntelligentUI;

  const keyed = !!conversation && !!cardKey;
  const registered = useCards((s) => keyed && (source === "live" || !!conversationCards(conversation, s).blocks[cardKey]));
  const answer: ViewAction | undefined = useCards((s) => (keyed ? conversationCards(conversation, s).actions[cardKey] : undefined));
  const stored = useCards((s) => (keyed ? s.drafts[draftKey(conversation, cardKey, s.hub)] : undefined));
  // a card without a key (an agent's chat, a block not told apart) keeps its draft here
  const [own, setOwn] = useState<CardDraft>(NO_DRAFT);
  const draft = keyed ? (stored ?? NO_DRAFT) : own;
  const patch = (f: (d: CardDraft) => CardDraft) => (keyed ? updateDraft(conversation, cardKey, f) : setOwn(f));
  const [asking, setAsking] = useState<Asking | null>(null);
  const [compactExpanded, setCompactExpanded] = useState(false);

  const initialMode: CardDisplayMode =
    raw.display_mode === "side_panel" || raw.display_mode === "fullscreen" ? raw.display_mode : "inline";
  const [requestedMode, setRequestedMode] = useState<CardDisplayMode>(initialMode);
  const [viewportWidth, setViewportWidth] = useState(() => (typeof window !== "undefined" ? window.innerWidth : 1280));
  useEffect(() => {
    if (typeof window === "undefined") return;
    const onResize = () => setViewportWidth(window.innerWidth);
    window.addEventListener("resize", onResize);
    return () => window.removeEventListener("resize", onResize);
  }, []);
  const displayMode = effectiveCardDisplayMode(requestedMode, viewportWidth);
  const opener = useRef<HTMLButtonElement>(null);
  useReplacementFocus(displayMode !== "inline", opener);

  const actions = useMemo(() => cardActions(raw), [raw]);
  // the pages still there in this version (an update may take one away): the stack keeps what still reads
  const pages = isObject(raw.pages) ? raw.pages : {};
  const stack: string[] = [];
  for (const p of draft.stack) if (p in pages) stack.push(p);
  else break;
  const page = stack.at(-1) ?? "";
  const activePage = page ? pages[page] : raw;
  const pageModel = page && isObject(activePage) && isObject(activePage.model) ? activePage.model : undefined;
  const declaredModel = pageModel ?? raw.model;
  const baseModel = useMemo(() => isObject(declaredModel) ? declaredModel : {}, [declaredModel]);
  const modelOverrides = draft.modelVersion === version ? (pageModel ? draft.pageModels?.[page] : draft.model) : undefined;
  const liveModel = useMemo(() => modelOverrides ? { ...baseModel, ...modelOverrides } : baseModel, [baseModel, modelOverrides]);
  const { view, elapsedMs } = useMemo(() => pageView(activePage, !!htmlRuns, liveModel), [activePage, htmlRuns, liveModel]);

  useEffect(() => {
    onEvalMetrics?.({ elapsedMs, model: liveModel });
  }, [elapsedMs, liveModel, onEvalMetrics]);

  // open as its conversation's pinned card, the first page leaves out the title and the leading status the card's count
  // row says (#23000)
  const headless = !!pinned && !page;
  const shown = useMemo(() => (view && headless ? withoutLeadingStatus(view) : view), [view, headless]);
  const rootTitle = typeof raw.title === "string" ? raw.title : undefined;
  const fallbackText = String(raw.fallback ?? "");

  // Settings › Labs `visual_answers_density`:
  // - `text_only`: always render plain-text fallback.
  // - `compact`: collapse complex visual cards to title + fallback with an explicit expand toggle.
  if (density === "text_only") {
    return <FallbackCard text={fallbackText} />;
  }
  if (density === "compact" && !compactExpanded && !exportMode && hasComplexVisual(raw)) {
    return (
      <div className="card-ui my-3 rounded-card bg-surface px-4 py-3 shadow-card" data-assistant-card="compact">
        <div className="flex items-start justify-between gap-2">
          <div className="min-w-0 flex-1">
            {rootTitle && <p className="mb-1 text-meta font-semibold text-ink">{rootTitle}</p>}
            <p className="text-meta leading-relaxed whitespace-pre-wrap break-words text-ink-2 select-text">{fallbackText}</p>
          </div>
          <Button tone="quiet" onClick={() => setCompactExpanded(true)} className="shrink-0">
            <span className="truncate">{t("ui-htmlcard.compact_expand")}</span>
          </Button>
        </div>
      </div>
    );
  }

  if (!view) return <FallbackCard text={fallbackText} />;

  const answered = !!answer;
  // what was sent shows once answered (the hub's record wins); else the card's own, under what was typed
  const values = answered && (answer.page ?? "") === page ? { ...fieldValues(view), ...(answer.values ?? {}) } : { ...fieldValues(view), ...draft.values };
  const sending = draft.sending;
  const canReply = !readOnlyLock && !exportMode && ((keyed && registered && takesAnswers && !answered && !sending?.inFlight) || Boolean(onLocalReply));
  const canOpen = !readOnlyLock && !exportMode;

  const canPress = (a: UIAction) => {
    const sem = actions.get(a.id);
    if (!sem) return false;
    if (sem.set) return !exportMode;
    if (sem.reply) return canReply;
    if (sem.open) return canOpen;
    return !exportMode; // push, pop
  };

  const patchModel = (change: DataModelMap) => patch((d) => {
    const model = d.modelVersion === version ? d.model : undefined;
    const pageModels = d.modelVersion === version ? d.pageModels : undefined;
    if (pageModel) {
      const currentPage = { ...pageModels?.[page], ...change };
      return { ...d, model, pageModels: { ...pageModels, [page]: currentPage }, modelVersion: version };
    }
    return { ...d, model: { ...model, ...change }, pageModels, modelVersion: version };
  });

  const onModelChange = (key: string, value: string | number | boolean) => {
    if (exportMode || !key || isForbiddenProtoKey(key)) return;
    const candidate = { ...liveModel, [key]: value };
    if (!validateDataModel(candidate).ok) return;
    patchModel({ [key]: value });
  };

  const go = (a: UIAction, chosen?: { item: UIItem; value: string }) => {
    const sem = actions.get(a.id);
    if (!sem) return;
    const setTarget = sem.set;
    if (setTarget) {
      // UI v14 zero-roundtrip local DataModel mutation; never consumes persistent reply or asks confirm.
      const res = applySetAction(liveModel, setTarget);
      if (res.ok) {
        const overrides = Object.fromEntries(Object.keys(setTarget).map((key) => [key, res.model[key]]));
        patchModel(overrides);
      }
      return;
    }
    if (sem.pop) return patch((d) => ({ ...d, stack: stack.slice(0, -1) }));
    if (sem.page) return stack.length < STACK_MOST && patch((d) => ({ ...d, stack: [...stack, sem.page!] }));
    if (sem.open) {
      if (!canOpen) return undefined;
      if (sem.confirm || requiresOpenConfirmation(sem.open)) return setAsking({ action: a, sem, page, values: {}, version });
      return openTargetOf(sem.open, manager);
    }
    if (!sem.reply || !canReply) return;
    const sent = replyValues(view, values, a, sem, liveModel, chosen);
    const bad = Object.entries(sent).find(([name]) => view.sections.some((s) => s.items.some((it) => it.type === "field" && it.name === name && it.kind === "number")) && numberProblem(sent[name]));
    if (bad) return patch((d) => ({ ...d, error: t("ui-assistantcard.check_number") }));
    if (onLocalReply) {
      onLocalReply({ actionId: a.id, reply: sem.reply, values: sent });
      return;
    }
    // a confirm, or a card that changed under the last submit: asked natively first, at the version shown now
    if (sem.confirm || draft.changed) return setAsking({ action: a, sem, page, values: sent, version });
    void send({ action: a, sem, page, values: sent, version }, false);
  };

  const send = async (x: Asking, confirmed: boolean) => {
    const out = await submitAction(conversation, cardKey, { action: x.action.id, page: x.page, values: x.values, expectedVersion: x.version, confirmed });
    if (out === "changed") toast(t("ui-assistantcard.changed_toast"));
    if (out === "answered_elsewhere") toast(t("ui-assistantcard.elsewhere"));
  };

  const retry = () => {
    if (!sending || sending.inFlight) return;
    const a = { id: sending.action };
    void send({ action: a, sem: actions.get(a.id) ?? {}, page: sending.page, values: sending.values, version: sending.expectedVersion }, sending.confirmed);
  };

  const title = headless ? undefined : (view.title ?? rootTitle);
  const unified = isUnifiedV14Card(raw);
  const replies = [...actions.values()].some((a) => a.reply);
  const hint = !keyed || !replies || answered || onLocalReply ? undefined : !registered ? "waiting" : !takesAnswers ? "unsupported" : undefined;

  const displayedView = shown ?? view;
  const singleHtmlCard = (() => {
    if (!htmlRuns || !displayedView || stack.length > 0) return false;
    if (density === "compact" && compactExpanded && !exportMode) return false;
    let onlyItem: UIItem | undefined;
    for (const s of displayedView.sections) {
      for (const it of s.items) {
        if (onlyItem) return false;
        onlyItem = it;
      }
    }
    return onlyItem?.type === "html" && Boolean(onlyItem.key);
  })();

  // the pinned card draws its sections as a card without chrome does, in its own look (pinned-look.ts)
  const sectionsNode = (
    <CardSectionsBoundary key={`${cardKey}/${page}`} resetKey={version}>
    <PinnedCardLook.Provider value={!!pinned}>
    <ViewSections
      view={displayedView}
      compact={pinned}
      unified={unified}
      values={values}
      setValue={(name, v) => !answered && patch((d) => ({ ...d, values: { ...d.values, [name]: v }, error: undefined }))}
      busy={sending?.inFlight ? sending.action : ""}
      onPress={(a) => go(a)}
      onChoose={(it, v) => {
        if (answered) return;
        patch((d) => ({ ...d, values: { ...d.values, [it.name ?? ""]: v } }));
        if (it.action) go(it.action, { item: it, value: v });
      }}
      canPress={canPress}
      // an html reply's action is the component's key, not one of the card's actions: nothing to mark
      chosen={answer && answer.kind !== "html" ? answer.action : undefined}
      locked={answered || !!sending?.inFlight || exportMode}
      model={liveModel}
      onModelChange={onModelChange}
      exportMode={exportMode}
      renderHtml={htmlRuns ? (it) => (
        <HtmlItem
          key={`${cardKey}/${version}/${page}/${it.key ?? ""}`}
          item={it}
          conversation={conversation}
          cardKey={cardKey}
          version={version}
          page={page}
          fallback={fallbackText}
          cardTitle={singleHtmlCard ? title : undefined}
          displayMode={initialMode}
          intelligentUI={intelligentUIOverride}
          lane2bEnabled={lane2bOverride}
        />
      ) : undefined}
    />
    </PinnedCardLook.Provider>
    </CardSectionsBoundary>
  );

  const showModeButtons = intelligentUI && !exportMode && hasComplexVisual(raw) && !hasHtml(raw) && displayMode === "inline";
  const showHeader = !singleHtmlCard && Boolean(title || stack.length > 0 || (density === "compact" && compactExpanded) || showModeButtons);

  // Whose card this is scopes what a graph's `key` keeps (lib/extension-owner.tsx): the conversation and the card's
  // key, so two cards' graphs never share one entry even when the same extension drew them.
  return (
    <ExtensionOwnerScope owner={`${conversation}/${cardKey}`}>
      <div
        className={cx("card-ui my-3 flex flex-col text-meta leading-normal", unified ? "gap-2" : "gap-3")}
        data-assistant-card="persona-view"
        data-card-key={keyed ? cardKey : undefined}
        data-card-version={version}
        data-card-readonly={readOnlyLock ? "1" : undefined}
        data-card-display-mode={displayMode}
        data-card-unified={unified ? "1" : undefined}
      >
        {!unified && showHeader && (
          <div className={cx("flex min-w-0 items-center gap-1", pinned ? "px-4" : "px-1")}>
            {stack.length > 0 && (
              <Button tone="quiet" icon="chevronLeft" onClick={() => patch((d) => ({ ...d, stack: stack.slice(0, -1) }))} className="-ml-2 shrink-0">
                <span className="truncate">{t("ui-assistantcard.back")}</span>
              </Button>
            )}
            {title && <p className="min-w-0 flex-1 truncate text-meta font-semibold text-ink">{title}</p>}
            {density === "compact" && compactExpanded && !exportMode && (
              <Button tone="quiet" onClick={() => setCompactExpanded(false)} className="h-6 shrink-0 px-2 text-submeta">
                {t("ui-htmlcard.compact_collapse")}
              </Button>
            )}
            {showModeButtons && (
              <>
                <Button tone="quiet" onClick={() => setRequestedMode("side_panel")} className="hidden h-6 shrink-0 px-1.5 text-submeta sm:inline-flex">
                  {t("ui-htmlcard.mode_side_panel")}
                </Button>
                <Button ref={opener} tone="quiet" onClick={() => setRequestedMode("fullscreen")} className="h-6 shrink-0 px-1.5 text-submeta">
                  {t("ui-htmlcard.mode_fullscreen")}
                </Button>
              </>
            )}
          </div>
        )}
        {displayMode === "inline" || exportMode ? (
          unified ? (
            <div className="p-v14-card">
              {showHeader && (
                <div className="p-v14-head">
                  {stack.length > 0 && (
                    <Button tone="quiet" icon="chevronLeft" onClick={() => patch((d) => ({ ...d, stack: stack.slice(0, -1) }))} className="-ml-2 shrink-0">
                      <span className="truncate">{t("ui-assistantcard.back")}</span>
                    </Button>
                  )}
                  {title && <h3 className="p-v14-title truncate">{title}</h3>}
                  {density === "compact" && compactExpanded && !exportMode && (
                    <button type="button" onClick={() => setCompactExpanded(false)} className="p-v14-mode-btn shrink-0">
                      {t("ui-htmlcard.compact_collapse")}
                    </button>
                  )}
                  {showModeButtons && (
                    <div className="flex shrink-0 items-center gap-0.5">
                      <button type="button" onClick={() => setRequestedMode("side_panel")} className="p-v14-mode-btn hidden sm:inline-flex">
                        {t("ui-htmlcard.mode_side_panel")}
                      </button>
                      <button ref={opener} type="button" onClick={() => setRequestedMode("fullscreen")} className="p-v14-mode-btn">
                        {t("ui-htmlcard.mode_fullscreen")}
                      </button>
                    </div>
                  )}
                </div>
              )}
              {sectionsNode}
            </div>
          ) : (
            sectionsNode
          )
        ) : (
          <>
            <div className="flex items-center justify-between gap-2 rounded-card px-5 py-3.5 text-tree-row text-ink-3" style={{ backgroundColor: "var(--v14-card-bg)" }}>
              <span className="truncate">{title || t("ui-htmlcard.badge_short")} · {t(displayMode === "fullscreen" ? "ui-htmlcard.mode_fullscreen" : "ui-htmlcard.mode_side_panel")}</span>
              <button type="button" onClick={() => setRequestedMode("inline")} className="p-v14-mode-btn shrink-0">
                {t("ui-htmlcard.mode_inline")}
              </button>
            </div>
            <CardDisplayModal mode={displayMode} title={title || t("ui-htmlcard.badge_short")} onModeChange={setRequestedMode}>
              {unified ? <div className="p-v14-card">{sectionsNode}</div> : sectionsNode}
            </CardDisplayModal>
          </>
        )}
        <CardStatus answer={answer} draft={draft} hint={hint} onRetry={retry} inset={pinned} />
        {asking && (
          <Dialog
            open
            onClose={() => setAsking(null)}
            width={420}
            title={t("ui-assistantcard.confirm_title")}
            footer={
              <>
                <button type="button" onClick={() => setAsking(null)} className="p-v14-confirm-cancel">
                  <span className="truncate">{t("common.cancel")}</span>
                </button>
                <button
                  type="button"
                  onClick={() => {
                    const x = asking;
                    setAsking(null);
                    if (x.sem.open) {
                      openTargetOf(x.sem.open, manager);
                      return;
                    }
                    void send(x, true);
                  }}
                  className="p-v14-confirm-send"
                >
                  <span className="truncate">{asking.sem.open ? t("settings-extensionview.ok") : t("ui-assistantcard.send")}</span>
                </button>
              </>
            }
          >
            <div className="flex flex-col gap-2.5 text-meta leading-relaxed break-words text-ink-2" data-v14-confirm="">
              {!asking.sem.open && draft.changed && <p className="text-orange">{t("ui-assistantcard.changed_confirm")}</p>}
              {asking.sem.confirm ? <p>{asking.sem.confirm}</p> : asking.sem.open ? <p>{confirmOpenText(asking.sem.open)}</p> : null}
              {!asking.sem.open && (
                <>
                  <p className="text-label text-ink-3">{t("ui-assistantcard.will_send")}</p>
                  <p className="p-v14-confirm-quote whitespace-pre-wrap select-text">
                    {replyPreview(asking.sem.reply ?? "", view, asking.values)}
                  </p>
                </>
              )}
            </div>
          </Dialog>
        )}
      </div>
    </ExtensionOwnerScope>
  );
}

/** What the owner confirms before a terminal link opens (#16741): the computer, or the extension and its target. */
function confirmOpenText(target: string): string {
  const to = openTarget(target);
  if (to?.kind === "terminal") return t("settings-extensionview.confirm_open_terminal", { machine: to.mid });
  if (to?.kind === "ext-terminal") return t("settings-extensionview.confirm_open_ext_terminal", { extension: to.extension, target: to.target });
  return target;
}

/** The message as the hub will write it (viewReplyMessage): the reply, then a line per value, by name. */
function replyPreview(reply: string, view: UIView, values: Record<string, string>): string {
  const names = Object.keys(values).sort();
  return [reply, ...names.map((k) => `${labelOf(view, k)}：${values[k]}`)].join("\n"); // i18n-ignore: the hub's own format
}

const labelOf = (view: UIView, name: string) => {
  for (const s of view.sections) for (const it of s.items) if (it.name === name) return it.label || name;
  return name;
};

/** Under the card: what became of the answer, or why it cannot be given yet. */
function CardStatus({ answer, draft, hint, onRetry, inset }: { answer?: ViewAction; draft: CardDraft; hint?: "waiting" | "unsupported"; onRetry: () => void; inset?: boolean }) {
  let line: React.ReactNode = null;
  let tone = "text-ink-3";
  if (answer) {
    if (answer.status === "failed") {
      tone = "text-red";
      line = t("ui-assistantcard.status_failed");
    } else line = answer.status === "pending" ? t("ui-assistantcard.status_pending") : t("ui-assistantcard.status_sent");
  } else if (draft.sending?.inFlight) line = t("ui-assistantcard.sending");
  else if (draft.error) {
    tone = "text-red";
    line = draft.error;
  } else if (draft.changed) {
    tone = "text-orange";
    line = t("ui-assistantcard.changed");
  } else if (hint) line = t(hint === "waiting" ? "ui-assistantcard.waiting" : "ui-assistantcard.unsupported");
  if (!line) return null;
  const retry = !answer && draft.sending && !draft.sending.inFlight;
  return (
    <div className={cx("flex min-w-0 items-center gap-2", inset ? "px-4" : "px-1", "text-submeta", tone)} role="status">
      {answer && answer.status !== "failed" && <Icon name="check" size={12} className="shrink-0" />}
      <span className="min-w-0 flex-1 truncate" title={typeof line === "string" ? line : undefined}>{line}</span>
      {draft.elsewhere && answer && <span className="shrink-0 truncate">{t("ui-assistantcard.elsewhere_short")}</span>}
      {retry && (
        <Button tone="quiet" icon="retry" onClick={onRetry} className="shrink-0">
          <span className="truncate">{t("ui-assistantcard.retry")}</span>
        </Button>
      )}
    </div>
  );
}
