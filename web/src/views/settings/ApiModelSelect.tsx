import { useState } from "react";
import { t } from "../../i18n";
import { withModelSource } from "../../lib/model-copy";
import { suggestModelId, typedModelProblem, type ModelIdSuggestionCandidate } from "../../lib/model-id-input";
import type { ProviderModel } from "../../lib/providers";
import { Icon } from "../../ui/icons";

export const apiModelInputClass =
  "h-9 w-full rounded-control bg-field px-3 text-meta text-ink shadow-inset-field outline-none placeholder:text-ink-3 focus:shadow-[inset_0_0_0_1px_var(--accent)] disabled:opacity-60";

/** Inline model ID format validation with a one-click display-name-to-slug fix when matched. */
export function ModelIdValidation({
  value,
  models,
  disabled,
  onFix,
}: {
  value: string;
  models?: ReadonlyArray<ModelIdSuggestionCandidate>;
  disabled?: boolean;
  onFix: (slug: string) => void;
}) {
  const problem = typedModelProblem(value);
  if (!problem) return null;
  const suggestion = suggestModelId(value, models);
  return (
    <div role="alert" data-testid="model-id-validation" className="mt-1 flex flex-wrap items-center gap-2 text-submeta text-red">
      <Icon name="warning" size={12} className="shrink-0" />
      <span className="min-w-0 break-words">{problem}</span>
      {suggestion && (
        <button
          type="button"
          data-testid="model-id-suggestion"
          disabled={disabled}
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => onFix(suggestion)}
          className="shrink-0 font-mono font-medium text-accent-ink hover:underline disabled:opacity-50"
        >
          {t("ui-modelpicker.use_custom", { id: suggestion })}
        </button>
      )}
    </div>
  );
}

/** Direct API model picker: discovered list first, custom ID tucked behind a secondary toggle when a list exists. */
export function ApiModelSelect({
  models,
  listing,
  error,
  onReload,
  value,
  placeholder,
  emptyLabel,
  disabled,
  selectLabel,
  inputLabel,
  hint,
  onChange,
}: {
  models: ProviderModel[];
  listing: boolean;
  error: string;
  onReload: () => void;
  value: string;
  placeholder?: string;
  emptyLabel?: string;
  disabled?: boolean;
  selectLabel?: string;
  inputLabel?: string;
  hint?: string;
  onChange: (model: string) => void;
}) {
  const [manualOpen, setManualOpen] = useState(false);
  const unlisted = Boolean(value && !models.some((item) => item.id === value));
  const showManual = models.length === 0 || manualOpen || unlisted;
  return (
    <div className="flex flex-col gap-2">
      <label className="block">
        <span className="mb-1 block text-label font-medium text-ink-2">
          {selectLabel ?? t("settings-modelconfiguration.api_models")}
        </span>
        <select className={apiModelInputClass} value={value} disabled={disabled} onChange={(e) => onChange(e.target.value)}>
          <option value="">{emptyLabel ?? t("settings-modelconfiguration.follow_default")}</option>
          {unlisted && (
            <option value={value}>{t("settings-modelconfiguration.model_current", { id: value })}</option>
          )}
          {models.map((item) => (
            <option key={item.id} value={item.id}>
              {[item.name && item.name !== item.id ? `${item.name} (${item.id})` : item.id, withModelSource(item.owned_by)].filter(Boolean).join(" · ")}
            </option>
          ))}
        </select>
      </label>
      {showManual ? (
        <div className="block">
          <label className="block">
            <span className="mb-1 block text-label font-medium text-ink-2">
              {inputLabel ?? t("settings-modelconfiguration.api_model_id")}
            </span>
            <input
              className={`${apiModelInputClass} font-mono`}
              value={value}
              disabled={disabled}
              placeholder={placeholder ?? emptyLabel ?? t("settings-modelconfiguration.follow_default")}
              spellCheck={false}
              autoComplete="off"
              onChange={(e) => onChange(e.target.value)}
            />
          </label>
          <ModelIdValidation value={value} models={models} disabled={disabled} onFix={onChange} />
        </div>
      ) : (
        <button
          type="button"
          data-testid="api-model-other"
          disabled={disabled}
          onClick={() => setManualOpen(true)}
          className="self-start text-submeta font-medium text-accent-ink hover:underline disabled:opacity-50"
        >
          {t("settings-modelconfiguration.api_model_other")}
        </button>
      )}
      {hint && <p className="text-submeta text-ink-3">{hint}</p>}
      {listing && <p role="status" className="text-submeta text-ink-3">{t("settings-modelconfiguration.api_models_loading")}</p>}
      {error && (
        <div role="alert" className="flex items-start gap-2 text-submeta text-ink-3">
          <span className="min-w-0 break-words">{t("settings-modelconfiguration.list_error", { error })}</span>
          <button
            type="button"
            disabled={disabled || listing}
            onClick={onReload}
            className="shrink-0 whitespace-nowrap font-medium text-accent-ink hover:underline"
          >
            {t("settings-modelconfiguration.retry")}
          </button>
        </div>
      )}
    </div>
  );
}
