import { useEffect, useId, useRef, useState } from "react";
import { t } from "../../i18n";
import { ApiError } from "../../lib/api";
import { getReadSetting, setManualRead } from "../../lib/read-setting";
import { navigate } from "../../lib/router";
import { useStore } from "../../lib/store";
import { Button, Dialog, Loading, toast } from "../../ui/atoms";
import { DisclosureButton, DisclosurePanel } from "../../ui/Disclosure";
import { fadeInStyle } from "../../ui/motion";
import {
  AUTO_POPUP_SETTING, loadChangelog, MANUAL_READ_SETTING, prLink, safeToggle, saveAutoPopupPreference,
  settingsPath, useAutoPopupPreference, type Change, type Changelog, type ChangeKind, type Highlight, type ToggleKey,
} from "./hub-changelog";
import type { ChangelogOpening } from "./open-whats-new";

const pollDelays = [1_000, 2_000, 3_000, 4_000];

function useChangelog(open: boolean, { initial, since, lang }: ChangelogOpening) {
  const [data, setData] = useState<Changelog | null | undefined>(initial);
  const [polling, setPolling] = useState(initial?.summary_pending === true);
  const [failed, setFailed] = useState(false);
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    if (!open) return;
    const controller = new AbortController();
    const { signal } = controller;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const poll = (current: Changelog, index: number) => {
      if (signal.aborted) return;
      setPolling(current.summary_pending && index < pollDelays.length);
      if (!current.summary_pending || index >= pollDelays.length) return;
      timer = setTimeout(() => {
        void loadChangelog(since, lang, signal, true).then((next) => {
          if (signal.aborted) return;
          if (next.head_sha !== current.head_sha || next.since_sha !== current.since_sha || next.locale !== current.locale) {
            setPolling(false);
            return;
          }
          setData(next);
          poll(next, index + 1);
        }, () => poll(current, index + 1));
      }, pollDelays[index]);
    };
    if (initial) poll(initial, 0);
    else void loadChangelog(since, lang, signal).then((result) => {
      if (signal.aborted) return;
      setData(result);
      poll(result, 0);
    }, (error: unknown) => {
      if (signal.aborted) return;
      if (error instanceof ApiError && error.status === 404) setData(null);
      else setFailed(true);
    });
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [open, initial, since, lang, attempt]);

  const retry = () => {
    setFailed(false);
    setAttempt((n) => n + 1);
  };
  return { data, polling, failed, retry };
}

const changeGroups = [
  ["feature", "whats-new.features"],
  ["fix", "whats-new.fixes"],
  ["performance", "whats-new.performance"],
  ["improvement", "whats-new.improvements"],
  ["other", "whats-new.other_changes"],
] as const;

function PRLink({ item }: { item: Change | Highlight }) {
  const link = prLink(item);
  if (!link || item.pr_number === undefined) return null;
  return <a className="touch-hit shrink-0 text-label text-accent-ink underline underline-offset-2"
    href={link} target="_blank" rel="noopener noreferrer"
    aria-label={t("whats-new.pull_request", { number: item.pr_number })}>#{item.pr_number}</a>;
}

function GroupedChanges({ changes, preview = false }: { changes: Change[]; preview?: boolean }) {
  const groups = new Map<ChangeKind | "other", Change[]>();
  for (const change of changes) {
    const kind = changeGroups.find(([name]) => name === change.kind)?.[0] ?? "other";
    const group = groups.get(kind);
    if (group) group.push(change);
    else groups.set(kind, [change]);
  }
  return (
    <div className="space-y-3">
      {changeGroups.map(([kind, label]) => {
        const entries = groups.get(kind);
        if (!entries?.length) return null;
        return <section key={kind}>
          <h3 className="text-meta font-semibold text-ink">{t(label)}</h3>
          <ul className="mt-1 space-y-1">
            {(preview ? entries.slice(0, 2) : entries).map((entry, index) => <li key={index} className="flex items-baseline justify-between gap-3 text-meta text-ink-2">
              <span className="min-w-0 break-words">{entry.title}</span>
              {!preview && <PRLink item={entry} />}
            </li>)}
          </ul>
        </section>;
      })}
    </div>
  );
}

/** Every change behind the shared fold's "Show all N" (docs/design/DESIGN_SYSTEM.md 3.10.1). Under the highlights
 *  the list opens under the button; with no highlights the preview is the list's first rows, so it grows in place and
 *  the button stays its last row. */
function AllChanges({ changes, preview = false }: { changes: Change[]; preview?: boolean }) {
  const [open, setOpen] = useState(false);
  const id = useId();
  const button = <DisclosureButton kind="all" count={changes.length} open={open} onToggle={() => setOpen((o) => !o)}
    controls={id} className="self-start" />;
  if (preview) {
    return (
      <div className="flex min-w-0 flex-col gap-2">
        <div id={id}><GroupedChanges changes={changes} preview={!open} /></div>
        {button}
      </div>
    );
  }
  return (
    <div className="flex min-w-0 flex-col">
      {button}
      <DisclosurePanel open={open} id={id}><GroupedChanges changes={changes} /></DisclosurePanel>
    </div>
  );
}

function Highlights({ items, close }: { items: Highlight[]; close: () => void }) {
  const preference = useAutoPopupPreference();
  const featureDecisions = useStore((s) => s.assistant?.features);
  const [undoable, setUndoable] = useState<Partial<Record<ToggleKey, boolean>>>({});
  const [working, setWorking] = useState<{ key: ToggleKey; enabling: boolean }>();
  const pending = useRef(false);

  const toggle = async (key: ToggleKey, enable: boolean) => {
    if (pending.current) return;
    pending.current = true;
    setWorking({ key, enabling: enable });
    try {
      if (key === MANUAL_READ_SETTING) {
        await setManualRead(enable);
        if (getReadSetting().manual !== enable) throw new Error("Hub did not confirm the read preference");
      } else if (!await saveAutoPopupPreference(enable)) return;
      setUndoable((current) => ({ ...current, [key]: enable }));
    } catch {
      toast(t("whats-new.save_failed"), "error");
    } finally {
      pending.current = false;
      setWorking(undefined);
    }
  };

  return (
    <div className="space-y-2" style={fadeInStyle()}>
      {items.map((item, index) => {
        const action = item.try_it;
        const key = safeToggle(action);
        const path = settingsPath(action, featureDecisions);
        let control;
        if (key && action?.action === "toggle") {
          const enabled = key === AUTO_POPUP_SETTING
            ? preference.enabled ?? action.enabled
            : undoable[key] ?? action.enabled;
          const busy = working?.key === key;
          const undo = busy ? !working.enabling : enabled && undoable[key] === true;
          control = enabled && !undo && !busy
            ? <span className="text-label font-medium text-ink-2">{t("whats-new.enabled")}</span>
            : <Button className="pointer-coarse:min-h-11" busy={busy}
                disabled={working !== undefined || (key === AUTO_POPUP_SETTING && preference.saving)}
                onClick={() => { void toggle(key, !undo); }}>
                {t(undo ? "whats-new.undo" : "whats-new.try_it")}
              </Button>;
        } else if (path) {
          control = <Button className="pointer-coarse:min-h-11" onClick={() => { close(); navigate(path); }}>{t("whats-new.open_settings")}</Button>;
        }
        return <article key={index} className="rounded-card border border-line bg-inset px-4 py-3">
          <div className="flex items-baseline justify-between gap-3">
            <h3 className="min-w-0 break-words text-card-title font-semibold text-ink">{item.title}</h3>
            <PRLink item={item} />
          </div>
          <p className="mt-1 break-words text-meta leading-relaxed text-ink-2">{item.description}</p>
          {control && <div className="mt-2">{control}</div>}
        </article>;
      })}
    </div>
  );
}

export default function WhatsNewDialog({ open, request, onDismiss }: {
  open: boolean;
  request: ChangelogOpening;
  onDismiss: (data?: Changelog) => void;
}) {
  const { data, polling, failed, retry } = useChangelog(open, request);
  const preference = useAutoPopupPreference();
  const close = () => onDismiss(data ?? undefined);
  const disableAutoPopup = async () => {
    try {
      if (await saveAutoPopupPreference(false)) toast(t("whats-new.auto_disabled"), "ok");
    } catch {
      toast(t("whats-new.save_failed"), "error");
    }
  };
  const showOptOut = (preference.enabled ?? data?.auto_popup_enabled) === true || preference.saving;
  const highlights = data?.summary_status === "cached" ? data.highlights : [];
  return (
    <Dialog open={open} onClose={close} title={t("whats-new.title")} width={520} footer={<>
      {showOptOut && <Button tone="quiet" className="mr-auto pointer-coarse:min-h-11" busy={preference.saving}
        onClick={() => { void disableAutoPopup(); }}>{t("whats-new.disable_auto")}</Button>}
      <Button tone="primary" className="pointer-coarse:min-h-11" onClick={close}>{t("settings-hubsettings.got_it")}</Button>
    </>}>
      {data === undefined && (failed ? <div className="flex flex-wrap items-center gap-3">
        <p role="alert" className="text-meta text-ink-2">{t("whats-new.load_failed")}</p>
        <Button className="pointer-coarse:min-h-11" onClick={retry}>{t("whats-new.retry")}</Button>
      </div> : <Loading />)}
      {(data === null || (data && !data.changes.length && !highlights.length)) &&
        <p className="text-meta text-ink-2">{t("whats-new.empty")}</p>}
      {data && (highlights.length > 0 || data.changes.length > 0) && (
        <div className="space-y-3">
          {polling && <p role="status" className="text-meta text-ink-2">{t("whats-new.summary_pending")}</p>}
          {highlights.length > 0 && <Highlights items={highlights} close={close} />}
          {data.changes.length > 0 && <AllChanges changes={data.changes} preview={!highlights.length} />}
          {data.truncated && <p className="text-label text-ink-2">{t("whats-new.recent_only")}</p>}
        </div>
      )}
    </Dialog>
  );
}
