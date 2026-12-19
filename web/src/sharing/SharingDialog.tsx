import { useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { formatDate, formatList, t } from "../i18n";
import { credentialOwner, onCredentialChange } from "../lib/api";
import { defaultKnown, defaultManager, onManagerChoice, shownManager } from "../lib/manager-choice";
import { getState, onHubEvent, subscribe } from "../lib/store";
import type { Session } from "../lib/types";
import { Button, Dialog, Spinner, Switch, toast } from "../ui/atoms";
import { askConfirm } from "../ui/confirm";
import { Disclosure } from "../ui/Disclosure";
import { DisclosureSection } from "../ui/DisclosureSection";
import { Icon } from "../ui/icons";
import { MarkdownOnDemand } from "../ui/MarkdownOnDemand";
import { ShareSize } from "../ui/share-tokens";
import "../ui/share-tokens.css";
import { SharesClient } from "./client";
import { ShareChoice as Choice } from "./ShareChoice";
import { EXPIRY_DAYS, publicBrowserOrigin, SharingModel, type ExpiryChoice, type Missing } from "./model";
import type { Catalog, PublicMessage, Selection, ShareMetadata, ShareTargetKind } from "./types";

// The Share dialog (#26515; docs/design/DESIGN_SYSTEM.md 4.9), one for a Persona conversation and an Agent session:
// it checks every prerequisite as it opens and lists what is missing at once with its fix, shows each link as one
// row with Copy and Stop sharing, and keeps the form short, its less used settings folded.

const label = (key: string, params?: Record<string, string | number>) => t(`agent-sharing.${key}`, params);
const failures = new Set(["source_changed", "ownership_conflict", "member_hub", "share_link_unrecoverable", "scope_changed", "lost", "insecure_transport_ack_required"]);
export function sharingError(code: string | null) {
  if (!code) return "";
  return label(failures.has(code) ? code : /conflict|expired|changed|stale/.test(code) ? "conflict" : "failure");
}
function scope(session: Session, kind: ShareTargetKind) {
  const state = getState();
  if (kind === "assistant") {
    return JSON.stringify({
      owner: credentialOwner(), manager: shownManager(), default: defaultManager(), known: defaultKnown(),
      mesh: state.mesh.map((m) => [m.hub_id, m.self]).sort(),
      session: [session.machine_id, session.session_id, session.manager],
    });
  }
  const machine = state.machines.find((m) => m.id === session.machine_id);
  const live = state.sessions[session.machine_id]?.find((s) => s.session_id === session.session_id && (!session.manager || s.manager === session.manager)) ?? session;
  return JSON.stringify({ owner: credentialOwner(), manager: shownManager(), default: defaultManager(), known: defaultKnown(),
    mesh: state.mesh.map((m) => [m.hub_id, m.self]).sort(), machine: machine && [machine.id, machine.machine_uid, machine.manager, machine.hub_id],
    session: [live.machine_id, live.session_id, live.manager, live.source_instance_id] });
}

/** `title`: the chat's name as the page that opened this shows it; a new link is titled with it (its page's heading),
 *  and the dialog shows it. Undefined when that page shows only a placeholder: the hub then titles the link itself. */
export default function SharingDialog({ session, targetKind, title, onClose }: { session: Session; targetKind?: ShareTargetKind; title?: string; onClose: () => void }) {
  const kind: ShareTargetKind = targetKind ?? (session.assistant ? "assistant" : "agent");
  const [, redraw] = useState(0); const modelRef = useRef<SharingModel | null>(null);
  const [model, setModel] = useState<SharingModel | null>(null);
  const [previewOpen, setPreviewOpen] = useState(false);
  const [copyState, setCopyState] = useState<{ key: string; status: "copied" | "failed" } | null>(null);
  const props = useRef({ session, onClose, kind, title }); props.current = { session, onClose, kind, title };
  useEffect(() => {
    const original = scope(session, kind);
    let manager: string;
    if (kind === "assistant") {
      manager = session.manager || shownManager() || (defaultKnown() ? defaultManager() : "");
    } else {
      const machine = getState().machines.find((m) => m.id === session.machine_id);
      const conflict = !!session.manager && !!machine?.manager && session.manager !== machine.manager;
      manager = conflict ? "" : session.manager ?? machine?.manager ?? (defaultKnown() ? defaultManager() : "");
    }
    const client = new SharesClient(manager, session.machine_id, session.session_id, () => scope(props.current.session, props.current.kind) === original, kind);
    const next = new SharingModel(client, () => redraw((n) => n + 1), () => props.current.title?.trim() ?? "");
    modelRef.current = next; setModel(next); void next.open();
    const retire = () => { next.dispose(); props.current.onClose(); };
    const check = () => { if (!client.valid()) retire(); };
    const offs = [onCredentialChange(retire), onManagerChoice(retire), subscribe(check), onHubEvent("hello", retire), onHubEvent("managers", retire)];
    const storage = () => { credentialOwner(); check(); }; window.addEventListener("storage", storage);
    return () => { offs.forEach((off) => off()); window.removeEventListener("storage", storage); next.dispose(); modelRef.current = null; };
  }, [session.machine_id, session.session_id, session.manager, kind]);
  const close = () => { if (!model?.state.busy) { model?.dispose(); onClose(); } };
  const state = model?.state;
  const deadlines = [state?.preview?.expires_at, state?.catalog?.expires_at].filter((value): value is string => !!value).map(Date.parse);
  const validityDeadline = Math.min(...deadlines);
  useEffect(() => {
    const remaining = validityDeadline - Date.now();
    if (!Number.isFinite(remaining) || remaining <= 0) return;
    const timer = setTimeout(() => redraw((n) => n + 1), Math.min(remaining + 1, 2_147_483_647));
    return () => clearTimeout(timer);
  }, [validityDeadline]);
  const copyURL = async (key: string, url: string) => {
    const current = modelRef.current; if (!url || !current?.client.valid()) return;
    setCopyState(null);
    try { await navigator.clipboard.writeText(url); if (current === modelRef.current && current.client.valid()) setCopyState({ key, status: "copied" }); }
    catch { if (current === modelRef.current && current.client.valid()) setCopyState({ key, status: "failed" }); }
  };
  // A new link is copied as it is made: the click that made it is the one that asked for it.
  const createdID = state?.createdID;
  useEffect(() => {
    const made = createdID ? modelRef.current?.state.shares.find((s) => s.share_id === createdID) : undefined;
    if (made?.public_url) void copyURL(made.share_id, made.public_url);
  }, [createdID]);
  const stop = async (share: ShareMetadata) => {
    const ok = await askConfirm({ title: label("stop_title"), message: label("stop_body"), confirmLabel: label("stop"), destructive: true });
    const current = modelRef.current;
    if (!ok || !current) return;
    await current.revoke(share);
    if (current === modelRef.current && !current.state.error) toast(label("stopped"), "ok");
  };

  const missing = model?.missing() ?? [];
  const ready = state?.phase === "ready";
  const active = state?.shares.filter((s) => s.status === "active") ?? [];
  const showForm = Boolean(model?.canCreate() && state?.stage === "home" && (!active.length || state.creating));
  const editing = state?.stage === "edit";
  const blocker = model?.blocker() ?? null;
  const footer = !state ? null : showForm || editing ? (
    <div className="share-footer">
      {blocker
        ? <p className="share-label share-footer-note" role="status" data-sharing-blocker={blocker}>{label(`blocker_${blocker}`)}</p>
        : model!.requiresTransportAck() ? <p className="share-label share-warning share-footer-note" role="note" data-sharing-http-warning>{transportWarning(state.preview?.transport_warning ?? state.transportWarning)}</p> : null}
      <div className="share-buttons">
        {editing && <Button onClick={() => model?.closeEdit()} disabled={state.busy}>{label("cancel")}</Button>}
        {showForm && state.creating && <Button onClick={() => model?.cancelNewLink()} disabled={state.busy}>{label("cancel")}</Button>}
        <Button onClick={() => { setPreviewOpen(true); void model?.preview(); }} disabled={!model?.canPreview()}>{label("preview")}</Button>
        <Button tone="primary" busy={state.busy && !previewOpen} disabled={!model?.canSave()} onClick={() => { setPreviewOpen(false); void model?.save(); }} testId="sharing-save">{label(editing ? "save" : "create")}</Button>
      </div>
    </div>
  ) : <div className="share-buttons"><Button onClick={close} disabled={!!state?.busy}>{label("done")}</Button></div>;

  return <>
    <Dialog open onClose={close} title={label("title")} width={ShareSize.dialog} footer={footer}>
      <div className="share-stack" data-sharing-dialog>
        <p className="share-label">{label(kind === "assistant" ? "intro_conversation" : "intro_agent")}</p>
        {!ready && <p role="status" className="share-label share-checking"><Spinner />{label("checking")}</p>}
        {ready && state?.error && <div role="alert" className="share-alert"><Icon name="alertCircle" size={16} /><p className="share-text">{sharingError(state.error)}</p><Button size="sm" disabled={state.busy} onClick={() => void model?.open()}>{label("check_again")}</Button></div>}
        {ready && model && missing.length > 0 && <MissingList model={model} missing={missing} session={session} />}
        {ready && model && state!.shares.length > 0 && <LinksSection model={model} copyState={copyState} onCopy={copyURL} onStop={stop} />}
        {ready && model && !showForm && !editing && model.canCreate() && active.length > 0 && (
          <div><Button tone="quiet" icon="plus" onClick={() => model.newLink()} disabled={state!.busy} testId="sharing-new-link">{label("new")}</Button></div>
        )}
        {ready && model && showForm && <CreateForm model={model} heading={active.length > 0} title={title?.trim()} />}
      </div>
    </Dialog>
    {model && <FullPreviewDialog
      model={model}
      open={previewOpen && !!state?.preview}
      onClose={() => setPreviewOpen(false)}
      onSave={() => { setPreviewOpen(false); void model.save(); }}
    />}
  </>;
}

/** Everything missing, at once, each with its fix where the owner can make it. */
function MissingList({ model, missing, session }: { model: SharingModel; missing: Missing[]; session: Session }) {
  const machine = getState().machines.find((m) => m.id === session.machine_id)?.name || session.machine_id;
  return (
    <section className="share-needs" aria-labelledby="share-needs-title" data-sharing-missing={missing.map((m) => m.code).join(" ")}>
      <h3 id="share-needs-title">{label(missing.length > 1 ? "needs_title_steps" : "needs_title")}</h3>
      <ol className="share-need-list">
        {missing.map((m, i) => <li key={m.code} className="share-need" data-sharing-need={m.code}>
          <span aria-hidden className="share-need-mark">{missing.length > 1 ? i + 1 : <Icon name="alertCircle" size={14} />}</span>
          <div className="share-need-body">{m.code === "site" ? <SiteNeed model={model} /> : <Need model={model} need={m} computer={machine} />}</div>
        </li>)}
      </ol>
    </section>
  );
}

function Need({ model, need, computer }: { model: SharingModel; need: Missing; computer: string }) {
  const s = model.state;
  const retry = <Button size="sm" disabled={s.busy} busy={s.busy} onClick={() => void model.open()}>{label("check_again")}</Button>;
  switch (need.code) {
    case "device": return <><strong>{label("need_device")}</strong><p>{label("need_device_body")}</p></>;
    case "claim": return <><strong>{label("need_claim")}</strong><p>{label("need_claim_body")}</p><div className="share-buttons"><Button size="sm" tone="primary" disabled={s.busy} busy={s.busy} onClick={() => void model.claim()} testId="sharing-claim">{label("claim_confirm")}</Button></div></>;
    case "ownership": return <><strong>{label("need_ownership")}</strong><p>{label("need_ownership_body")}</p></>;
    case "assistant": return <><strong>{label("need_assistant")}</strong><p>{label("need_assistant_body")}</p></>;
    case "offline": return <><strong>{label("need_offline", { computer })}</strong><p>{label("need_offline_body", { computer })}</p><div className="share-buttons">{retry}</div></>;
    case "outdated": return <><strong>{label("need_outdated", { computer })}</strong><p>{label("need_outdated_body")}</p><div className="share-buttons">{retry}</div></>;
    case "mesh": return <><strong>{label("need_unsupported")}</strong><p>{label("mesh_machine_unsupported")}</p></>;
    case "empty": {
      const c = s.catalog;
      return <><strong>{label("need_empty")}</strong><p>{label("need_empty_body")}</p><OmissionLine catalog={c} showTools={false} /></>;
    }
    case "not_owner": return <><strong>{label("need_unsupported")}</strong><p>{label("not_owner")}</p></>;
    case "unsupported": return <><strong>{label("need_unsupported")}</strong><p>{label(need.reason ?? "source_unsupported")}</p></>;
    default: return <><strong>{label("need_unavailable")}</strong><p>{label("need_unavailable_body")}</p><div className="share-buttons">{retry}</div></>;
  }
}

const SITE_ERRORS = new Set(["site_invalid", "site_private_address", "site_same_as_app", "site_conflict", "site_private_network", "site_config", "site_member_hub", "site_needs_admin"]);
/** The sharing address: only shown when the hub has no internet-reachable address (or is missing the viewer build). */
function SiteNeed({ model }: { model: SharingModel }) {
  const s = model.state; const site = s.site;
  const [value, setValue] = useState("");
  const [manual, setManual] = useState(false);
  const id = useId();
  if (site?.origin && !site.ready) {
    return <><strong>{label("need_site_unready")}</strong><p>{label("site_unready")}</p></>;
  }
  if (site?.reason === "private_network") {
    return <><strong>{label("need_site_off")}</strong><p>{label("site_private_network")}</p></>;
  }
  if (site && !site.can_edit) {
    const why = site.reason === "member_hub" ? "site_member_hub" : site.reason === "config" ? "site_unready" : site.private_network ? "site_private_needs_admin" : "site_needs_admin";
    return <><strong>{label(site.private_network ? "need_site_private" : "need_site")}</strong><p>{label(why)}</p></>;
  }
  if (!site) return <><strong>{label("need_site")}</strong><p>{label("site_needs_admin")}</p></>;
  const error = s.siteError ? label(SITE_ERRORS.has(s.siteError) ? s.siteError : "site_failure") : "";
  const suggested = publicBrowserOrigin();
  if (suggested && !manual) {
    return (
      <div className="share-stack share-site" data-settings-sharing-site>
        <div>
          <strong>{label("need_site_private")}</strong>
          <p>{label("need_site_private_current")}</p>
        </div>
        <div className="share-site-suggested" data-sharing-site-suggested>{suggested}</div>
        <div className="share-buttons">
          <Button size="sm" tone="primary" className="whitespace-nowrap" disabled={s.siteBusy} busy={s.siteBusy} onClick={() => void model.saveSite(suggested)} testId="sharing-site-use-current">{label("site_use_current")}</Button>
          <Button size="sm" tone="quiet" className="whitespace-nowrap" disabled={s.siteBusy} onClick={() => setManual(true)} testId="sharing-site-other">{label("site_use_other")}</Button>
        </div>
        {error && <p role="alert" className="share-error share-label">{error}</p>}
      </div>
    );
  }
  return (
    <form className="share-stack share-site" data-settings-sharing-site onSubmit={(e) => { e.preventDefault(); void model.saveSite(value); }}>
      <div>
        <label htmlFor={id}><strong>{label("need_site_private")}</strong></label>
        <p>{label("need_site_private_body")}</p>
      </div>
      <div className="share-site-row">
        <input id={id} className="share-field share-site-field" type="url" inputMode="url" autoComplete="off" spellCheck={false} placeholder={label("site_placeholder")} value={value}
          aria-invalid={Boolean(error) || undefined} aria-describedby={error ? `${id}-error` : undefined} onChange={(e) => setValue(e.target.value)} disabled={s.siteBusy} />
        <Button type="submit" tone="primary" className="whitespace-nowrap" disabled={!value.trim() || s.siteBusy} busy={s.siteBusy} testId="sharing-site-save">{label("site_save")}</Button>
        {suggested && <Button type="button" tone="quiet" className="whitespace-nowrap" disabled={s.siteBusy} onClick={() => setManual(false)}>{label("site_back_current")}</Button>}
      </div>
      {error && <p id={`${id}-error`} role="alert" className="share-error share-label">{error}</p>}
      {!value.trim() && !error && <p className="share-label" data-sharing-site-hint>{label("site_save_missing")}</p>}
    </form>
  );
}

function LinksSection({ model, copyState, onCopy, onStop }: { model: SharingModel; copyState: { key: string; status: "copied" | "failed" } | null; onCopy: (key: string, url: string) => void; onStop: (share: ShareMetadata) => void }) {
  const s = model.state;
  const active = s.shares.filter((x) => x.status === "active");
  const past = s.shares.filter((x) => x.status !== "active");
  return (
    <section className="share-stack share-links" aria-label={label("links")} data-sharing-links>
      {active.length > 0 && <h3>{label(active.length > 1 ? "links" : "link")}</h3>}
      {active.map((share) => <div key={share.share_id} className="share-link-card">
        <LinkRow share={share} model={model} created={s.createdID === share.share_id} copyStatus={copyState?.key === share.share_id ? copyState.status : null} onCopy={onCopy} onStop={onStop} />
        {s.stage === "edit" && s.target?.share_id === share.share_id && <EditPanel model={model} />}
      </div>)}
      {past.length > 0 && <DisclosureSection header={<span className="share-label">{label("past_links", { count: past.length })}</span>} className="share-past"
        headerClassName="share-fold-header" bodyClassName="share-stack share-past-body" lazy>
        {past.map((share) => <div key={share.share_id} className="share-past-row" data-sharing-item={share.share_id}>
          <span className="share-status-tag">{label(share.status)}</span>
          <span className="share-label">{label("selected", { count: share.selection.count })} · {displayTime(share.updated_at)}</span>
        </div>)}
      </DisclosureSection>}
    </section>
  );
}

function LinkRow({ share, model, created, copyStatus, onCopy, onStop }: { share: ShareMetadata; model: SharingModel; created: boolean; copyStatus: "copied" | "failed" | null; onCopy: (key: string, url: string) => void; onStop: (share: ShareMetadata) => void }) {
  const s = model.state;
  const editingThis = s.stage === "edit" && s.target?.share_id === share.share_id;
  const meta = [
    label("selected", { count: share.selection.count }),
    label("expires_on", { date: displayTime(share.expires_at) }),
    share.publication_status === "live" ? label("live") : share.publication_status === "paused" ? label("paused") : "",
    share.show_tools ? label("tools_on") : "",
  ].filter(Boolean).join(" · ");
  return (
    <div className="share-link-row" data-sharing-item={share.share_id} data-sharing-created={created || undefined}>
      {created && <p className="share-created" role="status"><Icon name="check" size={14} />{label(copyStatus === "failed" ? "created_copy_failed" : "created")}</p>}
      {share.public_url ? (
        <div className="share-link-bar">
          <span className="share-link share-link-box" data-sharing-link={share.share_id} title={share.public_url}><Icon name="link" size={14} className="share-link-icon" /><span className="share-link-text">{share.public_url}</span></span>
          <div className="share-link-actions">
            <Button icon={copyStatus === "copied" ? "check" : "copy"} onClick={() => onCopy(share.share_id, share.public_url!)} disabled={s.busy} data-sharing-copy={share.share_id}>{label(copyStatus === "copied" ? "copied_short" : "copy")}</Button>
            <Button tone="quiet" className="share-stop" onClick={() => onStop(share)} disabled={s.busy} data-sharing-stop={share.share_id}>{label("stop")}</Button>
          </div>
        </div>
      ) : (
        <div className="share-legacy" data-sharing-legacy={share.share_id}>
          <p className="share-label share-text">{label("legacy_link_help")}</p>
          <div className="share-buttons">
            <Button onClick={() => void model.issueLink(share.share_id)} disabled={s.busy} busy={s.issuingLinkID === share.share_id} data-sharing-issue-link={share.share_id}>{label("legacy_get_link")}</Button>
            <Button tone="quiet" className="share-stop" onClick={() => onStop(share)} disabled={s.busy} data-sharing-stop={share.share_id}>{label("stop")}</Button>
          </div>
        </div>
      )}
      {copyStatus === "failed" && <p role="status" className="share-error share-label">{label("copy_failed")}</p>}
      <div className="share-link-meta">
        <span className="share-label">{meta}</span>
        {!editingThis && <Button size="sm" tone="quiet" icon="sliders" onClick={() => void model.edit(share.share_id)} disabled={s.busy} data-sharing-edit={share.share_id}>{label("edit")}</Button>}
      </div>
      {share.publication_status === "paused" && <p className="share-label">{pauseReasonHelp(share.pause_reason)}</p>}
      {s.issuedLinks[share.share_id] && <p role="status" className="share-label">{label("legacy_link_ready")}</p>}
    </div>
  );
}

/** One link's settings, under its row: the messages on it and the same options as a new link. */
function EditPanel({ model }: { model: SharingModel }) {
  const s = model.state;
  if (!s.target) return null;
  const blocked = s.busy;
  return (
    <div className="share-edit share-stack" data-sharing-edit-panel>
      {s.replacing ? <CatalogSelection model={model} /> : <section className="share-stack">
        <div className="share-section-head"><h4>{label("sealed")}</h4>
          <Button size="sm" tone="quiet" disabled={blocked || !s.canWiden || s.removed.length > 0} onClick={() => void model.replaceSelection()}>{label("replace")}</Button></div>
        <p className="share-label">{label("remove_help")}</p>
        {s.sealed && <MessagePickerList dataAttr="data-sharing-sealed-picker" hasMore={!!s.sealed.next_cursor} loadingMore={s.loadingMoreSealed} disabled={blocked} onLoadMore={() => void model.moreSealed()}>
          {s.sealed.messages.map((m) => <MessageChoice key={m.message_id} message={m} kind={model.targetKind} assistantName={s.sealed?.agent_label} type="checkbox" checked={!s.removed.includes(m.message_id)} disabled={blocked}
            onChange={() => model.change({ removed: s.removed.includes(m.message_id) ? s.removed.filter((id) => id !== m.message_id) : [...s.removed, m.message_id] })} />)}
        </MessagePickerList>}
        {!s.canWiden && <p className="share-label">{label(s.widenReason === "machine_offline" ? "cannot_widen_offline" : "cannot_widen")}</p>}
      </section>}
      <Options model={model} />
    </div>
  );
}

function CreateForm({ model, heading, title }: { model: SharingModel; heading: boolean; title?: string }) {
  return (
    <section className="share-stack" data-sharing-form aria-label={label("new")}>
      {heading && <h3>{label("new")}</h3>}
      <CatalogSelection model={model} title={title} />
      <Options model={model} />
    </section>
  );
}

/** Work details, new messages, and the folded link settings: the same set for a new link and an edit, for a Persona
 *  conversation and an Agent session. */
function Options({ model }: { model: SharingModel }) {
  const s = model.state;
  const editing = s.stage === "edit";
  const inactive = editing && s.target?.status !== "active";
  const blocked = s.busy || inactive;
  const removing = s.removed.length > 0;
  const futureUnavailable = !editing || s.replacing ? !s.catalog?.can_include_future : !s.canWiden;
  const toolsID = useId(); const futureID = useId();
  const expiresIn = (n: number) => n === 1 ? label("expires_in_day") : label("expires_in", { count: n });
  const expiryNow = editing ? (s.expiry === "keep" ? label("expires_on", { date: displayTime(s.target!.expires_at) }) : expiresIn(s.expiry)) : expiresIn(s.days);
  const summary = [expiryNow, label(s.openAt === "latest" ? "opens_latest" : "opens_start")].join(" · ");
  return (
    <div className="share-stack share-options">
      <div className="share-toggle">
        <div id={toolsID}><strong>{label("tools")}</strong><p className="share-label">{label(model.targetKind === "assistant" ? "tools_help_conversation" : "tools_help")}</p></div>
        <Switch label={label("tools")} describedBy={toolsID} on={s.showTools} disabled={blocked || (!s.showTools && editing && (!s.canWiden || removing))} onChange={(showTools) => model.change({ showTools })} />
      </div>
      <div className="share-toggle">
        <div id={futureID}><strong>{label("future")}</strong><p className="share-label">{label("future_help")}</p></div>
        <Switch label={label("future")} describedBy={futureID} on={s.includeFuture} disabled={blocked || (!s.includeFuture && (futureUnavailable || removing))} onChange={(includeFuture) => model.change({ includeFuture })} />
      </div>
      <DisclosureSection className="share-settings" headerClassName="share-fold-header" bodyClassName="share-stack share-settings-body" headerTestId="sharing-link-settings"
        header={<span className="share-fold-title"><strong>{label("link_settings")}</strong><span className="share-label">{summary}</span></span>}>
        <div className="share-stack share-setting" data-sharing-expiry>
          <strong>{label("expires")}</strong>
          {editing
            ? <Choice label={label("expires")} value={String(s.expiry)} disabled={blocked} options={(["keep", ...EXPIRY_DAYS] as ExpiryChoice[]).map((c) => ({ v: String(c), label: c === "keep" ? label("keep_expiry") : label(c === 1 ? "day" : "days", { count: c }), disabled: !model.expiryAllowed(c) }))}
              onChange={(v) => model.change({ expiry: v === "keep" ? "keep" : Number(v) as 1 | 3 | 7 | 30 })} />
            : <Choice label={label("expires")} value={String(s.days)} disabled={blocked} options={EXPIRY_DAYS.map((d) => ({ v: String(d), label: label(d === 1 ? "day" : "days", { count: d }) }))}
              onChange={(v) => model.change({ days: Number(v) as 1 | 3 | 7 | 30 })} />}
          <span className="share-label">{label("cap")}</span>
        </div>
        <div className="share-stack share-setting" data-sharing-open-at>
          <strong>{label("open_at")}</strong>
          <Choice label={label("open_at")} value={s.openAt} disabled={blocked} options={[{ v: "start", label: label("open_at_start") }, { v: "latest", label: label("open_at_latest") }]} onChange={(v) => model.change({ openAt: v === "latest" ? "latest" : "start" })} />
        </div>
      </DisclosureSection>
    </div>
  );
}

function FullPreviewDialog({ model, open, onClose, onSave }: { model: SharingModel; open: boolean; onClose: () => void; onSave: () => void }) {
  const s = model.state;
  const p = s.preview;
  const previewEmpty = !!p && (p.can_create === false || p.reason === "empty_after_filter");
  const scrollRef = useRef<HTMLDivElement>(null);
  const initialScrolledIdRef = useRef<string | null>(null);
  const prependAnchorRef = useRef<{ height: number; top: number } | null>(null);
  const requestOlder = () => {
    const el = scrollRef.current;
    if (!p?.next_cursor || s.loadingOlderPreview || s.busy) return;
    if (el) prependAnchorRef.current = { height: el.scrollHeight, top: el.scrollTop };
    void model.morePreview();
  };
  useLayoutEffect(() => {
    if (!open || !p || previewEmpty) return;
    const el = scrollRef.current;
    if (!el) return;
    if (prependAnchorRef.current) {
      const anchor = prependAnchorRef.current;
      prependAnchorRef.current = null;
      el.scrollTop = anchor.top + Math.max(0, el.scrollHeight - anchor.height);
      return;
    }
    if (initialScrolledIdRef.current !== p.preview_id) {
      initialScrolledIdRef.current = p.preview_id;
      el.scrollTop = el.scrollHeight;
    }
  }, [open, p?.preview_id, p?.messages.length, previewEmpty]);
  useEffect(() => {
    if (!open) { initialScrolledIdRef.current = null; prependAnchorRef.current = null; }
  }, [open]);
  const handleScroll = () => {
    const el = scrollRef.current;
    if (!el || !p?.next_cursor || s.loadingOlderPreview || s.busy) return;
    if (el.scrollTop <= 120) requestOlder();
  };
  if (!open || !p) return null;
  return <Dialog open onClose={onClose} title={label("preview_title")} width={ShareSize.sheet} footer={<div className="share-buttons">
    <Button onClick={onClose} disabled={s.busy}>{label("close_preview")}</Button>
    <Button tone="primary" disabled={!model.canSave()} onClick={onSave}>{label(s.stage === "edit" ? "save" : "create")}</Button>
  </div>}>
    <div className="share-stack" data-sharing-preview>
      {p.automated_summary_warning && <p className="share-warning share-label" role="note" data-sharing-automated-warning>{label("automated_summary_warning")}</p>}
      {previewEmpty
        ? <div className="share-stack share-box" data-sharing-empty-after-filter><h3>{label("need_empty")}</h3><p className="share-label share-text">{label("need_empty_body")}</p><OmissionLine catalog={{ omissions: p.omissions, omission_counts: p.omission_counts }} showTools={false} /></div>
        : <>
            <p className="share-label" data-sharing-preview-note>{label("preview_note")}</p>
            <p className="share-label">{label("selected_now", { count: p.selected_count })}</p>
            <div ref={scrollRef} className="share-preview-scroll" data-sharing-preview-scroll onScroll={handleScroll}>
              {p.next_cursor && <div className="share-preview-top">
                {s.loadingOlderPreview
                  ? <span role="status" className="share-label">{label("loading_older")}</span>
                  : <Button disabled={s.busy} onClick={requestOlder}>{label("load_older")}</Button>}
              </div>}
              {p.messages.map((m) => <PlainMessage key={m.message_id} message={m} kind={model.targetKind} assistantName={p.agent_label} />)}
            </div>
          </>}
    </div>
  </Dialog>;
}
/** The hub's localized warning is plain text rendered escaped; a missing or oversized one falls back to the catalog. */
function transportWarning(text: string | null | undefined) { return text && text.length <= 1000 ? text : label("transport_warning"); }
function pauseReasonHelp(reason: string | null) {
  if (reason === "conversation_cleared") return label("paused_cleared");
  if (reason === "conversation_archived") return label("paused_archived");
  if (reason === "source_changed") return label("paused_source_changed");
  return label("paused_help");
}
export function displayTime(iso: string) { return formatDate(iso, { dateStyle: "medium", timeStyle: "short" }) || "—"; }
export function formatTimeRange(first?: string | null, last?: string | null): string {
  const firstMs = first ? Date.parse(first) : Number.NaN;
  const lastMs = last ? Date.parse(last) : Number.NaN;
  if (!Number.isFinite(firstMs) && !Number.isFinite(lastMs)) return "";
  if (!Number.isFinite(lastMs) || !Number.isFinite(firstMs)) return displayTime(Number.isFinite(firstMs) ? first! : last!);
  const d1 = new Date(firstMs);
  const d2 = new Date(lastMs);
  const sameDay = d1.getFullYear() === d2.getFullYear() && d1.getMonth() === d2.getMonth() && d1.getDate() === d2.getDate();
  if (sameDay) {
    const start = formatDate(first!, { dateStyle: "medium", timeStyle: "short" });
    const end = formatDate(last!, { timeStyle: "short" });
    if (!start || !end || start.endsWith(end)) return start || end;
    return label("time_range", { from: start, to: end });
  }
  const start = formatDate(first!, { dateStyle: "medium" });
  const end = formatDate(last!, { dateStyle: "medium" });
  if (!start || !end || start === end) return start || end;
  return label("time_range", { from: start, to: end });
}

const omissionReasons = new Set(["unknown_provenance", "unfinished_turn", "unassociated_execution", "component_incomplete", "component_limit", "unsupported_content", "context_snapshot", "forwarded_content", "relayed_turn", "tool_output", "unattended_turn", "compaction_summary", "card_or_approval", "delegation_brief", "incomplete_or_unclosed"]);
function omissionReason(code: string) { return label(omissionReasons.has(code) ? `omission_${code}` : "omission_other"); }
/** What stays out of the link, on one line. With work details on, tool calls are in (folded), so they are not listed. */
function OmissionLine({ catalog, showTools }: { catalog: Pick<Catalog, "omissions" | "omission_counts"> | null; showTools: boolean }) {
  const reasons = [...new Set(catalog?.omissions ?? [])].filter((r) => !(showTools && r === "tool_output"));
  if (!reasons.length) return null;
  const items = reasons.map((r) => { const n = catalog?.omission_counts?.[r]; return typeof n === "number" && n > 0 ? label("omission_item_count", { label: omissionReason(r), count: n }) : omissionReason(r); });
  return <p className="share-label" data-sharing-omissions>{label("not_included", { items: formatList(items) })}</p>;
}
/** How many messages the selection covers. "From" counts against the complete catalog, whose pages arrive oldest first. */
export function selectedCount(c: { total_messages?: number; messages: { message_id: string }[] }, selection: Selection): number | null {
  if (selection.mode === "all") return c.total_messages ?? c.messages.length;
  if (selection.mode === "individual") return selection.message_ids.length;
  const at = c.messages.findIndex((m) => m.message_id === selection.from_message_id);
  return at < 0 || c.total_messages === undefined ? null : c.total_messages - at;
}

function CatalogSelection({ model, title }: { model: SharingModel; title?: string }) {
  const s = model.state, c = s.catalog;
  const selection = s.selection; const group = useId();
  const kind = model.targetKind;
  const assistantName = c?.agent_label;
  if (!c?.can_share) return null;
  const modes: Selection["mode"][] = ["all", "from", "individual"];
  const pick = (mode: Selection["mode"]): Selection => mode === "all" ? { mode } : mode === "from" ? { mode, from_message_id: "" } : { mode, message_ids: [] };
  const range = formatTimeRange(c.first_message_at, c.last_message_at);
  const recent = (c.recent_messages?.length ? c.recent_messages : c.messages).slice(-3);
  const count = selectedCount(c, selection);
  return <section className="share-stack">
    {c.automated_summary_warning && <p className="share-warning share-label" role="note" data-sharing-automated-warning>{label("automated_summary_warning")}</p>}
    <div className="share-stack share-setting">
      <strong id={group}>{label("selection")}</strong>
      <Choice label={label("selection")} value={selection.mode} disabled={s.busy} options={modes.map((mode) => ({ v: mode, label: label(mode) }))} onChange={(mode) => model.change({ selection: pick(mode as Selection["mode"]) })} />
    </div>
    {selection.mode === "all" ? <div className="share-summary-card" data-sharing-summary>
      {title && <p className="share-summary-title" data-sharing-title title={title}>{title}</p>}
      <div className="share-summary-meta">
        <span className="share-summary-count" data-sharing-selected="">{label("summary_messages", { count: c.total_messages ?? c.messages.length })}</span>
        {range && <span data-sharing-time-range>· {range}</span>}
      </div>
      {recent.length > 0 && <div className="share-recent-list" data-sharing-recent>
        <span className="share-label">{label("recent_heading")}</span>
        {recent.map((m) => <MessageSnippet key={m.message_id} message={m} kind={kind} assistantName={assistantName} />)}
      </div>}
    </div> : <>
      <p className="share-label" role="status" data-sharing-selected>{count !== null && (selection.mode === "individual" ? count > 0 : !!selection.from_message_id) ? label("selected_now", { count }) : label(selection.mode === "from" ? "pick_from_help" : "pick_help")}</p>
      <MessagePickerList dataAttr="data-sharing-picker" hasMore={!!c.next_cursor} loadingMore={s.loadingMoreCatalog} disabled={s.busy} onLoadMore={() => void model.moreCatalog()}>
        {c.messages.map((m) => <MessageChoice
          key={m.message_id}
          message={m}
          kind={kind}
          assistantName={assistantName}
          type={selection.mode === "from" ? "radio" : "checkbox"}
          name={group + "message"}
          checked={selection.mode === "from" ? selection.from_message_id === m.message_id : selection.message_ids.includes(m.message_id)}
          disabled={s.busy || !m.selectable || selection.mode === "individual" && selection.message_ids.length >= 1000 && !selection.message_ids.includes(m.message_id)}
          onChange={() => model.change({ selection: selection.mode === "from" ? { mode: "from", from_message_id: m.message_id } : { mode: "individual", message_ids: selection.mode === "individual" && selection.message_ids.includes(m.message_id) ? selection.message_ids.filter((id) => id !== m.message_id) : [...(selection.mode === "individual" ? selection.message_ids : []), m.message_id] } })}
        />)}
      </MessagePickerList>
    </>}
    {!c.complete && <p className="share-warning share-label">{label("coverage")}</p>}
    <OmissionLine catalog={c} showTools={s.showTools} />
  </section>;
}
function MessagePickerList({ dataAttr, hasMore, loadingMore, disabled, onLoadMore, children }: { dataAttr: "data-sharing-picker" | "data-sharing-sealed-picker"; hasMore: boolean; loadingMore: boolean; disabled: boolean; onLoadMore: () => void; children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  const handleScroll = () => {
    const el = ref.current;
    if (!el || !hasMore || loadingMore || disabled) return;
    if (el.scrollHeight - el.scrollTop - el.clientHeight <= 80) onLoadMore();
  };
  const props = dataAttr === "data-sharing-picker" ? { "data-sharing-picker": "" } : { "data-sharing-sealed-picker": "" };
  return <div ref={ref} className="share-picker-list" onScroll={handleScroll} {...props}>
    {children}
    {hasMore && <div className="share-picker-more">
      {loadingMore
        ? <span role="status" className="share-label">{t("common.loading")}</span>
        : <Button disabled={disabled} onClick={onLoadMore}>{label("older")}</Button>}
    </div>}
  </div>;
}
/** The speaker word shown before a message in the dialog lists and preview.
 *  An assistant-conversation share uses the frozen snapshot assistant name (the same
 *  `agent_label` the public header shows), falling back to the Persona brand; an
 *  Agent session keeps the generic Agent role word. The owner is always You. */
function messageRoleLabel(kind: ShareTargetKind, role: PublicMessage["role"], assistantName?: string | null): string {
  if (role === "user") return t("public-share.user");
  if (kind !== "assistant") return t("public-share.assistant");
  return assistantName?.trim() || t("public-share.brand");
}
/** A message's words as the public page shows them: the owner's as typed (plain text, as their chat bubble shows them:
 *  a command's stars and a "1) … 2) …" stay as they are), a reply's as Markdown. */
function MessageWords({ message, compact }: { message: PublicMessage; compact?: boolean }) {
  return message.role === "user"
    ? <div className="share-text share-plain" data-sharing-plain>{message.text}</div>
    : <MarkdownOnDemand text={message.text} small compact={compact} sharePreview />;
}
/** One message, clamped to a few lines. */
function MessageSnippet({ message, kind, assistantName }: { message: PublicMessage; kind: ShareTargetKind; assistantName?: string | null }) {
  return <div className="share-snippet" data-sharing-snippet>
    <span className="share-snippet-role">{messageRoleLabel(kind, message.role, assistantName)}</span>
    <div className="share-snippet-text share-markdown"><MessageWords message={message} compact /></div>
  </div>;
}
function MessageChoice({ message, kind, assistantName, type, name, checked, disabled, onChange }: { message: PublicMessage; kind: ShareTargetKind; assistantName?: string | null; type: "radio" | "checkbox"; name?: string; checked: boolean; disabled: boolean; onChange: () => void }) {
  const id = useId();
  return <label htmlFor={id} className="share-picker-row">
    <input id={id} type={type} name={name} checked={checked} disabled={disabled} onChange={onChange} />
    <MessageSnippet message={message} kind={kind} assistantName={assistantName} />
  </label>;
}
export function PlainMessage({ message: m, kind = "agent", assistantName }: { message: PublicMessage; kind?: ShareTargetKind; assistantName?: string | null }) {
  return <article><div className="share-label">{messageRoleLabel(kind, m.role, assistantName)}</div><div className="share-markdown"><MessageWords message={m} /></div>
    {!!m.execution?.length && <Disclosure className="share-work" panelClassName="flex flex-col gap-2">{m.execution.map((item, index) => {
      const visibleResults = item.kind === "tool" ? (item.results ?? []).filter((r) => r.text.trim().length > 0) : [];
      return <div className="share-box" key={index}>{item.kind === "tool" ? <><strong>{item.name}</strong><p>{label("arguments")}</p><pre>{item.arguments}</pre>{visibleResults.length > 0 && <><p>{label("results")}</p>{visibleResults.map((r, i) => <pre key={i}>{r.text}</pre>)}</>}</> : <>{item.kind === "agent" && <strong>{label("agent_work")}</strong>}<div className="share-markdown"><MarkdownOnDemand text={item.text} small sharePreview /></div></>}</div>;
    })}</Disclosure>}
  </article>;
}
