import { useEffect, useRef, useState } from "react";
import { SettingsRows } from "../../../core/SettingsRows";
import { t } from "../../../i18n";
import { ApiError, errorText } from "../../../lib/api";
import { accountTitle, type LarkAccount, type LarkAccountList } from "../../../lib/lark-accounts";
import { ownedAssistant, type ScopedAssistantClient } from "../../../lib/scoped-assistant-api";
import { cx } from "../../../ui/atoms";
import { Icon, type IconName } from "../../../ui/icons";
import { Count, LarkAvatar } from "../../inbox/InboxParts";
import { LarkDisplaySettings } from "../LarkDisplaySettings";
import { Group, Pill } from "../SettingsParts";
import { useScopedAssistant } from "../../../lib/useScopedAssistant";

interface LarkStatus {
  configured: boolean;
  connected: boolean;
  name?: string;
  error?: string;
  last_event_at?: number;
}

export interface LarkGatewaySnapshot {
  status: LarkStatus | null;
  accounts: LarkAccountList | null;
  error: string;
  loading: boolean;
}

function larkUses(): { icon: IconName; title: string; detail: string }[] {
  return [
    { icon: "inbox", title: t("settings-connectors.use_inbox"), detail: t("settings-connectors.use_inbox_detail") },
    { icon: "book", title: t("settings-connectors.use_knowledge"), detail: t("settings-connectors.use_knowledge_detail") },
    { icon: "spark", title: t("settings-connectors.use_assistant"), detail: t("settings-connectors.use_assistant_detail") },
    { icon: "agent", title: "/agent", detail: t("settings-connectors.use_agent_detail") },
  ];
}

export const LARK_USES_COUNT = 4;

export function LarkUsesRows() {
  return (
    <div className="divide-y divide-line">
      {larkUses().map((u) => (
        <div key={u.title} className="flex items-start gap-3 px-4 py-2.5">
          <Icon name={u.icon} size={15} className="mt-0.5 shrink-0 text-accent" />
          <div className="min-w-0">
            <div className="text-meta text-ink">{u.title}</div>
            <div className="mt-0.5 text-submeta leading-snug text-ink-3">{u.detail}</div>
          </div>
        </div>
      ))}
    </div>
  );
}

function LarkAccountRow({ a, isDefault }: { a: LarkAccount; isDefault: boolean }) {
  const detail = a.quarantined ? t("settings-connectors.account_quarantined") : !a.signed_in ? t("settings-connectors.signed_out") : a.tenant || t("settings-connectors.signed_in");
  return (
    <div data-account={a.id} className="flex items-center gap-3 px-4 py-2.5">
      <LarkAvatar name={accountTitle(a)} size={30} avatarURL={a.avatar_url} avatar={a.avatar} account={a.id} />
      <div className="min-w-0 flex-1">
        <div className="truncate text-meta text-ink">{accountTitle(a)}</div>
        <div className={cx("mt-0.5 truncate text-submeta", a.signed_in ? "text-ink-3" : "text-red")}>{detail}</div>
      </div>
      {isDefault && <Pill>{t("settings-connectors.default")}</Pill>}
      {a.signed_in && a.unread > 0 && <Count n={a.unread} />}
    </div>
  );
}

type LarkGatewaySettingsProps = {
  reloadKey: number;
  onSnapshot: (snapshot: LarkGatewaySnapshot) => void;
};

export function LarkGatewaySettings({ manager, ...props }: LarkGatewaySettingsProps & { manager: string }) {
  const { client } = useScopedAssistant(ownedAssistant(manager), "service", "lark");
  return <LarkGatewayResource key={client.key} {...props} client={client} />;
}

function LarkGatewayResource({ client, reloadKey, onSnapshot }: LarkGatewaySettingsProps & { client: ScopedAssistantClient }) {
  const [st, setSt] = useState<LarkStatus | null>(null);
  const [accounts, setAccounts] = useState<LarkAccountList | null>(null);
  const [error, setError] = useState("");
  const [absent, setAbsent] = useState(false);
  const [loading, setLoading] = useState(true);
  const read = useRef(0);
  const load = () => {
    const n = ++read.current;
    setLoading(true);
    // the Feishu accounts on the hub's Lark gateway (docs/extensions/feishu.md "Multiple accounts"); a hub from before them has none to list
    client.request<LarkAccountList>("/lark/accounts").then((r) => n === read.current && setAccounts(r)).catch(() => n === read.current && setAccounts(null));
    client.request<LarkStatus>("/lark/status")
      .then((r) => n === read.current && (setSt(r), setAbsent(false), setError("")))
      // the current assistant has no such connector (its manager has no route for it): the group shows "not set up"
      .catch((e) => n === read.current && (e instanceof ApiError && e.status === 404 ? (setSt({ configured: false, connected: false }), setAbsent(true), setError("")) : (setAbsent(false), setError(errorText(e)))))
      .finally(() => n === read.current && setLoading(false));
  };
  useEffect(() => {
    load();
    return () => { read.current++; };
  }, [client, reloadKey]);

  useEffect(() => {
    onSnapshot({ status: st, accounts, error, loading });
  }, [st, accounts, error, loading, onSnapshot]);

  const state = !st ? (loading ? t("settings-connectors.checking") : t("settings-connectors.status_unknown")) : !st.configured ? t("settings-connectors.not_configured") : st.connected ? t("settings-connectors.connected") : t("settings-connectors.unreachable");

  const accountList = accounts?.accounts ?? [];
  const hasAccountRows = accountList.length > 0;
  const isMultiAccount = accountList.length > 1;
  const hasSignedOut = accountList.some((a) => !a.signed_in || a.quarantined);
  const showAccountsCard = hasAccountRows || !st || !st.configured || Boolean(st.name);

  return (
    <>
      {showAccountsCard && (
        <Group
          anchor="lark"
          title={t("settings-integrations.lark_accounts_card_title")}
          footer={
            isMultiAccount
              ? t("settings-connectors.accounts_note")
              : st?.configured === false
                ? t("settings-connectors.lark_footer_unconfigured")
                : undefined
          }
        >
          {hasAccountRows ? (
            <>
              {accountList.map((a) => (
                <LarkAccountRow key={a.id} a={a} isDefault={a.id === accounts?.default} />
              ))}
              {!isMultiAccount && !hasSignedOut && st?.name && accountTitle(accountList[0]!) !== st.name && (
                <div className="px-4 py-2 text-submeta text-ink-3">{st.name}</div>
              )}
            </>
          ) : !st && loading ? (
            <div className="px-4 py-3 text-meta text-ink-3">{t("settings-connectors.checking")}</div>
          ) : st?.configured === false ? (
            <div className="px-4 py-3 text-meta text-ink-2">{t("settings-connectors.not_configured")}</div>
          ) : (
            <div className="flex items-center gap-3 px-4 py-2.5">
              <span className="flex size-8 shrink-0 items-center justify-center rounded-control bg-accent-tint text-accent-ink">
                <Icon name="chat" size={15} />
              </span>
              <div className="min-w-0 flex-1">
                <div className="truncate text-meta text-ink">{st?.name || t("settings-connectors.lark")}</div>
                <div className="mt-0.5 truncate text-submeta text-ink-3">{state}</div>
              </div>
            </div>
          )}
        </Group>
      )}

      <Group
        anchor="lark-display"
        title={t("settings-integrations.lark_display_card_title")}
        footer={st?.configured === false ? undefined : t("settings-connectors.lark_footer")}
      >
        <SettingsRows place="connectors.lark" />
        {!absent && <LarkDisplaySettings hideTitle />}
      </Group>
    </>
  );
}
