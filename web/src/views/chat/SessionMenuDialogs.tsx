// The Rename, Rename space and Delete dialogs a session's menus open (the chat's ⋯ menu, an Agent row's, a space's): a
// chunk of their own (SessionDialogs.tsx loads them with lazyDialog), so the first screen does not carry them (#10382).
// The menu that offers one starts the chunk when it opens (preloadSessionDialogs), so the click draws the dialog at once.
import { useEffect, useState } from "react";
import { isUntouchedStart } from "../../lib/agent-archives";
import { agentId, sessionAgent } from "../../lib/agent-kind";
import { api, enc, errorText, sessionPath } from "../../lib/api";
import { sessionEngineName } from "../../lib/engine-names";
import { herdrTabName, sessionCan, sessionCanRename, sessionHasRenameTab, sessionHasRenameTitle, sessionTitle } from "../../lib/format";
import { useHerdrTabName } from "../../lib/agents-display";
import { renameUnifiedBody } from "../../lib/session-actions";
import { href, navigate } from "../../lib/router";
import { askOnTheSide, SIDE_TEXT_MAX, sideParentOf } from "../../lib/side-chat";
import { showSide } from "../../lib/side-panel";
import { dropSession, getSession, refresh, refreshAssistant, upsertSession } from "../../lib/store";
import type { Session } from "../../lib/types";
import { Button, Dialog, toast } from "../../ui/atoms";
import { homeSession } from "../../lib/space-name";
import { currentLanguage, t } from "../../i18n";
import { cleanupReady, KEEP, runCleanup, useAgentWorktree, WorktreeCleanup, type Cleanup } from "./SessionWorktreeCleanup";

// "Rename": one name for the user; the hub and node sync it to the engine tab and, where the CLI supports it, the
// session name themselves (UX review G15 — the old dialog asked for a "herdr tab name" and a "Session name" separately).

/** The name the single rename field opens on: the same value the chat header/list shows. The tab choice is gated
 *  on the real engine tab name (`herdrTabName` ignores non-herdr hosts such as Orca/Paseo/Tern) and falls back to
 *  the trimmed title when a tab id exists but its label is blank (review finding 2). */
export function renameInitialName(session: Session, preferTab: boolean): string {
  if (session.assistant) return session.title ?? "";
  const hasTab = sessionHasRenameTab(session);
  const hasTitle = sessionHasRenameTitle(session);
  const tabName = herdrTabName(session);
  if (hasTab && (!hasTitle || (preferTab && Boolean(tabName)))) {
    return tabName || session.title?.trim() || "";
  }
  return session.title?.trim() || session.slot_name?.trim() || "";
}

export function RenameDialog({ session, open, onClose }: { session: Session; open: boolean; onClose: () => void }) {
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const preferTab = useHerdrTabName();
  const hasTab = sessionHasRenameTab(session);
  const hasTitle = sessionHasRenameTitle(session);
  useEffect(() => {
    if (!open) return;
    setName(renameInitialName(session, preferTab));
    // only when it opens: a push while typing must not overwrite the field
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);
  const body = renameUnifiedBody(session, name);
  const agent = agentId(sessionAgent(session).agent);
  let renameHint;
  if (session.assistant) {
    renameHint = t("chat-sessiondialogs.rename_hint_assistant");
  } else if (sessionCan(session, "terminal")) {
    if (hasTab && hasTitle) {
      renameHint = t("chat-sessiondialogs.rename_hint_unified");
    } else if (hasTab) {
      renameHint = t("chat-sessiondialogs.rename_hint_tab_only");
    } else if (hasTitle && session.source_kind !== "runtime" && (agent === "claude" || agent === "codex")) {
      renameHint = t(agent === "codex" ? "chat-sessiondialogs.rename_hint_codex" : "chat-sessiondialogs.rename_hint_agent");
    }
  }
  const save = async () => {
    // the form submits on Enter while the field stays editable: a second Enter would rename (type /rename) twice
    if (busy) return;
    if (!body) return onClose();
    setBusy(true);
    try {
      await api(`${sessionPath(session.machine_id, session.session_id)}/rename`, { method: "POST", json: body });
      // the list shows the new name at once; the hub's push confirms it
      const latest = getSession(session.machine_id, session.session_id) ?? session;
      upsertSession({ ...latest, ...(body.title ? { title: body.title } : {}), ...(body.tab_name ? { slot_name: body.tab_name } : {}) });
      if (session.assistant) void refreshAssistant().catch(() => {});
      toast(t("chat-sessiondialogs.renamed"), "ok");
      onClose();
    } catch (e) {
      toast(t("chat-sessiondialogs.change_failed", { error: errorText(e) }), "error");
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog
      open={open && sessionCanRename(session)}
      onClose={onClose}
      title={t("chat-sessiondialogs.rename")}
      footer={
        <>
          <Button tone="quiet" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button tone="primary" busy={busy} disabled={!body} onClick={() => void save()}>
            {t("common.save")}
          </Button>
        </>
      }
    >
      <form
        className="flex flex-col gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <Field label={t("chat-sessiondialogs.name")} value={name} onChange={setName} autoFocus />
        {renameHint && <p className="text-label leading-relaxed text-ink-3">{renameHint}</p>}
        <button type="submit" hidden />
      </form>
    </Dialog>
  );
}

// "Rename space": the terminal engine's workspace (herdr's, an Orca worktree), or Paseo's project (and the pins / mutes
// that name it). The hint names the engine (#17053). Never the computer's home space (My terminals, lib/space-name.ts):
// its node keeps it by its label, and no menu offers it.
export function RenameSpaceDialog({ session, open, onClose }: { session: Session; open: boolean; onClose: () => void }) {
  const home = homeSession(session);
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (open) setName(session.space_name ?? "");
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);
  const next = name.trim();
  const save = async () => {
    if (busy) return; // a second Enter while the first rename is out
    if (home || !session.space_id || !next || next === session.space_name) return onClose();
    setBusy(true);
    try {
      await api(`/machines/${enc(session.machine_id)}/spaces/${enc(session.space_id)}/rename`, { method: "POST", json: { name: next } });
      void refresh().catch(() => {});
      toast(t("chat-sessiondialogs.space_renamed"), "ok");
      onClose();
    } catch (e) {
      toast(t("chat-sessiondialogs.change_failed", { error: errorText(e) }), "error");
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog
      open={open && !home}
      onClose={onClose}
      title={t("chat-sessiondialogs.rename_space")}
      footer={
        <>
          <Button tone="quiet" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button tone="primary" busy={busy} disabled={!next || next === session.space_name} onClick={() => void save()}>
            {t("common.save")}
          </Button>
        </>
      }
    >
      <form
        className="flex flex-col gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <Field label={t("chat-sessiondialogs.space_name")} value={name} onChange={setName} autoFocus />
        {session.space_kind !== "paseo" && <p className="text-label leading-relaxed text-ink-3">{t("chat-sessiondialogs.rename_space_hint", { engine: sessionEngineName(session) })}</p>}
        <button type="submit" hidden />
      </form>
    </Dialog>
  );
}

function Field({ label, value, onChange, autoFocus }: { label: string; value: string; onChange: (v: string) => void; autoFocus?: boolean }) {
  return (
    <label className="flex flex-col gap-1">
      <span className="text-label text-ink-3">{label}</span>
      <input
        value={value}
        autoFocus={autoFocus}
        onChange={(e) => onChange(e.target.value)}
        className="h-9 rounded-control bg-surface px-3 text-meta text-ink shadow-btn outline-none focus:shadow-[inset_0_0_0_1px_var(--accent)]"
      />
    </label>
  );
}

// "Ask on the side…" (#19005, lib/side-chat.ts): a question to a side chat of this Agent session, which shares its
// conversation, folder and tools and leaves it alone. Sending keeps the dialog (and the question) until the hub answers,
// then opens the new side in the Side sessions panel; a refusal keeps the question to try again.
export function SideChatDialog({ session, open, onClose }: { session: Session; open: boolean; onClose: () => void }) {
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (open) setText("");
  }, [open]);
  const question = text.trim();
  const ask = async () => {
    if (busy || !question) return;
    setBusy(true);
    try {
      const res = await askOnTheSide(session, question, currentLanguage());
      showSide(session.machine_id, sideParentOf(session), res.session_id);
      if (res.send_error) toast(t("chat-sessiondialogs.side_not_sent", { error: res.send_error }), "error");
      else toast(t("chat-sessiondialogs.side_started"), "ok");
      onClose();
    } catch (e) {
      toast(t("chat-sessiondialogs.side_failed", { error: errorText(e) }), "error");
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={t("chat-sessiondialogs.side_title")}
      footer={
        <>
          <Button tone="quiet" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button tone="primary" busy={busy} disabled={!question} onClick={() => void ask()}>
            {t("chat-sessiondialogs.side_ask")}
          </Button>
        </>
      }
    >
      <form
        className="flex flex-col gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          void ask();
        }}
      >
        <p className="text-label leading-relaxed text-ink-3">{t("chat-sessiondialogs.side_hint")}</p>
        <textarea
          value={text}
          autoFocus
          rows={4}
          maxLength={SIDE_TEXT_MAX}
          aria-label={t("chat-sessiondialogs.side_title")}
          placeholder={t("chat-sessiondialogs.side_placeholder")}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
              e.preventDefault();
              void ask();
            }
          }}
          className="min-h-24 resize-y rounded-control bg-surface px-3 py-2 text-meta text-ink shadow-btn outline-none focus:shadow-[inset_0_0_0_1px_var(--accent)]"
        />
      </form>
    </Dialog>
  );
}

// "Delete chat" (issue #801): the hub takes it out of every app's list; the transcript stays on the computer and the
// conversation comes back once it is used again (claude --resume).
export function DeleteSessionDialog({ session, machineName, open, onClose }: { session: Session; machineName: string; open: boolean; onClose: () => void }) {
  const [busy, setBusy] = useState(false);
  const wt = useAgentWorktree(session, open && !isUntouchedStart(session));
  const [cleanup, setCleanup] = useState<Cleanup>(KEEP);
  useEffect(() => {
    if (open) setCleanup(KEEP); // each time: keeping is the default
  }, [open]);
  const go = async () => {
    setBusy(true);
    try {
      await api(sessionPath(session.machine_id, session.session_id), { method: "DELETE" });
      dropSession(session.machine_id, session.session_id);
      if (location.pathname === href({ name: "session", mid: session.machine_id, sid: session.session_id })) navigate({ name: "home" }, true);
      toast(t("chat-sessiondialogs.deleted"), "ok");
      onClose();
      await runCleanup(session.machine_id, wt, cleanup, session.host);
    } catch (e) {
      toast(t("chat-sessiondialogs.delete_failed", { error: errorText(e) }), "error");
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={t("chat-sessiondialogs.delete_title")}
      footer={
        <>
          <Button tone="quiet" onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button tone="danger" busy={busy} disabled={!cleanupReady(wt, cleanup)} onClick={go}>
            {t("chat-sessiondialogs.delete")}
          </Button>
        </>
      }
    >
      <p className="text-meta leading-relaxed text-ink-2">
        {t("chat-sessiondialogs.delete_detail", { title: sessionTitle(session), machine: machineName })}
      </p>
      {wt && <WorktreeCleanup st={wt} value={cleanup} onChange={setCleanup} />}
    </Dialog>
  );
}
