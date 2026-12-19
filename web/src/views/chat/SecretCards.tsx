// A secret run's and a secret hand-off's cards (lib/tool-detail.ts isSecretRun / isSecretHandoff): drawn only for such a
// permission, so they load with the first one (Interactions.tsx InteractionCard, behind PermissionCardFrame), off the
// first screen (#20767).
// What the agent is waiting on (questions, plans, permissions, terminal dialogs, MCP forms and links), as Beautiful UI's Approval Card.
import { useLayoutEffect, useRef, useState } from "react";
import { useComposition } from "../../lib/ime";
import { overlayOpen } from "../../lib/inbox-keys";
import { isShortcutsHeld } from "../../lib/shortcuts";
import type { Interaction } from "../../lib/types";
import { secretHandoffInput, secretRunInput, type HandoffLauncherKind } from "../../lib/tool-detail";
import { Button, SECRET_INPUT } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { t } from "../../i18n";
import { useChatCardTapGuard } from "./card-tap-guard";
import { Card, resolve, useCardKeys } from "./Interactions";
import { CardDetails, CardText } from "./CardDetails";

/** The commands a secret run's card lists before Details: the rest are one press away, beside the chat (#24195). */
const SHOWN_COMMANDS = 3;

/** A secret run's commands, numbered, each wrapped whole. */
function SecretCommands({ commands }: { commands: string[] }) {
  return (
    <ol className="flex flex-col gap-1 font-mono text-label leading-relaxed">
      {commands.map((c, i) => (
        <li key={i} className="flex items-baseline gap-2.5">
          <span aria-hidden className="w-3.5 shrink-0 text-right text-ink-3 tabular-nums select-none">{i + 1}</span>
          <code data-secret-run-command className="min-w-0 flex-1 whitespace-pre-wrap break-all text-ink">{c}</code>
        </li>
      ))}
    </ol>
  );
}

export function SecretRunCard({ ix }: { ix: Interaction }) {
  const [busy, setBusy] = useState<"run" | "decline" | null>(null);
  const [password, setPassword] = useState("");
  const input = useRef<HTMLInputElement>(null);
  const run = useRef<HTMLButtonElement>(null);
  const ime = useComposition();
  const keys = useCardKeys();
  const tapGuard = useChatCardTapGuard(ix);
  // a field taken off the page keeps its value until collected, and Firefox offers to save a formless password field
  // that is removed while it holds one (its form-removal capture): it is emptied before React removes it
  useLayoutEffect(() => {
    const el = input.current;
    return () => {
      if (el) el.value = "";
    };
  }, []);
  const { machine, purpose, delivery, commands } = secretRunInput(ix.tool_input);
  // without commands in tool_input the hub's summary (the computer, the purpose and every command) stands in for them;
  // with neither, nothing says what would run and Run stays off
  const summary = commands.length ? "" : (ix.summary?.trim() ?? "");
  // the hub refuses a password of spaces alone
  const ready = password.trim() !== "" && (commands.length > 0 || summary !== "");
  const label = ix.fields?.find((f) => f.key === "password")?.label?.trim() || t("chat-interactions.password");
  const send = async (body: Record<string, unknown>, key: "run" | "decline") => {
    setPassword("");
    setBusy(key);
    await resolve(ix, body, { handoffCard: true });
    setBusy(null);
  };
  return (
    <Card
      compact
      dotTone="warm"
      previewWhenTitleHidden
      kicker={t("chat-interactions.secret_run_kicker")}
      title={t("chat-interactions.secret_run_title", { machine })}
      subtitle={purpose || undefined}
      cardKeys={keys}
      tapGuard={tapGuard}
      footer={
        <span className="ml-auto flex items-center gap-2"
          onKeyDownCapture={(e) => {
            // Holding the key that moved focus must never activate Run.
            if (e.target === run.current && e.key === "Enter" &&
              (e.repeat || ime.busy(e.nativeEvent) || e.altKey || e.ctrlKey || e.metaKey || e.shiftKey)) {
              e.preventDefault();
              e.stopPropagation();
            }
          }}
        >
          <Button
            tone="secondary"
            busy={busy === "decline"}
            disabled={busy !== null}
            onClick={() => void send({ allow: false }, "decline")}
            className="rounded-control bg-transparent text-ink-2 enabled:hover:bg-danger-wash enabled:hover:text-red"
          >
            {t("chat-interactions.secret_run_decline")}
          </Button>
          <Button
            ref={run}
            tone="primary"
            busy={busy === "run"}
            disabled={busy !== null || !ready}
            onClick={() => void send({ allow: true, values: { password } }, "run")}
            className="rounded-control"
          >
            {t("chat-interactions.secret_run_run")}
          </Button>
        </span>
      }
    >
      <div className="flex flex-col gap-2.5">
        {(commands.length > 0 || summary) && (
          <div className="min-w-0 overflow-hidden rounded-control bg-inset shadow-hairline">
            <div className="flex items-center justify-between gap-2 px-3 pt-2 pb-1.5 text-submeta text-ink-3">
              <span className="min-w-0 truncate">
                {commands.length > 0
                  ? t("chat-interactions.secret_run_commands_count", { count: commands.length })
                  : t("chat-interactions.secret_run_commands")}
              </span>
              {delivery === "env" && (
                <span className="shrink-0 whitespace-nowrap font-mono text-ink-2">
                  {t("chat-interactions.secret_run_via_env")}
                </span>
              )}
            </div>
            <div className="px-3 pb-2.5">
              {commands.length > 0 ? (
                <>
                  <SecretCommands commands={commands.slice(0, SHOWN_COMMANDS)} />
                  {commands.length > SHOWN_COMMANDS && (
                    <CardDetails id={`${ix.id}:commands`} title={t("chat-interactions.secret_run_title", { machine })} className="mt-1">
                      <SecretCommands commands={commands} />
                    </CardDetails>
                  )}
                </>
              ) : (
                <CardText id={`${ix.id}:summary`} title={t("chat-interactions.secret_run_title", { machine })} text={summary} look="mono" data-secret-run-summary="" />
              )}
            </div>
          </div>
        )}
        <div className="flex flex-col gap-1.5">
          {/* The user's computer password, not this site's: "one-time-code" keeps Chrome from offering to save it (its
              password parser skips such fields) and from suggesting a generated one ("new-password" would); no name, no
              form. */}
          <div className="relative flex items-center">
            <input
              ref={input}
              type="password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              {...ime.handlers}
              onBlur={ime.onBlur}
              // Keep submission on the native Run button. Enter in the password
              // field can move focus there, but is never itself an approval.
              onKeyDown={(e) => {
                if (e.key !== "Enter" || e.defaultPrevented || ime.busy(e.nativeEvent) ||
                  e.repeat || e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
                const field = e.currentTarget;
                const doc = field.ownerDocument;
                if (doc.activeElement !== field || isShortcutsHeld() || overlayOpen(doc) ||
                  doc.querySelector("dialog[open], [data-shortcut-layer]") ||
                  field.closest("[inert], [hidden], [aria-hidden=true], fieldset[disabled]")) return;
                e.preventDefault();
                e.stopPropagation();
                if (ready && !busy && !window.personaDesktop) run.current?.focus();
                else field.blur();
              }}
              placeholder={label}
              aria-label={label}
              disabled={busy !== null}
              {...SECRET_INPUT}
              autoComplete="one-time-code"
              autoCapitalize="off"
              autoCorrect="off"
              enterKeyHint="done"
              className="h-9 w-full min-w-0 rounded-control bg-field pr-9 pl-3 text-meta text-ink shadow-hairline outline-none placeholder:text-ink-3 focus-visible:ring-2 focus-visible:ring-accent"
            />
            <Icon name="lock" size={14} className="pointer-events-none absolute right-3 text-ink-3" />
          </div>
          {delivery === "env" ? (
            <p role="alert" className="text-submeta leading-snug text-ink-3">
              {t("chat-interactions.secret_run_env_warning")}
            </p>
          ) : (
            <span className="text-submeta leading-snug text-ink-3">
              {t("chat-interactions.secret_run_note")}
            </span>
          )}
        </div>
      </div>
    </Card>
  );
}

/**
 * The hand-off card (#3962): secret values a provider holds, handed to one Agent run once the user approves here. Only
 * this card approves it (lib/card-answer.ts sends its approval with the card's feature; Overview's rows and the
 * notifications open the chat instead), and no key does: Allow is a press of its button. It says what goes where:
 * each variable with the item it comes from, the Agent and its computer, where it runs and what it is asked.
 */
/** What an Agent's hand-off starts through, as the card says it (#20563): a script's path, a shell function's or alias's
 *  name, a provider's, or claude. */
function handoffStarts(kind: HandoffLauncherKind, launcher: string): string {
  switch (kind) {
    case "script": return t("chat-interactions.secret_handoff_starts_script", { path: launcher });
    case "function": return t("chat-interactions.secret_handoff_starts_function", { name: launcher });
    case "alias": return t("chat-interactions.secret_handoff_starts_alias", { name: launcher });
    case "shell": return t("chat-interactions.secret_handoff_starts_shell", { name: launcher });
    case "provider": return t("chat-interactions.secret_handoff_starts_provider", { name: launcher });
    case "claude": return t("chat-interactions.secret_handoff_starts_claude");
  }
}

export function SecretHandoffCard({ ix }: { ix: Interaction }) {
  const [busy, setBusy] = useState<"allow" | "always" | "deny" | null>(null);
  const keys = useCardKeys();
  const tapGuard = useChatCardTapGuard(ix);
  const { variables, store, agent, machine, cwd, prompt, site, app, appId, launcher, launcherKind } = secretHandoffInput(ix.tool_input);
  // nothing says what would be handed over: only Deny
  const ready = variables.length > 0;
  const go = async (body: Record<string, unknown>, key: "allow" | "always" | "deny") => {
    setBusy(key);
    await resolve(ix, body, { handoffCard: true });
    setBusy(null);
  };
  // A browser fill (#20352) says the website, an app's fill the app and its bundle id; an Agent's hand-off what it
  // starts through (#20563), as it is.
  const fill = site !== "" || app !== "";
  const lead = app
    ? machine ? t("chat-interactions.secret_fill_app_lead", { machine, app }) : t("chat-interactions.secret_fill_app_lead_bare", { app })
    : site
      ? machine ? t("chat-interactions.secret_fill_lead", { machine, site }) : t("chat-interactions.secret_fill_lead_bare", { site })
      : agent
        ? t("chat-interactions.secret_handoff_lead", { agent, machine })
        : t("chat-interactions.secret_handoff_lead_unnamed", { machine });
  const starts = fill || !launcherKind ? "" : handoffStarts(launcherKind, launcher);
  const title = app
    ? t("chat-interactions.secret_fill_app_title")
    : site ? t("chat-interactions.secret_fill_title") : t("chat-interactions.secret_handoff_title");
  return (
    <Card
      kicker={t("chat-interactions.permission_kicker")}
      title={store ? ix.tool_title || ix.summary || t("chat-interactions.secret_handoff_title") : title}
      cardKeys={keys}
      tapGuard={tapGuard}
      footer={
        <>
          <Button tone="quiet" busy={busy === "deny"} disabled={busy !== null} onClick={() => void go({ allow: false }, "deny")}>
            {t("chat-interactions.deny")}
          </Button>
          <span className="flex gap-1.5">
            {ix.always_label && (
              <Button tone="secondary" busy={busy === "always"} disabled={busy !== null || !ready} onClick={() => void go({ allow: true, always: true }, "always")}>
                {t("chat-interactions.always_allow")}
              </Button>
            )}
            <Button tone="primary" busy={busy === "allow"} disabled={busy !== null || !ready} onClick={() => void go({ allow: true }, "allow")}>
              {t("chat-interactions.allow")}
            </Button>
          </span>
        </>
      }
    >
      <div className="flex flex-col gap-2">
        <p className="text-meta leading-relaxed text-ink">{store ? ix.summary : machine || fill ? lead : t("chat-interactions.secret_handoff_lead_bare")}</p>
        {starts && <p data-handoff-launcher className="text-meta leading-snug break-words text-ink-2">{starts}</p>}
        {app && appId && <p data-handoff-app-id className="font-mono text-label leading-snug break-all text-ink-2">{appId}</p>}
        <ul className="flex flex-col gap-1">
          {variables.map((v) => (
            <li key={v.name} data-handoff-variable className="flex min-w-0 items-baseline gap-2">
              <code className="shrink-0 font-mono text-label text-ink">{v.name}</code>
              <span className="min-w-0 break-words text-meta text-ink-2">{v.title ? `${v.provider} › ${v.title}` : v.provider}</span>
            </li>
          ))}
        </ul>
        {!fill && (cwd || prompt) && (
          <div className="flex flex-col gap-0.5 text-label leading-snug text-ink-3">
            {cwd && <span data-handoff-cwd className="truncate font-mono">{cwd}</span>}
            {prompt && <span data-handoff-prompt className="line-clamp-2">{prompt}</span>}
          </div>
        )}
        <span className="text-label leading-snug text-ink-3">
          {t("chat-interactions.secret_handoff_note")}
          {ix.always_label ? ` ${t("chat-interactions.secret_handoff_always_scope", { scope: ix.always_label })}` : ""}
        </span>
      </div>
    </Card>
  );
}
