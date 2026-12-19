// Optional continuous-scroll Settings v2 view (default OFF; loaded lazily only when enabled via scroll-mode.ts).
// Renders all 17 categories in one stream with IntersectionObserver progressive mounting,
// left-sidebar scroll-spy sync, and smooth jump-to-section anchors.
import {
  Fragment,
  useCallback,
  useEffect,
  useImperativeHandle,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
  type Ref,
  type RefObject,
} from "react";
import { t } from "../../i18n";
import { Button } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { scrollBehavior } from "../../ui/stream/motion";
import { AssistantScopeBar } from "./AssistantScopeBar";
import {
  categoryHint,
  categoryLabel,
  groupLabel,
  V2_CATEGORIES,
  V2_GROUPS,
  type V2CategoryId,
  type V2CategoryMeta,
} from "./registry";

const READING_LINE_PX = 96;
const BOTTOM_FALLBACK_PX = 24;
const CLICK_LOCK_MS = 550;
const MOUNT_AHEAD_MARGIN = "480px 0px";

export interface ContinuousScrollApi {
  jumpTo: (category: V2CategoryId, onMounted?: () => void) => void;
}

export interface ContinuousScrollStreamProps {
  api: Ref<ContinuousScrollApi>;
  scrollerRef: RefObject<HTMLDivElement | null>;
  initialCategory: V2CategoryId;
  modifiedOnly: boolean;
  modifiedSet: Set<V2CategoryId> | null;
  headerControls: ReactNode;
  onShowAll: () => void;
  onSpyCategory: (category: V2CategoryId) => void;
  renderCategory: (category: V2CategoryId) => ReactNode;
}

export function ContinuousScrollStream({
  api,
  scrollerRef,
  initialCategory,
  modifiedOnly,
  modifiedSet,
  headerControls,
  onShowAll,
  onSpyCategory,
  renderCategory,
}: ContinuousScrollStreamProps) {
  const visibleGroups = V2_GROUPS.map((group) => ({
    group,
    items: V2_CATEGORIES.filter(
      (cat) => cat.group === group.id && (!modifiedOnly || (modifiedSet?.has(cat.id) ?? false)),
    ),
  })).filter((entry) => entry.items.length > 0);

  const visibleOrder = visibleGroups.flatMap((entry) => entry.items.map((c) => c.id));
  const orderKey = visibleOrder.join(",");

  const [mounted, setMounted] = useState<ReadonlySet<V2CategoryId>>(() => new Set([initialCategory]));
  const sectionsRef = useRef<Map<V2CategoryId, HTMLElement>>(new Map());
  const spiedRef = useRef<V2CategoryId>(initialCategory);
  const lockUntilRef = useRef<number>(0);
  const lockTimerRef = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const pendingJumpRef = useRef<{ category: V2CategoryId; onMounted?: () => void } | null>(null);
  const spyCallbackRef = useRef(onSpyCategory);
  spyCallbackRef.current = onSpyCategory;

  const mountCategory = useCallback((id: V2CategoryId) => {
    setMounted((prev) => (prev.has(id) ? prev : new Set([...prev, id])));
  }, []);

  const scrollToElement = useCallback(
    (id: V2CategoryId, smooth: boolean) => {
      const el = sectionsRef.current.get(id);
      if (!el) return;
      spiedRef.current = id;
      spyCallbackRef.current(id);
      lockUntilRef.current = Date.now() + CLICK_LOCK_MS;
      clearTimeout(lockTimerRef.current);
      lockTimerRef.current = setTimeout(() => {
        lockUntilRef.current = 0;
      }, CLICK_LOCK_MS);
      const scroller = scrollerRef.current;
      const behavior = smooth ? scrollBehavior() : "auto";
      if (scroller && typeof scroller.scrollTo === "function") {
        const top = Math.max(
          0,
          scroller.scrollTop + (el.getBoundingClientRect().top - scroller.getBoundingClientRect().top) - 88,
        );
        scroller.scrollTo({ top, behavior });
      } else {
        el.scrollIntoView?.({ block: "start", behavior });
      }
    },
    [scrollerRef],
  );

  useImperativeHandle(
    api,
    () => ({
      jumpTo(category, onMounted) {
        if (modifiedOnly && !visibleOrder.includes(category)) {
          pendingJumpRef.current = { category, onMounted };
          mountCategory(category);
          onShowAll();
          return;
        }
        if (mounted.has(category) && sectionsRef.current.has(category)) {
          pendingJumpRef.current = null;
          scrollToElement(category, !onMounted);
          onMounted?.();
        } else {
          pendingJumpRef.current = { category, onMounted };
          mountCategory(category);
        }
      },
    }),
    [modifiedOnly, mounted, mountCategory, onShowAll, scrollToElement, visibleOrder],
  );

  // Execute deferred jump once its target section is visible and mounted in the DOM.
  useLayoutEffect(() => {
    const pending = pendingJumpRef.current;
    if (!pending || !mounted.has(pending.category) || !sectionsRef.current.has(pending.category)) return;
    pendingJumpRef.current = null;
    scrollToElement(pending.category, !pending.onMounted);
    pending.onMounted?.();
  }, [mounted, orderKey, scrollToElement]);

  // Initial scroll to non-first category on mount.
  useLayoutEffect(() => {
    if (initialCategory !== visibleOrder[0] && sectionsRef.current.has(initialCategory)) {
      scrollToElement(initialCategory, false);
    }
    // Only on initial mount of continuous scroll mode.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Progressive section mounting as sections come near the viewport.
  useEffect(() => {
    const root = scrollerRef.current;
    if (typeof IntersectionObserver === "undefined") return;
    const io = new IntersectionObserver(
      (entries) => {
        for (const entry of entries) {
          if (!entry.isIntersecting) continue;
          const id = (entry.target as HTMLElement).dataset.settingsV2StreamSection as V2CategoryId | undefined;
          if (id) mountCategory(id);
        }
      },
      { root, rootMargin: MOUNT_AHEAD_MARGIN },
    );
    for (const el of sectionsRef.current.values()) io.observe(el);
    return () => io.disconnect();
  }, [mountCategory, orderKey, scrollerRef]);

  // Scroll-spy tracking active category in left 4x18 sidebar.
  useEffect(() => {
    const scroller = scrollerRef.current;
    if (!scroller || visibleOrder.length === 0) return;
    let rafId = 0;
    let scheduled = false;

    const measure = () => {
      scheduled = false;
      rafId = 0;
      if (Date.now() < lockUntilRef.current) return;
      if (scroller.clientHeight === 0) return;
      let active = visibleOrder[0];
      const scrollable = scroller.scrollHeight > scroller.clientHeight + 1;
      if (scrollable && scroller.scrollTop + scroller.clientHeight >= scroller.scrollHeight - BOTTOM_FALLBACK_PX) {
        active = visibleOrder[visibleOrder.length - 1];
      } else {
        const line = scroller.getBoundingClientRect().top + READING_LINE_PX;
        for (const id of visibleOrder) {
          const el = sectionsRef.current.get(id);
          if (el && el.getBoundingClientRect().top <= line) {
            active = id;
          }
        }
      }
      if (active !== spiedRef.current) {
        spiedRef.current = active;
        spyCallbackRef.current(active);
      }
    };

    const onScroll = () => {
      if (scheduled) return;
      scheduled = true;
      rafId = requestAnimationFrame(measure);
    };

    scroller.addEventListener("scroll", onScroll, { passive: true });
    return () => {
      scroller.removeEventListener("scroll", onScroll);
      if (scheduled && rafId) cancelAnimationFrame(rafId);
    };
  }, [orderKey, scrollerRef, visibleOrder]);

  useEffect(() => () => clearTimeout(lockTimerRef.current), []);

  return (
    <div data-settings-v2-stream="" className="sv2-stream-wrap">
      <div data-settings-page-header="" className="sv2-page-header sv2-stream-header">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="min-w-0 flex-1">
            <h1 data-settings-page-title="" className="sv2-page-title">
              {t("settings-v2.stream_title")}
            </h1>
            <p data-settings-page-subtitle="" className="sv2-page-subtitle truncate">
              {t("settings-v2.stream_subtitle")}
            </p>
          </div>
          <div className="flex shrink-0 items-center gap-1.5">{headerControls}</div>
        </div>
      </div>

      {visibleGroups.length === 0 ? (
        <div className="mt-6 rounded-card bg-surface px-4 py-6 text-center shadow-card">
          <p className="text-meta text-ink-2">{t("settings-v2.modified_empty")}</p>
          <div className="mt-3">
            <Button size="sm" tone="secondary" onClick={onShowAll}>
              {t("settings-v2.modified_show_all")}
            </Button>
          </div>
        </div>
      ) : (
        visibleGroups.map(({ group, items }) => (
          <div key={group.id} data-settings-v2-stream-group={group.id} className="sv2-stream-group">
            <div className="sv2-stream-group-heading">{groupLabel(group)}</div>
            {items.map((cat) => (
              <StreamSection
                key={cat.id}
                meta={cat}
                mounted={mounted.has(cat.id)}
                setRef={(el) => {
                  if (el) sectionsRef.current.set(cat.id, el);
                  else sectionsRef.current.delete(cat.id);
                }}
              >
                {mounted.has(cat.id) ? (
                  <Fragment>
                    <AssistantScopeBar assistantScoped={cat.assistantScoped} />
                    {renderCategory(cat.id)}
                  </Fragment>
                ) : (
                  <div aria-hidden="true" data-settings-v2-stream-placeholder={cat.id} className="sv2-stream-placeholder" />
                )}
              </StreamSection>
            ))}
          </div>
        ))
      )}
    </div>
  );
}

function StreamSection({
  meta,
  mounted,
  setRef,
  children,
}: {
  meta: V2CategoryMeta;
  mounted: boolean;
  setRef: (el: HTMLElement | null) => void;
  children: ReactNode;
}) {
  const title = categoryLabel(meta);
  return (
    <section
      ref={setRef}
      id={`v2-section-${meta.id}`}
      data-settings-v2-stream-section={meta.id}
      data-settings-v2-mounted={mounted ? "true" : "false"}
      aria-label={title}
      className="sv2-stream-section"
    >
      <div className="sv2-stream-section-head">
        <span className="sv2-stream-section-icon">
          <Icon name={meta.icon} size={15} />
        </span>
        <div className="min-w-0 flex-1">
          <h2 className="sv2-stream-section-title">{title}</h2>
          <p className="sv2-stream-section-sub truncate">{categoryHint(meta)}</p>
        </div>
      </div>
      {children}
    </section>
  );
}
