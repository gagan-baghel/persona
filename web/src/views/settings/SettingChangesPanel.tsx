import { useCallback, useEffect, useRef, useState } from "react";
import { formatDate, t } from "../../i18n";
import { errorText } from "../../lib/api";
import {
  listSettingChanges,
  revertSettingChange,
  settingValueText,
  type SettingChangeItem,
  type SettingChangeStatus,
} from "../../lib/setting-changes";
import { Button, Loading, Pill, type PillTone } from "../../ui/atoms";
import { Group, RowConfirm, RowFailed } from "./SettingsParts";

function actorLabel(actor: string): string {
  switch (actor) {
    case "user": return t("assistant-changes.actor_user");
    case "assistant": return t("assistant-changes.actor_assistant");
    case "autonomous": return t("assistant-changes.actor_autonomous");
    default: return t("assistant-changes.actor_unknown");
  }
}

function statusLabel(status: SettingChangeStatus): string {
  switch (status) {
    case "applied": return t("assistant-changes.status_applied");
    case "failed": return t("assistant-changes.status_failed");
    case "reverted": return t("assistant-changes.status_reverted");
    default: return t("assistant-changes.status_unknown");
  }
}

function statusTone(status: SettingChangeStatus): PillTone | undefined {
  switch (status) {
    case "applied": return "green";
    case "failed": return "red";
    case "reverted": return "outline";
    default: return undefined;
  }
}

function when(value?: string): string {
  return value && Number.isFinite(Date.parse(value)) ? formatDate(value, { dateStyle: "medium", timeStyle: "short" }) : "";
}

function ChangeValue({ label, value }: { label: string; value: unknown }) {
  const text = settingValueText(value);
  return (
    <div className="min-w-0 rounded-control bg-inset px-2 py-1 shadow-hairline">
      <span className="me-1 text-submeta text-ink-3">{label}</span>
      <span className="line-clamp-2 whitespace-pre-wrap break-words text-label text-ink-2">{text || t("assistant-changes.empty_value")}</span>
    </div>
  );
}

function ChangeRow({
  item,
  busy,
  disabled,
  error,
  onRevert,
}: {
  item: SettingChangeItem;
  busy: boolean;
  disabled: boolean;
  error?: string;
  onRevert: () => Promise<boolean>;
}) {
  const [confirming, setConfirming] = useState(false);
  const created = when(item.created_at);
  const reverted = when(item.reverted_at);
  const sensitive = item.sensitive === true || item.redacted === true;
  const canRevert = item.revertible === true && item.status === "applied";
  const title = item.title?.trim() || item.key || t("assistant-changes.untitled");
  const showKey = Boolean(item.key) && item.key !== title;
  const hasValues = item.before !== undefined || item.after !== undefined;

  useEffect(() => {
    if (!canRevert) setConfirming(false);
  }, [canRevert]);

  const confirmRevert = async () => {
    if (await onRevert()) setConfirming(false);
  };

  return (
    <li className="flex min-w-0 flex-col gap-2 px-4 py-3" data-setting-change-id={item.id} data-setting-change-status={item.status}>
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-submeta text-ink-3">
        {created && <time dateTime={item.created_at}>{created}</time>}
        <span>{actorLabel(item.actor)}</span>
        {item.scope && (
          <Pill tone="outline" size="sm" wrap>
            <span className="sr-only">{t("assistant-changes.scope")}: </span>
            {item.scope}
          </Pill>
        )}
        <Pill tone={statusTone(item.status)} size="sm">{statusLabel(item.status)}</Pill>
        {sensitive && <Pill tone="orange" size="sm">{t("assistant-changes.sensitive")}</Pill>}
      </div>

      <div className="min-w-0">
        <p className="break-words text-meta font-medium text-ink">{title}</p>
        {showKey && <code className="mt-0.5 block break-all text-submeta text-ink-3">{item.key}</code>}
      </div>

      {sensitive ? (
        <p className="text-label text-ink-3">{t("assistant-changes.values_redacted")}</p>
      ) : hasValues ? (
        <div className="grid min-w-0 gap-1.5 sm:grid-cols-2">
          <ChangeValue label={t("assistant-changes.before")} value={item.before} />
          <ChangeValue label={t("assistant-changes.after")} value={item.after} />
        </div>
      ) : null}

      {item.status === "failed" && item.error && (
        <p role="alert" className="break-words text-label text-red">{item.error}</p>
      )}
      {reverted && (
        <p className="text-submeta text-ink-3">{t("assistant-changes.reverted_at", { time: reverted })}</p>
      )}
      {error && <p role="alert" className="break-words text-label text-red">{error}</p>}

      {canRevert && (
        <div className="flex justify-end">
          <RowConfirm
            open={confirming}
            onCancel={() => setConfirming(false)}
            onConfirm={() => void confirmRevert()}
            confirm={t("assistant-changes.revert_confirm")}
            busy={busy}
            alignEnd
            trigger={(
              <Button tone="secondary" size="sm" disabled={disabled} onClick={() => setConfirming(true)}>
                {t("assistant-changes.revert")}
              </Button>
            )}
          />
        </div>
      )}
    </li>
  );
}

/** Permission-page history: one page at a time, with an independent inline error for each failed revert. */
export function SettingChangesPanel({ manager }: { manager?: string }) {
  const [items, setItems] = useState<SettingChangeItem[]>([]);
  const [nextCursor, setNextCursor] = useState<string | undefined>();
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [error, setError] = useState("");
  const [moreError, setMoreError] = useState("");
  const [revertingId, setRevertingId] = useState<string | null>(null);
  const [rowErrors, setRowErrors] = useState<Record<string, string>>({});
  const version = useRef(0);

  const loadInitial = useCallback(async () => {
    const at = ++version.current;
    setLoading(true);
    setLoadingMore(false);
    setError("");
    setMoreError("");
    try {
      const response = await listSettingChanges(manager);
      if (at !== version.current) return;
      setItems(Array.isArray(response.items) ? response.items : []);
      setNextCursor(typeof response.next_cursor === "string" ? response.next_cursor : undefined);
    } catch (e) {
      if (at !== version.current) return;
      setError(t("assistant-changes.load_failed", { error: errorText(e) }));
    } finally {
      if (at === version.current) setLoading(false);
    }
  }, [manager]);

  useEffect(() => {
    void loadInitial();
    return () => { version.current++; };
  }, [loadInitial]);

  const loadMore = async () => {
    const before = nextCursor;
    if (!before || loadingMore || loading) return;
    const at = version.current;
    setLoadingMore(true);
    setMoreError("");
    try {
      const response = await listSettingChanges(manager, before);
      if (at !== version.current) return;
      const incoming = Array.isArray(response.items) ? response.items : [];
      setItems((current) => {
        const seen = new Set(current.map((item) => item.id));
        return [...current, ...incoming.filter((item) => !seen.has(item.id))];
      });
      setNextCursor(typeof response.next_cursor === "string" ? response.next_cursor : undefined);
    } catch (e) {
      if (at === version.current) setMoreError(t("assistant-changes.load_failed", { error: errorText(e) }));
    } finally {
      if (at === version.current) setLoadingMore(false);
    }
  };

  const revert = async (item: SettingChangeItem): Promise<boolean> => {
    if (revertingId) return false;
    setRevertingId(item.id);
    setRowErrors((current) => {
      if (!current[item.id]) return current;
      const next = { ...current };
      delete next[item.id];
      return next;
    });
    try {
      const response = await revertSettingChange(manager, item.id);
      const updated = response?.item?.id ? response.item : { ...item, status: "reverted" as const };
      setItems((current) => current.map((candidate) => candidate.id === item.id ? { ...candidate, ...updated } : candidate));
      return true;
    } catch (e) {
      const message = t("assistant-changes.revert_failed", { error: errorText(e) });
      setRowErrors((current) => ({ ...current, [item.id]: message }));
      return false;
    } finally {
      setRevertingId(null);
    }
  };

  return (
    <Group
      anchor="setting-changes"
      title={t("assistant-changes.title")}
      footer={t("assistant-changes.footer")}
      right={(
        <Button tone="quiet" size="sm" icon="retry" disabled={loading} onClick={() => void loadInitial()}>
          {t("assistant-changes.refresh")}
        </Button>
      )}
    >
      {loading && <div className="px-4 py-3"><Loading /></div>}
      {!loading && error && (
        <RowFailed text={error} retry={t("assistant-changes.retry")} onRetry={() => void loadInitial()} />
      )}
      {!loading && !error && items.length === 0 && (
        <p className="px-4 py-3 text-label text-ink-3">{t("assistant-changes.empty")}</p>
      )}
      {!loading && !error && items.length > 0 && (
        <ul className="m-0 list-none divide-y divide-line p-0" data-setting-changes="">
          {items.map((item) => (
            <ChangeRow
              key={item.id}
              item={item}
              busy={revertingId === item.id}
              disabled={revertingId !== null && revertingId !== item.id}
              error={rowErrors[item.id]}
              onRevert={() => revert(item)}
            />
          ))}
        </ul>
      )}
      {!loading && !error && moreError && (
        <RowFailed text={moreError} retry={t("assistant-changes.retry")} onRetry={() => void loadMore()} />
      )}
      {!loading && !error && nextCursor && (
        <div className="flex justify-center border-t border-line px-4 py-3">
          <Button tone="secondary" size="sm" busy={loadingMore} disabled={loadingMore} onClick={() => void loadMore()}>
            {t("assistant-changes.load_more")}
          </Button>
        </div>
      )}
    </Group>
  );
}
