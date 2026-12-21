// Shared GitHub authentication status notice rendered below the delivery_gate setting row
// in both Settings v2 AutomationPage and legacy AssistantSettings.
import { t } from "../i18n";
import { parseGitHubAuthStatus } from "../lib/delivery-verification";
import { navigate } from "../lib/router";
import type { GitHubAuthStatus } from "../lib/types";
import { Button } from "./atoms";
import { Icon } from "./icons";

export interface DeliveryGateAuthStatusProps {
  deliveryGate: string;
  authStatus?: GitHubAuthStatus | null;
  githubAuthHref: string;
}

export function DeliveryGateAuthStatus({
  deliveryGate,
  authStatus,
  githubAuthHref,
}: DeliveryGateAuthStatusProps) {
  const status = parseGitHubAuthStatus(authStatus);
  if (!status) return null;

  if (status.state === "ready") {
    return (
      <div
        role="status"
        data-testid="delivery-gate-github-auth-status"
        data-github-auth-state="ready"
        className="flex flex-wrap items-center gap-2 bg-green-tint px-4 py-2 text-submeta font-medium text-green"
      >
        <Icon name="check" size={13} stroke={2.4} className="shrink-0 text-green" />
        <span className="min-w-0 [overflow-wrap:anywhere]">
          {t("settings-assistantsettings.delivery_gate_github_auth_ready")}
        </span>
      </div>
    );
  }

  if (deliveryGate === "off") return null;

  const openSettings = () => navigate(githubAuthHref);
  const messageKey = status.state === "error"
    ? "settings-assistantsettings.delivery_gate_github_auth_error"
    : "settings-assistantsettings.delivery_gate_github_auth_missing";

  return (
    <div
      role="status"
      data-testid="delivery-gate-github-auth-warning"
      data-github-auth-state={status.state}
      className="flex flex-col gap-2 bg-orange-tint px-4 py-3 text-label text-ink"
    >
      <div className="flex items-start gap-2">
        <Icon name="warning" size={15} stroke={2.1} className="mt-0.5 shrink-0 text-orange" />
        <div className="flex min-w-0 flex-1 flex-col gap-1">
          <p className="font-medium leading-snug text-ink [overflow-wrap:anywhere]">
            {t(messageKey)}
          </p>
          <p className="text-submeta leading-relaxed text-ink-2 [overflow-wrap:anywhere]">
            {t("settings-assistantsettings.delivery_gate_github_auth_workaround")}
          </p>
          {status.reason && (
            <p className="text-submeta leading-snug text-ink-3 [overflow-wrap:anywhere]">
              {status.reason}
            </p>
          )}
        </div>
      </div>
      <div className="flex flex-wrap items-center gap-2 pl-6">
        <Button
          tone="secondary"
          size="sm"
          icon="git"
          testId="delivery-gate-open-repositories"
          className="pointer-coarse:min-h-11"
          onClick={openSettings}
        >
          {t("settings-assistantsettings.delivery_gate_github_auth_open_connector")}
        </Button>
      </div>
    </div>
  );
}
