import { Suspense } from "react";
import { t } from "../../i18n";
import { lazyPage } from "../../lib/lazy-page";
import { PageBoundary } from "../PageBoundary";
import { Loading } from "../../ui/atoms";
import { DisclosureSection } from "../../ui/DisclosureSection";
import type { DelegationContext } from "./StandingAuthorizations";

const StandingAuthorizations = lazyPage(() => import("./StandingAuthorizations").then(m => m.StandingAuthorizations));

/** Read/revoke only: scopes are authored in the main conversation. The compact task hint reads grants before showing a control. */
export function AgentCommunicationScopes({ manager, compact, ...context }: DelegationContext & { manager: string; compact?: boolean }) {
  if (compact) return (
    <PageBoundary page="agent-communication"><Suspense fallback={null}>
      <StandingAuthorizations manager={manager} context={context} compact />
    </Suspense></PageBoundary>
  );
  return <DisclosureSection lazy data-agent-communication-scopes="" headerClassName="flex min-h-11 w-full min-w-0 cursor-pointer items-center gap-2 py-3 text-meta text-ink-2"
    header={t("settings-outbound.agent_communication")}>
    <PageBoundary page="agent-communication"><Suspense fallback={<Loading />}>
      <StandingAuthorizations manager={manager} context={context} />
    </Suspense></PageBoundary>
  </DisclosureSection>;
}
