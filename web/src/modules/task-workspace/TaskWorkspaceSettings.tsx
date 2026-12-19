// Lazy Settings page for the Task Workspace module (#19908 P4-8, #25963).
// Hosts pure orchestration settings for the active (or deep-linked) Manager:
//   1. Automatic task creation from messages (/assistant) + deep link to Core workspace settings
//   2. Directions & direction notes (/api/v1/modules/task-workspace/directions*)
//   3. Task attention preferences (/api/v1/modules/task-workspace/attention-prefs + /assistant)
import { useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import type { ModuleSettingsProps } from "../../core/module-host";
import { t } from "../../i18n";
import { api, credentialOwner, errorText, subscribeCredentialOwner } from "../../lib/api";
import { MANAGER_HEADER, sameManager, shownManager } from "../../lib/manager-choice";
import { navigate } from "../../lib/router";
import { integrationHref, settingsHref } from "../../lib/settings-href";
import { resolveTodosV2AttentionPrefs, type ResolvedTodosV2AttentionPrefs } from "../../lib/settings/task-attention";
import { patchAssistant, refreshAssistant, refreshTodos } from "../../lib/store";
import type { TodosV2AttentionPrefs as TodosV2AttentionPrefsPatch, TodosV2DigestWindowMinutes } from "../../lib/types";
import { Button, Loading, toast } from "../../ui/atoms";
import { ConfigurationManager } from "../../views/settings/ConfigurationManager";
import { DirectionNotes } from "../../views/settings/DirectionNotes";
import { Group, Row, SettingsHint, Switch } from "../../views/settings/SettingsParts";
import { SettingsChapter } from "../../views/settings/SettingsToc";
import { TodosV2AttentionPrefs } from "../../views/settings/TodosV2AttentionPrefs";
import {
  fetchWorkspaceAttentionPrefs,
  isAbortLikeError,
  isWorkspaceManagerOfflineError,
  isWorkspaceModuleUnavailableError,
  saveWorkspaceAttentionPrefs,
  workspaceDirectionNotesDeps,
} from "./api";

interface AssistantConfigSnapshot extends TodosV2AttentionPrefsPatch {
  manager?: string;
  owner_words_triage_enabled?: boolean;
}

export function TaskWorkspaceSettings({ manager }: ModuleSettingsProps) {
  const owner = useSyncExternalStore(subscribeCredentialOwner, credentialOwner, credentialOwner);
  return (
    <ConfigurationManager manager={manager}>
      {(target) => (
        <TaskWorkspaceSettingsForManager
          key={`${owner}:${target}`}
          manager={target}
          owner={owner}
          explicitManager={manager}
        />
      )}
    </ConfigurationManager>
  );
}

function TaskWorkspaceSettingsForManager({
  manager,
  owner,
  explicitManager,
}: {
  manager: string;
  owner: string;
  explicitManager?: string;
}) {
  const [assistantManager, setAssistantManager] = useState<string | null>(null);
  const [ownerWordsTriage, setOwnerWordsTriage] = useState(false);
  const [attentionPrefs, setAttentionPrefs] = useState<ResolvedTodosV2AttentionPrefs | undefined>(undefined);
  const [loading, setLoading] = useState(true);
  const [stateError, setStateError] = useState<"unavailable" | "offline" | "error" | null>(null);
  const [errorMessage, setErrorMessage] = useState("");
  const [reloadTick, setReloadTick] = useState(0);
  const [ownerWordsTriageBusy, setOwnerWordsTriageBusy] = useState(false);
  const ownerWordsTriageBusyRef = useRef(false);
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const directionDeps = useMemo(() => workspaceDirectionNotesDeps(manager, owner), [manager, owner]);

  useEffect(() => {
    const controller = new AbortController();
    let live = true;
    setLoading(true);
    setStateError(null);
    setErrorMessage("");
    setAssistantManager(null);

    void Promise.allSettled([
      fetchWorkspaceAttentionPrefs({ manager, owner, signal: controller.signal }),
      api<AssistantConfigSnapshot>("/assistant", {
        headers: { [MANAGER_HEADER]: manager },
        signal: controller.signal,
      }),
    ]).then(([attnRes, assistantRes]) => {
      if (!live || controller.signal.aborted) return;

      if (attnRes.status === "rejected") {
        const err = attnRes.reason;
        if (isAbortLikeError(err)) return;
        if (isWorkspaceModuleUnavailableError(err)) {
          setStateError("unavailable");
          setLoading(false);
          return;
        }
        if (isWorkspaceManagerOfflineError(err)) {
          setStateError("offline");
          setLoading(false);
          return;
        }
        if (assistantRes.status === "rejected") {
          if (isAbortLikeError(assistantRes.reason)) return;
          if (isWorkspaceManagerOfflineError(assistantRes.reason)) {
            setStateError("offline");
          } else {
            setStateError("error");
            setErrorMessage(errorText(err));
          }
          setLoading(false);
          return;
        }
      }

      if (assistantRes.status === "rejected" && isAbortLikeError(assistantRes.reason)) return;

      const assistantInfo = assistantRes.status === "fulfilled" && assistantRes.value.manager === manager
        ? assistantRes.value
        : null;
      setAssistantManager(assistantInfo?.manager ?? null);
      setOwnerWordsTriage(assistantInfo?.owner_words_triage_enabled === true);

      const mergedRaw: TodosV2AttentionPrefsPatch = {
        ...(assistantInfo ?? {}),
        ...(attnRes.status === "fulfilled" && attnRes.value.manager === manager
          ? { todos_v2_digest_window_minutes: attnRes.value.digest_window_minutes }
          : {}),
      };
      setAttentionPrefs(resolveTodosV2AttentionPrefs(mergedRaw));
      setLoading(false);
    });

    return () => {
      live = false;
      controller.abort();
    };
  }, [manager, owner, reloadTick]);

  const openTaskWorkspace = () => {
    navigate(`${integrationHref({ kind: "builtin_module", id: "task-workspace" }, manager)}#module-switch`, true);
  };

  const openCoreWorkspaceSettings = () => {
    navigate(`${settingsHref("persona", null, false, explicitManager)}#workspace-preference`);
  };

  const setOwnerWordsTriageEnabled = async (next: boolean) => {
    if (assistantManager !== manager || ownerWordsTriageBusyRef.current) return;
    const prev = ownerWordsTriage;
    ownerWordsTriageBusyRef.current = true;
    setOwnerWordsTriageBusy(true);
    setOwnerWordsTriage(next);
    try {
      const updated = await api<AssistantConfigSnapshot>("/assistant", {
        method: "PATCH",
        headers: { [MANAGER_HEADER]: manager },
        body: JSON.stringify({ owner_words_triage_enabled: next }),
      });
      if (!mountedRef.current) return;
      const confirmed = typeof updated?.owner_words_triage_enabled === "boolean"
        ? updated.owner_words_triage_enabled
        : next;
      setOwnerWordsTriage(confirmed);
      if (sameManager(manager, shownManager())) {
        void refreshAssistant().catch(() => {});
      }
      toast(t("task-workspace.settings_owner_words_triage_saved"), "ok");
    } catch (err) {
      if (!mountedRef.current) return;
      setOwnerWordsTriage(prev);
      toast(t("task-workspace.settings_owner_words_triage_failed", { error: errorText(err) }), "error");
    } finally {
      ownerWordsTriageBusyRef.current = false;
      if (mountedRef.current) {
        setOwnerWordsTriageBusy(false);
      }
    }
  };

  const saveDigestWindow = async (minutes: TodosV2DigestWindowMinutes) => {
    const res = await saveWorkspaceAttentionPrefs(minutes, { manager, owner });
    const confirmed = res.digest_window_minutes;
    setAttentionPrefs((prev) =>
      prev ? { ...prev, todos_v2_digest_window_minutes: confirmed } : prev,
    );
    if (sameManager(manager, shownManager())) {
      patchAssistant({ todos_v2_digest_window_minutes: confirmed });
      void refreshTodos({ invalidate: true });
    }
  };

  const handlePrefsSaved = (patch: TodosV2AttentionPrefsPatch) => {
    setAttentionPrefs((prev) => (prev ? { ...prev, ...patch } : prev));
  };

  if (loading) {
    return (
      <div data-task-workspace-settings="" data-manager={manager} className="px-4 py-6">
        <Loading />
      </div>
    );
  }

  if (stateError === "unavailable") {
    return (
      <div data-task-workspace-settings="" data-manager={manager} data-state="unavailable">
        <Group title={t("task-workspace.settings_workspace_group")}>
          <div className="space-y-3 px-4 py-4">
            <p className="text-meta font-medium text-ink">{t("task-workspace.settings_unavailable_title")}</p>
            <p className="text-label leading-relaxed text-ink-2">{t("task-workspace.settings_unavailable_body")}</p>
            <div className="flex flex-wrap gap-2">
              <Button tone="secondary" size="sm" onClick={openTaskWorkspace}>
                {t("task-workspace.settings_open_task_workspace")}
              </Button>
            </div>
          </div>
        </Group>
      </div>
    );
  }

  if (stateError === "offline" || stateError === "error") {
    return (
      <div data-task-workspace-settings="" data-manager={manager} data-state={stateError}>
        <Group title={t("task-workspace.settings_workspace_group")}>
          <div className="space-y-3 px-4 py-4">
            <p className="text-meta font-medium text-ink">
              {t(stateError === "offline" ? "task-workspace.settings_offline_title" : "task-workspace.load_error_title")}
            </p>
            <p className="text-label leading-relaxed text-ink-2">
              {stateError === "offline" ? t("task-workspace.settings_offline_body") : errorMessage}
            </p>
            <Button tone="secondary" size="sm" icon="retry" onClick={() => setReloadTick((n) => n + 1)}>
              {t("task-workspace.retry")}
            </Button>
          </div>
        </Group>
      </div>
    );
  }

  return (
    <div data-task-workspace-settings="" data-manager={manager}>
      <Group anchor="task-workspace-intro">
        <SettingsHint>{t("task-workspace.settings_intro")}</SettingsHint>
      </Group>

      <SettingsChapter id="task-capture" title={t("task-workspace.settings_chapter_workspace")}>
        <Group
          anchor="task-capture"
          title={t("task-workspace.settings_workspace_group")}
          footer={t("task-workspace.settings_workspace_footer")}
        >
          <Row
            anchor="owner-words-triage"
            label={t("task-workspace.settings_owner_words_triage_label")}
            hint={t("task-workspace.settings_owner_words_triage_hint")}
            wrapHint
          >
            <Switch
              on={ownerWordsTriage}
              onChange={(on) => void setOwnerWordsTriageEnabled(on)}
              disabled={assistantManager !== manager || ownerWordsTriageBusy}
              label={t("task-workspace.settings_owner_words_triage_label")}
            />
          </Row>
          <Row
            anchor="core-workspace-settings"
            label={t("task-workspace.settings_core_workspace_label")}
            hint={t("task-workspace.settings_core_workspace_hint")}
            wrapHint
            onClick={openCoreWorkspaceSettings}
          />
        </Group>
      </SettingsChapter>

      <SettingsChapter id="directions" title={t("task-workspace.settings_chapter_directions")}>
        <DirectionNotes
          deps={directionDeps}
          onOpenPermissions={() => {
            navigate(`${settingsHref("persona", null, false, explicitManager)}#default-permissions`);
          }}
        />
      </SettingsChapter>

      <SettingsChapter id="attention-prefs" title={t("task-workspace.settings_chapter_attention")}>
        <Group
          anchor="attention-prefs"
          title={t("task-workspace.settings_attention_group")}
          footer={t("task-workspace.settings_attention_footer")}
        >
          <TodosV2AttentionPrefs
            manager={manager}
            standalone
            prefsOverride={attentionPrefs}
            onSaveDigestWindow={saveDigestWindow}
            onPrefsSaved={handlePrefsSaved}
          />
        </Group>
      </SettingsChapter>
    </div>
  );
}
