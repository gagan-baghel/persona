// Machines › Add computer (docs/assistant/onboarding.md 4.2 "Your computers ↔ hub", 7.2 #11): pick the system, name it, and the hub adds the
// computer and gives its Persona Link a pairing link (POST /api/v1/auth/pair-codes {"add"}, feature machines_add). The
// dialog then says how to use the link on that system, waits for the computer to come online (the countdown and the
// polling of Settings › Devices › Connect a new device) and asks, on the same screen, whether it is yours (…/confirm | …/reject). With
// `confirm` it opens straight at that question for a computer already waiting to be confirmed (the main conversation's
// "Confirm computer"), and offers a new link if that computer is not online.
import { useEffect, useMemo, useRef, useState } from "react";
import { t } from "../../i18n";
import {
  addBody,
  addedUnder,
  addErrorText,
  addStage,
  canAddComputer,
  COMPUTER_OSES,
  confirmStage,
  isPending,
  knownOS,
  LINK_LINUX_DOC,
  neverConnected,
  linuxCommand,
  PERSONA_LINK_INSTALL_DOC,
  rememberOS,
  windowsCommand,
  type ComputerCodeReply,
  type ComputerOS,
} from "../../lib/add-computer";
import { api, ApiError, enc, errorText } from "../../lib/api";
import { readinessChanged } from "../../lib/readiness";
import { clock, secondsLeft } from "../../lib/connect-device";
import { BUILTIN_MANAGER, useChosenManager, useKnownDefault, useShownManager } from "../../lib/manager-choice";
import { useRoster } from "../../lib/managers";
import { useStore } from "../../lib/store";
import { usePublicUIPlacements } from "../../lib/ui-placements-client";
import type { UIPlacementVisibility } from "../../lib/ui-placements-wire";
import { documentPage, visiblePoll } from "../../lib/visible-poll";
import type { Machine } from "../../lib/types";
import { Button, copyText, Dialog, IconButton, Menu, Spinner, useMenu, type MenuItem } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { NARROW, useMedia } from "../../ui/media-query";
import { Field, inputClass, Segmented } from "../assistant/parts";
import { useShownOffline } from "../ManagerParts";
import {
  DEVICES_COPY_SETUP,
  DEVICES_SHARE_SETUP,
  projectDevicesActions,
} from "./devices-actions-placements";
import { SSHSetup } from "./SSHSetup";

const POLL_MS = 3000;
const NAME_MAX = 40; // the hub's limit (docs/protocol/protocol.md "Computer pairing codes")

/** A computer to give a new code to (one added before that has not connected), instead of adding one. */
export interface PendingComputer {
  id: string;
  name: string;
}

type Outcome = "confirmed" | "rejected" | null;

export function AddComputer({ open, onClose, onSSHAdded, again, confirm }: { open: boolean; onClose: () => void; onSSHAdded?: () => void; again?: PendingComputer | null; confirm?: PendingComputer | null }) {
  const [os, setOS] = useState<ComputerOS>("mac");
  const [name, setName] = useState("");
  const [code, setCode] = useState<ComputerCodeReply | null>(null);
  // the manager the code was asked for (a new computer's `add.manager`; none for a new code, or a hub without a roster)
  const [asked, setAsked] = useState<string | undefined>(undefined);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [now, setNow] = useState(() => Date.now());
  const [polled, setPolled] = useState<Machine[] | null>(null);
  const [outcome, setOutcome] = useState<Outcome>(null);
  const [answering, setAnswering] = useState<"confirm" | "reject" | null>(null);
  // the hub refused a new one (too_many_pending): the computers in the way are listed with "Remove"
  const [tooMany, setTooMany] = useState(false);
  const [removing, setRemoving] = useState("");
  const [sshOpen, setSSHOpen] = useState(false);
  const seen = useRef(false);
  // Only the latest pair-codes request may land: a reply to one made before the dialog closed or switched computers is dropped.
  const seq = useRef(0);
  // every assistant's computers, as the hub lists them: who waits to be confirmed (the hub's limit counts them all) and
  // where a reused one is
  const listed = useStore((s) => s.machines);
  const canAdd = useStore((s) => canAddComputer(s.features));
  const canSSH = useStore((s) => s.features.includes("machines_ssh"));
  // A new computer is the current assistant's (docs/assistant/managers.md "Clients"): its real id, the default's too,
  // once the roster said which that is; until then (the first moments after a reload) nothing is added, and a hub
  // without a roster gets the request it always got. A roster that failed to read (not a 404, which clears the pick)
  // leaves the kept pick, which is the one named. An offline one can't take one now.
  const roster = useRoster();
  const shownManager = useShownManager();
  const picked = useChosenManager();
  const knownDefault = useKnownDefault();
  const rosterKnown = Boolean(roster) || Boolean(knownDefault);
  const target = roster ? shownManager : (picked ?? undefined);
  const offline = useShownOffline();
  const publicPlacements = usePublicUIPlacements();
  const narrow = useMedia(NARROW);
  const devicesPlacement = useMemo(
    () => projectDevicesActions(publicPlacements, narrow ? "compact" : "regular"),
    [publicPlacements, narrow],
  );

  const reset = () => {
    setCode(null);
    setError("");
    setPolled(null);
    setOutcome(null);
    setAnswering(null);
    setTooMany(false);
    seen.current = false;
  };

  // body: {"add"} for a new computer, {"machine"} for a new code for one added before
  const make = async (body: object, chosen?: ComputerOS) => {
    const mine = ++seq.current;
    setBusy(true);
    setError("");
    try {
      const reply = await api<ComputerCodeReply>("/auth/pair-codes", { method: "POST", json: body });
      if (mine !== seq.current) return;
      if (chosen && reply.machine) rememberOS(reply.machine, chosen);
      reset();
      setNow(Date.now());
      setCode(reply);
      // a new code for the same computer (it expired) keeps what its first one asked for
      const add = (body as { add?: { manager?: string } }).add;
      if (add) setAsked(add.manager);
    } catch (e) {
      if (mine !== seq.current) return;
      setError(addErrorText(e));
      setTooMany(e instanceof ApiError && e.code === "too_many_pending");
    } finally {
      if (mine === seq.current) setBusy(false);
    }
  };

  useEffect(() => {
    seq.current++; // drop any reply still on its way
    setBusy(false);
    if (!open) return;
    reset();
    setSSHOpen(false);
    setAsked(undefined);
    setName("");
    if (again) {
      setOS(knownOS(listed.find((m) => m.id === again.id)?.os, again.id) ?? "mac");
      void make({ machine: again.id });
    } else if (confirm) setOS(knownOS(listed.find((m) => m.id === confirm.id)?.os, confirm.id) ?? "mac");
    else setOS("mac");
  }, [open, again?.id, confirm?.id]);

  const id = code?.machine ?? confirm?.id ?? "";
  const fromStore = listed.find((m) => m.id === id);
  const fromPoll = polled?.find((m) => m.id === id);
  // The WebSocket's list or the polled one, whichever has it online first.
  const machine = [fromStore, fromPoll].find((m) => m?.online) ?? fromStore ?? fromPoll;
  if (machine) seen.current = true;
  const left = code ? secondsLeft(code.expires_at, now) : 0;
  const stage = code ? addStage(machine, left, seen.current) : confirm ? confirmStage(machine) : null;
  const waiting = open && !!code && !outcome && (stage === "waiting" || stage === "expired");

  useEffect(() => {
    if (!waiting) return;
    const tick = setInterval(() => setNow(Date.now()), 1000);
    // Every 3 s while the tab is shown, and once on coming back, so a computer that came online meanwhile shows at once.
    // The code was just made, so the first read still waits one period: visiblePoll's immediate one is skipped.
    let started = false;
    const stop = visiblePoll(() => {
      if (!started) return;
      api<{ machines?: Machine[] }>("/machines")
        .then((r) => setPolled(r.machines ?? []))
        .catch(() => {});
    }, POLL_MS, documentPage);
    started = true;
    return () => (clearInterval(tick), stop());
  }, [waiting]);

  const answer = async (what: "confirm" | "reject") => {
    setAnswering(what);
    setError("");
    try {
      await api(`/machines/${enc(id)}/${what}`, { method: "POST" });
      setOutcome(what === "confirm" ? "confirmed" : "rejected");
      void readinessChanged(); // the main conversation's card follows (it may have been waiting on this computer)
    } catch (e) {
      setError(errorText(e));
    } finally {
      setAnswering(null);
    }
  };

  // "Remove" one of the computers that keep a new one from being added; the list follows the hub's next machines push
  const remove = async (m: Machine) => {
    setRemoving(m.id);
    try {
      await api(`/machines/${enc(m.id)}/reject`, { method: "POST" });
      // room for the new one now: back to the plain form, "Next" tries again
      setTooMany(false);
      setError("");
      void readinessChanged();
    } catch (e) {
      setError(errorText(e));
      setTooMany(false);
    } finally {
      setRemoving("");
    }
  };
  const blocking = tooMany ? listed.filter(isPending) : [];

  const shown = code?.name || machine?.name || again?.name || confirm?.name || name.trim();
  // the computer went to another assistant than the one asked for (or the hub didn't say where: one from before
  // add.manager), said on the screens that wait for it
  const under = code ? addedUnder(asked, code, listed.find((m) => m.id === code.machine)?.manager) : null;
  const underNote = under ? (
    <p role="status" data-added-under={under} className="rounded-[8px] bg-orange-tint px-3 py-2 text-tree-row leading-relaxed text-ink">
      {t("machines-addcomputer.added_under", { name: roster?.managers.find((m) => m.id === under)?.name ?? under })}
    </p>
  ) : null;
  // a new link for a computer that never came online (or for the one being confirmed, which is not online)
  const relink = again ?? (confirm && code ? confirm : null);
  const showSSH = canSSH && !busy && !code && !again && !confirm;
  let body: React.ReactNode;
  let footer: React.ReactNode = (
    /* closes the add-computer dialog */
    <Button tone="quiet" onClick={onClose}>
      {t("machines-addcomputer.close")}
    </Button>
  );

  if (showSSH && sshOpen) {
    body = null;
  } else if (!code && again) {
    body = error ? <Failure text={error} onRetry={() => void make({ machine: again.id })} /> : <Busy />;
  } else if (!code && !confirm && offline) {
    // the current assistant is offline: nothing is added to it now
    body = (
      <div className="flex flex-col items-center gap-2 py-6 text-center" data-stage="assistant-offline">
        <span className="mb-1 flex size-11 items-center justify-center rounded-full bg-field text-ink-3">
          <Icon name="machine" size={19} />
        </span>
        <p className="max-w-[340px] text-meta leading-relaxed text-ink-2">{t("machines-addcomputer.assistant_offline", { name: offline.manager.name })}</p>
      </div>
    );
  } else if (!code && !confirm) {
    const trimmed = name.trim();
    const submit = () => trimmed && !busy && rosterKnown && void make(addBody(trimmed, os, target), os);
    body = (
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault();
          submit();
        }}
      >
        <div>
          <span className="mb-1 block text-label font-medium text-ink-2">{t("machines-addcomputer.os")}</span>
          <Segmented<ComputerOS> label={t("machines-addcomputer.os")} value={os} onChange={setOS} options={COMPUTER_OSES.map((v) => ({ v, label: t(`machines-addcomputer.os_${v}`) }))} />
        </div>
        <Field label={t("machines-addcomputer.name")} note={t("machines-addcomputer.name_note")}>
          <input
            className={inputClass}
            value={name}
            maxLength={NAME_MAX}
            autoFocus
            placeholder={t(`machines-addcomputer.name_placeholder_${os}`)}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        {tooMany && blocking.length > 0 ? (
          <TooMany machines={blocking} removing={removing} onRemove={(m) => void remove(m)} />
        ) : (
          error && (
            <p role="alert" className="rounded-[8px] bg-red-tint px-3 py-2 text-tree-row leading-relaxed text-red">
              {error}
            </p>
          )
        )}
      </form>
    );
    footer = (
      <>
        {/* cancels the add-computer form */}
        <Button tone="quiet" onClick={onClose}>
          {t("machines-addcomputer.cancel")}
        </Button>
        {/* busy until the roster says whose the computer will be (the first moments after a reload) */}
        {/* submits the add-computer form */}
        <Button tone="primary" disabled={!trimmed} busy={busy || !rosterKnown} onClick={submit}>
          {t("machines-addcomputer.next")}
        </Button>
      </>
    );
  } else if (outcome === "confirmed" || stage === "connected") {
    body = <Result icon="check" tone="text-green" title={t("machines-addcomputer.confirmed", { name: shown })} hint={t("machines-addcomputer.confirmed_hint")} />;
    footer = (
      /* closes the add-computer dialog after confirmation */
      <Button tone="primary" onClick={onClose}>{t("machines-addcomputer.done")}</Button>
    );
  } else if (outcome === "rejected" || stage === "gone") {
    body = (
      <Result
        icon="trash"
        tone="text-ink-3"
        title={t(outcome === "rejected" ? "machines-addcomputer.rejected" : "machines-addcomputer.gone", { name: shown })}
        hint={t("machines-addcomputer.rejected_hint")}
      />
    );
    footer = (
      /* closes the add-computer dialog after rejection */
      <Button tone="primary" onClick={onClose}>{t("machines-addcomputer.done")}</Button>
    );
  } else if (stage === "joined" && machine) {
    const about = [machine.system?.name || machine.os, machine.hostname].filter(Boolean).join(" · ");
    body = (
      <div className="flex flex-col items-center gap-2 py-4 text-center" data-stage="joined">
        <span className="mb-1 flex size-11 items-center justify-center rounded-full bg-orange-tint text-orange">
          <Icon name="machine" size={19} />
        </span>
        <p className="text-[14px] font-medium text-ink">{t("machines-addcomputer.joined", { name: shown })}</p>
        {about && <p className="text-label text-ink-3">{about}</p>}
        {underNote}
        <p className="max-w-[340px] text-tree-row leading-relaxed text-ink-2">{t("machines-addcomputer.joined_hint")}</p>
        {error && <p role="alert" className="text-tree-row text-red">{error}</p>}
      </div>
    );
    footer = (
      <>
        {/* host-protected pairing rejection inside confirmation dialog */}
        <Button tone="secondary" busy={answering === "reject"} disabled={!!answering} onClick={() => void answer("reject")}>
          {t("machines-addcomputer.reject")}
        </Button>
        {/* host-protected pairing confirmation inside confirmation dialog */}
        <Button tone="primary" busy={answering === "confirm"} disabled={!!answering} onClick={() => void answer("confirm")}>
          {t("machines-addcomputer.confirm")}
        </Button>
      </>
    );
  } else if (stage === "offline") {
    body = (
      <div className="flex flex-col items-center gap-2 py-6 text-center" data-stage="offline">
        <span className="mb-1 flex size-11 items-center justify-center rounded-full bg-orange-tint text-orange">
          <Icon name="machine" size={19} />
        </span>
        <p className="text-[14px] font-medium text-ink">{t("machines-addcomputer.offline", { name: shown })}</p>
        <p className="max-w-[340px] text-tree-row leading-relaxed text-ink-2">{t(canAdd ? "machines-addcomputer.offline_hint" : "machines-addcomputer.offline_hint_old")}</p>
        {error && <p role="alert" className="text-tree-row text-red">{error}</p>}
      </div>
    );
    footer = (
      <>
        {/* closes the offline confirmation dialog */}
        <Button tone="quiet" onClick={onClose}>
          {t("machines-addcomputer.close")}
        </Button>
        {/* host-protected removal of an unrecognised computer */}
        <Button tone="secondary" busy={answering === "reject"} disabled={!!answering || busy} onClick={() => void answer("reject")}>
          {t("machines-addcomputer.remove")}
        </Button>
        {canAdd && (
          /* requests a fresh pairing link for the offline computer */
          <Button tone={machine?.error_code === "never_connected" ? "primary" : "secondary"} busy={busy} disabled={!!answering} onClick={() => void make({ machine: id })}>
            {t("machines-addcomputer.new_link")}
          </Button>
        )}
      </>
    );
  } else if (stage === "expired") {
    body = (
      <div className="flex flex-col items-center gap-3 py-8 text-center">
        <p className="text-meta text-ink-2">{t("machines-addcomputer.expired")}</p>
        {error && <p role="alert" className="text-tree-row text-red">{error}</p>}
        {/* generates a replacement pairing code after expiry */}
        <Button tone="primary" busy={busy} onClick={() => void make({ machine: id })}>
          {t("machines-addcomputer.new_code")}
        </Button>
      </div>
    );
  } else if (!code) {
    body = <Busy />; // confirming: every stage without a code is drawn above
  } else {
    body = (
      <div className="flex flex-col gap-4" data-stage="waiting">
        {underNote}
        {relink && (
          // The hub does not know which system a computer that never connected runs: let the user switch.
          <Segmented<ComputerOS> label={t("machines-addcomputer.os")} value={os} onChange={setOS} options={COMPUTER_OSES.map((v) => ({ v, label: t(`machines-addcomputer.os_${v}`) }))} />
        )}
        <Instructions
          os={os}
          code={code}
          copyVis={devicesPlacement.visibility[DEVICES_COPY_SETUP]}
          shareVis={devicesPlacement.visibility[DEVICES_SHARE_SETUP]}
          pinnedOrder={devicesPlacement.pinned}
          moreOrder={devicesPlacement.more}
        />
        <div className="flex items-center justify-between gap-3 rounded-[10px] bg-field px-3 py-2.5 text-tree-row text-ink-2">
          <span className="flex min-w-0 items-center gap-2">
            <Spinner />
            <span className="truncate">{t("machines-addcomputer.waiting", { name: shown })}</span>
          </span>
          <span className="shrink-0 whitespace-nowrap tabular-nums text-ink-3">{t("machines-addcomputer.expires", { time: clock(left) })}</span>
        </div>
      </div>
    );
  }

  return (
    <Dialog open={open} onClose={onClose} width={480} title={again ? t("machines-addcomputer.title_again", { name: again.name }) : confirm ? t("machines-addcomputer.title_confirm") : t("machines-addcomputer.title")} footer={footer}>
      {body}
      {showSSH && (
        <SSHSetup open={sshOpen} onToggle={setSSHOpen} className={sshOpen ? undefined : "mt-4"}
          test={(host, signal) => api("/machines/ssh/test", { method: "POST", json: { ssh_host: host }, signal })}
          add={(input, signal) => api("/machines/ssh", { method: "POST", json: input, signal })}
          errorText={sshSetupError}
          ownerName={shownManager !== BUILTIN_MANAGER ? roster?.managers.find((m) => m.id === BUILTIN_MANAGER)?.name : undefined}
          onAdded={() => {
            onSSHAdded?.();
            void readinessChanged();
            onClose();
          }} />
      )}
    </Dialog>
  );
}

function sshSetupError(error: unknown): string {
  if (error instanceof ApiError && error.isJson && (error.code?.startsWith("ssh_") || error.code === "invalid_ssh_host")) {
    return error.message;
  }
  return errorText(error);
}

/** How to use the link on that system: one line on Linux and Windows, Persona Link on a Mac. */
function Instructions({
  os,
  code,
  copyVis,
  shareVis,
  pinnedOrder,
  moreOrder,
}: {
  os: ComputerOS;
  code: ComputerCodeReply;
  copyVis: UIPlacementVisibility;
  shareVis: UIPlacementVisibility;
  pinnedOrder: readonly string[];
  moreOrder: readonly string[];
}) {
  const macMenu = useMenu();
  if (os === "linux") {
    const { line, installs } = linuxCommand(code);
    return (
      <Steps>
        <Step n={1}>
          {t(installs ? "machines-addcomputer.linux_step_install" : "machines-addcomputer.linux_step_pair")}
          {!installs && (
            <>
              {" "}
              <a href={LINK_LINUX_DOC} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-0.5 whitespace-nowrap text-accent-ink hover:underline">
                {t("machines-addcomputer.linux_install_link")}
                <Icon name="external" size={11} />
              </a>
            </>
          )}
        </Step>
        <Command line={line} label={t("machines-addcomputer.copy_command")} copyVis={copyVis} />
        <Step n={2}>{t("machines-addcomputer.linux_step_done")}</Step>
      </Steps>
    );
  }
  if (os === "windows") {
    return (
      <Steps>
        <Step n={1}>{t("machines-addcomputer.windows_step_get")}</Step>
        <Step n={2}>{t("machines-addcomputer.windows_step_run")}</Step>
        <Command line={windowsCommand(code.pair_url)} label={t("machines-addcomputer.copy_command")} copyVis={copyVis} />
        <p className="pl-7 text-submeta leading-relaxed text-ink-3">{t("machines-addcomputer.windows_note")}</p>
      </Steps>
    );
  }
  const share = typeof navigator !== "undefined" && typeof navigator.share === "function";
  const shareAction = () => void navigator.share({ title: t("machines-addcomputer.share_title"), text: code.pair_url }).catch(() => {});
  const macPinned = pinnedOrder.filter((id) => id === DEVICES_COPY_SETUP || (id === DEVICES_SHARE_SETUP && share));
  const macMoreItems: MenuItem[] = [];
  for (const id of moreOrder) {
    if (id === DEVICES_COPY_SETUP) {
      macMoreItems.push(
        // overflow row for projected copy-setup action
        { key: "copy-setup", label: t("machines-addcomputer.copy_link"), icon: "copy", onSelect: () => void copyText(code.pair_url) },
      );
    } else if (id === DEVICES_SHARE_SETUP && share) {
      macMoreItems.push(
        // overflow row for projected share-setup action
        { key: "share-setup", label: t("machines-addcomputer.share_link"), icon: "send", onSelect: shareAction },
      );
    }
  }
  return (
    <Steps>
      <Step n={1}>
        {t("machines-addcomputer.mac_step_install")}{" "}
        <a href={PERSONA_LINK_INSTALL_DOC} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-0.5 whitespace-nowrap text-accent-ink hover:underline">
          {t("machines-addcomputer.mac_install_link")}
          <Icon name="external" size={11} />
        </a>
      </Step>
      <Step n={2}>{t("machines-addcomputer.mac_step_link")}</Step>
      {(macPinned.length > 0 || macMoreItems.length > 0) && (
        <div className="flex flex-wrap items-center gap-2 pl-7">
          {macPinned.map((id) =>
            id === DEVICES_COPY_SETUP ? (
              copyVis === "pinned" && (
                <span key={id} data-ui-placement={DEVICES_COPY_SETUP} className="inline-flex">
                  {/* projected copy-setup action */}
                  <Button icon="copy" onClick={() => void copyText(code.pair_url)}>
                    {t("machines-addcomputer.copy_link")}
                  </Button>
                </span>
              )
            ) : shareVis === "pinned" && share ? (
              <span key={id} data-ui-placement={DEVICES_SHARE_SETUP} className="inline-flex">
                {/* projected share-setup action */}
                <Button icon="send" onClick={shareAction}>
                  {t("machines-addcomputer.share_link")}
                </Button>
              </span>
            ) : null,
          )}
          {macMoreItems.length > 0 && (
            <>
              {/* overflow menu trigger for tucked setup copy/share actions */}
              <IconButton icon="more" label={t("machines-addcomputer.copy_link")} active={Boolean(macMenu.anchor)} onClick={macMenu.open} />
              {macMenu.anchor && (
                /* overflow menu for projected setup copy/share actions */
                <Menu anchor={macMenu.anchor} onClose={macMenu.close} align="right" items={macMoreItems} />
              )}
            </>
          )}
        </div>
      )}
    </Steps>
  );
}

function Steps({ children }: { children: React.ReactNode }) {
  return <div className="flex flex-col gap-2.5">{children}</div>;
}

function Step({ n, children }: { n: number; children: React.ReactNode }) {
  return (
    <div className="flex items-start gap-2.5 text-meta leading-relaxed text-ink">
      <span className="mt-px flex size-[18px] shrink-0 items-center justify-center rounded-full bg-accent-tint text-[11px] font-semibold text-accent-ink tabular-nums">{n}</span>
      <span className="min-w-0">{children}</span>
    </div>
  );
}

/** A command to paste, whole, with its copy button (it carries the pairing link: no wrapping into a shell's two lines). */
function Command({ line, label, copyVis }: { line: string; label: string; copyVis: UIPlacementVisibility }) {
  const menu = useMenu();
  return (
    <div className="ml-7 flex items-start gap-2 rounded-[16px] bg-inset p-2 pl-3">
      <code className="min-w-0 flex-1 select-all break-all py-1 font-mono text-submeta leading-relaxed text-ink">{line}</code>
      {copyVis === "pinned" && (
        <span data-ui-placement={DEVICES_COPY_SETUP} className="inline-flex">
          {/* projected copy-setup command action */}
          <Button icon="copy" onClick={() => void copyText(line)}>
            {label}
          </Button>
        </span>
      )}
      {copyVis === "more" && (
        <>
          {/* overflow menu trigger for tucked copy-setup command action */}
          <IconButton icon="more" label={label} active={Boolean(menu.anchor)} onClick={menu.open} />
          {menu.anchor && (
            /* overflow menu for projected copy-setup command action */
            <Menu
              anchor={menu.anchor}
              onClose={menu.close}
              align="right"
              items={[
                // overflow row for projected copy-setup command action
                { key: "copy-command", label, icon: "copy", onSelect: () => void copyText(line) },
              ]}
            />
          )}
        </>
      )}
    </div>
  );
}

/** The computers waiting that keep a new one from being added (the hub takes 3): those that never connected say so,
 *  not "Waiting for you" (there is nothing to confirm yet), and each can be removed here. */
function TooMany({ machines, removing, onRemove }: { machines: Machine[]; removing: string; onRemove: (m: Machine) => void }) {
  const never = machines.every(neverConnected);
  return (
    <div role="alert" className="flex flex-col gap-2 rounded-[8px] bg-orange-tint px-3 py-2.5" data-too-many>
      <p className="text-tree-row leading-relaxed text-ink">
        {t(never ? "machines-addcomputer.too_many_never" : "machines-addcomputer.too_many_waiting", { count: machines.length })}
      </p>
      <ul className="flex flex-col gap-1">
        {machines.map((m) => (
          <li key={m.id} className="flex min-h-8 items-center gap-2">
            <Icon name="machine" size={13} className="shrink-0 text-ink-3" />
            <span className="min-w-0 flex-1 truncate text-tree-row text-ink">{m.name}</span>
            <span className="shrink-0 text-submeta whitespace-nowrap text-ink-3">
              {neverConnected(m) ? t("machines-addcomputer.never_connected") : m.online ? t("machines-addcomputer.waiting_confirm") : t("machines-addcomputer.offline_short")}
            </span>
            {/* removes a blocking pending computer from the too-many-pending recovery list */}
            <Button tone="secondary" busy={removing === m.id} disabled={!!removing} onClick={() => onRemove(m)}>
              {t("machines-addcomputer.remove")}
            </Button>
          </li>
        ))}
      </ul>
    </div>
  );
}

function Result({ icon, tone, title, hint }: { icon: "check" | "trash"; tone: string; title: string; hint: string }) {
  return (
    <div className="flex flex-col items-center gap-2 py-8 text-center">
      <Icon name={icon} size={28} stroke={2.2} className={tone} />
      <p className="text-[14px] font-medium text-ink">{title}</p>
      <p className="max-w-[340px] text-label leading-relaxed text-ink-3">{hint}</p>
    </div>
  );
}

function Busy() {
  return (
    <div className="flex justify-center py-10">
      <Spinner size={16} />
    </div>
  );
}

function Failure({ text, onRetry }: { text: string; onRetry: () => void }) {
  return (
    <div className="flex flex-col items-center gap-3 py-6 text-center">
      <p role="alert" className="text-meta text-red">{text}</p>
      {/* retries failed pairing code request */}
      <Button onClick={onRetry}>{t("machines-addcomputer.retry")}</Button>
    </div>
  );
}
