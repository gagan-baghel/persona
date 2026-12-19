// Settings › Labs sources for Intelligent Chat UI & Visual Answers (RFC 3.6, ADR-3, ADR-4):
//   1. `visual_answers_density` ("auto" | "compact" | "text_only")
//   2. `intelligent_ui_v1` (Phase 1 borderless container & automatic `--p-*` theme injection)
//   3. `visual_answers_lane2b` (Phase 3 pure-Web Lane 2B opaque-origin sandbox for non-sensitive visuals)
// Wired to GET/PUT /api/v1/assistant using compare-and-swap `expected_*` fields matching Foundation's profile_write.go.
import { t } from "../i18n";
import { api, ApiError } from "./api";
import { checkUpdate, CONFIGURATION_VERSION, ConfigurationError, type ConfigurationDocument, type ConfigurationSource } from "./configuration/contract";
import { MANAGER_HEADER, sameManager, shownManager } from "./manager-choice";
import { onHubEvent, patchAssistant } from "./store";

export type VisualAnswersDensity = "auto" | "compact" | "text_only";

interface VisualAnswersSettings {
  manager?: string;
  visual_answers_density?: string;
  intelligent_ui_v1?: boolean;
  visual_answers_lane2b?: boolean;
}

const VALID_DENSITIES: readonly VisualAnswersDensity[] = ["auto", "compact", "text_only"];

export function normalizeVisualAnswersDensity(raw: unknown): VisualAnswersDensity {
  return typeof raw === "string" && (VALID_DENSITIES as readonly string[]).includes(raw)
    ? (raw as VisualAnswersDensity)
    : "auto";
}

function visualAnswersDocument(manager: string, state: VisualAnswersSettings, savedField?: string): ConfigurationDocument {
  if (state.manager !== manager) throw new ConfigurationError("configuration_unavailable");
  const densitySupported = typeof state.visual_answers_density === "string" && state.visual_answers_density !== "";
  const v1Supported = typeof state.intelligent_ui_v1 === "boolean";
  const lane2bSupported = typeof state.visual_answers_lane2b === "boolean";
  const density = normalizeVisualAnswersDensity(state.visual_answers_density);
  const v1 = state.intelligent_ui_v1 === true;
  const lane2b = state.visual_answers_lane2b === true;
  const revision = `${density}|${String(v1)}|${String(lane2b)}`;
  return {
    schema_version: CONFIGURATION_VERSION,
    id: "assistant-visual-answers",
    revision,
    title: t("settings-labs.work_area"),
    groups: [
      {
        id: "visual-answers",
        title: t("settings-labs.visual_answers_group"),
        fields: [
          {
            id: "visual_answers_density",
            kind: "select",
            default: "auto",
            title: t("settings-labs.visual_answers_density_title"),
            description: t("settings-labs.visual_answers_density_hint"),
            select: {
              presentation: "segmented",
              options: [
                { value: "auto", title: t("settings-labs.visual_answers_density_auto") },
                { value: "compact", title: t("settings-labs.visual_answers_density_compact") },
                { value: "text_only", title: t("settings-labs.visual_answers_density_text_only") },
              ],
            },
            ...(!densitySupported && { read_only: true, disabled_reason: t("settings-labs.visual_answers_unsupported") }),
            details: [
              { title: t("settings-labs.scope"), description: t("settings-labs.visual_answers_scope") },
              { title: t("settings-labs.activation"), description: t("settings-labs.visual_answers_activation") },
              { title: t("settings-labs.rollback"), description: t("settings-labs.visual_answers_density_rollback") },
            ],
          },
          {
            id: "intelligent_ui_v1",
            kind: "toggle",
            default: false,
            title: t("settings-labs.intelligent_ui_v1_title"),
            description: t("settings-labs.intelligent_ui_v1_hint"),
            ...(!v1Supported && { read_only: true, disabled_reason: t("settings-labs.visual_answers_unsupported") }),
            details: [
              { title: t("settings-labs.scope"), description: t("settings-labs.visual_answers_scope") },
              { title: t("settings-labs.activation"), description: t("settings-labs.visual_answers_activation") },
              { title: t("settings-labs.rollback"), description: t("settings-labs.intelligent_ui_v1_rollback") },
            ],
          },
          {
            id: "visual_answers_lane2b",
            kind: "toggle",
            default: false,
            title: t("settings-labs.visual_answers_lane2b_title"),
            description: t("settings-labs.visual_answers_lane2b_hint"),
            ...(!lane2bSupported && { read_only: true, disabled_reason: t("settings-labs.visual_answers_unsupported") }),
            details: [
              { title: t("settings-labs.scope"), description: t("settings-labs.visual_answers_browser_scope") },
              { title: t("settings-labs.activation"), description: t("settings-labs.visual_answers_activation") },
              { title: t("settings-labs.rollback"), description: t("settings-labs.visual_answers_lane2b_rollback") },
            ],
          },
        ],
      },
    ],
    values: {
      visual_answers_density: density,
      intelligent_ui_v1: v1,
      visual_answers_lane2b: lane2b,
    },
    ...(savedField && {
      notices: { [savedField]: { kind: "info", message: t("settings-labs.visual_answers_saved") } },
    }),
  };
}

function parseRevision(revision: string): { density: VisualAnswersDensity; v1: boolean; lane2b: boolean } {
  const [d, v1, lane2b] = revision.split("|");
  return {
    density: normalizeVisualAnswersDensity(d),
    v1: v1 === "true",
    lane2b: lane2b === "true",
  };
}

export function visualAnswersLabsSource(manager: string): ConfigurationSource {
  const headers = { [MANAGER_HEADER]: manager };
  return {
    key: `labs:assistant-visual-answers:${manager}`,
    subscribe: (changed) =>
      onHubEvent("assistant_settings", (event) => {
        if (event.manager === manager) changed();
      }),
    read: async (signal) => visualAnswersDocument(manager, await api<VisualAnswersSettings>("/assistant", { headers, signal })),
    update: async (update, signal) => {
      const prev = parseRevision(update.revision);
      const currentDoc = visualAnswersDocument(manager, {
        manager,
        visual_answers_density: prev.density,
        intelligent_ui_v1: prev.v1,
        visual_answers_lane2b: prev.lane2b,
      });
      const refused = checkUpdate(currentDoc, update);
      if (refused) throw refused;

      const payload: Record<string, unknown> = {};
      let changedField: string | undefined;

      if (update.reset?.includes("visual_answers_density") || update.changes?.visual_answers_density !== undefined) {
        const nextDensity = update.reset?.includes("visual_answers_density")
          ? "auto"
          : normalizeVisualAnswersDensity(update.changes?.visual_answers_density);
        payload.visual_answers_density = nextDensity;
        payload.expected_visual_answers_density = prev.density;
        changedField = "visual_answers_density";
      }
      if (update.reset?.includes("intelligent_ui_v1") || update.changes?.intelligent_ui_v1 !== undefined) {
        const nextV1 = update.reset?.includes("intelligent_ui_v1") ? false : update.changes?.intelligent_ui_v1 === true;
        payload.intelligent_ui_v1 = nextV1;
        payload.expected_intelligent_ui_v1 = prev.v1;
        changedField ??= "intelligent_ui_v1";
      }
      if (update.reset?.includes("visual_answers_lane2b") || update.changes?.visual_answers_lane2b !== undefined) {
        const nextLane2B = update.reset?.includes("visual_answers_lane2b")
          ? false
          : update.changes?.visual_answers_lane2b === true;
        payload.visual_answers_lane2b = nextLane2B;
        payload.expected_visual_answers_lane2b = prev.lane2b;
        changedField ??= "visual_answers_lane2b";
      }

      try {
        const state = await api<VisualAnswersSettings>("/assistant", {
          method: "PUT",
          headers,
          signal,
          json: payload,
        });
        if (sameManager(manager, shownManager())) {
          patchAssistant({
            visual_answers_density: normalizeVisualAnswersDensity(state.visual_answers_density),
            intelligent_ui_v1: state.intelligent_ui_v1 === true,
            visual_answers_lane2b: state.visual_answers_lane2b === true,
          });
        }
        return visualAnswersDocument(manager, state, changedField);
      } catch (e) {
        if (e instanceof ApiError) throw ConfigurationError.fromBody(e.body, e.status);
        throw e;
      }
    },
  };
}
