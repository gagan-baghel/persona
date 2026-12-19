// Settings › Notifications › Auto-quiet reminders (attention decay):
// Reuses GET / PUT /api/v1/assistant/attention's `decay` field to let owners opt in to folding
// repeatedly ignored ordinary reminders (never urgent, critical, or system notices), choose
// suggest-only vs automatic folding and delivery style (held vs silent), inspect recorded
// categories with ignore rates, and restore any category to baseline in one click — even after
// turning the master switch off.
//
// Older hubs without `decay` or with `decay.available === false` quietly hide this card without
// disturbing the rest of Settings › Notifications. Read-only / answer-only sessions lock controls
// honestly and roll back on HTTP 403. Every read/write is fenced by credential generation + token,
// selected assistant, monotonic sequence number, and mount guard to prevent cross-login or
// cross-assistant leakage, double-click races, and ABA overwrites.
import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { t } from "../../i18n";
import {
  ApiError,
  credentialOwner,
  errorText,
  getToken,
  isAbort,
  subscribeCredentialOwner,
} from "../../lib/api";
import { shownManager, useShownManager } from "../../lib/manager-choice";
import {
  getAttention,
  updateAttentionDecay,
  type AttentionAuthContext,
  type AttentionDecayCategory,
  type AttentionDecayDelivery,
  type AttentionDecayMode,
  type AttentionDecayState,
  type AttentionDecayUpdate,
  type AttentionReply,
} from "../../lib/space-entries";
import { getState, useStore } from "../../lib/store";
import { Button, cx, Pill, toast, type PillTone } from "../../ui/atoms";
import { Icon, type IconName } from "../../ui/icons";
import { onSegmentKey, SegmentedTrack } from "../../ui/Segmented";
import { Group, Row, SettingMetaBadge, Switch } from "./SettingsParts";

type LoadedDecay = {
  gen: string;
  token: string;
  manager: string;
  canWrite: boolean;
  decay: AttentionDecayState;
};

type SavingOp = "toggle" | "mode" | "delivery" | { restore: string } | null;

function categoryId(c: Pick<AttentionDecayCategory, "source_key" | "kind">): string {
  return `${c.source_key}:${c.kind}`;
}

function normalizeMode(mode: string | undefined): AttentionDecayMode {
  return mode === "apply" ? "apply" : "suggest";
}

function normalizeDelivery(delivery: string | undefined): AttentionDecayDelivery {
  return delivery === "silent" ? "silent" : "held";
}

function normalizeDecay(raw: AttentionDecayState | undefined | null): AttentionDecayState | null {
  if (!raw || raw.available !== true) return null;
  return {
    available: true,
    recording: Boolean(raw.recording),
    enabled: Boolean(raw.enabled),
    mode: normalizeMode(raw.mode),
    delivery: normalizeDelivery(raw.delivery),
    min_resolved: typeof raw.min_resolved === "number" && raw.min_resolved > 0 ? raw.min_resolved : 4,
    ignore_threshold:
      typeof raw.ignore_threshold === "number" && raw.ignore_threshold > 0 && raw.ignore_threshold <= 1
        ? raw.ignore_threshold
        : 0.8,
    categories: Array.isArray(raw.categories) ? raw.categories : [],
  };
}

function isForbidden(err: unknown): boolean {
  if (err instanceof ApiError) return err.status === 403;
  return typeof err === "object" && err !== null && "status" in err && (err as { status?: unknown }).status === 403;
}

function categoryTitle(category: Pick<AttentionDecayCategory, "source_key" | "kind">): string {
  if (category.source_key === "assistant" && category.kind === "notify_user") {
    return t("settings-notifications.decay_cat_assistant_notify");
  }
  if (category.source_key === "assistant" && category.kind === "routine_push") {
    return t("settings-notifications.decay_cat_assistant_routine");
  }
  if (category.source_key === "schedule" && category.kind === "notify_user") {
    return t("settings-notifications.decay_cat_schedule_notify");
  }
  if (category.source_key === "schedule" && category.kind === "routine_push") {
    return t("settings-notifications.decay_cat_schedule_routine");
  }
  const sourceLabel =
    category.source_key === "assistant"
      ? t("settings-notifications.decay_source_assistant")
      : category.source_key === "schedule"
        ? t("settings-notifications.decay_source_schedule")
        : category.source_key.replaceAll("_", " ");
  const kindLabel =
    category.kind === "notify_user"
      ? t("settings-notifications.decay_kind_notify")
      : category.kind === "routine_push"
        ? t("settings-notifications.decay_kind_routine")
        : category.kind.replaceAll("_", " ");
  return t("settings-notifications.decay_cat_fallback", { source: sourceLabel, kind: kindLabel });
}

function categoryStatus(category: AttentionDecayCategory): { label: string; tone?: PillTone } {
  if (category.restored) {
    return { label: t("settings-notifications.decay_status_restored"), tone: "green" };
  }
  switch (category.action) {
    case "held":
      return { label: t("settings-notifications.decay_status_held"), tone: "orange" };
    case "silent":
      return { label: t("settings-notifications.decay_status_silent"), tone: "orange" };
    case "suggest":
      return { label: t("settings-notifications.decay_status_suggest"), tone: "accent" };
    default:
      return { label: t("settings-notifications.decay_status_normal") };
  }
}

function categorySummary(category: AttentionDecayCategory): string {
  const ignored = Math.max(0, (category.dismissed ?? 0) + (category.timeout ?? 0));
  const resolved = Math.max(0, category.resolved ?? 0);
  const rate =
    typeof category.ignore_rate === "number" && Number.isFinite(category.ignore_rate)
      ? Math.round(Math.max(0, Math.min(1, category.ignore_rate)) * 100)
      : null;
  const stats =
    rate !== null && resolved > 0
      ? t("settings-notifications.decay_cat_stats", { rate, ignored, resolved })
      : t("settings-notifications.decay_cat_gathering", { presented: Math.max(0, category.presented ?? 0) });
  return category.restored
    ? `${stats} · ${t("settings-notifications.decay_cat_restored_note")}`
    : stats;
}

function DecaySegmented<T extends string>({
  label,
  value,
  options,
  disabled,
  onChange,
}: {
  label: string;
  value: T;
  options: readonly { value: T; label: string; testId: string }[];
  disabled?: boolean;
  onChange: (value: T) => void;
}) {
  return (
    <SegmentedTrack
      role="radiogroup"
      label={label}
      className={cx("inline-flex max-w-full gap-0.5 rounded-control p-0.5 max-sm:w-full", disabled && "opacity-60")}
      thumbClassName="rounded-control"
    >
      {options.map((option, idx) => {
        const selected = value === option.value;
        return (
          <button
            key={option.value}
            type="button"
            role="radio"
            disabled={disabled}
            tabIndex={selected ? 0 : -1}
            aria-checked={selected}
            data-selected={selected}
            data-testid={option.testId}
            onClick={() => {
              if (!disabled && !selected) onChange(option.value);
            }}
            onKeyDown={(e) =>
              onSegmentKey(e, idx, options.length, (next) => {
                const target = options[next];
                if (target && !disabled && target.value !== value) onChange(target.value);
              })
            }
            className={cx(
              "relative z-1 min-h-7 flex-1 whitespace-nowrap rounded-control px-3 py-1 text-label transition-colors duration-150 disabled:cursor-default pointer-coarse:min-h-9",
              selected ? "font-medium text-ink" : "text-ink-3 hover:text-ink-2",
            )}
          >
            {option.label}
          </button>
        );
      })}
    </SegmentedTrack>
  );
}

function DecayOptionRow({
  icon,
  anchor,
  label,
  hint,
  children,
}: {
  icon: IconName;
  anchor: string;
  label: string;
  hint: string;
  children: React.ReactNode;
}) {
  return (
    <div
      data-row=""
      data-settings-row={anchor}
      className="flex flex-col items-stretch gap-3 px-4 py-2.5 sm:flex-row sm:items-center"
    >
      <div className="flex min-w-0 flex-1 items-center gap-3">
        <span className="flex size-7 shrink-0 items-center justify-center rounded-control bg-inset text-ink-2 shadow-hairline">
          <Icon name={icon} size={14} />
        </span>
        <div className="min-w-0 flex-1">
          <div data-row-label="" className="truncate text-meta text-ink">
            {label}
          </div>
          <div data-row-hint="" className="mt-0.5 whitespace-normal break-words text-submeta leading-snug text-ink-3">
            {hint}
          </div>
        </div>
      </div>
      <div className="flex min-w-0 shrink-0 items-center max-sm:w-full">{children}</div>
    </div>
  );
}

export function AttentionDecaySettings() {
  const readOnlySession = useStore((s) => s.readOnlySession);
  const credential = useSyncExternalStore(subscribeCredentialOwner, credentialOwner);
  const manager = useShownManager();
  const [loaded, setLoaded] = useState<LoadedDecay | null>(null);
  const [saving, setSaving] = useState<SavingOp>(null);

  const mountedRef = useRef(true);
  const seqRef = useRef(0);
  const inFlightRef = useRef(false);
  const abortRef = useRef<AbortController | null>(null);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      seqRef.current += 1;
      inFlightRef.current = false;
      abortRef.current?.abort();
    };
  }, []);

  useEffect(() => {
    const gen = credential;
    const token = getToken();
    const mySeq = ++seqRef.current;
    inFlightRef.current = false;
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    setSaving(null);

    const isCurrentContext = () =>
      mountedRef.current && credentialOwner() === gen && getToken() === token && shownManager() === manager;
    const auth: AttentionAuthContext = {
      token: token || undefined,
      tokenOwner: gen,
      manager,
      isAuthContextCurrent: isCurrentContext,
    };

    void getAttention(controller.signal, auth).then(
      (reply: AttentionReply) => {
        if (!isCurrentContext() || seqRef.current !== mySeq) return;
        const decay = normalizeDecay(reply?.decay);
        if (!decay) {
          setLoaded(null);
          return;
        }
        setLoaded({
          gen,
          token,
          manager,
          canWrite: reply.can_write !== false,
          decay,
        });
      },
      () => {
        // Older hubs without the route/field or transient unreachability stay quietly hidden
        // so the rest of Settings › Notifications remains undisturbed.
        if (!isCurrentContext() || seqRef.current !== mySeq) return;
        setLoaded(null);
      },
    );

    return () => {
      seqRef.current += 1;
      controller.abort();
    };
  }, [credential, manager]);

  const snapshot = loaded && loaded.gen === credential && loaded.manager === manager ? loaded : null;
  if (!snapshot) return null;

  const { decay } = snapshot;
  const canWrite = snapshot.canWrite && !readOnlySession && !getState().readOnlySession;
  const busy = saving !== null;
  const mode = normalizeMode(decay.mode);
  const delivery = normalizeDelivery(decay.delivery);
  const thresholdPercent = Math.round(decay.ignore_threshold * 100);
  const showCategories = decay.enabled || decay.categories.length > 0;

  const commit = async (
    patch: AttentionDecayUpdate,
    optimistic: (prev: AttentionDecayState) => AttentionDecayState,
    op: Exclude<SavingOp, null>,
    successToast?: string,
  ) => {
    if (!canWrite || inFlightRef.current) return;
    const gen = snapshot.gen;
    const token = snapshot.token;
    const targetManager = snapshot.manager;
    const isCurrentContext = () =>
      mountedRef.current && credentialOwner() === gen && getToken() === token && shownManager() === targetManager;
    // Synchronous live credential and assistant verification BEFORE optimistic mutation or PUT dispatch.
    if (!isCurrentContext()) return;

    const mySeq = ++seqRef.current;
    inFlightRef.current = true;
    abortRef.current?.abort();
    const previous = snapshot;

    setSaving(op);
    setLoaded((current) =>
      current && current.gen === gen && current.manager === targetManager
        ? { ...current, decay: optimistic(current.decay) }
        : current,
    );

    const auth: AttentionAuthContext = {
      token: token || undefined,
      tokenOwner: gen,
      manager: targetManager,
      isAuthContextCurrent: isCurrentContext,
    };

    try {
      const reply = await updateAttentionDecay(patch, auth);
      if (!isCurrentContext() || seqRef.current !== mySeq) return;
      const nextDecay = normalizeDecay(reply?.decay);
      setLoaded((current) => {
        if (!current || current.gen !== gen || current.manager !== targetManager) return current;
        return {
          ...current,
          canWrite: reply?.can_write !== false,
          decay: nextDecay ?? current.decay,
        };
      });
      if (successToast) toast(successToast, "ok");
    } catch (e) {
      if (!isCurrentContext() || seqRef.current !== mySeq) return;
      if (isAbort(e)) {
        setLoaded((current) => (current && current.gen === gen && current.manager === targetManager ? previous : current));
        return;
      }
      if (isForbidden(e)) {
        setLoaded((current) =>
          current && current.gen === gen && current.manager === targetManager
            ? { ...previous, canWrite: false }
            : current,
        );
        toast(t("settings-notifications.decay_readonly_error"), "error");
        return;
      }
      setLoaded((current) => (current && current.gen === gen && current.manager === targetManager ? previous : current));
      toast(t("settings-notifications.save_failed", { error: errorText(e) }), "error");
    } finally {
      if (seqRef.current === mySeq) {
        inFlightRef.current = false;
        if (isCurrentContext()) setSaving(null);
      }
    }
  };

  const handleToggle = (enabled: boolean) => {
    void commit(
      { enabled },
      (prev) => ({
        ...prev,
        enabled,
        recording: enabled ? true : prev.recording,
      }),
      "toggle",
    );
  };

  const handleMode = (nextMode: AttentionDecayMode) => {
    void commit({ mode: nextMode }, (prev) => ({ ...prev, mode: nextMode }), "mode");
  };

  const handleDelivery = (nextDelivery: AttentionDecayDelivery) => {
    void commit({ delivery: nextDelivery }, (prev) => ({ ...prev, delivery: nextDelivery }), "delivery");
  };

  const handleRestore = (category: AttentionDecayCategory) => {
    const key = categoryId(category);
    const title = categoryTitle(category);
    void commit(
      { restore: { source_key: category.source_key, kind: category.kind } },
      (prev) => ({
        ...prev,
        categories: prev.categories.map((item) =>
          categoryId(item) === key ? { ...item, restored: true, action: "none" } : item,
        ),
      }),
      { restore: key },
      t("settings-notifications.decay_restored_toast", { category: title }),
    );
  };

  const switchLabel = t("settings-notifications.decay_toggle");

  return (
    <Group
      anchor="attention-decay"
      title={t("settings-notifications.decay_title")}
      right={<SettingMetaBadge kind="synced" />}
      collapsible
    >
      <Row
        icon="filter"
        anchor="attention-decay-enabled"
        label={switchLabel}
        hint={t("settings-notifications.decay_toggle_hint")}
        wrapHint
      >
        <Switch
          on={decay.enabled}
          onChange={handleToggle}
          disabled={!canWrite || busy}
          label={switchLabel}
        />
      </Row>

      {!canWrite && (
        <div
          data-attention-decay-readonly=""
          role="status"
          className="flex items-start gap-2.5 bg-inset px-4 py-2.5 text-submeta leading-snug text-ink-2"
        >
          <Icon name="shield" size={14} className="mt-0.5 shrink-0 text-ink-3" />
          <span>{t("settings-notifications.decay_readonly_notice")}</span>
        </div>
      )}

      {decay.enabled && (
        <>
          <DecayOptionRow
            icon="sliders"
            anchor="attention-decay-mode"
            label={t("settings-notifications.decay_mode")}
            hint={t(
              mode === "apply"
                ? "settings-notifications.decay_mode_apply_hint"
                : "settings-notifications.decay_mode_suggest_hint",
            )}
          >
            <DecaySegmented<AttentionDecayMode>
              label={t("settings-notifications.decay_mode")}
              value={mode}
              disabled={!canWrite || busy}
              options={[
                {
                  value: "suggest",
                  label: t("settings-notifications.decay_mode_suggest"),
                  testId: "attention-decay-mode-suggest",
                },
                {
                  value: "apply",
                  label: t("settings-notifications.decay_mode_apply"),
                  testId: "attention-decay-mode-apply",
                },
              ]}
              onChange={handleMode}
            />
          </DecayOptionRow>

          <DecayOptionRow
            icon="bellOff"
            anchor="attention-decay-delivery"
            label={t("settings-notifications.decay_delivery")}
            hint={t(
              delivery === "silent"
                ? "settings-notifications.decay_delivery_silent_hint"
                : "settings-notifications.decay_delivery_held_hint",
            )}
          >
            <DecaySegmented<AttentionDecayDelivery>
              label={t("settings-notifications.decay_delivery")}
              value={delivery}
              disabled={!canWrite || busy}
              options={[
                {
                  value: "held",
                  label: t("settings-notifications.decay_delivery_held"),
                  testId: "attention-decay-delivery-held",
                },
                {
                  value: "silent",
                  label: t("settings-notifications.decay_delivery_silent"),
                  testId: "attention-decay-delivery-silent",
                },
              ]}
              onChange={handleDelivery}
            />
          </DecayOptionRow>
        </>
      )}

      {showCategories && (
        <>
          <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5 bg-inset px-4 py-2">
            <span className="text-label font-medium text-ink-2">
              {t("settings-notifications.decay_categories_title")}
            </span>
            <span className="text-submeta text-ink-3">
              {t("settings-notifications.decay_threshold_summary", {
                min: decay.min_resolved,
                threshold: thresholdPercent,
              })}
            </span>
          </div>

          {decay.categories.length === 0 ? (
            <div data-attention-decay-empty="" className="px-4 py-3 text-submeta leading-relaxed text-ink-3">
              {t("settings-notifications.decay_categories_empty", {
                min: decay.min_resolved,
                threshold: thresholdPercent,
              })}
            </div>
          ) : (
            decay.categories.map((category) => {
              const key = categoryId(category);
              const title = categoryTitle(category);
              const status = categoryStatus(category);
              const restoringThis = typeof saving === "object" && saving !== null && saving.restore === key;
              return (
                <div
                  key={key}
                  data-attention-decay-category={key}
                  className="flex flex-col gap-2.5 px-4 py-3 sm:flex-row sm:items-center sm:justify-between"
                >
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="text-meta font-medium text-ink">{title}</span>
                      <Pill tone={status.tone}>{status.label}</Pill>
                    </div>
                    <p className="mt-0.5 text-submeta leading-snug text-ink-3">
                      {categorySummary(category)}
                    </p>
                  </div>
                  {!category.restored && (
                    <div className="flex shrink-0 items-center sm:justify-end">
                      <Button
                        size="sm"
                        tone="secondary"
                        icon="undo"
                        busy={restoringThis}
                        disabled={!canWrite || busy}
                        testId={`attention-decay-restore-${category.source_key}-${category.kind}`}
                        aria-label={t("settings-notifications.decay_restore_aria", { category: title })}
                        onClick={() => handleRestore(category)}
                      >
                        {t("settings-notifications.decay_restore")}
                      </Button>
                    </div>
                  )}
                </div>
              );
            })
          )}
        </>
      )}
    </Group>
  );
}
