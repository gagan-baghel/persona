// The personal list's Browse by account (#16248): the hub groups personal Agents by account id, which says nothing on its
// own. Its heading and the account picker name the account as `/agents` lists it (lib/agents.ts accountGroup), after its
// hub-proxied account avatar (when the source supplies one, or from a loaded session of the account), falling back to
// its provider's mark: the agent mark of the product it drives where the web bundles one, else its label's letter tile.
import { useMemo, useState, type ReactNode } from "react";
import { accountAvatar, accountGroup, providerLabel, providerMarkAgent, useAgentList, type AccountAvatarTarget } from "../../lib/agents";
import { AgentMark } from "../../ui/AgentMark";
import { SignedImg } from "../../ui/SignedImg";
import { SESSION_LIST_METRICS } from "../../ui/list-metrics";
import { agentAccountAvatarURL, agentAvatarURL } from "./AgentAvatar";

/** The mark of an account's provider (or its hub-proxied avatar when available), beside the account's name. */
export function AccountMark({ provider, avatar }: { provider: string; avatar?: AccountAvatarTarget | null }) {
  const [failed, setFailed] = useState<string | null>(null);
  const size = SESSION_LIST_METRICS.accountMark;
  const url = !avatar ? null
    : avatar.kind === "account" ? agentAccountAvatarURL(avatar.source, avatar.accountId, avatar.avatarVersion)
    : agentAvatarURL({ id: avatar.id, title: "", hasAvatar: true, avatarVersion: avatar.avatarVersion });
  if (url && failed !== url) {
    return (
      <span
        aria-hidden
        data-account-avatar={avatar!.kind}
        className="inline-flex shrink-0 items-center justify-center overflow-hidden rounded-full bg-inset"
        style={{ width: size, height: size }}
      >
        <SignedImg src={url} alt="" width={size} height={size} loading="lazy" decoding="async" className="size-full object-cover" onError={() => setFailed(url)} />
      </span>
    );
  }
  return <AgentMark agent={providerMarkAgent(provider)} size={size} decorative />;
}

/** PagedSessionList's `label` and `accountMark` for a personal list, read off the agents store. */
export function useAccountGroups(): {
  label: (dimension: string, value: string) => string;
  accountMark: (account: string) => ReactNode;
  providerOptions: { key: string; label: string }[];
} {
  const { sources, sessions } = useAgentList();
  return useMemo(() => {
    const providers = new Map<string, string>();
    for (const session of sessions) {
      if (session.provider && !providers.has(session.provider)) providers.set(session.provider, providerLabel(session.provider));
    }
    return {
      label: (dimension: string, value: string) => (dimension === "group" ? accountGroup(value, sources, sessions).name : value),
      accountMark: (account: string) => {
        const { provider } = accountGroup(account, sources, sessions);
        const avatar = accountAvatar(account, sources, sessions);
        return provider || avatar ? <AccountMark provider={provider} avatar={avatar} /> : undefined;
      },
      providerOptions: [...providers].map(([key, label]) => ({ key, label })).sort((a, b) => a.label.localeCompare(b.label)),
    };
  }, [sources, sessions]);
}
