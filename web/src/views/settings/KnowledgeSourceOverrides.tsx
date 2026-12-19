import { useEffect, useState } from "react";
import { t } from "../../i18n";
import { errorText } from "../../lib/api";
import type { HubConnector } from "../../lib/connectors";
import {
  effectiveMessageRule,
  isSelectionSources,
  MESSAGE_RULES,
  selectChatSources,
  type KBSelection,
  type SelectionRule,
  type SelectionSources,
} from "../../lib/kb-selection";
import { defaultManager } from "../../lib/manager-choice";
import { Button } from "../../ui/atoms";
import { Group, settingsInputClass, Switch } from "./SettingsParts";

const text = (key: string, values?: Record<string, string | number>) => t(`settings-knowledge.${key}`, values);

/**
 * Shared per-source chat rule override editor.
 * Used by both Settings v2 (`KnowledgePage`) and legacy `KnowledgeSelection`.
 */
export function SourceRuleOverrides({
  selection,
  edit,
  request,
  current,
  manager,
}: {
  selection: KBSelection;
  edit: (change: (draft: KBSelection) => void) => void;
  request: <T>(path: string, method?: string, json?: unknown) => Promise<T>;
  current: () => boolean;
  manager: string;
}) {
  // The same source roster/advertisement as the Add-chat picker; the section also lists source keys the document
  // already overrides even when the advertisement is unavailable (older hub, transient failure).
  const [sources, setSources] = useState<HubConnector[]>([]);
  const [advertised, setAdvertised] = useState<SelectionSources | null>(null);
  const [source, setSource] = useState("");
  const [error, setError] = useState("");

  useEffect(() => {
    let live = true;
    const connectorsRead = request<{ connectors: HubConnector[] }>("/connectors");
    const sourcesRead = request<unknown>("/kb/selection/sources").catch(() => null);
    void Promise.all([connectorsRead, sourcesRead])
      .then(([data, sourcesData]) => {
        if (!live || !current()) return;
        setSources(data.connectors ?? []);
        setAdvertised(isSelectionSources(sourcesData) ? sourcesData : null);
      })
      .catch((e) => {
        if (live && current()) setError(errorText(e));
      });
    return () => {
      live = false;
    };
    // Request ownership is immutable for the lifetime of this section.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const listedIds = selectChatSources(sources, manager, defaultManager(), advertised).map((s) => s.id);
  const configuredIds = Object.keys(selection.messages.sources ?? {});
  const options = [...new Set([...listedIds, ...configuredIds])].sort();
  const connectorName = (id: string) => sources.find((s) => s.id === id)?.name ?? id;
  const overrideRules = source ? selection.messages.sources?.[source] : undefined;
  const hasOverride = (name: string) => Boolean(overrideRules?.[name]);

  // Writing a field seeds the override rule from the effective value (global or existing override), so the stored
  // override stays a complete MessageRule and the controls stay WYSIWYG.
  const setField = (name: string, field: keyof SelectionRule, next: boolean | number | null) => {
    if (!source) return;
    edit((s) => {
      s.messages.sources ??= {};
      const rules: Record<string, SelectionRule> = s.messages.sources[source] ?? {};
      const rule: SelectionRule = { ...effectiveMessageRule(s.messages, source, name), ...rules[name] };
      (rule as unknown as Record<string, unknown>)[field] = next;
      rules[name] = rule;
      s.messages.sources[source] = rules;
    });
    setError("");
  };

  const resetRule = (name: string) => {
    if (!source) return;
    edit((s) => {
      const rules = s.messages.sources?.[source];
      if (!rules || !(name in rules)) return;
      delete rules[name];
      if (Object.keys(rules).length === 0) delete s.messages.sources![source];
      if (s.messages.sources && Object.keys(s.messages.sources).length === 0) s.messages.sources = null;
    });
  };

  const removeSource = () => {
    if (!source) return;
    edit((s) => {
      if (!s.messages.sources) return;
      delete s.messages.sources[source];
      if (Object.keys(s.messages.sources).length === 0) s.messages.sources = null;
    });
  };

  return (
    <Group
      title={text("source_overrides")}
      anchor="knowledge-source-overrides"
      footer={text("source_overrides_hint")}
    >
      <div className="px-4 py-3">
        <label className="mb-3 block text-label text-ink-2">
          {text("override_source")}
          <select
            aria-label={text("override_source")}
            value={source}
            onChange={(e) => setSource(e.target.value)}
            className={`${settingsInputClass} mt-1`}
            data-source-override-select=""
          >
            <option value="">{text("choose_override_source")}</option>
            {options.map((id) => (
              <option key={id} value={id}>
                {connectorName(id)} · {id}
              </option>
            ))}
          </select>
        </label>
        {error && (
          <p role="alert" className="mb-2 text-label text-red">
            {error}
          </p>
        )}
        {!source && (
          <p className="text-label leading-relaxed text-ink-3">{text("source_overrides_empty")}</p>
        )}
        {source && options.length === 0 && (
          <p className="text-label text-ink-3">{text("no_sources")}</p>
        )}
        {source && (
          <>
            <div className="mb-3 flex flex-wrap items-center gap-2">
              <span className="min-w-0 flex-1 break-words text-label text-ink-3">
                {text("source_overrides_for", { source })}
              </span>
              {configuredIds.includes(source) && (
                <Button size="sm" tone="quiet" onClick={removeSource} data-source-remove-all="">
                  {text("remove_source_overrides")}
                </Button>
              )}
            </div>
            <div className="flex flex-col gap-3">
              {MESSAGE_RULES.map((name) => {
                const effective = effectiveMessageRule(selection.messages, source, name);
                const customized = hasOverride(name);
                return (
                  <div
                    key={name}
                    className="rounded-control border border-line p-3"
                    data-source-override-rule={`${source}/${name}`}
                  >
                    <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
                      <SourceInlineToggle
                        label={text(`rule_messages_${name}`)}
                        on={effective.on}
                        onChange={(on) => setField(name, "on", on)}
                      />
                      <SourceDaysInput
                        label={text("days")}
                        value={effective.days}
                        onChange={(n) => setField(name, "days", n)}
                      />
                      <SourceDaysInput
                        label={text("attachments")}
                        value={effective.attachment_days ?? null}
                        onChange={(n) => setField(name, "attachment_days", n)}
                      />
                      {customized && (
                        <Button
                          size="sm"
                          tone="quiet"
                          onClick={() => resetRule(name)}
                          data-source-rule-reset={name}
                        >
                          {text("reset_rule")}
                        </Button>
                      )}
                    </div>
                    {name === "mentions" && (
                      <div className="mt-2 flex items-center justify-between gap-3">
                        <span className="text-label text-ink-2">{text("include_all")}</span>
                        <Switch
                          label={text("include_all")}
                          on={effective.include_all ?? true}
                          onChange={(on) => setField(name, "include_all", on)}
                        />
                      </div>
                    )}
                    {name === "mine" && (
                      <div className="mt-2">
                        <SourceDaysInput
                          context
                          label={text("context")}
                          value={effective.context}
                          onChange={(n) => setField(name, "context", n)}
                        />
                      </div>
                    )}
                  </div>
                );
              })}
            </div>
          </>
        )}
      </div>
    </Group>
  );
}

function SourceDaysInput({
  label,
  value,
  onChange,
  context = false,
}: {
  label: string;
  value: number | null | undefined;
  onChange: (n: number | null) => void;
  context?: boolean;
}) {
  return (
    <label className="flex min-w-0 items-center gap-2 text-label text-ink-2">
      <span className="shrink-0">{label}</span>
      <input
        type="number"
        min={context ? 0 : 1}
        max={context ? 200 : 36500}
        step={1}
        value={value ?? ""}
        placeholder={text("default")}
        onChange={(e) => onChange(e.target.value === "" ? null : Number(e.target.value))}
        className={`${settingsInputClass} max-w-24 shrink-0`}
      />
    </label>
  );
}

function SourceInlineToggle(props: {
  label: string;
  on: boolean;
  disabled?: boolean;
  onChange: (on: boolean) => void;
}) {
  return (
    <span className="inline-flex items-center gap-2 text-meta text-ink">
      <span>{props.label}</span>
      <Switch {...props} />
    </span>
  );
}
