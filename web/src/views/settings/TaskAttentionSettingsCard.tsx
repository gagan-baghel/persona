// Formal Settings card for the six Manager-backed task attention preferences (#19908, #27236).
// Shared by Settings v2 (Automation) and legacy Settings (Assistant profile), reading/writing through
// lib/settings/task-attention.ts.
import { useCallback, useEffect, useState } from "react";
import { t } from "../../i18n";
import { errorText, isAbort } from "../../lib/api";
import {
  getTodosV2State,
  readTaskAttentionSettings,
  recordTodosV2State,
  type AssistantAttentionSettings,
} from "../../lib/settings/task-attention";
import type { TodosV2AttentionPrefs as TodosV2AttentionPrefsPatch } from "../../lib/types";
import { Loading } from "../../ui/atoms";
import { ConfigurationManager } from "./ConfigurationManager";
import { Group, RowFailed, SettingMetaBadge } from "./SettingsParts";
import { TodosV2AttentionPrefs } from "./TodosV2AttentionPrefs";

export interface TaskAttentionSettingsCardProps {
  manager?: string;
  /** Optional profile already loaded by the host page to avoid a duplicate initial GET /assistant. */
  initialSettings?: AssistantAttentionSettings | null;
  /** Optional callback when any preference saves so the host page can keep its own snapshot in sync. */
  onPrefsSaved?: (patch: TodosV2AttentionPrefsPatch) => void;
}

function TaskAttentionSettingsCardBody({
  manager,
  initialSettings,
  onPrefsSaved,
}: {
  manager: string;
  initialSettings?: AssistantAttentionSettings | null;
  onPrefsSaved?: (patch: TodosV2AttentionPrefsPatch) => void;
}) {
  const hasMatchingInitial = Boolean(initialSettings && initialSettings.manager === manager);
  const hasCached = Boolean(getTodosV2State(manager));
  const [status, setStatus] = useState<"loading" | "ready" | "error">(
    hasMatchingInitial || hasCached ? "ready" : "loading",
  );
  const [loadError, setLoadError] = useState<string | null>(null);
  const [reloadTick, setReloadTick] = useState(0);

  useEffect(() => {
    if (initialSettings && initialSettings.manager === manager) {
      recordTodosV2State(manager, initialSettings);
      setStatus("ready");
      setLoadError(null);
    }
  }, [initialSettings, manager]);

  useEffect(() => {
    if (hasMatchingInitial && reloadTick === 0) return;
    const controller = new AbortController();
    let live = true;
    if (reloadTick > 0 || !getTodosV2State(manager)) {
      setStatus("loading");
    }
    setLoadError(null);
    void readTaskAttentionSettings(manager, {
      signal: controller.signal,
      dedupe: reloadTick === 0,
    }).then(
      () => {
        if (!live || controller.signal.aborted) return;
        setStatus("ready");
        setLoadError(null);
      },
      (err: unknown) => {
        if (!live || controller.signal.aborted || isAbort(err)) return;
        setStatus("error");
        setLoadError(errorText(err));
      },
    );
    return () => {
      live = false;
      controller.abort();
    };
  }, [hasMatchingInitial, manager, reloadTick]);

  const handleRetry = useCallback(() => {
    setReloadTick((n) => n + 1);
  }, []);

  return (
    <div data-task-attention-settings="" data-manager={manager}>
      <Group
        anchor="task-attention"
        title={t("settings-assistantsettings.task_attention_title")}
        right={<SettingMetaBadge kind="assistant" />}
        footer={t("settings-assistantsettings.task_attention_footer")}
      >
        {status === "loading" && (
          <div data-task-attention-state="loading" className="px-4 py-4">
            <Loading />
          </div>
        )}

        {status === "error" && (
          <RowFailed
            text={loadError ?? t("settings-configuration.error_failed")}
            retry={t("settings-features.manager_modules_reload")}
            onRetry={handleRetry}
          />
        )}

        {status === "ready" && (
          <TodosV2AttentionPrefs
            manager={manager}
            standalone
            onPrefsSaved={onPrefsSaved}
          />
        )}
      </Group>
    </div>
  );
}

export function TaskAttentionSettingsCard({
  manager,
  initialSettings,
  onPrefsSaved,
}: TaskAttentionSettingsCardProps) {
  return (
    <ConfigurationManager manager={manager}>
      {(target) => (
        <TaskAttentionSettingsCardBody
          key={target}
          manager={target}
          initialSettings={initialSettings}
          onPrefsSaved={onPrefsSaved}
        />
      )}
    </ConfigurationManager>
  );
}
