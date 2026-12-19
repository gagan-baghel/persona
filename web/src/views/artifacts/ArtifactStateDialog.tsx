import { useCallback, useEffect, useRef, useState } from "react";
import { formatDate, t } from "../../i18n";
import { errorText } from "../../lib/api";
import {
  ARTIFACT_STATE_SCOPES,
  artifactStatePageUsage,
  artifactStateScopeUsage,
  clearArtifactState,
  deleteArtifactStateItem,
  downloadArtifactStateExport,
  formatArtifactBytes,
  getArtifactStateItem,
  isArtifactErrorCode,
  listArtifactState,
  updateArtifact,
  type ArtifactDTO,
  type ArtifactStateExportScope,
  type ArtifactStateItemDTO,
  type ArtifactStateLimitsDTO,
  type ArtifactStateScope,
  type ArtifactStateUsageDTO,
} from "../../lib/artifacts";
import { shortTime } from "../../lib/format";
import { Button, copyText, cx, Dialog, Loading, Switch, toast } from "../../ui/atoms";
import { Icon, type IconName } from "../../ui/icons";
import { SearchField } from "../../ui/SearchField";
import { onSegmentKey } from "../../ui/Segmented";

const PAGE_LIMIT = 50;
const VALID_PREFIX_RE = /^[A-Za-z0-9._:/-]{0,128}$/;

function isValidPrefix(prefix: string): boolean {
  return VALID_PREFIX_RE.test(prefix) && !prefix.includes("..");
}

/** The scopes every page shows; guest-append joins them only for pages that take or hold visitors' entries. */
const BASE_SCOPES: readonly ArtifactStateScope[] = ["mine", "public-read"];

const SCOPE_ICON: Record<ArtifactStateScope, IconName> = {
  mine: "lock",
  "public-read": "web",
  "guest-append": "users",
};

function scopeLabel(scope: ArtifactStateScope): string {
  switch (scope) {
    case "mine":
      return t("artifacts.state_scope_mine");
    case "public-read":
      return t("artifacts.state_scope_public");
    case "guest-append":
      return t("artifacts.state_scope_guest");
  }
}

function scopeHint(scope: ArtifactStateScope, takesGuestEntries: boolean): string {
  switch (scope) {
    case "mine":
      return t("artifacts.state_scope_mine_hint");
    case "public-read":
      return t("artifacts.state_scope_public_hint");
    case "guest-append":
      return takesGuestEntries ? t("artifacts.state_scope_guest_hint") : t("artifacts.state_scope_guest_closed_hint");
  }
}

function scopeEmptyDetail(scope: ArtifactStateScope): string {
  switch (scope) {
    case "mine":
      return t("artifacts.state_empty_mine_detail");
    case "public-read":
      return t("artifacts.state_empty_public_detail");
    case "guest-append":
      return t("artifacts.state_empty_guest_detail");
  }
}

function clearOptionLabel(target: ArtifactStateExportScope, count: number): string {
  switch (target) {
    case "all":
      return t("artifacts.state_clear_option_all", { count });
    case "mine":
      return t("artifacts.state_clear_option_mine", { count });
    case "public-read":
      return t("artifacts.state_clear_option_public", { count });
    case "guest-append":
      return t("artifacts.state_clear_option_guest", { count });
  }
}

/** Whether a guest-append entry came from a visitor rather than the owner's own page (the hub sets `by`). */
function isVisitorEntry(item: ArtifactStateItemDTO): boolean {
  return item.by ? item.by === "guest" : item.updated_by === "guest";
}

function writerLabel(item: ArtifactStateItemDTO): string {
  if (item.scope === "guest-append") {
    return isVisitorEntry(item) ? t("artifacts.state_author_visitor") : t("artifacts.state_author_owner");
  }
  switch (item.updated_by) {
    case "assistant":
      return t("artifacts.state_writer_assistant");
    case "owner_app":
      return t("artifacts.state_writer_app");
    default:
      return t("artifacts.state_writer_page");
  }
}

function writerBadgeClass(item: ArtifactStateItemDTO): string {
  if (item.scope === "guest-append") return isVisitorEntry(item) ? "bg-field text-ink-2" : "bg-accent-tint text-accent-ink";
  if (item.updated_by === "assistant") return "bg-ai-tint text-accent-ink";
  return "bg-field text-ink-2";
}

function isPlainScalar(value: unknown): value is string | number | boolean | null {
  return value === null || typeof value === "string" || typeof value === "number" || typeof value === "boolean";
}

/**
 * A visitor's entry as plain text for the list: a string as written, a flat object (the usual comment, such as
 * `{"name","text"}`) as `name: … · text: …`, anything else as compact JSON. It is only ever rendered as a React text
 * node, never as HTML; the inspector shows the whole value as JSON.
 */
function guestEntryText(value: unknown): string {
  if (isPlainScalar(value)) return typeof value === "string" ? value : String(value);
  if (value && typeof value === "object" && !Array.isArray(value)) {
    const fields = Object.entries(value);
    if (fields.length > 0 && fields.every(([, v]) => isPlainScalar(v))) {
      return fields.map(([k, v]) => `${k}: ${String(v)}`).join(" · ");
    }
  }
  try {
    return JSON.stringify(value) ?? "null";
  } catch {
    return String(value);
  }
}

function quotaRatio(used: number, max: number): number {
  if (!Number.isFinite(used) || !Number.isFinite(max) || max <= 0) return 0;
  return Math.min(1, Math.max(0, used / max));
}

function quotaPercentLabel(used: number, max: number): string {
  const ratio = quotaRatio(used, max);
  if (used > 0 && ratio < 0.01) return "< 1%";
  return `${Math.round(ratio * 100)}%`;
}

function quotaBarColor(ratio: number): string {
  if (ratio >= 0.95) return "bg-red";
  if (ratio >= 0.8) return "bg-orange";
  return "bg-accent-ink";
}

function formatJsonValue(value: unknown): string {
  try {
    return JSON.stringify(value, null, 2) ?? "null";
  } catch {
    return String(value);
  }
}

function QuotaMeter({
  label,
  usedLabel,
  sublabel,
  used,
  max,
}: {
  label: string;
  usedLabel: string;
  sublabel: string;
  used: number;
  max: number;
}) {
  const ratio = quotaRatio(used, max);
  const pct = Math.round(ratio * 100);
  return (
    <div className="flex min-w-0 flex-col gap-1.5 rounded-control border border-line bg-surface px-3 py-2.5">
      <div className="flex items-baseline justify-between gap-2 text-xs">
        <span className="font-medium text-ink">{label}</span>
        <span className="shrink-0 font-mono text-label text-ink-2 tabular-nums">{usedLabel}</span>
      </div>
      <div
        role="progressbar"
        aria-label={label}
        aria-valuemin={0}
        aria-valuemax={max > 0 ? max : 100}
        aria-valuenow={Math.min(used, max > 0 ? max : 100)}
        className="h-1.5 w-full overflow-hidden rounded-full bg-field"
      >
        <div
          className={cx("h-full rounded-full transition-[width] duration-200", quotaBarColor(ratio))}
          style={{ width: `${used > 0 ? Math.max(2, pct) : 0}%` }}
        />
      </div>
      <div className="flex items-center justify-between gap-2 text-submeta text-ink-3">
        <span className="min-w-0 truncate">{sublabel}</span>
        <span className="shrink-0 tabular-nums">{quotaPercentLabel(used, max)}</span>
      </div>
    </div>
  );
}

export function ArtifactStateDialog({
  artifact,
  onClose,
  onArtifactUpdated,
  onUsageChanged,
}: {
  artifact: ArtifactDTO;
  onClose: () => void;
  onArtifactUpdated: (updated: ArtifactDTO) => void;
  onUsageChanged: (artifactId: string, stateBytes: number, stateKeyCount: number, locked: boolean) => void;
}) {
  const [scope, setScope] = useState<ArtifactStateScope>("mine");
  const [prefixInput, setPrefixInput] = useState("");
  const [appliedPrefix, setAppliedPrefix] = useState("");
  const [items, setItems] = useState<ArtifactStateItemDTO[]>([]);
  const [nextCursor, setNextCursor] = useState<string | null>(null);
  const [usage, setUsage] = useState<ArtifactStateUsageDTO>({
    mine_bytes: 0,
    mine_keys: 0,
    public_read_bytes: 0,
    public_read_keys: 0,
  });
  const [ownerBytes, setOwnerBytes] = useState(0);
  const [limits, setLimits] = useState<ArtifactStateLimitsDTO>({
    max_value_bytes: 262_144,
    max_page_bytes: 10_485_760,
    max_page_keys: 5000,
    max_owner_bytes: 104_857_600,
  });
  const [locked, setLocked] = useState(Boolean(artifact.owner_state_locked));
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [error, setError] = useState("");

  // Selected item & full JSON inspector state
  const [selectedKey, setSelectedKey] = useState<string | null>(null);
  const [detailCache, setDetailCache] = useState<Record<string, ArtifactStateItemDTO>>({});
  const [detailLoading, setDetailLoading] = useState(false);
  const [detailError, setDetailError] = useState("");
  const [confirmingDeleteKey, setConfirmingDeleteKey] = useState<string | null>(null);
  const [deletingKey, setDeletingKey] = useState<string | null>(null);

  // Lock, export & clear state
  const [lockBusy, setLockBusy] = useState(false);
  const [exportBusy, setExportBusy] = useState(false);
  const [clearOpen, setClearOpen] = useState(false);
  const [clearTarget, setClearTarget] = useState<ArtifactStateExportScope>("mine");
  const [clearBusy, setClearBusy] = useState(false);

  const loadGenRef = useRef(0);
  const detailGenRef = useRef(0);
  const onUsageChangedRef = useRef(onUsageChanged);
  onUsageChangedRef.current = onUsageChanged;

  useEffect(() => {
    setLocked(Boolean(artifact.owner_state_locked));
  }, [artifact.owner_state_locked]);

  // Debounce prefix input slightly while validating allowed prefix syntax locally.
  const prefixValid = isValidPrefix(prefixInput.trim());
  useEffect(() => {
    const trimmed = prefixInput.trim();
    if (!isValidPrefix(trimmed)) return;
    if (trimmed === appliedPrefix) return;
    const handle = setTimeout(() => setAppliedPrefix(trimmed), trimmed === "" ? 0 : 180);
    return () => clearTimeout(handle);
  }, [prefixInput, appliedPrefix]);

  const fetchPage = useCallback(async (opts: { scope: ArtifactStateScope; prefix: string; cursor?: string; append: boolean }) => {
    const gen = ++loadGenRef.current;
    if (opts.append) setLoadingMore(true);
    else setLoading(true);
    setError("");
    try {
      const res = await listArtifactState(artifact.artifact_id, {
        scope: opts.scope,
        prefix: opts.prefix || undefined,
        limit: PAGE_LIMIT,
        cursor: opts.cursor,
        // Visitors' entries are at most 4 KiB each, so their list carries the values the rows show.
        include_values: opts.scope === "guest-append" || undefined,
      });
      if (gen !== loadGenRef.current) return;
      const incoming = res.items ?? [];
      setItems((prev) => {
        if (!opts.append) return incoming;
        const seen = new Set(prev.map((x) => x.key));
        return [...prev, ...incoming.filter((x) => !seen.has(x.key))];
      });
      setNextCursor(res.next_cursor ?? null);
      setUsage(res.usage);
      setOwnerBytes(res.owner_bytes);
      setLimits(res.limits);
      setLocked(res.locked);
      const total = artifactStatePageUsage(res.usage);
      onUsageChangedRef.current(artifact.artifact_id, total.bytes, total.keys, res.locked);
    } catch (e) {
      if (gen !== loadGenRef.current) return;
      setError(errorText(e));
    } finally {
      if (gen === loadGenRef.current) {
        setLoading(false);
        setLoadingMore(false);
      }
    }
  }, [artifact.artifact_id]);

  useEffect(() => {
    setSelectedKey(null);
    setConfirmingDeleteKey(null);
    setDetailError("");
    void fetchPage({ scope, prefix: appliedPrefix, append: false });
  }, [scope, appliedPrefix, fetchPage]);

  const selectedListItem = selectedKey ? items.find((x) => x.key === selectedKey) ?? null : null;
  const cacheId = selectedListItem ? `${scope}:${selectedListItem.key}:${selectedListItem.rev}` : "";
  const selectedDetail = selectedListItem
    ? (selectedListItem.value !== undefined ? selectedListItem : detailCache[cacheId] ?? null)
    : null;

  const loadItemDetail = useCallback(async (item: ArtifactStateItemDTO, itemScope: ArtifactStateScope) => {
    const keyId = `${itemScope}:${item.key}:${item.rev}`;
    if (item.value !== undefined) {
      setDetailLoading(false);
      setDetailError("");
      return;
    }
    const gen = ++detailGenRef.current;
    setDetailLoading(true);
    setDetailError("");
    try {
      const res = await getArtifactStateItem(artifact.artifact_id, itemScope, item.key);
      if (gen !== detailGenRef.current) return;
      setDetailCache((prev) => ({
        ...prev,
        [keyId]: res.item,
        [`${itemScope}:${res.item.key}:${res.item.rev}`]: res.item,
      }));
    } catch (e) {
      if (gen !== detailGenRef.current) return;
      setDetailError(errorText(e));
    } finally {
      if (gen === detailGenRef.current) setDetailLoading(false);
    }
  }, [artifact.artifact_id]);

  const handleSelectItem = (item: ArtifactStateItemDTO) => {
    setSelectedKey(item.key);
    setConfirmingDeleteKey(null);
    const id = `${scope}:${item.key}:${item.rev}`;
    if (item.value !== undefined || detailCache[id]) {
      setDetailLoading(false);
      setDetailError("");
      return;
    }
    void loadItemDetail(item, scope);
  };

  const handleToggleLock = async (nextLocked: boolean) => {
    if (lockBusy) return;
    setLockBusy(true);
    setError("");
    try {
      const res = await updateArtifact(artifact.artifact_id, {
        expected_revision: artifact.revision,
        owner_state_locked: nextLocked,
      });
      setLocked(Boolean(res.artifact.owner_state_locked));
      onArtifactUpdated(res.artifact);
      toast(
        res.artifact.owner_state_locked
          ? t("artifacts.state_locked_toast")
          : t("artifacts.state_unlocked_toast"),
        "ok",
      );
    } catch (e) {
      setError(errorText(e));
      if (isArtifactErrorCode(e, "revision_conflict")) {
        void fetchPage({ scope, prefix: appliedPrefix, append: false });
      }
    } finally {
      setLockBusy(false);
    }
  };

  const handleDeleteItem = async (item: ArtifactStateItemDTO) => {
    if (deletingKey) return;
    setDeletingKey(item.key);
    setError("");
    try {
      await deleteArtifactStateItem(artifact.artifact_id, scope, item.key, item.rev);
      if (selectedKey === item.key) setSelectedKey(null);
      setConfirmingDeleteKey(null);
      toast(t("artifacts.state_key_deleted_toast"), "ok");
      await fetchPage({ scope, prefix: appliedPrefix, append: false });
    } catch (e) {
      setError(errorText(e));
      if (isArtifactErrorCode(e, "revision_conflict")) {
        await fetchPage({ scope, prefix: appliedPrefix, append: false });
      }
    } finally {
      setDeletingKey(null);
    }
  };

  const handleExport = async () => {
    if (exportBusy) return;
    setExportBusy(true);
    setError("");
    try {
      await downloadArtifactStateExport(artifact.artifact_id, "all");
      toast(t("artifacts.state_exported_toast"), "ok");
    } catch (e) {
      setError(errorText(e));
    } finally {
      setExportBusy(false);
    }
  };

  const openClearConfirm = () => {
    setClearTarget(artifactStateScopeUsage(usage, scope).keys > 0 ? scope : "all");
    setClearOpen(true);
  };

  const handleConfirmClear = async () => {
    if (clearBusy) return;
    setClearBusy(true);
    setError("");
    try {
      await clearArtifactState(artifact.artifact_id, clearTarget);
      setClearOpen(false);
      setSelectedKey(null);
      setConfirmingDeleteKey(null);
      setDetailCache({});
      toast(t("artifacts.state_cleared_toast"), "ok");
      await fetchPage({ scope, prefix: appliedPrefix, append: false });
    } catch (e) {
      setError(errorText(e));
    } finally {
      setClearBusy(false);
    }
  };

  const { bytes: pageBytes, keys: pageKeys } = artifactStatePageUsage(usage);
  const scopeUsage = artifactStateScopeUsage(usage, scope);
  // Offer "this scope only" or "everything" when both mean something different.
  const clearChoiceShown = scopeUsage.keys > 0 && pageKeys > scopeUsage.keys;
  const clearTargetUsage = clearTarget === "all"
    ? { bytes: pageBytes, keys: pageKeys }
    : artifactStateScopeUsage(usage, clearTarget);
  const clearTargetCount = clearTargetUsage.keys;
  const clearTargetBytes = clearTargetUsage.bytes;

  const takesGuestEntries = Boolean(artifact.guest_append_enabled);
  const guestUsage = artifactStateScopeUsage(usage, "guest-append");
  // The Visitors tab shows while the page takes visitors' entries or holds some (and stays while it is open).
  const guestShown = takesGuestEntries || guestUsage.keys > 0 || scope === "guest-append";
  const scopes = guestShown ? ARTIFACT_STATE_SCOPES : BASE_SCOPES;
  const guestScope = scope === "guest-append";

  return (
    <Dialog
      open
      title={t("artifacts.state_dialog_title", { title: artifact.title })}
      width={780}
      onClose={() => !clearBusy && !lockBusy && onClose()}
      footer={
        <div className="flex w-full flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-1.5">
            <Button
              size="sm"
              tone="secondary"
              icon="download"
              data-action="export-state"
              busy={exportBusy}
              disabled={loading || exportBusy || pageKeys === 0}
              onClick={() => void handleExport()}
            >
              {t("artifacts.state_export_action")}
            </Button>
            <Button
              size="sm"
              tone="quiet"
              icon="trash"
              data-action="clear-state"
              disabled={loading || clearBusy || pageKeys === 0}
              onClick={openClearConfirm}
              className="text-red hover:bg-danger-wash hover:text-red"
            >
              {t("artifacts.state_clear_action")}
            </Button>
          </div>
          <Button size="sm" tone="secondary" onClick={onClose}>
            {t("artifacts.close")}
          </Button>
        </div>
      }
    >
      <div data-artifact-state-dialog="" className="flex flex-col gap-3">
        {/* Quota bars: this page + owner total */}
        <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
          <QuotaMeter
            label={t("artifacts.state_quota_page")}
            usedLabel={`${formatArtifactBytes(pageBytes)} / ${formatArtifactBytes(limits.max_page_bytes)}`}
            sublabel={t("artifacts.state_quota_keys", {
              used: pageKeys,
              max: limits.max_page_keys,
            })}
            used={pageBytes}
            max={limits.max_page_bytes}
          />
          <QuotaMeter
            label={t("artifacts.state_quota_total")}
            usedLabel={`${formatArtifactBytes(ownerBytes)} / ${formatArtifactBytes(limits.max_owner_bytes)}`}
            sublabel={guestShown
              ? t("artifacts.state_quota_breakdown_guest", {
                mine: formatArtifactBytes(usage.mine_bytes),
                pub: formatArtifactBytes(usage.public_read_bytes),
                guest: formatArtifactBytes(guestUsage.bytes),
              })
              : t("artifacts.state_quota_breakdown", {
                mine: formatArtifactBytes(usage.mine_bytes),
                pub: formatArtifactBytes(usage.public_read_bytes),
              })}
            used={ownerBytes}
            max={limits.max_owner_bytes}
          />
        </div>

        {/* Read-only lock row */}
        <div className="flex items-center justify-between gap-3 rounded-control border border-line bg-inset px-3 py-2.5">
          <div className="flex min-w-0 items-start gap-2">
            <Icon
              name={locked ? "lock" : "unlock"}
              size={15}
              className={cx("mt-0.5 shrink-0", locked ? "text-orange" : "text-ink-3")}
            />
            <div className="min-w-0">
              <div className="text-xs font-medium text-ink">{t("artifacts.state_lock_label")}</div>
              <p className="mt-0.5 text-label leading-snug text-ink-2">
                {t("artifacts.state_lock_hint")}
              </p>
            </div>
          </div>
          <Switch
            on={locked}
            onChange={(next) => void handleToggleLock(next)}
            disabled={lockBusy}
            label={t("artifacts.state_lock_label")}
          />
        </div>

        {/* Scope switcher + prefix search */}
        <div className="flex flex-col gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <div
              className="inline-flex items-center gap-1"
              role="radiogroup"
              aria-label={t("artifacts.state_scope_label")}
            >
              {scopes.map((sc, i) => {
                const active = scope === sc;
                const count = artifactStateScopeUsage(usage, sc).keys;
                return (
                  <button
                    key={sc}
                    type="button"
                    role="radio"
                    aria-checked={active}
                    tabIndex={active ? 0 : -1}
                    data-state-scope={sc}
                    onClick={() => setScope(sc)}
                    onKeyDown={(e) => onSegmentKey(e, i, scopes.length, (j) => setScope(scopes[j]!))}
                    className={cx(
                      "inline-flex items-center gap-1.5 whitespace-nowrap rounded-control px-2.5 py-1.5 text-xs font-medium transition-colors",
                      active ? "bg-ink text-surface" : "bg-surface text-ink-2 shadow-hairline hover:bg-hover hover:text-ink",
                    )}
                  >
                    <Icon name={SCOPE_ICON[sc]} size={12} />
                    <span>{scopeLabel(sc)}</span>
                    <span className={cx("tabular-nums", active ? "text-surface/80" : "text-ink-3")}>({count})</span>
                  </button>
                );
              })}
            </div>
            <div className="min-w-44 flex-1">
              <SearchField
                size="sm"
                tone="inset"
                value={prefixInput}
                onChange={setPrefixInput}
                placeholder={t("artifacts.state_search_placeholder")}
              />
            </div>
          </div>
          <p className="text-label text-ink-3">{scopeHint(scope, takesGuestEntries)}</p>
          {!prefixValid && (
            <p role="alert" className="text-label text-red">
              {t("artifacts.state_invalid_prefix")}
            </p>
          )}
        </div>

        {/* Clear confirmation panel (never window.confirm) */}
        {clearOpen && (
          <div
            role="alertdialog"
            aria-label={t("artifacts.state_clear_confirm_title")}
            data-clear-confirm=""
            className="flex flex-col gap-2.5 rounded-control border border-red/40 bg-danger-wash/60 px-3.5 py-3"
          >
            <div className="flex items-start gap-2">
              <Icon name="warning" size={16} className="mt-0.5 shrink-0 text-red" />
              <div className="min-w-0 flex-1">
                <p className="text-xs font-semibold text-ink">{t("artifacts.state_clear_confirm_title")}</p>
                <p className="mt-0.5 text-label leading-snug text-ink-2">
                  {t("artifacts.state_clear_confirm_body", {
                    count: clearTargetCount,
                    size: formatArtifactBytes(clearTargetBytes),
                  })}
                </p>
              </div>
            </div>

            {clearChoiceShown && (
              <div className="flex flex-wrap items-center gap-1.5" role="radiogroup" aria-label={t("artifacts.state_clear_scope_label")}>
                {([scope, "all"] as const).map((target) => {
                  const chosen = clearTarget === target;
                  const text = clearOptionLabel(target, target === "all" ? pageKeys : scopeUsage.keys);
                  return (
                    <button
                      key={target}
                      type="button"
                      role="radio"
                      aria-checked={chosen}
                      data-clear-scope={target}
                      disabled={clearBusy}
                      onClick={() => setClearTarget(target)}
                      className={cx(
                        "rounded-control px-2.5 py-1 text-label font-medium transition-colors",
                        chosen ? "bg-ink text-surface" : "bg-surface text-ink-2 shadow-hairline hover:bg-hover",
                      )}
                    >
                      {text}
                    </button>
                  );
                })}
              </div>
            )}

            <div className="flex flex-wrap items-center justify-end gap-1.5">
              <Button size="sm" tone="quiet" disabled={clearBusy} onClick={() => setClearOpen(false)}>
                {t("common.cancel")}
              </Button>
              <Button
                size="sm"
                tone="danger"
                data-action="confirm-clear-state"
                busy={clearBusy}
                disabled={clearBusy || clearTargetCount === 0}
                onClick={() => void handleConfirmClear()}
              >
                {t("artifacts.state_clear_confirm_action")}
              </Button>
            </div>
          </div>
        )}

        {error && (
          <p role="alert" className="text-xs text-red">
            {error}
          </p>
        )}

        {/* Keys list + JSON value viewer */}
        {loading ? (
          <div className="flex justify-center py-8">
            <Loading />
          </div>
        ) : !items.length ? (
          <div className="flex flex-col items-center gap-1.5 rounded-control border border-line bg-inset px-4 py-8 text-center">
            <Icon name={appliedPrefix ? "search" : "layers"} size={22} className="text-ink-3" />
            <p className="text-meta font-medium text-ink">
              {appliedPrefix ? t("artifacts.state_empty_filtered") : t("artifacts.state_empty_title")}
            </p>
            {!appliedPrefix && (
              <p className="max-w-sm text-xs text-ink-2">{scopeEmptyDetail(scope)}</p>
            )}
          </div>
        ) : (
          <div className="grid grid-cols-1 gap-3 md:grid-cols-[minmax(0,1fr)_minmax(0,1.15fr)]">
            {/* Key list */}
            <div className="flex min-w-0 flex-col overflow-hidden rounded-control border border-line bg-surface">
              <ul
                aria-label={t("artifacts.state_keys_list_label")}
                className="max-h-80 divide-y divide-line overflow-y-auto"
              >
                {items.map((item) => {
                  const selected = selectedKey === item.key;
                  const confirming = confirmingDeleteKey === item.key;
                  const isDeleting = deletingKey === item.key;
                  return (
                    <li key={item.key} className={cx("transition-colors", selected ? "bg-accent-tint/60" : "hover:bg-hover/60")}>
                      <div className="flex items-start gap-2 px-3 py-2">
                        <button
                          type="button"
                          data-state-key={item.key}
                          aria-pressed={selected}
                          onClick={() => handleSelectItem(item)}
                          className="min-w-0 flex-1 text-left"
                        >
                          <div className="flex flex-wrap items-center gap-1.5">
                            <span className="truncate font-mono text-xs font-medium text-ink" title={item.key}>
                              {item.key}
                            </span>
                            <span
                              data-state-writer={item.scope === "guest-append" ? (isVisitorEntry(item) ? "visitor" : "owner") : item.updated_by}
                              className={cx("shrink-0 rounded-full px-1.5 py-0.5 text-submeta font-medium", writerBadgeClass(item))}
                            >
                              {writerLabel(item)}
                            </span>
                          </div>
                          {guestScope && item.value !== undefined && (
                            <p
                              data-guest-entry-text=""
                              className="mt-0.5 line-clamp-2 whitespace-pre-wrap break-words text-xs text-ink-2"
                            >
                              {guestEntryText(item.value)}
                            </p>
                          )}
                          <div className="mt-0.5 flex flex-wrap items-center gap-x-2 text-submeta text-ink-3 tabular-nums">
                            <span>{formatArtifactBytes(item.bytes)}</span>
                            {!guestScope && <span>v{item.rev}</span>}
                            <span>{shortTime(item.updated_at)}</span>
                          </div>
                        </button>

                        {confirming ? (
                          <div className="flex shrink-0 items-center gap-1">
                            <Button
                              size="sm"
                              tone="danger"
                              data-action="confirm-delete-state-item"
                              data-state-key={item.key}
                              busy={isDeleting}
                              disabled={deletingKey !== null}
                              onClick={() => void handleDeleteItem(item)}
                            >
                              {t("artifacts.state_delete_confirm")}
                            </Button>
                            <Button
                              size="sm"
                              tone="quiet"
                              disabled={deletingKey !== null}
                              onClick={() => setConfirmingDeleteKey(null)}
                            >
                              {t("common.cancel")}
                            </Button>
                          </div>
                        ) : (
                          <button
                            type="button"
                            aria-label={t("artifacts.state_delete_key_aria", { key: item.key })}
                            title={t("artifacts.state_delete_key")}
                            data-action="delete-state-item"
                            data-state-key={item.key}
                            disabled={deletingKey !== null}
                            onClick={() => setConfirmingDeleteKey(item.key)}
                            className="touch-hit flex size-7 shrink-0 items-center justify-center rounded-control text-ink-3 transition-colors hover:bg-danger-wash hover:text-red disabled:opacity-40"
                          >
                            <Icon name="trash" size={14} />
                          </button>
                        )}
                      </div>
                    </li>
                  );
                })}
              </ul>
              {nextCursor && (
                <div className="border-t border-line bg-inset px-3 py-2 text-center">
                  <Button
                    size="sm"
                    tone="secondary"
                    data-action="state-load-more"
                    busy={loadingMore}
                    disabled={loadingMore}
                    onClick={() => void fetchPage({ scope, prefix: appliedPrefix, cursor: nextCursor, append: true })}
                  >
                    {t("artifacts.state_load_more")}
                  </Button>
                </div>
              )}
            </div>

            {/* Formatted JSON inspector */}
            <div className="flex min-w-0 flex-col gap-2 rounded-control border border-line bg-inset p-3">
              {!selectedListItem ? (
                <div className="flex flex-1 flex-col items-center justify-center gap-1 py-10 text-center">
                  <Icon name="code" size={20} className="text-ink-3" />
                  <p className="text-xs text-ink-2">{t("artifacts.state_select_key_hint")}</p>
                </div>
              ) : (
                <>
                  <div className="flex flex-wrap items-start justify-between gap-2">
                    <div className="min-w-0 flex-1">
                      <div className="break-all font-mono text-xs font-semibold text-ink">
                        {selectedListItem.key}
                      </div>
                      <div className="mt-1 flex flex-wrap items-center gap-1.5 text-submeta text-ink-3">
                        <span className={cx("rounded-full px-1.5 py-0.5 font-medium", writerBadgeClass(selectedListItem))}>
                          {selectedListItem.scope === "guest-append"
                            ? t("artifacts.state_added_by", { who: writerLabel(selectedListItem) })
                            : t("artifacts.state_last_changed_by", { who: writerLabel(selectedListItem) })}
                        </span>
                        <span>{formatArtifactBytes(selectedListItem.bytes)}</span>
                        {selectedListItem.scope !== "guest-append" && <span>v{selectedListItem.rev}</span>}
                        <span>{formatDate(selectedListItem.updated_at, { dateStyle: "medium", timeStyle: "short" })}</span>
                      </div>
                    </div>
                    {selectedDetail && (
                      <Button
                        size="sm"
                        tone="secondary"
                        icon="copy"
                        data-action="copy-state-json"
                        onClick={() => void copyText(formatJsonValue(selectedDetail.value), { done: t("artifacts.state_json_copied") })}
                      >
                        {t("artifacts.state_copy_json")}
                      </Button>
                    )}
                  </div>

                  {detailLoading ? (
                    <div className="flex justify-center py-8">
                      <Loading />
                    </div>
                  ) : detailError ? (
                    <div role="alert" className="flex flex-wrap items-center justify-between gap-2 rounded-control border border-line bg-surface px-3 py-2 text-xs text-red">
                      <span className="min-w-0 break-words">{detailError}</span>
                      <Button size="sm" tone="secondary" icon="retry" onClick={() => void loadItemDetail(selectedListItem, scope)}>
                        {t("artifacts.retry")}
                      </Button>
                    </div>
                  ) : selectedDetail ? (
                    <pre
                      data-state-json-viewer=""
                      className="max-h-64 overflow-auto rounded-control border border-line bg-surface p-2.5 font-mono text-xs leading-relaxed text-ink whitespace-pre-wrap break-words"
                    >
                      {formatJsonValue(selectedDetail.value)}
                    </pre>
                  ) : null}
                </>
              )}
            </div>
          </div>
        )}
      </div>
    </Dialog>
  );
}
