import { useEffect, useMemo, useState } from "react";
import { errorText } from "../../lib/api";
import { conversationProjectChoices, loadConversationProject, saveConversationProject, type ConversationProject } from "../../lib/conversation-project";
import { useTodoProjects, type TodoProject } from "../../lib/todo-projects";
import { Button, cx, Dialog, toast } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { t } from "../../i18n";
import { inputClass } from "./parts";

/** "Project…" in a conversation's menu (#31854): shows the knowledge-base project the conversation is in, offers the
 *  projects its title and tags suggest first (one tap puts it there), any other project by search, and taking it out.
 *  New tasks and to-dos from the conversation go into its project. `projects` replaces the shared list in tests. */
export function ConversationProjectDialog({ open, conversationId, onClose, projects }: { open: boolean; conversationId: string; onClose: () => void; projects?: TodoProject[] }) {
  const shared = useTodoProjects();
  const list = projects ?? shared;
  const [view, setView] = useState<ConversationProject>();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");
  const [query, setQuery] = useState("");

  useEffect(() => {
    if (!open) return;
    setView(undefined);
    setError("");
    setQuery("");
    const abort = new AbortController();
    loadConversationProject(conversationId, abort.signal).then(setView, (e) => !abort.signal.aborted && setError(errorText(e)));
    return () => abort.abort();
  }, [open, conversationId]);

  const suggested = useMemo(() => new Set((view?.suggestions ?? []).map((s) => s.project)), [view]);
  const choices = useMemo(() => {
    const q = query.trim().toLowerCase();
    const all = conversationProjectChoices(view, list);
    return q ? all.filter((p) => p.name.toLowerCase().includes(q) || p.slug.toLowerCase().includes(q)) : all;
  }, [view, list, query]);

  const save = async (project: string) => {
    if (busy) return;
    setBusy(project || "-");
    setError("");
    try {
      const next = await saveConversationProject(conversationId, project);
      setView(next);
      toast(project ? t("assistant-conversation-project.saved", { name: next.name || project }) : t("assistant-conversation-project.cleared"), "ok");
      onClose();
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy("");
    }
  };

  return (
    <Dialog
      open={open}
      onClose={() => !busy && onClose()}
      title={t("assistant-conversation-project.title")}
      width={420}
      footer={
        <>
          {view?.project && (
            <Button tone="quiet" busy={busy === "-"} disabled={Boolean(busy)} onClick={() => void save("")}>{t("assistant-conversation-project.remove")}</Button>
          )}
          <Button tone="quiet" disabled={Boolean(busy)} onClick={onClose}>{t("common.cancel")}</Button>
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
        <ul className="mt-2.5 flex flex-col gap-1" data-conversation-project-choices>
          {choices.map((p) => {
            const current = p.slug === view.project;
            return (
              <li key={p.slug}>
                <button
                  type="button"
                  disabled={Boolean(busy) || current}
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
    </Dialog>
  );
}
