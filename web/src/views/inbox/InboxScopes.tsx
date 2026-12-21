// The Inbox's scope switcher and its notice (docs/assistant/inbox.md "Channels and scopes", #21259; the state is
// lib/inbox-scopes.ts). An extension may offer named sets of connector channels, such as what one Agent handles: the
// header's quiet menu names what the list shows ("All channels" or the scope) and picks another, with each provider's
// scopes under its name when there are several. Nothing is drawn while the hub offers none (and nothing is picked), so an
// Inbox without such an extension looks as it always did. A scope that cannot be checked keeps the rows it showed and
// says so, with Retry and All channels; one that is gone goes back to all channels with a toast.
import { useEffect, useRef, useState } from "react";
import { t } from "../../i18n";
import { chooseScope, loadScopes, reloadScoped, scopeForSession, scopeSections, useInboxScopes, type InboxScope } from "../../lib/inbox-scopes";
import { useKnownDefault } from "../../lib/manager-choice";
import { href } from "../../lib/router";
import { Button, cx, Menu, toast, useMenu, type MenuItem } from "../../ui/atoms";
import { Icon } from "../../ui/icons";

/** The header's switcher: what the list shows, and its menu (All channels, then the scopes). `className`: where it is
 *  hidden (under an opened item that has the list's place). */
export function ScopeMenu({ className }: { className?: string }) {
  const scopes = useInboxScopes((s) => s.scopes);
  const pick = useInboxScopes((s) => s.pick);
  const status = useInboxScopes((s) => s.status);
  const gone = useInboxScopes((s) => s.gone);
  const menu = useMenu();
  // a pick the hub no longer has, or a hub that cannot scope: said once, when it happens on this page
  const told = useRef(gone?.seq ?? 0);
  useEffect(() => {
    if (!gone || gone.seq <= told.current) return;
    told.current = gone.seq;
    toast(t("inbox-scopes.gone", { name: gone.name }));
  }, [gone]);
  // no scopes and nothing picked: no switcher; a pick keeps it, so All channels stays in reach
  if (!pick && !scopes?.length) return null;
  const name = pick ? pick.name : t("inbox-scopes.all");
  const trouble = Boolean(pick) && (status === "unavailable" || status === "failed");
  // the button's name says the trouble, which its mark's title alone would not (the name stands over what is inside)
  const label = trouble ? t("inbox-scopes.unavailable_mark", { name }) : t("inbox-scopes.menu_label", { name });
  const row = (s: InboxScope): MenuItem => ({ key: `scope:${s.id}`, label: s.name, radio: true, checked: pick?.id === s.id, onSelect: () => chooseScope(s) });
  const listed = Boolean(pick && scopes?.some((s) => s.id === pick.id));
  const items: MenuItem[] = [
    // clears the scope within the projected scope menu
    { key: "all", label: t("inbox-scopes.all"), radio: true, checked: !pick, onSelect: () => chooseScope(null) },
    // the pick the list doesn't name now (its provider not there just now) stays, so it is seen as the one shown
    ...(pick && !listed ? [{ ...row(pick), dim: true }] : []),
    ...scopeSections(scopes ?? []).flatMap((section): MenuItem[] => [
      ...(section.provider !== null ? [{ key: `provider:${section.key}`, label: section.provider, heading: true, divider: true, onSelect: () => {} }] : []),
      ...section.scopes.map(row),
    ]),
  ].map((it, i) => (i === 1 ? { ...it, divider: true } : it));
  return (
    <>
      {/* renders the projected Inbox source scope trigger */}
      <button
        type="button"
        onClick={(e) => {
          // opening it reads the scopes again when they are older than the hub keeps them
          if (!menu.anchor) void loadScopes();
          menu.open(e);
        }}
        aria-haspopup="menu"
        aria-expanded={Boolean(menu.anchor)}
        aria-label={label}
        title={label}
        data-inbox-scope-menu
        data-ui-placement="core/inbox.source-scopes"
        data-on={pick ? "" : undefined}
        className={cx(
          "touch-hit inline-flex h-7 max-w-[220px] min-w-0 shrink items-center gap-1 rounded-control px-2 text-label transition-colors duration-150 hover:bg-hover hover:text-ink",
          pick ? "font-medium text-ink" : "text-ink-2",
          className,
        )}
      >
        <span className="min-w-0 truncate">{name}</span>
        {trouble && (
          <span title={t("inbox-scopes.unavailable_mark", { name })} className="shrink-0 text-attention" data-inbox-scope-trouble>
            <Icon name="alertCircle" size={12} stroke={2.2} />
          </span>
        )}
        <Icon name="chevron" size={10} stroke={2.4} className="shrink-0 opacity-70" />
      </button>
      {menu.anchor &&
        // lists the choices for the projected scope trigger
        <Menu anchor={menu.anchor} onClose={menu.close} align="left" width={240} header={t("inbox-scopes.menu")} items={items} />}
    </>
  );
}

/** Over the list, in UnreadNotice's place and look: the picked scope could not be checked. Its rows stay as they were
 *  (all of them before its first answer), with Retry and All channels. */
export function ScopeNotice() {
  const pick = useInboxScopes((s) => s.pick);
  const status = useInboxScopes((s) => s.status);
  const shown = useInboxScopes((s) => s.members !== null);
  const busy = useInboxScopes((s) => s.busy);
  if (!pick || (status !== "unavailable" && status !== "failed")) return null;
  return (
    <div role="status" data-inbox-scope-notice={status} className="mt-3 flex items-start gap-2.5 rounded-card bg-field px-3 py-2.5 text-ink-2">
      <Icon name="info" size={14} stroke={2.2} className="mt-0.5 shrink-0 text-ink-3" />
      <div className="min-w-0 flex-1">
        <p className="text-tree-row leading-[1.5] text-pretty break-words">{t(shown ? "inbox-scopes.unavailable" : "inbox-scopes.unavailable_all", { name: pick.name })}</p>
        <div className="mt-2 flex flex-wrap items-center gap-1.5">
          {/* retries the unavailable scope */}
          <Button tone="secondary" size="sm" icon="retry" busy={busy} onClick={() => void reloadScoped()} className="touch-hit" testId="inbox-scope-retry">
            {busy ? t("inbox-inboxlist.retrying") : t("inbox-inboxlist.retry")}
          </Button>
          {/* clears the unavailable scope */}
          <Button tone="quiet" size="sm" onClick={() => chooseScope(null)} className="touch-hit" testId="inbox-scope-all">
            {t("inbox-scopes.all")}
          </Button>
        </div>
      </div>
    </div>
  );
}

/** `/inbox?session=<machine>/<session>` (`on`: the list's own address), on the page of `manager` (useInboxScopePolling's):
 *  once the roster's default is known, so that manager no longer moves, and its scopes are read, the scope that stands for
 *  that Agent session is picked (and kept under it), and the address loses the query, so a reload doesn't pick it again.
 *  Before that the query waits: a pick made under the manager taken before the roster is read would be replaced by the
 *  real one's kept pick. */
export function useScopeSessionPick(on: boolean, manager: string): void {
  const [ask] = useState(() => (on && typeof location !== "undefined" ? new URLSearchParams(location.search).get("session") : null));
  const settled = useKnownDefault() !== "";
  // the store's manager: until it is `manager`, the scopes read are another's
  const reading = useInboxScopes((s) => s.manager);
  const scopes = useInboxScopes((s) => s.scopes);
  const support = useInboxScopes((s) => s.support);
  const done = useRef(false);
  useEffect(() => {
    if (!ask || done.current || !settled || reading !== manager || (scopes === null && support !== "no")) return;
    done.current = true;
    const at = ask.indexOf("/");
    const found = at > 0 ? scopeForSession(scopes ?? [], ask.slice(0, at), ask.slice(at + 1)) : undefined;
    if (found) chooseScope(found);
    if (new URLSearchParams(location.search).has("session")) history.replaceState(history.state, "", href({ name: "inbox" }));
  }, [ask, settled, manager, reading, scopes, support]);
}
