// Conversation & direction notes (#10086, #40579, docs/assistant/unified-entry.md "Direction notes"): what the owner
// writes for each pinned conversation or current direction — its rules, the readings that prove progress, its terms.
// The hub gives them to that conversation as part of its own instructions and to the Agents newly started for it; no
// other chat sees them. The list combines GET /api/v1/assistant/leaders with pinned ordinary conversations
// (`pinned_conversations`), deduplicated, reading each pinned chat's notes via GET /assistant/directions/{id} (falling
// back to empty notes on legacy 404); a save PUTs …/directions/{id}/notes, one conversation at a time.
import { useEffect, useRef, useState } from "react";
import { t } from "../../i18n";
import { api, ApiError, enc, errorText } from "../../lib/api";
import { parseConversationPins } from "../../lib/assistant-conversation-pins";
import { isBackgroundSupervisor } from "../../lib/background-supervisor";
import { ago } from "../../lib/format";
import type { AssistantInfo } from "../../lib/types";
import { Button, cx, Loading, toast } from "../../ui/atoms";
import { Group, Row, settingsFieldClass } from "./SettingsParts";
import { textareaClass } from "../assistant/parts";

/** The hub keeps at most this many characters (directionNotesMost). */
export const DIRECTION_NOTES_MAX = 4000;

export type DirectionAutoReviewPolicy = "" | "off" | "on_demand" | "before_leader";

export interface DirectionNotesEntry {
  id: string;
  name?: string;
  title?: string;
  project?: string;
  ended?: boolean;
  notes?: string;
  notes_at?: string;
  auto_review_policy?: DirectionAutoReviewPolicy;
  /** Non-empty when reading this entry's notes failed with a transient error (not 404/405); disables saving until reloaded. */
  load_error?: string;
}

/** The hub calls; tests swap them. */
export interface DirectionNotesDeps {
  list: () => Promise<DirectionNotesEntry[]>;
  save: (id: string, notes: string) => Promise<string>;
  savePolicy?: (id: string, policy: DirectionAutoReviewPolicy) => Promise<DirectionAutoReviewPolicy>;
  /** Reloads a single pinned conversation's notes after a transient load failure. */
  reload?: (id: string, fallbackTitle?: string) => Promise<DirectionNotesEntry>;
}

async function readPinnedConversationNotes(
  scoped: typeof api,
  id: string,
  fallbackTitle?: string,
): Promise<DirectionNotesEntry> {
  try {
    const detail = await scoped<{
      name?: string;
      project?: string;
      notes?: string;
      notes_at?: string | null;
      auto_review_policy?: DirectionAutoReviewPolicy;
    }>(`/assistant/directions/${enc(id)}`);
    return {
      id,
      name: detail?.name?.trim() || undefined,
      title: fallbackTitle,
      project: detail?.project?.trim() || undefined,
      notes: typeof detail?.notes === "string" ? detail.notes : "",
      notes_at: typeof detail?.notes_at === "string" && detail.notes_at ? detail.notes_at : undefined,
      auto_review_policy: detail?.auto_review_policy ?? "",
    };
  } catch (e) {
    if (e instanceof ApiError && (e.status === 404 || e.status === 405)) {
      return { id, title: fallbackTitle, notes: "" };
    }
    return { id, title: fallbackTitle, load_error: errorText(e) };
  }
}

async function listDirectionsAndPinnedConversations(scoped: typeof api): Promise<DirectionNotesEntry[]> {
  const leadersRes = await scoped<{ leaders?: DirectionNotesEntry[] }>("/assistant/leaders");
  const leaders = leadersRes.leaders ?? [];
  const seen = new Set(leaders.filter((d) => d.id && !d.ended).map((d) => d.id));

  let assistant: AssistantInfo | null = null;
  try {
    assistant = await scoped<AssistantInfo>("/assistant");
  } catch {
    return leaders;
  }
  const pins = parseConversationPins(assistant?.pinned_conversations).filter(
    (pin) =>
      pin.conversation_id
      && pin.conversation_id !== assistant?.main
      && !isBackgroundSupervisor(assistant, pin.conversation_id)
      && !seen.has(pin.conversation_id),
  );
  if (!pins.length) return leaders;

  const titleById = new Map<string, string>();
  for (const conv of assistant?.conversations ?? []) {
    if (conv.session_id && !conv.deleted && !conv.archived && conv.title?.trim()) {
      titleById.set(conv.session_id, conv.title.trim());
    }
  }
  const pinnedEntries = await Promise.all(
    pins.map((pin) => readPinnedConversationNotes(scoped, pin.conversation_id, titleById.get(pin.conversation_id))),
  );
  return [...leaders, ...pinnedEntries];
}

export function directionNotesDeps(scoped: typeof api = api): DirectionNotesDeps {
  return {
    list: () => listDirectionsAndPinnedConversations(scoped),
    save: async (id, notes) => (await scoped<{ notes?: string }>(`/assistant/directions/${enc(id)}/notes`, { method: "PUT", json: { notes } })).notes ?? "",
    savePolicy: async (id, policy) =>
      (await scoped<{ auto_review_policy?: DirectionAutoReviewPolicy }>(`/assistant/directions/${enc(id)}/auto-review-policy`, {
        method: "PUT",
        json: { auto_review_policy: policy },
      })).auto_review_policy ?? "",
    reload: (id, fallbackTitle) => readPinnedConversationNotes(scoped, id, fallbackTitle),
  };
}

export function DirectionNotes({ deps, onOpenPermissions }: { deps: DirectionNotesDeps; onOpenPermissions?: () => void }) {
  const [state, setState] = useState<{ deps: DirectionNotesDeps; list: DirectionNotesEntry[] | null; error: string }>({
    deps,
    list: null,
    error: "",
  });
  const [reloadTick, setReloadTick] = useState(0);
  const list = state.deps === deps ? state.list : null;
  const error = state.deps === deps ? state.error : "";
  useEffect(() => {
    let live = true;
    setState((prev) => (prev.deps === deps && prev.list === null && prev.error === "" ? prev : { deps, list: null, error: "" }));
    deps.list().then(
      (all) => live && setState({ deps, list: all.filter((d) => d.id && !d.ended), error: "" }),
      (e) => live && setState({ deps, list: [], error: errorText(e) }),
    );
    return () => { live = false; };
  }, [deps, reloadTick]);
  return (
    <Group anchor="direction-notes" title={t("settings-directionnotes.title")} footer={t("settings-directionnotes.footer")}>
      {onOpenPermissions && (
        <Row anchor="direction-permissions" label={t("settings-directionnotes.permissions")} hint={<span className="whitespace-normal">{t("settings-directionnotes.permissions_hint")}</span>} wrapHint onClick={onOpenPermissions} />
      )}
      {list === null ? (
        <div className="px-4 py-4"><Loading /></div>
      ) : list.length === 0 ? (
        <p className="px-4 py-4 text-label leading-relaxed text-ink-3">
          {error ? t("settings-directionnotes.load_failed", { error }) : t("settings-directionnotes.empty")}
        </p>
      ) : (
        list.map((d) => <DirectionNotesRow key={d.id} entry={d} deps={deps} onRetryAll={() => setReloadTick((n) => n + 1)} />)
      )}
    </Group>
  );
}

function DirectionNotesRow({ entry, deps, onRetryAll }: { entry: DirectionNotesEntry; deps: DirectionNotesDeps; onRetryAll: () => void }) {
  const [current, setCurrent] = useState(entry);
  const name = current.name?.trim() || current.title?.trim() || current.id;
  const [base, setBase] = useState(current.notes ?? "");
  const [text, setText] = useState(current.notes ?? "");
  const [at, setAt] = useState(current.notes_at);
  const [busy, setBusy] = useState(false);
  const [reloading, setReloading] = useState(false);
  const [policy, setPolicy] = useState<DirectionAutoReviewPolicy>(current.auto_review_policy ?? "");
  const [policyBusy, setPolicyBusy] = useState(false);
  const mountedRef = useRef(true);
  const depsRef = useRef(deps);
  depsRef.current = deps;
  const textRef = useRef(text);
  const policyRef = useRef(policy);
  const busyRef = useRef(false);
  const policyBusyRef = useRef(false);
  const saveSeqRef = useRef(0);
  const policySeqRef = useRef(0);
  useEffect(() => {
    mountedRef.current = true;
    return () => { mountedRef.current = false; };
  }, []);
  const loadError = current.load_error ?? "";
  const changed = !loadError && text !== base;
  const over = [...text].length > DIRECTION_NOTES_MAX;
  const onRetry = async () => {
    if (reloading) return;
    const reload = depsRef.current.reload;
    if (!reload) {
      onRetryAll();
      return;
    }
    const activeDeps = depsRef.current;
    setReloading(true);
    try {
      const next = await reload(current.id, current.title);
      if (!mountedRef.current || depsRef.current !== activeDeps) return;
      setCurrent(next);
      if (!next.load_error) {
        const loaded = next.notes ?? "";
        setBase(loaded);
        textRef.current = loaded;
        setText(loaded);
        setAt(next.notes_at);
        const nextPolicy = next.auto_review_policy ?? "";
        policyRef.current = nextPolicy;
        setPolicy(nextPolicy);
      }
    } catch (e) {
      if (!mountedRef.current || depsRef.current !== activeDeps) return;
      setCurrent((prev) => ({ ...prev, load_error: errorText(e) }));
    } finally {
      if (mountedRef.current) setReloading(false);
    }
  };
  const changePolicy = async (next: DirectionAutoReviewPolicy) => {
    const savePolicy = depsRef.current.savePolicy;
    if (!savePolicy || policyBusyRef.current || next === policyRef.current) return;
    const activeDeps = depsRef.current;
    const prev = policyRef.current;
    const seq = ++policySeqRef.current;
    policyBusyRef.current = true;
    policyRef.current = next;
    setPolicy(next);
    setPolicyBusy(true);
    try {
      const kept = await savePolicy(current.id, next);
      if (!mountedRef.current || depsRef.current !== activeDeps || seq !== policySeqRef.current) return;
      policyRef.current = kept;
      setPolicy(kept);
      toast(t("settings-directionnotes.policy_saved", { name }), "ok");
    } catch (e) {
      if (!mountedRef.current || depsRef.current !== activeDeps || seq !== policySeqRef.current) return;
      policyRef.current = prev;
      setPolicy(prev);
      toast(t("settings-directionnotes.policy_save_failed", { error: errorText(e) }), "error");
    } finally {
      if (seq === policySeqRef.current) {
        policyBusyRef.current = false;
        if (mountedRef.current) setPolicyBusy(false);
      }
    }
  };
  const save = async () => {
    const submitted = textRef.current;
    if (loadError || busyRef.current || submitted === base || [...submitted].length > DIRECTION_NOTES_MAX) return;
    const activeDeps = depsRef.current;
    const seq = ++saveSeqRef.current;
    busyRef.current = true;
    setBusy(true);
    try {
      const kept = await activeDeps.save(current.id, submitted);
      if (!mountedRef.current || depsRef.current !== activeDeps || seq !== saveSeqRef.current) return;
      setBase(kept);
      if (textRef.current === submitted) {
        textRef.current = kept;
        setText(kept);
      }
      setAt(kept ? new Date().toISOString() : undefined);
      toast(t("settings-directionnotes.saved", { name }), "ok");
    } catch (e) {
      if (!mountedRef.current || depsRef.current !== activeDeps || seq !== saveSeqRef.current) return;
      toast(t("settings-directionnotes.save_failed", { error: errorText(e) }), "error");
    } finally {
      if (seq === saveSeqRef.current) {
        busyRef.current = false;
        if (mountedRef.current) setBusy(false);
      }
    }
  };
  const meta = [current.project ? t("settings-directionnotes.project", { name: current.project }) : "", at && base ? t("settings-directionnotes.edited", { when: ago(at) }) : ""]
    .filter(Boolean).join(" · ");
  return (
    <div className="px-4 py-3" data-direction={current.id}>
      <div className="mb-2 flex items-center gap-2">
        <span className="min-w-0 flex-1 truncate text-meta font-medium text-ink">{name}</span>
        {meta && <span className="shrink-0 truncate text-submeta text-ink-3">{meta}</span>}
      </div>
      {loadError ? (
        <div role="alert" data-direction-load-error={current.id} className="flex items-center gap-3 rounded-control border border-line bg-field px-3 py-2.5">
          <span className="min-w-0 flex-1 text-label text-red">
            {t("settings-directionnotes.load_failed", { error: loadError })}
          </span>
          <Button size="sm" tone="secondary" busy={reloading} disabled={reloading} data-direction-retry={current.id} onClick={() => void onRetry()}>
            {t("sidebar.retry")}
          </Button>
        </div>
      ) : (
        <>
          <textarea
            className={cx(textareaClass, "min-h-20")}
            rows={4}
            value={text}
            aria-label={t("settings-directionnotes.title") + " · " + name}
            placeholder={t("settings-directionnotes.placeholder")}
            onChange={(e) => {
              const next = e.target.value;
              textRef.current = next;
              setText(next);
            }}
          />
          <div className="mt-2 flex items-center gap-3">
            <span className={cx("min-w-0 flex-1 text-submeta tabular-nums", over ? "text-red" : "text-ink-3")}>
              {changed || over ? t("settings-directionnotes.count", { count: [...text].length, max: DIRECTION_NOTES_MAX }) : ""}
            </span>
            {changed && <Button tone="quiet" disabled={busy} onClick={() => { if (busyRef.current) return; textRef.current = base; setText(base); }}>{t("settings-assistantsettings.revert")}</Button>}
            <Button tone="primary" busy={busy} disabled={busy || !changed || over} onClick={() => void save()}>{t("common.save")}</Button>
          </div>
          {deps.savePolicy && (
            <div className="mt-2 flex items-center gap-3">
              <span className="min-w-0 flex-1 text-submeta text-ink-3">{t("settings-directionnotes.auto_review_policy")}</span>
              <select
                className={settingsFieldClass}
                aria-label={t("settings-directionnotes.auto_review_policy") + " · " + name}
                value={policy}
                disabled={policyBusy}
                onChange={(e) => void changePolicy(e.target.value as DirectionAutoReviewPolicy)}
              >
                <option value="">{t("settings-directionnotes.policy_inherit")}</option>
                <option value="off">{t("settings-directionnotes.policy_off")}</option>
                <option value="on_demand">{t("settings-directionnotes.policy_on_demand")}</option>
                <option value="before_leader">{t("settings-directionnotes.policy_before_leader")}</option>
              </select>
            </div>
          )}
        </>
      )}
    </div>
  );
}
