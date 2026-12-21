// Put in terminal on a reply's shell code block (docs/web/web.md "Put in terminal"; docs/design/DESIGN_SYSTEM.md §3.11):
// the chat's action that ui/Markdown.tsx's CodeBlock draws after Copy and Wrap (ui/code-terminal.ts). Its own chunk with
// its words, loaded once a chat on a hub that opens My terminals shows a shell block. The rules are
// lib/put-in-terminal.ts's; this asks the hub, says what happened under the bar, and hands the command to the Terminal
// page (lib/pending-paste.ts), which types it without Enter once it has control of the shell.
import { useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { createPortal } from "react-dom";
import { t } from "../../i18n";
import { api, ApiError, credentialOwner, enc, errorText, subscribeCredentialOwner } from "../../lib/api";
import { useScopedMachines } from "../../lib/current-assistant";
import { homeHost, homeUnavailable, readRecency } from "../../lib/home-terminal";
import { useShownManager } from "../../lib/manager-choice";
import { machineWithHub } from "../../lib/mesh";
import { setPendingPaste } from "../../lib/pending-paste";
import { offersPutInTerminal, putTarget, terminalText, type Prepared } from "../../lib/put-in-terminal";
import { usePutInTerminalSetting } from "../../lib/put-in-terminal-pref";
import { navigate } from "../../lib/router";
import { HOME_FEATURE } from "../../lib/shell-entry";
import { getSession, useStore } from "../../lib/store";
import { Button, copyText, IconButton, Spinner, toast } from "../../ui/atoms";
import type { CodeTerminalProps } from "../../ui/code-terminal";
import { Icon } from "../../ui/icons";
import { checkFullDevice, knownFullDevice, listingOf, readListings, readsVersion, subscribeReads } from "./put-in-terminal-reads";

/** A listing older than this is read again when the button is pressed, before the shell is chosen. */
const FRESH_MS = 5_000;
/** The longest a press waits for those reads: a computer slow to answer leaves the choice to the listings held. */
const PRESS_WAIT_MS = 3_000;

/** What the bar says under itself after a press: why nothing went into a terminal, and what can be done instead. */
type Say =
  | { kind: "empty" | "too_long" | "choose" }
  | { kind: "offline" | "unable" | "unable_outdated" | "lines"; computer: string }
  | { kind: "failed"; computer: string; error: string; retry: () => void };

/** The command goes to `/shell/<mid>/<id>`, where the Terminal page types it once it has control of the shell; `fresh`:
 *  a tab this press opened. */
function hand(mid: string, id: string, computer: string, fresh: boolean, put: { text: string; lines: number }) {
  setPendingPaste({ mid, id, text: put.text, lines: put.lines, computer, fresh });
  navigate({ name: "shell", mid, id });
}

export function PutInTerminal({ chat, text, lang, notice }: CodeTerminalProps) {
  const hub = useStore((s) => s.features.includes(HOME_FEATURE));
  const setting = usePutInTerminalSetting();
  const owner = useSyncExternalStore(subscribeCredentialOwner, credentialOwner, credentialOwner);
  const manager = useShownManager();
  useSyncExternalStore(subscribeReads, readsVersion);
  const scoped = useScopedMachines();
  const all = useStore((s) => s.machines);
  // the computers a press can use: the assistant's, or only the Agent's own (another assistant's, too), since an Agent's
  // command goes there and nowhere else; only they decide whether the button shows (principle 2)
  const computers = useMemo(() => (chat.assistant ? scoped : all.filter((m) => m.id === chat.mid)), [chat.assistant, chat.mid, scoped, all]);
  const onlineKey = computers.filter((m) => m.online).map((m) => m.id).join("\n");
  const full = knownFullDevice(owner, manager);
  useEffect(() => {
    if (hub && setting) void checkFullDevice(owner, manager);
  }, [hub, setting, owner, manager]);
  useEffect(() => {
    if (hub && setting && full) void readListings(onlineKey ? onlineKey.split("\n") : []);
  }, [hub, setting, full, onlineKey]);
  const capable = onlineKey ? onlineKey.split("\n").filter((mid) => homeHost(listingOf(mid))).length : 0;
  const offered = offersPutInTerminal({ hub, fullDevice: full === true, setting, capable });

  const [busy, setBusy] = useState(false);
  const [say, setSay] = useState<Say | null>(null);
  const [copyable, setCopyable] = useState("");
  const alive = useRef(true);
  // set again on mount: React's development double mount runs the cleanup once before the button is used
  useEffect(() => {
    alive.current = true;
    return () => void (alive.current = false);
  }, []);

  // a press whose fresh read found the computer can no longer keeps the button until what it says is closed
  if (!offered && !busy && !say) return null;
  const name = (mid: string) => machineWithHub(mid, all);

  /** A new tab of My terminals on `mid` (in `cwd`), then the command goes there; a failure is said with Retry and Copy. */
  const openTab = async (mid: string, cwd: string | undefined, put: { text: string; lines: number }) => {
    const at = location.pathname + location.search;
    setSay(null);
    setBusy(true);
    try {
      const res = await api<{ terminal: string }>(`/machines/${enc(mid)}/panes`, { method: "POST", json: { home: true, reuse: false, ...(cwd && { cwd }) } });
      // the user went elsewhere meanwhile: the page is not taken from them; the shell waits for a tap
      if (!alive.current || location.pathname + location.search !== at) {
        toast(t("chat-putinterminal.ready", { computer: name(mid) }), "info", { label: t("chat-putinterminal.open"), run: () => hand(mid, res.terminal, name(mid), true, put) });
        return;
      }
      hand(mid, res.terminal, name(mid), true, put);
    } catch (e) {
      if (!alive.current) return;
      if (e instanceof ApiError && e.status === 409 && e.body.code === "node_outdated") setSay({ kind: "unable_outdated", computer: name(mid) });
      else
        setSay({
          kind: "failed",
          computer: name(mid),
          error: e instanceof ApiError && e.status === 403 ? t("terminal-shellpage.forbidden") : errorText(e),
          retry: () => void openTab(mid, cwd, put),
        });
    } finally {
      if (alive.current) setBusy(false);
    }
  };

  const press = async () => {
    if (busy) return;
    setSay(null);
    const put: Prepared = terminalText(text, lang);
    setCopyable("refused" in put ? text.replace(/\n$/, "") : put.text);
    if ("refused" in put) return setSay({ kind: put.refused });
    const ids = onlineKey ? onlineKey.split("\n") : [];
    setBusy(true);
    await Promise.race([readListings(ids, FRESH_MS), new Promise((done) => setTimeout(done, PRESS_WAIT_MS))]);
    if (!alive.current) return;
    setBusy(false);
    const listings = Object.fromEntries(ids.map((mid) => [mid, listingOf(mid)]));
    const cwd = chat.assistant ? undefined : getSession(chat.mid, chat.sid)?.cwd || undefined;
    const target = putTarget({ chat: { assistant: chat.assistant, mid: chat.mid, cwd }, computers, listings, recency: readRecency(), lines: put.lines });
    switch (target.kind) {
      case "shell":
        return hand(target.mid, target.id, name(target.mid), false, put);
      case "tab":
        return void openTab(target.mid, target.cwd, put);
      case "choose":
        return setSay({ kind: "choose" });
      case "copy": {
        const why = target.why === "unable" && homeUnavailable(listings[target.mid]) === "outdated" ? "unable_outdated" : target.why;
        return setSay({ kind: why, computer: name(target.mid) });
      }
    }
  };

  return (
    <>
      <button
        type="button"
        title={t("chat-putinterminal.put_title")}
        aria-busy={busy || undefined}
        onClick={() => void press()}
        data-put-in-terminal=""
        className="touch-hit inline-flex min-h-6 shrink-0 items-center gap-1 whitespace-nowrap rounded-chip px-1.5 py-0.5 text-ink-3 transition-colors duration-150 hover:bg-hover-2 hover:text-ink focus-visible:text-ink"
      >
        {busy ? <Spinner size={12} /> : <Icon name="terminal" size={12.5} stroke={1.9} />}
        {t("chat-putinterminal.put")}
      </button>
      {say && notice && createPortal(<Notice say={say} copyable={copyable} onClose={() => setSay(null)} />, notice)}
    </>
  );
}

function noticeWords(say: Say): string {
  switch (say.kind) {
    case "failed":
      return t("chat-putinterminal.failed", { computer: say.computer, error: say.error });
    case "empty":
      return t("chat-putinterminal.empty");
    case "too_long":
      return t("chat-putinterminal.too_long");
    case "choose":
      return t("chat-putinterminal.choose");
    case "offline":
      return t("chat-putinterminal.offline", { computer: say.computer });
    case "unable":
      return t("chat-putinterminal.unable", { computer: say.computer });
    case "unable_outdated":
      return t("chat-putinterminal.unable_outdated", { computer: say.computer });
    case "lines":
      return t("chat-putinterminal.lines", { computer: say.computer });
  }
}

/** Under the bar: why the command went nowhere, with what to do instead (Retry, Copy, or the Terminal page). */
function Notice({ say, copyable, onClose }: { say: Say; copyable: string; onClose: () => void }) {
  const words = noticeWords(say);
  const reach = "pointer-coarse:min-h-11";
  return (
    <div
      role={say.kind === "failed" ? "alert" : "status"}
      data-put-notice={say.kind}
      className="flex flex-wrap items-center gap-x-2 gap-y-1.5 border-t border-line px-3 py-2 text-xs text-ink-2 select-none"
    >
      <Icon name={say.kind === "failed" ? "warning" : "info"} size={13} className="shrink-0 text-ink-3" />
      <span className="min-w-0 flex-1 basis-48 break-words">{words}</span>
      <div className="ml-auto flex shrink-0 items-center gap-2">
        {say.kind === "failed" && (
          <Button size="sm" tone="secondary" icon="retry" className={reach} onClick={() => { onClose(); say.retry(); }}>
            {t("terminal-shellpage.retry")}
          </Button>
        )}
        {say.kind === "choose" ? (
          <Button size="sm" tone="secondary" icon="terminal" className={reach} onClick={() => { onClose(); navigate({ name: "shell" }); }}>
            {t("chat-putinterminal.open_terminal")}
          </Button>
        ) : say.kind !== "empty" && (
          <Button size="sm" tone="secondary" icon="copy" className={reach} onClick={() => { onClose(); void copyText(copyable); }}>
            {t("ui-markdown.copy")}
          </Button>
        )}
        <IconButton icon="x" label={t("common.close")} size={24} iconSize={13} onClick={onClose} />
      </div>
    </div>
  );
}
