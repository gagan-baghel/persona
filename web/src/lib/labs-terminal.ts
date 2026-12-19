// Settings › Labs' first module (#9877): the terminal renderer (lib/labs.ts) as a configuration Document
// (lib/configuration/contract.ts), so the Labs page draws it with the generic form. Local to this browser: no request
// leaves the page. The same rules as any source: an update names this Document and the revision it was made against,
// is checked here, and is answered with the Document as committed.
import { t } from "../i18n";
import { checkUpdate, CONFIGURATION_VERSION, ConfigurationError, type ConfigurationDocument, type ConfigurationSource, type ConfigurationUpdate } from "./configuration/contract";
import { DEFAULT_TERMINAL_RENDERER, readTerminalRenderer, resetTerminalRenderer, subscribeTerminalLocalOutput, subscribeTerminalRenderer, terminalLocalOutputEnabled, writeTerminalLocalOutput, writeTerminalRenderer, type TerminalRenderer } from "./labs";
import { TERMINAL_LABS_ID, TERMINAL_LOCAL_OUTPUT_LABS_ID } from "./labs-catalog";

export { TERMINAL_LABS_ID } from "./labs-catalog";
export const TERMINAL_LABS_FIELD = "renderer";
export const TERMINAL_LOCAL_OUTPUT_FIELD = "local_output";

/** The revision: what is stored (another tab writing changes it too). */
function revision(state: ReturnType<typeof readTerminalRenderer>): string {
  return state.source === "unreadable" ? "unreadable" : state.raw === null ? "default" : `saved:${state.raw}`;
}

function document(): ConfigurationDocument {
  const state = readTerminalRenderer();
  const notice = state.source === "invalid" ? t("settings-labs.invalid") : state.source === "unreadable" ? t("settings-labs.unreadable") : "";
  return {
    schema_version: CONFIGURATION_VERSION,
    id: TERMINAL_LABS_ID,
    revision: revision(state),
    title: t("settings-labs.area_agents"),
    groups: [
      {
        id: "terminal",
        title: t("settings-labs.terminal_group"),
        fields: [
          {
            id: TERMINAL_LABS_FIELD,
            kind: "select",
            title: t("settings-labs.terminal_renderer"),
            description: t("settings-labs.terminal_renderer_hint"),
            default: DEFAULT_TERMINAL_RENDERER,
            select: {
              presentation: "segmented",
              options: [
                { value: "standard", title: t("settings-labs.terminal_renderer_standard") },
                { value: "webgl", title: t("settings-labs.terminal_renderer_webgl") },
              ],
            },
            details: [
              { title: t("settings-labs.scope"), description: t("settings-labs.scope_browser") },
              { title: t("settings-labs.activation"), description: t("settings-labs.terminal_renderer_activation") },
              { title: t("settings-labs.rollback"), description: t("settings-labs.terminal_renderer_rollback") },
            ],
          },
        ],
      },
    ],
    values: { [TERMINAL_LABS_FIELD]: state.value },
    ...(notice ? { notices: { [TERMINAL_LABS_FIELD]: { kind: "warning", message: notice } } } : {}),
  };
}

function update(u: ConfigurationUpdate): ConfigurationDocument {
  // the writer's rules (schema/configuration/README.md "Change and reset"), against what is stored now
  const refused = checkUpdate(document(), u);
  if (refused) throw refused;
  const saved = u.reset?.includes(TERMINAL_LABS_FIELD)
    ? resetTerminalRenderer()
    : writeTerminalRenderer(u.changes?.[TERMINAL_LABS_FIELD] as TerminalRenderer);
  if (!saved.ok) throw new ConfigurationError("storage_failed", t("settings-labs.save_failed"));
  return document();
}

/** The terminal renderer's Labs source: reads and writes this browser's choice, and follows other tabs. */
export function terminalLabsSource(): ConfigurationSource {
  return {
    key: `labs:${TERMINAL_LABS_ID}`,
    read: async () => document(),
    update: async (u) => update(u),
    subscribe: subscribeTerminalRenderer,
  };
}

function localOutputDocument(): ConfigurationDocument {
  const enabled = terminalLocalOutputEnabled();
  return {
    schema_version: CONFIGURATION_VERSION,
    id: TERMINAL_LOCAL_OUTPUT_LABS_ID,
    revision: String(enabled),
    title: t("settings-labs.area_agents"),
    groups: [{
      id: "terminal",
      title: t("settings-labs.trial"),
      fields: [{
        id: TERMINAL_LOCAL_OUTPUT_FIELD,
        kind: "toggle",
        title: t("settings-labs.terminal_local_output_title"),
        description: t("settings-labs.terminal_local_output_hint"),
        default: false,
        details: [
          { title: t("settings-labs.scope"), description: t("settings-labs.terminal_local_output_scope") },
          { title: t("settings-labs.activation"), description: t("settings-labs.terminal_local_output_activation") },
          { title: t("settings-labs.rollback"), description: t("settings-labs.terminal_local_output_rollback") },
        ],
      }],
    }],
    values: { [TERMINAL_LOCAL_OUTPUT_FIELD]: enabled },
  };
}

export function terminalLocalOutputLabsSource(): ConfigurationSource {
  return {
    key: `labs:${TERMINAL_LOCAL_OUTPUT_LABS_ID}`,
    read: async () => localOutputDocument(),
    update: async (update) => {
      const refused = checkUpdate(localOutputDocument(), update);
      if (refused) throw refused;
      if (!writeTerminalLocalOutput(update.changes?.[TERMINAL_LOCAL_OUTPUT_FIELD] === true)) {
        throw new ConfigurationError("storage_failed", t("settings-labs.save_failed"));
      }
      return localOutputDocument();
    },
    subscribe: subscribeTerminalLocalOutput,
  };
}
