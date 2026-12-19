import { useEffect, useRef, useState } from "react";
import { t } from "../../i18n";
import { api, enc, errorText } from "../../lib/api";
import { ago } from "../../lib/format";
import { memoryEntries, memoryTypeLabel, memoryTypeTone, type MemoryEntry, type MemoryFile } from "../../lib/memory";
import { Button, Dialog, toast } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { Field, inputClass, Tag, textareaClass } from "../assistant/parts";

const categories = ["", "user", "feedback", "project", "reference"];

function categoryLabel(category: string): string {
  return categories.includes(category)
    ? memoryTypeLabel(category) ?? t("settings-assistantsettings.memory_uncategorized")
    : t("settings-assistantsettings.memory_other_category");
}

interface MemoryDraft {
  title: string;
  category: string;
  body: string;
}

function draftOf(entry: MemoryEntry): MemoryDraft {
  return { title: entry.title, category: entry.type ?? "", body: entry.body };
}

function sameMemoryEntry(a: MemoryEntry, b: MemoryEntry): boolean {
  return (
    a === b ||
    (a.file.name === b.file.name &&
      a.file.updated_at === b.file.updated_at &&
      a.file.content === b.file.content &&
      a.file.card?.revision === b.file.card?.revision &&
      a.file.card?.title === b.file.card?.title &&
      a.file.card?.category === b.file.card?.category &&
      a.file.card?.body === b.file.card?.body)
  );
}

export function MemoryRow({ e, onOpen }: { e: MemoryEntry; onOpen: () => void }) {
  const summary = e.detail || e.body.trim().split("\n", 1)[0];
  return (
    <button type="button" onClick={onOpen} className="touch-hit flex w-full items-center gap-3 px-4 py-2.5 text-left transition-colors hover:bg-hover">
      <span className="min-w-0 flex-1">
        <span className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
          <span className="min-w-0 truncate text-meta text-ink">{e.title}</span>
          <Tag tone={memoryTypeTone(e.type)}>{categoryLabel(e.type ?? "")}</Tag>
        </span>
        {summary && <span className="mt-0.5 block truncate text-label text-ink-3">{summary}</span>}
      </span>
      <span className="shrink-0 text-label text-ink-3">{ago(e.file.updated_at)}</span>
      <Icon name="chevronRight" size={12} className="shrink-0 text-ink-3" />
    </button>
  );
}

export function MemoryDialog({ scopedApi, entry, onClose, onChanged }: {
  scopedApi: typeof api;
  entry: MemoryEntry;
  onClose: () => void;
  onChanged: () => void;
}) {
  const [saved, setSaved] = useState(entry);
  const [draft, setDraft] = useState<MemoryDraft | null>(null);
  const [confirm, setConfirm] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const mountedRef = useRef(true);
  const busyRef = useRef(false);
  const draftRef = useRef<MemoryDraft | null>(null);
  draftRef.current = draft;
  const lastEntryRef = useRef(entry);
  const pendingEntryRef = useRef<MemoryEntry | null>(null);
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      busyRef.current = false;
    };
  }, []);
  useEffect(() => {
    if (sameMemoryEntry(entry, lastEntryRef.current)) return;
    lastEntryRef.current = entry;
    if (draftRef.current === null) {
      pendingEntryRef.current = null;
      setSaved(entry);
    } else {
      pendingEntryRef.current = entry;
    }
  }, [entry]);
  const editable = saved.file.card?.revision;
  const editMetadata = saved.file.card?.edit_metadata === true;
  const current = draftOf(saved);
  const changed = draft !== null && (draft.title.trim() !== current.title || draft.category !== current.category || draft.body !== current.body);
  const path = `/assistant/memory/${enc(saved.file.name)}`;

  const save = async () => {
    if (!draft || !editable || busy || busyRef.current || !changed || !draft.title.trim()) return;
    busyRef.current = true;
    setBusy(true);
    setError("");
    try {
      const file = await scopedApi<MemoryFile>(path, { method: "PATCH", json: {
        revision: editable,
        title: draft.title.trim() === current.title ? undefined : draft.title.trim(),
        category: draft.category === current.category ? undefined : draft.category,
        body: draft.body === current.body ? undefined : draft.body,
      } });
      if (!mountedRef.current) return;
      const [next] = memoryEntries([file]);
      if (next) setSaved(next);
      pendingEntryRef.current = null;
      setDraft(null);
      toast(t("settings-assistantsettings.memory_saved"), "ok");
    } catch (err) {
      if (!mountedRef.current) return;
      setError(errorText(err));
    } finally {
      busyRef.current = false;
      if (mountedRef.current) {
        setBusy(false);
        onChanged();
      }
    }
  };

  const remove = async () => {
    if (busy || busyRef.current) return;
    busyRef.current = true;
    setBusy(true);
    setError("");
    try {
      await scopedApi(path, { method: "DELETE" });
      if (!mountedRef.current) return;
      toast(t("settings-assistantsettings.deleted", { title: saved.title }), "ok");
      onChanged();
      onClose();
    } catch (err) {
      if (!mountedRef.current) return;
      setError(errorText(err));
    } finally {
      busyRef.current = false;
      if (mountedRef.current) setBusy(false);
    }
  };

  const cancelDraft = () => {
    if (pendingEntryRef.current !== null) {
      setSaved(pendingEntryRef.current);
      pendingEntryRef.current = null;
    }
    setDraft(null);
    setError("");
  };

  const footer = draft ? (
    <>
      <Button tone="quiet" disabled={busy} onClick={cancelDraft}>{t("common.cancel")}</Button>
      <Button tone="primary" busy={busy} disabled={!changed || !draft.title.trim()} onClick={() => void save()}>{t("common.save")}</Button>
    </>
  ) : confirm ? (
    <>
      <Button tone="quiet" disabled={busy} onClick={() => { setConfirm(false); setError(""); }}>{t("common.cancel")}</Button>
      <Button tone="danger" busy={busy} onClick={() => void remove()}>{t("settings-assistantsettings.delete")}</Button>
    </>
  ) : (
    <>
      <Button tone="quiet" icon="trash" className="mr-auto text-red enabled:hover:text-red" onClick={() => setConfirm(true)}>{t("settings-assistantsettings.delete")}</Button>
      {editable && <Button tone="secondary" icon="pencil" onClick={() => setDraft(current)}>{t("settings-assistantsettings.edit")}</Button>}
    </>
  );

  return (
    <Dialog open onClose={() => !busy && !busyRef.current && onClose()} title={confirm ? t("settings-assistantsettings.memory_delete_title") : saved.title} width={600} footer={footer}>
      {error && <p role="alert" className="mb-3 text-meta text-red">{error}</p>}
      {draft ? (
        <div className="grid gap-3">
          <Field label={t("settings-assistantsettings.memory_title")}>
            <input className={inputClass} value={draft.title} maxLength={200} required autoFocus={editMetadata}
              disabled={busy || !editMetadata} onChange={(event) => setDraft({ ...draft, title: event.target.value })} />
          </Field>
          <Field label={t("settings-assistantsettings.memory_category")}>
            <select className={inputClass} value={draft.category} disabled={busy || !editMetadata}
              onChange={(event) => setDraft({ ...draft, category: event.target.value })}>
              {!categories.includes(current.category) && <option value={current.category}>{categoryLabel(current.category)}</option>}
              {categories.map((option) => <option key={option} value={option}>{categoryLabel(option)}</option>)}
            </select>
          </Field>
          <Field label={t("settings-assistantsettings.memory_content")}>
            <textarea className={textareaClass} rows={8} value={draft.body} autoFocus={!editMetadata}
              disabled={busy} onChange={(event) => setDraft({ ...draft, body: event.target.value })} />
          </Field>
        </div>
      ) : confirm ? (
        <p className="text-meta text-ink-2">{t("settings-assistantsettings.delete_confirm", { title: saved.title })}</p>
      ) : (
        <div className="space-y-3">
          <div className="flex flex-wrap items-center gap-2">
            <Tag tone={memoryTypeTone(saved.type)}>{categoryLabel(current.category)}</Tag>
            {saved.file.updated_at && <span className="text-label text-ink-3">{t("settings-assistantsettings.updated", { when: ago(saved.file.updated_at) })}</span>}
          </div>
          {saved.detail && <p className="text-meta text-ink-2">{saved.detail}</p>}
          <div className="max-h-[50vh] overflow-y-auto whitespace-pre-wrap break-words rounded-control bg-field p-3 text-body leading-relaxed text-ink">
            {saved.body || t("settings-assistantsettings.empty_body")}
          </div>
          {!editable && <p className="text-label text-ink-3">{t("settings-assistantsettings.memory_read_only")}</p>}
        </div>
      )}
    </Dialog>
  );
}
