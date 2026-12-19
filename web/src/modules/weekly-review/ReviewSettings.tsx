// Settings › Integrations › Weekly review (docs/assistant/weekly-review.md "Settings"): whether Persona prepares a review on its own
// each week and when, what it may read, Review my week, and the past reviews. Off by default; every change is the whole
// settings object, saved at once (the hub answers the settings now in force).
import { useEffect, useRef, useState } from "react";
import { hubServes, useModuleStates, type ModuleSettingsProps } from "../../core/module-host";
import { formatLocale, t } from "../../i18n";
import { credentialOwner, errorText } from "../../lib/api";
import { navigate } from "../../lib/router";
import { Button, Loading, Pill, toast } from "../../ui/atoms";
import { Group, Row, RowFailed, settingsInputClass, Switch } from "../../views/settings/SettingsParts";
import { WEEKLY_REVIEW_CALL_MODES, type WeeklyReviewCallMode, type WeeklyReviewSettings, type WeeklyReviewSummary } from "../../lib/weekly-review-wire";
import { getReviewSettings, listReviews, putReviewSettings, reviewPath, startReview } from "./api";
import { weeklyReviewFeature } from "./module";

/** Monday first, as the hub numbers them (1 Monday … 7 Sunday). */
const WEEKDAYS = [1, 2, 3, 4, 5, 6, 7];

export function ReviewSettings({ manager }: ModuleSettingsProps) {
  useModuleStates();
  const active = hubServes(weeklyReviewFeature, undefined, manager);
  return (
    <div>
      {active && <ReviewOptions key={`options:${manager ?? ""}`} manager={manager} />}
      <PastReviews key={`past:${manager ?? ""}`} canStart={active} manager={manager} />
    </div>
  );
}

function ReviewOptions({ manager }: { manager?: string }) {
  const [value, setValue] = useState<WeeklyReviewSettings | null>(null);
  const [failed, setFailed] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [round, setRound] = useState(0);
  const alive = useRef(true);
  const savingRef = useRef(false);
  useEffect(() => {
    alive.current = true;
    return () => { alive.current = false; };
  }, []);
  useEffect(() => {
    let live = true;
    const owner = credentialOwner();
    getReviewSettings(manager).then(
      (v) => { if (live && credentialOwner() === owner) setValue(v); },
      (e: unknown) => { if (live && credentialOwner() === owner) setFailed(errorText(e)); },
    );
    return () => { live = false; };
  }, [round, manager]);

  const save = async (next: WeeklyReviewSettings) => {
    if (savingRef.current) return;
    const before = value;
    const owner = credentialOwner();
    const current = () => alive.current && credentialOwner() === owner;
    savingRef.current = true;
    setValue(next); // shown at once; put back if the hub refuses it
    setBusy(true);
    try {
      const saved = await putReviewSettings(next, manager);
      if (current()) setValue(saved);
    } catch (e) {
      if (current()) {
        setValue(before);
        toast(t("weekly-review.save_failed", { error: errorText(e) }), "error");
      }
    } finally {
      savingRef.current = false;
      if (alive.current) setBusy(false);
    }
  };

  return (
    <>
      <p className="mb-4 px-1 text-meta text-ink-2">{t("weekly-review.settings_intro")}</p>
      {failed ? (
        <Group title={t("weekly-review.settings_group")}>
          <RowFailed text={t("weekly-review.load_failed", { error: failed })} retry={t("weekly-review.retry")} onRetry={() => { setFailed(null); setRound((n) => n + 1); }} />
        </Group>
      ) : !value ? (
        <Loading />
      ) : (
        <>
          <Group title={t("weekly-review.settings_group")} footer={t("weekly-review.enabled_hint")}>
            <Row label={t("weekly-review.enabled")}>
              <Switch on={value.enabled} disabled={busy} label={t("weekly-review.enabled")} onChange={(on) => void save({ ...value, enabled: on })} />
            </Row>
            <Row label={t("weekly-review.weekday")}>
              <select className={settingsInputClass} value={value.weekday} disabled={busy || !value.enabled} aria-label={t("weekly-review.weekday")}
                onChange={(e) => void save({ ...value, weekday: Number(e.target.value) })}>
                {WEEKDAYS.map((d) => <option key={d} value={d}>{weekdayName(d)}</option>)}
              </select>
            </Row>
            <Row label={t("weekly-review.time")}>
              <input className={settingsInputClass} type="time" value={value.time} disabled={busy || !value.enabled} aria-label={t("weekly-review.time")}
                onChange={(e) => { if (/^\d{2}:\d{2}$/.test(e.target.value)) void save({ ...value, time: e.target.value }); }} />
            </Row>
          </Group>
          <Group title={t("weekly-review.sources_group")} footer={t("weekly-review.sources_hint")}>
            <Row label={t("weekly-review.source_todos")} hint={t("weekly-review.source_todos_hint")}>
              <Switch on={value.sources.todos} disabled={busy} label={t("weekly-review.source_todos")} onChange={(on) => void save({ ...value, sources: { ...value.sources, todos: on } })} />
            </Row>
            <Row label={t("weekly-review.source_assistant")} hint={t("weekly-review.source_assistant_hint")}>
              <Switch on={value.sources.assistant} disabled={busy} label={t("weekly-review.source_assistant")} onChange={(on) => void save({ ...value, sources: { ...value.sources, assistant: on } })} />
            </Row>
            <Row label={t("weekly-review.source_conversations")} hint={t("weekly-review.source_conversations_hint")}>
              <Switch on={value.sources.conversations} disabled={busy} label={t("weekly-review.source_conversations")} onChange={(on) => void save({ ...value, sources: { ...value.sources, conversations: on } })} />
            </Row>
            <Row label={t("weekly-review.source_agents")} hint={t("weekly-review.source_agents_hint")}>
              <Switch on={value.sources.agents} disabled={busy} label={t("weekly-review.source_agents")} onChange={(on) => void save({ ...value, sources: { ...value.sources, agents: on } })} />
            </Row>
            <Row label={t("weekly-review.source_chats")} hint={t("weekly-review.source_chats_hint")}>
              <Switch on={value.sources.chats} disabled={busy} label={t("weekly-review.source_chats")} onChange={(on) => void save({ ...value, sources: { ...value.sources, chats: on } })} />
            </Row>
            <Row label={t("weekly-review.source_knowledge")} hint={t("weekly-review.source_knowledge_hint")}>
              <Switch on={value.sources.knowledge} disabled={busy} label={t("weekly-review.source_knowledge")} onChange={(on) => void save({ ...value, sources: { ...value.sources, knowledge: on } })} />
            </Row>
          </Group>
          {/* the meeting's call (#19127): only where the hub's settings carry a mode this app knows, since a module from
              before refuses a PUT with a field it does not know, and a newer mode would read as one it is not */}
          {value.call !== undefined && WEEKLY_REVIEW_CALL_MODES.includes(value.call) && (
            <Group title={t("weekly-review.call_group")} footer={t("weekly-review.call_hint")}>
              <Row label={t("weekly-review.call_label")}>
                <select className={settingsInputClass} value={value.call} disabled={busy} aria-label={t("weekly-review.call_label")} data-testid="weekly-review-call-mode"
                  onChange={(e) => void save({ ...value, call: e.target.value as WeeklyReviewCallMode })}>
                  <option value="ring">{t("weekly-review.call_ring")}</option>
                  <option value="notify">{t("weekly-review.call_notify")}</option>
                </select>
              </Row>
            </Group>
          )}
        </>
      )}
    </>
  );
}

/** Review my week, then the kept reviews, newest first; each opens its presenter. */
function PastReviews({ canStart, manager }: { canStart: boolean; manager?: string }) {
  const [list, setList] = useState<WeeklyReviewSummary[] | null>(null);
  const [failed, setFailed] = useState<string | null>(null);
  const [round, setRound] = useState(0);
  const [starting, setStarting] = useState(false);
  const alive = useRef(true);
  const startingRef = useRef(false);
  useEffect(() => {
    alive.current = true;
    return () => { alive.current = false; };
  }, []);
  useEffect(() => {
    let live = true;
    const owner = credentialOwner();
    listReviews(manager).then(
      (v) => { if (live && credentialOwner() === owner) setList(v.reviews ?? []); },
      (e: unknown) => { if (live && credentialOwner() === owner) setFailed(errorText(e)); },
    );
    return () => { live = false; };
  }, [round, manager]);
  const start = async () => {
    if (startingRef.current) return;
    const owner = credentialOwner();
    const current = () => alive.current && credentialOwner() === owner;
    startingRef.current = true;
    setStarting(true);
    try {
      const r = await startReview(manager);
      if (current()) navigate(reviewPath(r.id, manager));
    } catch (e) {
      if (current()) toast(t("weekly-review.start_failed", { error: errorText(e) }), "error");
    } finally {
      startingRef.current = false;
      if (alive.current) setStarting(false);
    }
  };
  return (
    <Group title={t("weekly-review.past_group")} right={canStart && <Button tone="primary" icon="play" busy={starting} onClick={() => void start()}>{t("weekly-review.review_now")}</Button>}>
      {failed ? (
        <RowFailed text={t("weekly-review.load_failed", { error: failed })} retry={t("weekly-review.retry")} onRetry={() => { setFailed(null); setRound((n) => n + 1); }} />
      ) : !list ? (
        <div className="px-4 py-3"><Loading /></div>
      ) : list.length === 0 ? (
        <p className="px-4 py-3 text-meta text-ink-3">{t("weekly-review.none_yet")}</p>
      ) : (
        list.map((r) => (
          <Row key={r.id} label={r.title} hint={rangeText(r.from, r.to)} onClick={() => navigate(reviewPath(r.id, manager))}>
            {r.state === "preparing" && <Pill tone="accent" size="sm">{t("weekly-review.state_preparing")}</Pill>}
            {r.state === "failed" && <Pill tone="red" size="sm">{t("weekly-review.state_failed")}</Pill>}
          </Row>
        ))
      )}
    </Group>
  );
}

/** Weekday d (1 Monday … 7 Sunday) in the interface language; 2024-01-01 was a Monday. */
function weekdayName(d: number): string {
  return new Intl.DateTimeFormat(formatLocale(), { weekday: "long", timeZone: "UTC" }).format(new Date(Date.UTC(2024, 0, d)));
}

/** The window as its dates, the last inclusive (the day of its last instant: `to` is exclusive). */
function rangeText(from: string, to: string): string {
  const f = new Date(from);
  const e = new Date(new Date(to).getTime() - 1);
  if (Number.isNaN(f.getTime()) || Number.isNaN(e.getTime())) return "";
  const day = new Intl.DateTimeFormat(formatLocale(), { month: "short", day: "numeric" });
  return t("weekly-review.window", { from: day.format(f), to: day.format(e) });
}
