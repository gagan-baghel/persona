// Connector connection and inbox/sync sections shared by built-in connectors and extensions in IntegrationDetail (#14847).
import { t } from "../../../i18n";
import {
  connectorState, connectorTone, connectorNeedsRecheck, githubOptions, hasSignedOutContradiction, isCalmConnectorNotice,
  isEnabled, isSignedIn, needsSignIn, larkcliOptions, signInFooter, signsInHere, undescribed,
  type ConnectorTone, type HubConnector,
} from "../../../lib/connectors";
import { ago } from "../../../lib/format";
import { ownedAssistant } from "../../../lib/scoped-assistant-api";
import { Button, cx } from "../../../ui/atoms";
import {
  connectorViaLabel, DataGroup, FeedsGroup, GitHubInbox, GitHubSections,
  LarkCLIDocuments, LarkCLITriage, showConnectorHubSideNote, SwitchGroup, useActions,
  type ConnectorPresentationContext,
} from "./ConnectorControls";
import { SignInSteps } from "./ConnectorSignIn";
import { Group, Row, SettingsHint } from "../SettingsParts";
import { useScopedAssistant } from "../../../lib/useScopedAssistant";

const DOT: Record<ConnectorTone, string> = {
  green: "bg-green",
  orange: "bg-orange",
  red: "bg-red",
  idle: "bg-line-strong",
};

/** Whether to show the hub-side `manager.json` credential hint for a connector block. */
export function showHubSideNote(c: HubConnector, hostContext: boolean | ConnectorPresentationContext = false): boolean {
  return showConnectorHubSideNote(c, hostContext);
}

export function hasConnectorEnableSwitch(c: HubConnector) {
  return signsInHere(c) || (c.id !== "github" && undescribed(c));
}

/** Connection status, sign-in, fix guide, and sign-out/delete-data for one hub connector. */
export function ConnectorConnectionBlock({
  connector: c,
  manager,
  reload,
  loading = false,
  showStatusCard = true,
  hideStatusHeader = false,
  authManagedByHost = false,
  hostHasAuth,
  hostExtensionSource,
  hostReadOnly,
  hideDanger = false,
  hideSignIn = false,
  readOnly = false,
}: {
  connector: HubConnector;
  manager: string;
  reload: () => Promise<void>;
  loading?: boolean;
  showStatusCard?: boolean;
  hideStatusHeader?: boolean;
  readOnly?: boolean;
  /**
   * True when the host integration already renders interactive top-level authentication UI
   * (such as an extension's `AuthGroup`) in the same connection section, so the hub-side
   * `manager.json` credential hint is suppressed.
   */
  authManagedByHost?: boolean;
  /** True when the owning extension declares `auth` in its manifest (fallback for older hubs omitting `auth_mode`). */
  hostHasAuth?: boolean;
  /** Owning extension's source (`"installed" | "builtin" | "hub.json"`), fallback for older hubs omitting `config_source`. */
  hostExtensionSource?: string;
  /** True when the owning extension is read-only (configured in `manager.json`). */
  hostReadOnly?: boolean;
  /** Omit inline sign-out / delete-data cards when the host moves destructive actions into L4 DangerZone. */
  hideDanger?: boolean;
  /** Suppress duplicate connector SignInSteps when the Hero already shows the host sign-in CTA. */
  hideSignIn?: boolean;
}) {
  const { client } = useScopedAssistant(ownedAssistant(manager), "connector", c.id);
  const a = useActions(reload, client);
  const calmNotice = isCalmConnectorNotice(c);
  const startingState = c.status === "starting";
  const presentationCtx: ConnectorPresentationContext = {
    authManagedByHost,
    hostHasAuth,
    hostExtensionSource,
    hostReadOnly,
  };

  return (
    <>
      {showStatusCard && (
        <Group title={hideStatusHeader ? undefined : t("settings-integrations.connector_status_title")}>
          <Row label={c.account || c.name}>
            <span className="flex items-center gap-1.5 text-label text-ink-2">
              <span aria-hidden className={cx("size-1.5 shrink-0 rounded-full", DOT[connectorTone(c)])} />
              <span>{connectorState(c)}</span>
            </span>
          </Row>
          {c.via && <Row label={connectorViaLabel(c, presentationCtx)}>{c.via}</Row>}
          {c.last_sync && <Row label={t("settings-hubconnector.last_sync")}>{ago(c.last_sync)}</Row>}
          {c.error && <SettingsHint alert={!calmNotice}>{c.error}</SettingsHint>}
        </Group>
      )}

      {!showStatusCard && c.error && (
        <Group>
          <SettingsHint alert={!calmNotice}>{c.error}</SettingsHint>
        </Group>
      )}

      {!readOnly && showHubSideNote(c, presentationCtx) && (
        <p className="-mt-3 mb-5 px-1 text-submeta leading-relaxed text-ink-3">
          {t("settings-hubconnector.hub_side_note")}
        </p>
      )}

      {!readOnly && c.id === "github" && !startingState && signsInHere(c) && <GitHubSections c={c} reload={reload} client={client} />}

      {!readOnly && c.id !== "github" && hasConnectorEnableSwitch(c) && (
        <>
          <SwitchGroup c={c} a={a} />
          {/* Starting up with no error yet: the calm progress line. A starting payload that already carries an
              error lets the status/error hint speak instead (the existing calm-notice treatment). */}
          {isEnabled(c) && startingState && !c.error && (
            <Group>
              <p className="px-4 py-3 text-meta text-ink-3">{t("settings-hubconnector.starting", { name: c.name })}</p>
            </Group>
          )}
          {/* Switched on but the hub has not described its capabilities yet (1 s poll): keep the same
              "sign-in arrives once it is on" notice; never a sign-in block for an undescribed program. */}
          {isEnabled(c) && !startingState && undescribed(c) && !isSignedIn(c) && (
            <Group>
              <p className="px-4 py-3 text-meta text-ink-3">{t("settings-hubconnector.starting", { name: c.name })}</p>
            </Group>
          )}
          {/* The guided sign-in block follows the unified status policy: explicit credential-missing states,
              the #20212 ok contradiction, or an error/no_permission payload that itself says the session was
              lost with no bound account. A transient error on an already bound account stays in recovery. */}
          {isEnabled(c) && !startingState && needsSignIn(c) && signsInHere(c) && !hideSignIn && (
            <SignInSteps c={c} reload={reload} footer={signInFooter(c)} client={client} />
          )}
          {!hideDanger && c.id !== "imessage" && <DataGroup c={c} a={a} logout={!authManagedByHost} />}
        </>
      )}

      {/* The guide group follows the legacy view: any non-ok status with a guide (including rate_limited, which
          isSignedIn treats as connected) keeps its recovery steps; the #20212 contradictory ok+signed-out payload
          is added via hasSignedOutContradiction. */}
      {!startingState && !!c.guide?.length && (c.status !== "ok" || hasSignedOutContradiction(c)) && (
        <Group title={t("settings-hubconnector.fix_title")}>
          {c.guide.map((step, i) => (
            <div key={i} className="flex items-baseline gap-3 px-4 py-2.5">
              <span className="w-4 shrink-0 text-label font-semibold text-accent-ink tabular-nums">{i + 1}</span>
              <span className="min-w-0 text-meta leading-relaxed text-ink select-text">{step}</span>
            </div>
          ))}
          <div className="px-4 py-2.5">
            <Button tone="secondary" icon="retry" onClick={() => void reload()} busy={loading}>
              {t("settings-hubconnector.recheck")}
            </Button>
          </div>
        </Group>
      )}

      {/* Guide-less error / no-permission states that the policy keeps out of SignInSteps still get an in-context
          Recheck beside the error: the shell header has a refresh too, but the recovery action belongs with the
          failure. When the hub sent guide steps, the group above already renders this same Recheck button. */}
      {!startingState && connectorNeedsRecheck(c) && !c.guide?.length && (
        <Group title={t("settings-hubconnector.fix_title")}>
          <div className="px-4 py-2.5">
            <Button tone="secondary" icon="retry" onClick={() => void reload()} busy={loading}>
              {t("settings-hubconnector.recheck")}
            </Button>
          </div>
        </Group>
      )}
    </>
  );
}

/** Whether `c` contributes any inbox or knowledge-base sync controls. */
export function connectorHasInbox(c: HubConnector): boolean {
  if (c.archive !== undefined || c.inbox !== undefined) return true;
  if (c.id === "github" && githubOptions(c.options)) return true;
  if (c.id === "larkcli" && larkcliOptions(c.options)) return true;
  return false;
}

/** Inbox & Sync controls (archive/inbox switches, GitHub inbox options, lark-cli triage & documents). */
export function ConnectorInboxBlock({
  connector: c,
  manager,
  reload,
  onSaved,
}: {
  connector: HubConnector;
  manager: string;
  reload: () => Promise<void>;
  onSaved: (next: HubConnector) => void;
}) {
  const { client } = useScopedAssistant(ownedAssistant(manager), "connector", c.id);
  const a = useActions(reload, client);
  const gh = c.id === "github" ? githubOptions(c.options) : null;
  const lc = c.id === "larkcli" ? larkcliOptions(c.options) : null;

  return (
    <>
      <FeedsGroup c={c} a={a} />
      {gh && <GitHubInbox key={JSON.stringify(c.options)} options={gh} onSaved={onSaved} client={client} />}
      {lc && <LarkCLITriage key={`t:${JSON.stringify(c.options)}`} options={lc} onSaved={onSaved} client={client} />}
      {lc && <LarkCLIDocuments key={JSON.stringify(c.options)} options={lc} onSaved={onSaved} client={client} />}
    </>
  );
}
