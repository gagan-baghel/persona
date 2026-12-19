// The live strip of a call no page shows (#20622, docs/web/web.md "Voice chat"): its conversation's page left, so the shell
// draws it on every page (core/ShellSlots.tsx): in the sidebar's foot, as one button on the folded rail, and as a strip
// over a narrow screen's page. Back opens the conversation, whose page takes the call back (and the strip goes); Mute and
// End act on the call where it is. A call that ended by itself while away says so until it is dismissed or opened.
// Below it, a call on another of the owner's devices (elsewhere.ts, #21320), which opens its conversation. Before them, a
// call pressed on the new-conversation page whose conversation is still being opened while the user went elsewhere
// (dialing.ts, docs/assistant/voice.md 6.14): "Calling Persona…" with Cancel; when it opens, its page takes the call.
import { t } from "../../../i18n";
import type { ShellLivePlace } from "../../../core/module-host";
import { conversationRoute } from "../../../lib/conversation-page";
import { navigate } from "../../../lib/router";
import { getState } from "../../../lib/store";
import { Button, useNow } from "../../../ui/atoms";
import { Icon } from "../../../ui/icons";
import { useDetachedCall, useVoiceSnapshot, voiceCalls, type DetachedCall } from "../calls";
import { hangUp, useDialingAway, type Dialing } from "../dialing";
import { deviceLabel, useCallsElsewhere } from "../elsewhere";
import { liveClock } from "../live-clock";
import type { LiveCall as CallElsewhere } from "../../../lib/live-calls-wire";


/** Opens the call's conversation (an assistant's or an Agent's page), which takes the call back. */
function back(c: DetachedCall) {
  const s = getState();
  navigate(conversationRoute(c.call.mid, c.call.sid, s.sessions, s.assistant));
}

/** "On call 03:12", or "Voice ended" once it ended by itself. */
function useLiveWords(c: DetachedCall): string {
  const now = useNow(1000, !c.over);
  return c.over ? t("voice.status_ended") : t("voice.live_on_call", { time: liveClock(now - c.since) });
}

export function LiveCall({ place }: { place: ShellLivePlace }) {
  const c = useDetachedCall();
  const away = useDialingAway();
  const elsewhere = useCallsElsewhere();
  return (
    <>
      {away && <DialingAway d={away} place={place} />}
      {c && (place === "rail" ? <RailCall c={c} /> : place === "top" ? <TopCall c={c} /> : <SidebarCall c={c} />)}
      {elsewhere.map((e) => <Elsewhere key={e.id} call={e} place={place} />)}
    </>
  );
}

/** A call on its way while no page shows it: who it calls, and Cancel (none once it is hanging up). */
function DialingAway({ d, place }: { d: Dialing; place: ShellLivePlace }) {
  const words = d.ending ? t("voice.dialing_ending") : t("voice.dialing", { name: d.label });
  const cancel = !d.ending && (
    <button type="button" data-testid="voice-dialing-away-cancel" aria-label={t("voice.dialing_cancel")} title={t("voice.dialing_cancel")} onClick={() => hangUp(d)}
      className="touch-hit flex size-7 shrink-0 items-center justify-center rounded-full bg-danger-fill text-white hover:brightness-105">
      <Icon name="hangUp" size={14} stroke={1.9} />
    </button>
  );
  if (place === "rail") return <div data-testid="voice-dialing-away" title={words} className="mt-2 flex shrink-0 justify-center">{cancel || <Icon name="call" size={16} stroke={2.1} className="text-ink-3" />}</div>;
  return (
    <div data-testid="voice-dialing-away" role="status"
      className={place === "top" ? "flex h-9 shrink-0 items-center gap-2 border-b border-line bg-inset px-3 text-meta font-medium text-ink-2" : "mx-2.5 mb-2 flex shrink-0 items-center gap-2 rounded-card bg-surface p-2 pl-2.5 text-tree-row text-ink-2 shadow-card"}>
      <Icon name="call" size={13} stroke={2.1} className="shrink-0 animate-pulse busy-motion text-ai" />
      <span className="min-w-0 flex-1 truncate">{words}</span>
      {cancel}
    </div>
  );
}

/** Opens the conversation a call on another device talks in. */
function openElsewhere(call: CallElsewhere) {
  const s = getState();
  navigate(conversationRoute(call.machine_id, call.session_id, s.sessions, s.assistant));
}

/** A call on another of the owner's devices (#21320): "On a call on iPhone · 03:12", which opens its conversation;
 *  "Ending the call on iPhone…" once this browser asked it to hang up. Quieter than this browser's own call: only its
 *  mark is green. */
function Elsewhere({ call, place }: { call: CallElsewhere; place: ShellLivePlace }) {
  const now = useNow(1000, !call.ending);
  const device = deviceLabel(call);
  const words = call.ending
    ? t("voice.elsewhere_ending", { device })
    : t("voice.elsewhere_on_call", { device, time: liveClock(Math.max(0, now - Date.parse(call.started_at))) });
  const mark = <Icon name="call" size={place === "rail" ? 16 : 13} stroke={2.1} className={call.ending ? "shrink-0 text-ink-3" : "shrink-0 text-green"} />;
  if (place === "rail") {
    return (
      <button type="button" data-testid="voice-elsewhere" onClick={() => openElsewhere(call)} aria-label={words} title={words}
        className="mt-2 flex size-9 shrink-0 items-center justify-center rounded-full text-ink-2 shadow-hairline hover:bg-hover">
        {mark}
      </button>
    );
  }
  if (place === "top") {
    return (
      <button type="button" data-testid="voice-elsewhere" onClick={() => openElsewhere(call)} title={t("voice.elsewhere_open")}
        className="flex h-9 shrink-0 items-center gap-2 border-b border-line bg-inset px-3 text-meta font-medium text-ink-2">
        {mark}
        <span className="min-w-0 truncate tabular-nums">{words}</span>
        <Icon name="chevronRight" size={13} stroke={2.2} className="ml-auto shrink-0" />
      </button>
    );
  }
  return (
    <button type="button" data-testid="voice-elsewhere" data-voice-elsewhere={call.ending ? "ending" : "live"} onClick={() => openElsewhere(call)}
      title={t("voice.elsewhere_open")}
      className="mx-2.5 mb-2 flex shrink-0 items-center gap-2 rounded-[12px] bg-surface px-2.5 py-2 text-left text-tree-row text-ink-2 shadow-card hover:bg-hover">
      {mark}
      <span className="min-w-0 truncate tabular-nums">{words}</span>
      <Icon name="chevronRight" size={13} stroke={2.2} className="ml-auto shrink-0 text-ink-3" />
    </button>
  );
}

function SidebarCall({ c }: { c: DetachedCall }) {
  const state = useLiveWords(c);
  const snap = useVoiceSnapshot(c.over ? null : c.call);
  const muted = Boolean(snap?.muted);
  return (
    <div
      role="group"
      aria-label={`${c.label} · ${state}`}
      data-testid="voice-live"
      data-voice-live={c.over ? "ended" : "live"}
      className="mx-2.5 mb-2 flex shrink-0 flex-col gap-2 rounded-[12px] bg-surface p-2 pl-2.5 shadow-card"
    >
      <div className="flex min-w-0 items-center gap-2 text-tree-row">
        <Icon name={c.over ? "hangUp" : "call"} size={14} stroke={2.1} className={c.over ? "shrink-0 text-ink-3" : "shrink-0 text-green"} />
        <span className="min-w-0 truncate font-semibold text-ink">{c.label}</span>
        <span className="ml-auto shrink-0 text-ink-2 tabular-nums">{state}</span>
      </div>
      <div className="flex items-center gap-1.5">
        {!c.over && (
          <button
            type="button"
            data-testid="voice-live-mute"
            aria-pressed={muted}
            aria-label={muted ? t("voice.unmute") : t("voice.mute")}
            title={muted ? t("voice.unmute") : t("voice.mute")}
            onClick={() => c.call.setMuted(!muted)}
            className={muted ? "touch-hit flex size-7 shrink-0 items-center justify-center rounded-full bg-accent-tint text-accent-ink" : "touch-hit flex size-7 shrink-0 items-center justify-center rounded-full text-ink-2 shadow-hairline hover:bg-hover hover:text-ink"}
          >
            <Icon name={muted ? "micOff" : "mic"} size={14} stroke={2} />
          </button>
        )}
        <Button tone="secondary" size="sm" testId="voice-live-back" onClick={() => back(c)} className="min-w-0 flex-1">
          <span className="truncate">{t("voice.live_back")}</span>
        </Button>
        {c.over ? (
          <button
            type="button"
            data-testid="voice-live-dismiss"
            aria-label={t("voice.close")}
            title={t("voice.close")}
            onClick={() => voiceCalls.dismiss()}
            className="touch-hit flex size-7 shrink-0 items-center justify-center rounded-full text-ink-3 hover:bg-hover hover:text-ink"
          >
            <Icon name="x" size={14} stroke={2} />
          </button>
        ) : (
          <button
            type="button"
            data-testid="voice-live-end"
            aria-label={t("voice.end")}
            title={t("voice.end_hint")}
            onClick={() => voiceCalls.end()}
            className="touch-hit flex size-7 shrink-0 items-center justify-center rounded-full bg-danger-fill text-white hover:brightness-105"
          >
            <Icon name="hangUp" size={14} stroke={1.9} />
          </button>
        )}
      </div>
    </div>
  );
}

/** Over a narrow screen's page: one line that opens the conversation. */
function TopCall({ c }: { c: DetachedCall }) {
  const state = useLiveWords(c);
  return (
    <button
      type="button"
      data-testid="voice-live"
      data-voice-live={c.over ? "ended" : "live"}
      onClick={() => back(c)}
      className={
        c.over
          ? "flex h-9 shrink-0 items-center gap-2 border-b border-line bg-inset px-3 text-meta font-medium text-ink-2"
          : "flex h-9 shrink-0 items-center gap-2 bg-green-tint px-3 text-meta font-medium text-green"
      }
    >
      <Icon name={c.over ? "hangUp" : "call"} size={13} stroke={2.2} className="shrink-0" />
      <span className="min-w-0 truncate tabular-nums">{`${c.label} · ${state}`}</span>
      <span className="ml-auto flex shrink-0 items-center gap-0.5">
        {t("voice.live_back")}
        <Icon name="chevronRight" size={13} stroke={2.2} />
      </span>
    </button>
  );
}

/** On the folded rail: one button that opens the conversation; its name says who and how long. */
function RailCall({ c }: { c: DetachedCall }) {
  const state = useLiveWords(c);
  const name = `${c.label} · ${state}`;
  return (
    <button
      type="button"
      data-testid="voice-live"
      data-voice-live={c.over ? "ended" : "live"}
      onClick={() => back(c)}
      aria-label={name}
      title={name}
      className={c.over ? "mt-2 flex size-9 shrink-0 items-center justify-center rounded-full text-ink-3 hover:bg-hover" : "mt-2 flex size-9 shrink-0 items-center justify-center rounded-full bg-green-tint text-green"}
    >
      <Icon name={c.over ? "hangUp" : "call"} size={16} stroke={2} />
    </button>
  );
}
