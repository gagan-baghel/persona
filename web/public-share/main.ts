import "virtual:public-share-palette";
import "../src/ui/share-tokens.css";
import "./style.css";
import { disconnectHighlighter } from "./highlight";
import { createTranslator, resolveLanguage } from "./i18n";
import {
  edgeLoaderView,
  element,
  footerView,
  headerView,
  jumpControlsView,
  messageAnchorId,
  messageView,
  parseMessageHash,
  speakerLabels,
  stateView,
} from "./render";
import {
  captureScrollAnchor,
  distanceFromBottom,
  restoreScrollAnchor,
  scrollToLatest,
  scrollToMessage,
  scrollToStart,
} from "./scroll";
import type { PublicShareMessage, PublicSharePage } from "./types";
import { Viewer, type ViewerState } from "./viewer";

const EDGE_LOAD_MARGIN = 320;
const JUMP_SCROLL_THRESHOLD = 240;

const browserLanguages = navigator.languages?.length ? navigator.languages : [navigator.language];
const lang = resolveLanguage(browserLanguages);
const t = createTranslator(lang);
document.documentElement.lang = lang;

const scheme = matchMedia("(prefers-color-scheme: dark)");
const applyScheme = () => document.documentElement.classList.toggle("dark", scheme.matches);
applyScheme();
scheme.addEventListener("change", applyScheme);

document.title = `${t("public-share.title")} — ${t("public-share.brand")}`;

const root = document.querySelector<HTMLElement>("#viewer")!;
const openedWork = new Set<string>();

let lastPage: PublicSharePage | null | undefined;
let lastPhase = "";
let headerEl: HTMLElement | null = null;
let messagesHost: HTMLElement | null = null;
let olderSlot: HTMLElement | null = null;
let newerSlot: HTMLElement | null = null;
let autoLoadArmed = false;
let armFrame = 0;

function reducedMotion(): boolean {
  return matchMedia("(prefers-reduced-motion: reduce)").matches;
}

function clearHash(): void {
  if (location.hash && typeof history !== "undefined" && history.replaceState) {
    history.replaceState(null, "", `${location.pathname}${location.search}`);
  }
}

function stickyHeaderBottom(): number {
  return headerEl ? headerEl.getBoundingClientRect().bottom : 0;
}

function buildMessageFragment(
  messages: readonly PublicShareMessage[],
  labels: { user: string; assistant: string } | undefined,
): DocumentFragment {
  const frag = document.createDocumentFragment();
  for (const msg of messages) {
    frag.append(
      messageView(msg, t, {
        open: openedWork.has(msg.message_id),
        labels,
        onToggleWork: (isOpen) => {
          if (isOpen) openedWork.add(msg.message_id);
          else openedWork.delete(msg.message_id);
        },
      }),
    );
  }
  return frag;
}

function highlightTarget(el: HTMLElement, smooth: boolean): void {
  scrollToMessage(el, smooth);
  el.classList.add("is-targeted");
  setTimeout(() => el.classList.remove("is-targeted"), 1800);
}

function syncEdgeLoaders(state: ViewerState): void {
  const page = state.page;
  if (olderSlot) {
    if (page?.has_older && page.before_cursor) {
      olderSlot.replaceChildren(
        edgeLoaderView("older", state.loadingOlder, state.busy, t, () => viewer.loadOlder()),
      );
    } else {
      olderSlot.replaceChildren();
    }
  }
  if (newerSlot) {
    if (page?.has_newer && (page.after_cursor || page.next_cursor)) {
      newerSlot.replaceChildren(
        edgeLoaderView("newer", state.loadingNewer, state.busy, t, () => viewer.loadNewer()),
      );
    } else {
      newerSlot.replaceChildren();
    }
  }
}

const jumpControls = jumpControlsView(
  t,
  () => {
    const page = viewer.state.page;
    if (!page || viewer.state.phase !== "ready") return;
    clearHash();
    if (!page.has_older) {
      scrollToStart(!reducedMotion());
      return;
    }
    viewer.jumpToStart();
  },
  () => {
    const page = viewer.state.page;
    if (!page || viewer.state.phase !== "ready") return;
    clearHash();
    if (!page.has_newer) {
      const lastMsg = messagesHost?.lastElementChild as HTMLElement | null;
      scrollToLatest(lastMsg, !reducedMotion());
      return;
    }
    viewer.jumpToLatest();
  },
);
document.body.append(jumpControls.nav);

function updateJumpControls(): void {
  const state = viewer.state;
  const page = state.page;
  const ready = state.phase === "ready" && Boolean(page) && (page?.messages.length ?? 0) > 0;
  const showStart = ready && Boolean(page!.has_older || window.scrollY > JUMP_SCROLL_THRESHOLD);
  const showLatest = ready && Boolean(page!.has_newer || distanceFromBottom() > JUMP_SCROLL_THRESHOLD);
  jumpControls.startBtn.classList.toggle("is-visible", showStart);
  jumpControls.latestBtn.classList.toggle("is-visible", showLatest);
  jumpControls.startBtn.disabled = state.busy && Boolean(page?.has_older);
  jumpControls.latestBtn.disabled = state.busy && Boolean(page?.has_newer);
  jumpControls.nav.classList.toggle("is-visible", showStart || showLatest);
}

function maybeLoadOnScroll(): void {
  if (!autoLoadArmed) return;
  const state = viewer.state;
  if (state.phase !== "ready" || state.busy || !state.page) return;
  if (state.page.has_older && state.page.before_cursor && window.scrollY <= EDGE_LOAD_MARGIN) {
    viewer.loadOlder();
    return;
  }
  if (state.page.has_newer && (state.page.after_cursor || state.page.next_cursor) && distanceFromBottom() <= EDGE_LOAD_MARGIN) {
    viewer.loadNewer();
  }
}

function handleScroll(): void {
  updateJumpControls();
  maybeLoadOnScroll();
}
window.addEventListener("scroll", handleScroll, { passive: true });
window.addEventListener("resize", updateJumpControls, { passive: true });

function handleHashChange(): void {
  const targetId = parseMessageHash(location.hash);
  if (!targetId || viewer.state.phase !== "ready") return;
  const existing = document.getElementById(messageAnchorId(targetId));
  if (existing) {
    highlightTarget(existing, !reducedMotion());
    return;
  }
  viewer.jumpAround(targetId);
}
window.addEventListener("hashchange", handleHashChange);

function armAutoLoad(repositionLatest = false): void {
  cancelAnimationFrame(armFrame);
  autoLoadArmed = false;
  armFrame = requestAnimationFrame(() => {
    if (repositionLatest && viewer.state.phase === "ready") {
      const lastMsg = messagesHost?.lastElementChild as HTMLElement | null;
      scrollToLatest(lastMsg, false);
    }
    autoLoadArmed = true;
    updateJumpControls();
  });
}

function render(state: ViewerState): void {
  // Busy-only or equivalent revalidation updates preserve existing DOM and scroll position.
  if (state.page === lastPage && state.phase === lastPhase) {
    syncEdgeLoaders(state);
    root.querySelectorAll<HTMLButtonElement>(".share-state button").forEach((b) => {
      b.disabled = state.busy;
    });
    updateJumpControls();
    return;
  }

  // Prepend older batch while preserving the reader's exact visual scroll anchor.
  if (
    state.phase === "ready" &&
    lastPhase === "ready" &&
    state.transition === "prepend" &&
    state.deltaCount > 0 &&
    state.page &&
    messagesHost
  ) {
    const anchor = captureScrollAnchor(messagesHost, stickyHeaderBottom());
    const added = state.page.messages.slice(0, state.deltaCount);
    const frag = buildMessageFragment(added, speakerLabels(state.page, t));
    const firstExisting = messagesHost.firstElementChild;
    if (firstExisting) {
      messagesHost.insertBefore(frag, firstExisting);
    } else {
      messagesHost.append(frag);
    }
    lastPage = state.page;
    syncEdgeLoaders(state);
    restoreScrollAnchor(anchor);
    updateJumpControls();
    return;
  }

  // Append newer batch smoothly at the bottom of the thread.
  if (
    state.phase === "ready" &&
    lastPhase === "ready" &&
    state.transition === "append" &&
    state.deltaCount > 0 &&
    state.page &&
    messagesHost
  ) {
    const added = state.page.messages.slice(state.page.messages.length - state.deltaCount);
    messagesHost.append(buildMessageFragment(added, speakerLabels(state.page, t)));
    lastPage = state.page;
    syncEdgeLoaders(state);
    updateJumpControls();
    return;
  }

  const sameVersion =
    state.phase === "ready" &&
    lastPhase === "ready" &&
    state.page &&
    lastPage &&
    state.page.revision === lastPage.revision &&
    state.page.content_version === lastPage.content_version;
  if (!sameVersion) {
    openedWork.clear();
  }

  lastPage = state.page;
  lastPhase = state.phase;
  cancelAnimationFrame(armFrame);
  autoLoadArmed = false;
  disconnectHighlighter();
  headerEl = null;
  messagesHost = null;
  olderSlot = null;
  newerSlot = null;

  if (state.page && state.phase === "ready") {
    const title = state.page.title?.trim() || t("public-share.title");
    document.title = `${title} — ${t("public-share.brand")}`;

    const header = headerView(state.page, lang, t);
    headerEl = header;

    const main = element("main", undefined, "share-main");
    olderSlot = element("div", undefined, "share-edge-slot share-edge-slot-top");
    const content = element("section", undefined, "share-thread");
    content.setAttribute("aria-label", title);
    messagesHost = content;

    if (!state.page.messages.length) {
      content.append(element("p", t("public-share.empty"), "share-empty"));
    } else {
      content.append(buildMessageFragment(state.page.messages, speakerLabels(state.page, t)));
    }

    newerSlot = element("div", undefined, "share-edge-slot share-edge-slot-bottom");
    const footer = footerView(state.page, lang, t);
    main.append(olderSlot, content, newerSlot, footer);

    root.replaceChildren(header, main);
    syncEdgeLoaders(state);

    let openedAtLatest = false;
    if (state.transition === "replace-around" && state.targetMessageId) {
      const targetEl = document.getElementById(messageAnchorId(state.targetMessageId));
      if (targetEl) {
        highlightTarget(targetEl, false);
      } else if (state.page.open_at === "latest") {
        scrollToLatest(content.lastElementChild as HTMLElement | null, false);
        openedAtLatest = true;
      } else {
        scrollToStart(false);
      }
    } else if (state.transition === "replace-latest") {
      scrollToLatest(content.lastElementChild as HTMLElement | null, false);
      openedAtLatest = true;
    } else {
      scrollToStart(false);
    }

    updateJumpControls();
    armAutoLoad(openedAtLatest);
    return;
  }

  const phase = state.phase === "unavailable" ? "unavailable" : state.phase === "error" ? "error" : "loading";
  const stateTitle =
    phase === "unavailable"
      ? t("public-share.unavailable_title")
      : phase === "error"
        ? t("public-share.error_title")
        : t("public-share.title");
  document.title = `${stateTitle} — ${t("public-share.brand")}`;
  const main = element("main", undefined, "share-main share-main-state");
  const box = stateView(phase, t, state.busy, phase === "error" ? () => viewer.retry() : undefined);
  const footer = footerView(null, lang, t);
  main.append(box, footer);
  root.replaceChildren(main);
  updateJumpControls();
}

const match = /^\/share\/([A-Za-z0-9_-]{64})$/.exec(location.pathname);
const viewer = new Viewer(match?.[1] ?? "", render);
if (match) {
  render(viewer.state);
  viewer.visibility(document.hidden);
  viewer.start(parseMessageHash(location.hash) ?? undefined);
} else {
  render({
    phase: "unavailable",
    page: null,
    busy: false,
    loadingOlder: false,
    loadingNewer: false,
    transition: "keep",
    targetMessageId: null,
    deltaCount: 0,
  });
}

document.addEventListener("visibilitychange", () => viewer.visibility(document.hidden));
window.addEventListener("pagehide", () => viewer.visibility(true));
window.addEventListener("pageshow", () => viewer.visibility(document.hidden));
