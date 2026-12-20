// The phone's tab bar (lib/phone-nav.ts "Tab bar"): the main chat, Agents, Channel chats when an external source has
// opened one (`/history/external`) and Settings along the bottom of a narrow screen, instead of the top bar's
// "Assistant | Agents" switch. Shown only on those places; any other page (a conversation, an Agent, To-dos…)
// keeps its own header and its way back, as with the switch. Agents carries how many agents are waiting for you, as
// the switch does. Hidden while the phone's keyboard is up (styles.css, `data-kb`), so the composer keeps its room.
import { useMemo, type MouseEvent } from "react";
import { t } from "../../../i18n";
import { externalOrigin } from "../../../lib/conversation-origins";
import { useScopedCounts } from "../../../lib/current-assistant";
import { useMessagesHome } from "../../../lib/messages-home";
import { href, onLinkClick, type Route } from "../../../lib/router";
import { useStore } from "../../../lib/store";
import { usePublicUIPlacements } from "../../../lib/ui-placements-client";
import { cx } from "../../../ui/atoms";
import { Icon, type IconName } from "../../../ui/icons";
import { WaitingBadge } from "../../ShellSwitch";
import {
  PHONE_EXTERNAL_CHATS_TAB,
  PHONE_MESSAGES_TAB,
  projectMobileTabBar,
  type OptionalPhoneTab,
} from "../../phone-tab-bar-placements";

export type PhoneTab = "assistant" | "agents" | "messages" | "external" | "settings";

type PhoneTabDef = {
  tab: PhoneTab;
  icon: IconName;
  to: Route;
  placementId: string;
  hostProtected?: boolean;
};

const CORE_LEADING_TABS: readonly PhoneTabDef[] = [
  { tab: "assistant", icon: "home", to: { name: "persona" }, placementId: "protected/phone.assistant", hostProtected: true },
  { tab: "agents", icon: "agent", to: { name: "agent-list" }, placementId: "protected/phone.agents", hostProtected: true },
];

const CORE_TRAILING_TAB: PhoneTabDef = {
  tab: "settings",
  icon: "gear",
  to: { name: "settings" },
  placementId: "protected/phone.settings",
  hostProtected: true,
};

const OPTIONAL_TAB_DEFS: Record<OptionalPhoneTab, PhoneTabDef> = {
  messages: { tab: "messages", icon: "chat", to: { name: "messages", path: [] }, placementId: PHONE_MESSAGES_TAB },
  external: { tab: "external", icon: "at", to: { name: "history", origin: "external" }, placementId: PHONE_EXTERNAL_CHATS_TAB },
};

/** The tab a route is, or undefined on a page that is not one of the main tabs (it shows no tab bar). */
export function phoneTabOf(route: Route, main?: string, showMessages = false): PhoneTab | undefined {
  switch (route.name) {
    case "persona":
      return !route.sid || route.sid === main ? "assistant" : undefined;
    case "agent-list":
      return "agents";
    case "messages":
      return showMessages && route.path.length === 0 ? "messages" : undefined;
    case "history":
      return route.origin === "external" ? "external" : undefined;
    case "settings":
      return "settings";
    default:
      return undefined;
  }
}

function tabLabel(tab: PhoneTab): string {
  switch (tab) {
    case "assistant":
      return t("shellswitch.assistant");
    case "agents":
      return t("agentspage.title");
    case "messages":
      return t("sidebar.nav_messages");
    case "external":
      return t("shellswitch.external");
    case "settings":
      return t("shellswitch.settings");
  }
}

export function PhoneTabBar({ route }: { route: Route }) {
  const main = useStore((s) => s.assistant?.main);
  const hasExternal = useStore((s) => Boolean(s.assistant?.conversations.some((c) => externalOrigin(c))));
  const legacyMessagesHome = useMessagesHome();
  const publicPlacements = usePublicUIPlacements();
  const activeOptionalTab: OptionalPhoneTab | undefined =
    route.name === "history" && route.origin === "external"
      ? "external"
      : route.name === "messages" && route.path.length === 0
        ? "messages"
        : undefined;
  const projected = useMemo(
    () => projectMobileTabBar(publicPlacements, { hasExternal, legacyMessagesHome, activeOptionalTab }),
    [publicPlacements, hasExternal, legacyMessagesHome, activeOptionalTab],
  );
  const tab = phoneTabOf(route, main, projected.allowMessagesRoute);
  const waiting = useScopedCounts().badge;
  if (!tab) return null;
  return <PhoneTabBarView tab={tab} waiting={waiting} optionalTabs={projected.optionalTabs} />;
}

/** The bar itself: `tab` is the current one, `waiting` the count on Agents (0: no badge). */
export function PhoneTabBarView({ tab, waiting, showMessages = false, showExternal = false, optionalTabs, onNavigate }: {
  tab: PhoneTab;
  waiting: number;
  showMessages?: boolean;
  showExternal?: boolean;
  /** Optional tabs in projected placement order (takes precedence over legacy showMessages/showExternal booleans). */
  optionalTabs?: readonly OptionalPhoneTab[];
  onNavigate?: (e: MouseEvent<HTMLAnchorElement>, to: Route) => void;
}) {
  // Keep the current destination visible even when its source has since gone; its existing route still works.
  const middleTabs: OptionalPhoneTab[] = optionalTabs
    ? [...optionalTabs]
    : [
        ...(showMessages ? (["messages"] as const) : []),
        ...(showExternal || tab === "external" ? (["external"] as const) : []),
      ];
  const tabs: PhoneTabDef[] = [
    ...CORE_LEADING_TABS,
    ...middleTabs.map((key) => OPTIONAL_TAB_DEFS[key]),
    CORE_TRAILING_TAB,
  ];
  return (
    <nav
      data-phone-tabs
      aria-label={t("shellswitch.tab_bar")}
      className="flex shrink-0 border-t border-line bg-page pb-[env(safe-area-inset-bottom)] lg:hidden"
    >
      {tabs.map((x) => {
        const on = x.tab === tab;
        const label = tabLabel(x.tab);
        const badge = x.tab === "agents" && waiting > 0 ? waiting : 0;
        return (
          <a
            key={x.tab}
            href={href(x.to)}
            onClick={(e) => (on ? e.preventDefault() : onNavigate ? onNavigate(e, x.to) : onLinkClick(e, x.to))}
            aria-current={on ? "page" : undefined}
            aria-label={badge ? t("shellswitch.waiting_label", { label, count: badge }) : label}
            className={cx(
              "relative flex min-h-12 min-w-0 flex-1 flex-col items-center justify-center gap-0.5 pt-1.5 pb-1 transition-colors duration-150",
              on ? "text-ink" : "text-ink-3 hover:text-ink-2",
            )}
            data-ui-placement={x.placementId}
            data-ui-protected={x.hostProtected ? "true" : undefined}
          >
            <span className="relative flex">
              <Icon name={x.icon} size={22} stroke={on ? 2.1 : 1.8} />
              {badge > 0 && <WaitingBadge count={badge} className="pointer-events-none absolute -top-1.5 left-4" />}
            </span>
            <span className={cx("max-w-full truncate px-1 text-submeta", on && "font-medium")}>{label}</span>
          </a>
        );
      })}
    </nav>
  );
}
