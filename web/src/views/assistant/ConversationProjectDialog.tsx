import { useEffect, useMemo, useRef, useState } from "react";
import { api, ApiError, enc, errorText } from "../../lib/api";
import { conversationProjectChoices, loadConversationProject, saveConversationProject, type ConversationProject } from "../../lib/conversation-project";
import { useTodoProjects, type TodoProject } from "../../lib/todo-projects";
import { Button, cx, Dialog, toast } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { t } from "../../i18n";
import { inputClass, textareaClass } from "./parts";

const NOTES_MAX = 4000;

/** In-memory per-conversation unsaved standing-notes drafts so accidental close or re-open never drops edits (Super Rule 5). */
const unsavedNotesDrafts = new Map<string, string>();

/** Test helper to clear cached unsaved notes drafts between unit tests. */
export function clearConversationNotesDrafts() {
  unsavedNotesDrafts.clear();
}

interface NotesSnapshot {
  notes: string;
  notes_at: string | null;
}

interface NotesConflict {
  notes: string;
  notes_at: string | null;
}

/** "Project & notes…" in a conversation's menu (#31854, #40579): binds an optional knowledge-base project (suggested
 *  projects first, one tap saves) and edits the conversation's standing notes via `GET /assistant/directions/{id}` and
 *  `PUT /assistant/directions/{id}/notes` (degrading cleanly when an older hub returns 404 and handling 409
 *  `notes_changed` conflicts). `projects` replaces the shared list in tests. */
export function ConversationProjectDialog({ open, conversationId, onClose, projects }: { open: boolean; conversationId: string; onClose: () => void; projects?: TodoProject[] }) {
  const shared = useTodoProjects();
  const list = projects ?? shared;
  const [view, setView] = useState<ConversationProject>();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");
  const [query, setQuery] = useState("");

  const [notesLoading, setNotesLoading] = useState(false);
  const [notesBase, setNotesBase] = useState("");
  const [notesText, setNotesText] = useState("");
  const [notesAt, setNotesAt] = useState<string | null>(null);
  const [notesBusy, setNotesBusy] = useState(false);
  const [notesError, setNotesError] = useState("");
  const [notesConflict, setNotesConflict] = useState<NotesConflict | null>(null);
  const notesTextRef = useRef("");

  useEffect(() => {
    if (!open) return;
    setView(undefined);
    setError("");
    setQuery("");
    const cachedDraft = unsavedNotesDrafts.get(conversationId);
    setNotesLoading(true);
    setNotesBase("");
    setNotesText(cachedDraft ?? "");
    notesTextRef.current = cachedDraft ?? "";
    setNotesAt(null);
    setNotesError("");
    setNotesConflict(null);
    const abort = new AbortController();
    loadConversationProject(conversationId, abort.signal).then(setView, (e) => !abort.signal.aborted && setError(errorText(e)));
    api<{ notes?: string; notes_at?: string | null }>(`/assistant/directions/${enc(conversationId)}`, { signal: abort.signal })
      .then(
        (res) => {
          if (abort.signal.aborted) return;
          const loaded = typeof res?.notes === "string" ? res.notes : "";
          const loadedAt = typeof res?.notes_at === "string" && res.notes_at ? res.notes_at : null;
          setNotesBase(loaded);
          const draft = unsavedNotesDrafts.get(conversationId);
          if (draft !== undefined && draft !== loaded) {
            setNotesText(draft);
            notesTextRef.current = draft;
          } else {
            unsavedNotesDrafts.delete(conversationId);
            setNotesText(loaded);
            notesTextRef.current = loaded;
          }
          setNotesAt(loadedAt);
          setNotesLoading(false);
        },
        (e) => {
          if (abort.signal.aborted) return;
          // Legacy hubs without unified conversation notes answer 404 for ordinary conversations: degrade to empty notes.
          if (e instanceof ApiError && (e.status === 404 || e.status === 405)) {
            setNotesBase("");
            const draft = unsavedNotesDrafts.get(conversationId);
            if (draft !== undefined && draft !== "") {
              setNotesText(draft);
              notesTextRef.current = draft;
            } else {
              unsavedNotesDrafts.delete(conversationId);
              setNotesText("");
              notesTextRef.current = "";
            }
            setNotesAt(null);
          } else {
            setNotesError(errorText(e));
          }
          setNotesLoading(false);
        },
      );
    return () => abort.abort();
  }, [open, conversationId]);

  const suggested = useMemo(() => new Set((view?.suggestions ?? []).map((s) => s.project)), [view]);
  const choices = useMemo(() => {
    const q = query.trim().toLowerCase();
    const all = conversationProjectChoices(view, list);
    return q ? all.filter((p) => p.name.toLowerCase().includes(q) || p.slug.toLowerCase().includes(q)) : all;
  }, [view, list, query]);

  const anyBusy = Boolean(busy) || notesBusy;
  const notesChanged = notesText !== notesBase;
  const notesOver = [...notesText].length > NOTES_MAX;

  const save = async (project: string) => {
    if (anyBusy) return;
    setBusy(project || "-");
    setError("");
    try {
      const next = await saveConversationProject(conversationId, project);
      setView(next);
      toast(project ? t("assistant-conversation-project.saved", { name: next.name || project }) : t("assistant-conversation-project.cleared"), "ok");
      // Keep the dialog open if the user has unsaved standing-notes edits so saving/removing a project never drops their draft.
      if (notesTextRef.current === notesBase) {
        onClose();
      }
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy("");
    }
  };

  const saveNotes = async (expectedAt: string | null = notesAt) => {
    const submitted = notesTextRef.current;
    if (anyBusy || (!notesConflict && submitted === notesBase) || [...submitted].length > NOTES_MAX) return;
    setNotesBusy(true);
    setNotesError("");
    try {
      const res = await api<NotesSnapshot>(`/assistant/directions/${enc(conversationId)}/notes`, {
        method: "PUT",
        json: { notes: submitted, notes_at: expectedAt },
      });
      const kept = typeof res?.notes === "string" ? res.notes : "";
      const keptAt = typeof res?.notes_at === "string" && res.notes_at ? res.notes_at : null;
      setNotesBase(kept);
      setNotesAt(keptAt);
      setNotesConflict(null);
      if (notesTextRef.current === submitted) {
        unsavedNotesDrafts.delete(conversationId);
        notesTextRef.current = kept;
        setNotesText(kept);
      } else {
        unsavedNotesDrafts.set(conversationId, notesTextRef.current);
      }
      toast(t("assistant-conversation-project.notes_saved"), "ok");
    } catch (e) {
      if (e instanceof ApiError && e.status === 409 && e.code === "notes_changed") {
        const curNotes = typeof e.body.notes === "string" ? e.body.notes : "";
        const curAt = typeof e.body.notes_at === "string" && e.body.notes_at ? e.body.notes_at : null;
        setNotesConflict({ notes: curNotes, notes_at: curAt });
      } else {
        setNotesError(errorText(e));
      }
    } finally {
      setNotesBusy(false);
    }
  };

  const onConfirm = () => {
    void saveNotes(notesConflict ? notesConflict.notes_at : notesAt);
  };

  const onRestore = () => {
    if (!notesConflict) return;
    unsavedNotesDrafts.delete(conversationId);
    notesTextRef.current = notesConflict.notes;
    setNotesText(notesConflict.notes);
    setNotesBase(notesConflict.notes);
    setNotesAt(notesConflict.notes_at);
    setNotesConflict(null);
    setNotesError("");
  };

  const onCancel = () => {
    unsavedNotesDrafts.delete(conversationId);
    notesTextRef.current = notesBase;
    setNotesText(notesBase);
    setNotesConflict(null);
    setNotesError("");
  };

  return (
    <Dialog
      open={open}
      onClose={() => !anyBusy && onClose()}
      title={t("assistant-conversation-project.title")}
      width={440}
      footer={
        <>
          {view?.project && (
            <Button tone="quiet" busy={busy === "-"} disabled={anyBusy} onClick={() => void save("")}>{t("assistant-conversation-project.remove")}</Button>
          )}
          <Button tone="quiet" disabled={anyBusy} onClick={onClose}>{t("common.close")}</Button>
        </>
      }
    >
      <p className="text-label text-ink-3">{t("assistant-conversation-project.explain")}</p>
      <input
        className={cx(inputClass, "mt-2.5")}
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        placeholder={t("assistant-conversation-project.search")}
        aria-label={t("assistant-conversation-project.search")}
      />
      {!view && !error && <p className="mt-2.5 text-label text-ink-3">{t("assistant-conversation-project.loading")}</p>}
      {view && choices.length === 0 && <p className="mt-2.5 text-label text-ink-3">{t("assistant-conversation-project.none")}</p>}
      {view && choices.length > 0 && (
        <ul className="mt-2.5 flex max-h-44 flex-col gap-1 overflow-y-auto" data-conversation-project-choices>
          {choices.map((p) => {
            const current = p.slug === view.project;
            return (
              <li key={p.slug}>
                <button
                  type="button"
                  disabled={anyBusy || current}
                  aria-pressed={current}
                  onClick={() => void save(p.slug)}
                  className={cx("flex w-full items-center gap-2 rounded-control px-2.5 py-1.5 text-left text-label text-ink hover:bg-field disabled:cursor-default", current && "bg-field")}
                >
                  <Icon name={current ? "check" : "folder"} size={12} stroke={2} className="shrink-0 text-ink-3" />
                  <span className="min-w-0 flex-1 truncate">{p.name}</span>
                  {!current && suggested.has(p.slug) && <span className="shrink-0 text-submeta text-accent-ink">{t("assistant-conversation-project.suggested")}</span>}
                  {current && <span className="shrink-0 text-submeta text-ink-3">{t("assistant-conversation-project.current")}</span>}
                </button>
              </li>
            );
          })}
        </ul>
      )}
      {error && <p role="alert" className="mt-1.5 text-submeta text-red">{error}</p>}

      <div className="mt-4 border-t border-line pt-3.5" data-conversation-notes-section>
        <div className="flex items-center justify-between gap-2">
          <label htmlFor={`conv-notes-${conversationId}`} className="text-meta font-medium text-ink">
            {t("assistant-conversation-project.notes_title")}
          </label>
          {(notesChanged || notesOver) && (
            <span className={cx("text-submeta tabular-nums", notesOver ? "text-red" : "text-ink-3")}>
              {t("settings-directionnotes.count", { count: [...notesText].length, max: NOTES_MAX })}
            </span>
          )}
        </div>
        <p className="mt-1 text-label text-ink-3">{t("assistant-conversation-project.notes_explain")}</p>
        {notesConflict && (
          <div role="alert" data-conversation-notes-conflict className="mt-2 rounded-control border border-line bg-field px-2.5 py-2">
            <p className="text-submeta text-red">{t("assistant-conversation-project.notes_conflict")}</p>
            <div className="mt-2 flex items-center justify-end gap-2">
              <Button
                size="sm"
                tone="secondary"
                disabled={anyBusy}
                data-conversation-notes-load-latest
                onClick={onRestore}
              >
                {t("assistant-conversation-project.notes_load_latest")}
              </Button>
              <Button
                size="sm"
                tone="danger"
                busy={notesBusy}
                disabled={anyBusy || notesOver}
                data-conversation-notes-overwrite
                onClick={onConfirm}
              >
                {t("assistant-conversation-project.notes_overwrite")}
              </Button>
            </div>
          </div>
        )}
        <textarea
          id={`conv-notes-${conversationId}`}
          data-conversation-notes-input
          className={cx(textareaClass, "mt-2 min-h-20")}
          rows={3}
          disabled={notesLoading || notesBusy}
          value={notesText}
          placeholder={notesLoading ? t("assistant-conversation-project.loading") : t("assistant-conversation-project.notes_placeholder")}
          onChange={(e) => {
            const next = e.target.value;
            notesTextRef.current = next;
            if (next === notesBase) unsavedNotesDrafts.delete(conversationId);
            else unsavedNotesDrafts.set(conversationId, next);
            setNotesText(next);
            setNotesError("");
          }}
        />
        {notesError && <p role="alert" className="mt-1.5 text-submeta text-red">{notesError}</p>}
        <div className="mt-2 flex items-center justify-end gap-2">
          {notesChanged && (
            <Button
              size="sm"
              tone="quiet"
              disabled={anyBusy}
              onClick={onCancel}
            >
              {t("settings-assistantsettings.revert")}
            </Button>
          )}
          <Button
            size="sm"
            tone="primary"
            busy={notesBusy}
            disabled={anyBusy || notesLoading || (!notesChanged && !notesConflict) || notesOver}
            data-conversation-notes-save
            onClick={onConfirm}
          >
            {t("assistant-conversation-project.notes_save")}
          </Button>
        </div>
      </div>
    </Dialog>
  );
}
