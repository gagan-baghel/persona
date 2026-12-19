// The opt-in Health layout trial and its live preview (#30935).
import { useEffect, useState } from "react";
import { moduleOn, subscribeModules } from "../../core/module-host";
import { t } from "../../i18n";
import { checkUpdate, CONFIGURATION_VERSION, ConfigurationError, type ConfigurationDocument, type ConfigurationSource } from "../../lib/configuration/contract";
import { ConfigurationController } from "../../lib/configuration/controller";
import { healthWorkspaceLab, subscribeHealthWorkspaceLab, writeHealthWorkspaceLab } from "../../lib/labs-health-workspace";
import { cx, Loading } from "../../ui/atoms";
import { ConfigurationFormView } from "./configuration/ConfigurationForm";
import { Group } from "./SettingsParts";

const ID = "health-workspace";
const FIELD = "layout";

function document_(): ConfigurationDocument {
  const enabled = healthWorkspaceLab();
  const available = moduleOn("health");
  return {
    schema_version: CONFIGURATION_VERSION,
    id: ID,
    revision: `${enabled}/${available}`,
    title: t("settings-labs.health_workspace_area"),
    groups: [{ id: "health", title: t("settings-labs.trial"), fields: [{
      id: FIELD, kind: "toggle", default: false,
      title: t("settings-labs.health_workspace_title"),
      description: t("settings-labs.health_workspace_hint"),
      ...(!available && { read_only: true, disabled_reason: t("settings-labs.health_workspace_requires_health") }),
      details: [
        { title: t("settings-labs.scope"), description: t("settings-labs.scope_browser") },
        { title: t("settings-labs.activation"), description: t("settings-labs.health_workspace_activation") },
        { title: t("settings-labs.rollback"), description: t("settings-labs.health_workspace_rollback") },
      ],
    }] }],
    values: { [FIELD]: enabled },
  };
}

const source: ConfigurationSource = {
  key: `labs:${ID}`,
  read: async () => document_(),
  update: async (update) => {
    const refused = checkUpdate(document_(), update);
    if (refused) throw refused;
    if (!writeHealthWorkspaceLab(update.changes?.[FIELD] === true)) {
      throw new ConfigurationError("storage_failed", t("settings-labs.save_failed"));
    }
    return document_();
  },
  subscribe: (listener) => {
    const stopPreference = subscribeHealthWorkspaceLab(listener);
    const stopModules = subscribeModules(listener);
    return () => { stopPreference(); stopModules(); };
  },
};

export function HealthWorkspaceLab({ labCard }: { labCard: boolean }) {
  const [ctl, setCtl] = useState<ConfigurationController | null>(null);
  useEffect(() => {
    const controller = new ConfigurationController(source);
    setCtl(controller);
    controller.start();
    return () => controller.dispose();
  }, []);
  if (!ctl) return <Group><div className="px-4 py-3"><Loading /></div></Group>;
  return (
    <ConfigurationFormView
      ctl={ctl}
      labCard={labCard}
      tocTitle={() => t("settings-labs.health_workspace_title")}
      fieldExtra={(field, _ctl, state) => field.id === FIELD && (
        <HealthWorkspacePreview on={(state.fields[FIELD]?.pending ?? state.doc?.values[FIELD]) === true} />
      )}
    />
  );
}

/** Both miniatures draw the same two parts of Health using the Settings theme, with no motion or image asset. */
function HealthWorkspacePreview({ on }: { on: boolean }) {
  const today = t("settings-labs.health_workspace_preview_today");
  const chat = t("settings-labs.health_workspace_preview_chat");
  const sample = "min-w-0 rounded-control border border-line bg-inset p-1.5 text-ink-2 break-words";
  return (
    <div className="mt-2 rounded-control border border-line bg-inset p-2.5 text-submeta" data-settings-preview={ID} data-preview-value={on ? "on" : "off"}>
      <p className="mb-1.5 font-medium">{t("settings-labs.preview")}</p>
      <div className="grid grid-cols-2 gap-2">
        {[false, true].map((split) => (
          <div
            key={String(split)}
            aria-current={split === on || undefined}
            className={cx("flex min-w-0 flex-col gap-1.5 rounded-control bg-surface p-2", split === on ? "ring-1 ring-accent" : "border border-line")}
          >
            <span className="font-medium">{t(split ? "settings-labs.graph_preview_after" : "settings-labs.graph_preview_before")}</span>
            <div className={cx("grid gap-1.5", split && "grid-cols-2")}>
              {split && <span className={sample}>{chat}</span>}
              <span className={sample}>{today}</span>
              {!split && <span className={sample}>{chat}</span>}
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}
