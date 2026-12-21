// Audience: people choosing which conversation looks after the work in a space.
import { useEffect, useId, useRef, useState } from "react";
import { t } from "../../i18n";
import { errorText } from "../../lib/api";
import { refreshDirectionTree } from "../../lib/direction-tree";
import { href, onLinkClick } from "../../lib/router";
import { refreshSpaceTrack, setSpaceSupervisor, type Track } from "../../lib/tracks";
import type { Session } from "../../lib/types";
import { Button } from "../../ui/atoms";
import { ListError } from "../../ui/ListError";
import { conversationTitle } from "../assistant/conversations";
import { SectionTitle } from "../assistant/parts";

export function SpaceSupervisor({ track, conversations, loadError, onReload }: {
  track: Track; conversations: Session[] | null; loadError: string; onReload: () => Promise<void>;
}) {
  const field = useId();
  const [selected, setSelected] = useState("");
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<{ stage: "write" | "refresh"; id: string; original: string } | null>(null);
  const locked = useRef(false);
  const alive = useRef(true);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);
  const supervisor = track.supervisor;
  const current = conversations?.find((s) => s.session_id === supervisor?.conversation_id);
  const candidates = (conversations ?? []).filter((s) => !s.archived && s.session_id !== supervisor?.conversation_id);
  const route = supervisor ? { name: "track" as const, slug: track.slug, sid: supervisor.conversation_id } : undefined;

  const change = async (id: string, refreshOnly = false) => {
    if (locked.current) return;
    locked.current = true;
    setBusy(true);
    setFailure(null);
    let written = refreshOnly;
    try {
      if (!refreshOnly) await setSpaceSupervisor(track.slug, id);
      written = true;
      await refreshSpaceTrack(track.slug);
      // This cache owns global progress; it must not mix spaces into sidebar directions.
      if (!await refreshDirectionTree()) throw new Error(t("spaces.supervisor_refresh_failed"));
      if (alive.current) setSelected("");
    } catch (e) {
      if (alive.current) setFailure({ stage: written ? "refresh" : "write", id, original: errorText(e) });
    } finally {
      locked.current = false;
      if (alive.current) setBusy(false);
    }
  };

  return (
    <section className="mb-5" aria-label={t("spaces.supervisor")} data-space-supervisor aria-busy={busy}>
      <SectionTitle center>{t("spaces.supervisor")}</SectionTitle>
      <form className="flex flex-col gap-3 rounded-card bg-surface p-4 shadow-card" onSubmit={(event) => {
        event.preventDefault();
        if (selected && candidates.some((s) => s.session_id === selected) && failure?.stage !== "refresh") void change(selected);
      }}>
        <p className="text-meta text-ink-2" role="status">
          {busy ? t("spaces.supervisor_saving") : route ? (
            <a className="font-medium text-accent-ink hover:underline" href={href(route)} onClick={(e) => onLinkClick(e, route)}>
              {current ? conversationTitle(current) : supervisor?.name || t("spaces.supervisor_assigned")}
            </a>
          ) : t("spaces.supervisor_unset")}
        </p>
        <p className="text-label text-ink-3">{t("spaces.supervisor_hint")}</p>
        {loadError ? <ListError text={t("spaces.load_failed")} original={loadError} onRetry={() => void onReload()} /> : (
          <div className="flex flex-wrap items-end gap-2">
            <label className="flex min-w-0 flex-1 flex-col gap-1 text-label text-ink-2" htmlFor={field}>
              {t("spaces.supervisor_conversation")}
              <select id={field} value={selected} disabled={busy || failure?.stage === "refresh" || !conversations} onChange={(e) => setSelected(e.target.value)} className="w-full rounded-control bg-field px-3 py-2 text-meta text-ink shadow-hairline">
                <option value="">{t("spaces.supervisor_choose")}</option>
                {candidates.map((s) => <option key={s.session_id} value={s.session_id}>{conversationTitle(s)}</option>)}
              </select>
            </label>
            <Button type="submit" size="sm" busy={busy} disabled={!selected || !candidates.some((s) => s.session_id === selected) || failure?.stage === "refresh"}>
              {t(supervisor ? "spaces.supervisor_replace" : "spaces.supervisor_assign")}
            </Button>
          </div>
        )}
        {supervisor && (
          <div>
            <Button tone="quiet" size="sm" disabled={busy || failure?.stage === "refresh"} onClick={() => void change("")}>{t("spaces.supervisor_remove")}</Button>
          </div>
        )}
        {failure && <ListError text={t(failure.stage === "refresh" ? "spaces.supervisor_refresh_failed" : "spaces.supervisor_failed")} original={failure.original} onRetry={() => void change(failure.id, failure.stage === "refresh")} />}
      </form>
    </section>
  );
}
