// One Labs card for the concurrent orchestration plane: collaboration_roles (durable multi-role stage pipelines and
// in-task hot-swap), workspace_checkpoint_rewind (atomic conversation + hidden-ref file rewind) and
// worktree_build_cache (reusing build files across Git worktrees). They share one reversible trial and one live
// preview, while each keeps its own independent toggle and the existing profile CAS keys
// (collaboration_roles / expected_collaboration_roles, workspace_checkpoint_rewind /
// expected_workspace_checkpoint_rewind and worktree_build_cache / expected_worktree_build_cache).
//
// A single switch writes only that field with its expected value. The card's shortcuts write the fields they change as
// one atomic update, each with its own expected value. A field an older manager omits stays read-only and is never sent.
import { t } from "../i18n";
import { api, ApiError, credentialOwner } from "./api";
import { checkUpdate, CONFIGURATION_VERSION, ConfigurationError, type ConfigurationDocument, type ConfigurationSource } from "./configuration/contract";
import { MANAGER_HEADER, sameManager, shownManager } from "./manager-choice";
import { onHubEvent, patchAssistant } from "./store";
import { COLLABORATION_ROLES_SETTINGS_ANCHOR, settingsHref } from "./settings-href";

const COLLABORATION = "collaboration_roles";
const CHECKPOINT = "workspace_checkpoint_rewind";
const BUILD_CACHE = "worktree_build_cache";
const FIELDS = [COLLABORATION, CHECKPOINT, BUILD_CACHE] as const;
type Field = (typeof FIELDS)[number];

interface Settings {
  manager?: string;
  collaboration_roles?: boolean;
  workspace_checkpoint_rewind?: boolean;
  worktree_build_cache?: boolean;
}

function encode(value: boolean | undefined): string {
  return value === true ? "1" : value === false ? "0" : "-";
}

const revisionOf = (settings: Settings) =>
  `${encode(settings.collaboration_roles)}|${encode(settings.workspace_checkpoint_rewind)}|${encode(settings.worktree_build_cache)}`;

function decode(token: string | undefined): boolean | undefined {
  return token === "1" ? true : token === "0" ? false : undefined;
}

function parseRevision(revision: string): Record<Field, boolean | undefined> {
  const [collaboration, checkpoint, cache] = revision.split("|");
  return { collaboration_roles: decode(collaboration), workspace_checkpoint_rewind: decode(checkpoint), worktree_build_cache: decode(cache) };
}

function savedMessage(field: Field): string {
  switch (field) {
    case COLLABORATION: return t("settings-labs.collaboration_roles_saved");
    case CHECKPOINT: return t("settings-labs.checkpoint_rewind_saved");
    case BUILD_CACHE: return t("settings-labs.worktree_build_cache_saved");
  }
}

function fieldDetails(field: Field): { title: string; description: string }[] {
  const prefix = field === COLLABORATION ? "collaboration_roles" : field === CHECKPOINT ? "checkpoint_rewind" : "worktree_build_cache";
  return [
    { title: t("settings-labs.scope"), description: t(`settings-labs.${prefix}_scope`) },
    { title: t("settings-labs.activation"), description: t(`settings-labs.${prefix}_activation`) },
    { title: t("settings-labs.rollback"), description: t(`settings-labs.${prefix}_rollback`) },
  ];
}

function toggle(field: Field, state: Settings): ConfigurationDocument["groups"][number]["fields"][number] {
  const supported = typeof state[field] === "boolean";
  const title = field === COLLABORATION
    ? t("settings-labs.collaboration_roles_title")
    : field === CHECKPOINT
      ? t("settings-labs.checkpoint_rewind_title")
      : t("settings-labs.worktree_build_cache_title");
  const hint = field === COLLABORATION
    ? t("settings-labs.collaboration_roles_hint")
    : field === CHECKPOINT
      ? t("settings-labs.checkpoint_rewind_hint")
      : t("settings-labs.worktree_build_cache_hint");
  const unsupported = field === COLLABORATION
    ? t("settings-labs.collaboration_roles_unsupported")
    : field === CHECKPOINT
      ? t("settings-labs.checkpoint_rewind_unsupported")
      : t("settings-labs.worktree_build_cache_unsupported");
  return {
    id: field,
    kind: "toggle",
    default: false,
    title,
    description: hint,
    ...(!supported && { read_only: true, disabled_reason: unsupported }),
    details: fieldDetails(field),
  };
}

export function collaborationWorkspaceDocument(manager: string, state: Settings, savedField?: Field): ConfigurationDocument {
  if (state.manager !== manager) throw new ConfigurationError("configuration_unavailable");
  return {
    schema_version: CONFIGURATION_VERSION,
    id: "assistant-collaboration-workspace",
    revision: revisionOf(state),
    title: t("settings-labs.work_area"),
    groups: [{
      id: "collaboration-workspace",
      title: t("settings-labs.collaboration_workspace_title"),
      fields: FIELDS.map((field) => toggle(field, state)),
    }],
    values: {
      [COLLABORATION]: state.collaboration_roles === true,
      [CHECKPOINT]: state.workspace_checkpoint_rewind === true,
      [BUILD_CACHE]: state.worktree_build_cache === true,
    },
    ...(savedField && { notices: { [savedField]: { kind: "info", message: savedMessage(savedField) } } }),
  };
}

/** The standard link to the Collaboration roles editor on Settings › Models & engines › By use. The editor is drawn on
 *  the "uses" page, so the link names that page and the editor's stable anchor. */
export function collaborationRolesSettingsHref(manager: string): string {
  return `${settingsHref("models", null, false, manager)}&view=uses#${COLLABORATION_ROLES_SETTINGS_ANCHOR}`;
}

export function collaborationWorkspaceLabsSource(manager: string): ConfigurationSource {
  const headers = { [MANAGER_HEADER]: manager };
  return {
    key: `labs:assistant-collaboration-workspace:${manager}`,
    subscribe: (changed) => onHubEvent("assistant_settings", (event) => {
      if (event.manager === manager) changed();
    }),
    read: async (signal) => collaborationWorkspaceDocument(manager, await api<Settings>("/assistant", { headers, signal })),
    update: async (update, signal) => {
      const prev = parseRevision(update.revision);
      const refused = checkUpdate(collaborationWorkspaceDocument(manager, {
        manager,
        collaboration_roles: prev.collaboration_roles,
        workspace_checkpoint_rewind: prev.workspace_checkpoint_rewind,
        worktree_build_cache: prev.worktree_build_cache,
      }), update);
      if (refused) throw refused;
      // Only the fields this update names, and only those the manager supports. An older manager's omitted field stays
      // read-only and is never sent, so it cannot fail the whole group.
      const changed = FIELDS.filter((field) => update.reset?.includes(field) || update.changes?.[field] !== undefined)
        .filter((field) => prev[field] !== undefined);
      if (!changed.length) throw new ConfigurationError("configuration_invalid");
      const json: Record<string, boolean> = {};
      for (const field of changed) {
        json[field] = update.reset?.includes(field) ? false : update.changes?.[field] === true;
        json[`expected_${field}`] = prev[field] as boolean;
      }
      const owner = credentialOwner();
      try {
        const state = await api<Settings>("/assistant", { method: "PUT", headers, signal, json });
        for (const field of changed) {
          if (state[field] !== json[field]) throw new ConfigurationError("configuration_unavailable");
        }
        // A response for another assistant is refused before anything reaches the store.
        const result = collaborationWorkspaceDocument(manager, state, changed.length === 1 ? changed[0] : undefined);
        if (!signal?.aborted && owner === credentialOwner() && sameManager(manager, shownManager())) {
          const patch: Partial<Settings> = {};
          for (const field of FIELDS) {
            if (typeof state[field] === "boolean") patch[field] = state[field];
          }
          patchAssistant(patch);
        }
        return result;
      } catch (error) {
        if (error instanceof ApiError) throw ConfigurationError.fromBody(error.body, error.status);
        throw error;
      }
    },
  };
}
