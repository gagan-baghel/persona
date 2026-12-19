import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { languagePreference, t } from "../../i18n";
import { api, ApiError, credentialOwner, errorText, getToken, isAbort, subscribeCredentialOwner } from "../../lib/api";
import { itemHeaders, shownManager, useChosenManager, useKnownDefault, useShownManager } from "../../lib/manager-choice";
import {
  ACCOUNT_LANGUAGE_PATH, buildPrefScopeRequest, defaultPrefScopeConfig, isAllowedPrefScopeValue, isPrefScopeDriftResponse,
  isPrefScopePolicy, isPrefScopeResolveResponse, normalizeDeviceValue, PREF_SCOPE_ALLOWED_VALUES, PREF_SCOPE_DRIFT_PATH,
  PREF_SCOPE_KEYS, PREF_SCOPE_POLICIES, PREF_SCOPE_RESOLVE_PATH, readPrefScopeConfig, writePrefScopeConfig,
  type PrefScopeConfig, type PrefScopeDeviceSnapshot, type PrefScopeDriftEntry, type PrefScopeKey,
  type PrefScopePolicy, type PrefScopeReason, type PrefScopeResolution, type PrefScopeSource, type PrefScopeValue,
} from "../../lib/pref-scope";
import { readSettingsScrollMode, subscribeSettingsScrollMode } from "../../lib/settings/scroll-mode";
import { Button, cx, Loading, toast } from "../../ui/atoms";
import { useTextSize } from "../../ui/look";
import { useTheme } from "../theme";
import { CompactRowHints, Group, Pill, Row, RowFailed, settingsFieldClass, SettingsHint, Switch } from "./SettingsParts";

type LoadStatus = "loading" | "unsupported" | "forbidden" | "error" | "ready";

const PREF_LABEL_KEY: Record<PrefScopeKey, string> = {
  "device.theme": "settings-pref-scope.pref_theme",
  "device.language": "settings-pref-scope.pref_language",
  "device.text_size": "settings-pref-scope.pref_text_size",
  "device.settings_scroll_mode": "settings-pref-scope.pref_scroll_mode",
};

const POLICY_LABEL_KEY: Record<PrefScopePolicy, string> = {
  "device-only": "settings-pref-scope.policy_device_only",
  "follow-account": "settings-pref-scope.policy_follow_account",
  "account-only": "settings-pref-scope.policy_account_only",
};

const SOURCE_LABEL_KEY: Record<PrefScopeSource, string> = {
  account: "settings-pref-scope.source_account",
  device: "settings-pref-scope.source_device",
  default: "settings-pref-scope.source_default",
  none: "settings-pref-scope.source_none",
};

const REASON_LABEL_KEY: Record<PrefScopeReason, string> = {
  pref_scope_disabled: "settings-pref-scope.reason_pref_scope_disabled",
  account_only: "settings-pref-scope.reason_account_only",
  account_only_default: "settings-pref-scope.reason_account_only_default",
  device_only: "settings-pref-scope.reason_device_only",
  device_only_default: "settings-pref-scope.reason_device_only_default",
  follow_account: "settings-pref-scope.reason_follow_account",
  follow_account_device_fallback: "settings-pref-scope.reason_follow_account_device_fallback",
  follow_account_default: "settings-pref-scope.reason_follow_account_default",
  account_device_conflict: "settings-pref-scope.reason_account_device_conflict",
  no_value: "settings-pref-scope.reason_no_value",
};

const VALUE_LABEL_KEY: Record<PrefScopeValue, string> = {
  system: "settings-pref-scope.val_system", light: "settings-pref-scope.val_light", dark: "settings-pref-scope.val_dark",
  en: "settings-pref-scope.val_en", "zh-Hans": "settings-pref-scope.val_zh_Hans", ja: "settings-pref-scope.val_ja",
  small: "settings-pref-scope.val_small", standard: "settings-pref-scope.val_standard", large: "settings-pref-scope.val_large",
  on: "settings-pref-scope.val_on", off: "settings-pref-scope.val_off",
};

const valueLabel = (value: PrefScopeValue | ""): string => (value ? t(VALUE_LABEL_KEY[value]) : t("settings-pref-scope.val_none"));
const sourceTone = (source: PrefScopeSource): "accent" | "green" | undefined => (source === "account" ? "accent" : source === "device" ? "green" : undefined);

export interface PreferenceScopeControlsProps {
  manager?: string;
  readOnly?: boolean;
}

export function PreferenceScopeControls({ manager: managerProp, readOnly = false }: PreferenceScopeControlsProps) {
  const owner = useSyncExternalStore(subscribeCredentialOwner, credentialOwner);
  const picked = useChosenManager();
  const knownDefault = useKnownDefault();
  const shown = useShownManager();
  const activeManager = managerProp ?? picked ?? (knownDefault || shown);

  const theme = useTheme();
  const textSize = useTextSize();
  const scrollMode = useSyncExternalStore(subscribeSettingsScrollMode, readSettingsScrollMode, () => false);
  const deviceLanguage = languagePreference();

  const deviceSnapshot = useMemo<PrefScopeDeviceSnapshot>(() => ({
    "device.theme": normalizeDeviceValue("device.theme", theme),
    "device.language": normalizeDeviceValue("device.language", deviceLanguage),
    "device.text_size": normalizeDeviceValue("device.text_size", textSize),
    "device.settings_scroll_mode": scrollMode ? "on" : "off",
  }), [theme, deviceLanguage, textSize, scrollMode]);

  const deviceKey = `${deviceSnapshot["device.theme"]}|${deviceSnapshot["device.language"]}|${deviceSnapshot["device.text_size"]}|${deviceSnapshot["device.settings_scroll_mode"]}`;

  const [status, setStatus] = useState<LoadStatus>("loading");
  const [config, setConfig] = useState<PrefScopeConfig>(() => readPrefScopeConfig(activeManager));
  const [accountLanguage, setAccountLanguage] = useState<string | undefined>(undefined);
  const [resolutions, setResolutions] = useState<PrefScopeResolution[] | null>(null);
  const [driftItems, setDriftItems] = useState<PrefScopeDriftEntry[] | null>(null);
  const [writeForbidden, setWriteForbidden] = useState(false);
  const [busy, setBusy] = useState(false);

  const mountedRef = useRef(true);
  const generationRef = useRef(0);
  const activeManagerRef = useRef(activeManager);
  activeManagerRef.current = activeManager;
  const configRef = useRef(config);
  configRef.current = config;
  const deviceSnapshotRef = useRef(deviceSnapshot);
  deviceSnapshotRef.current = deviceSnapshot;
  const deviceKeyRef = useRef(deviceKey);
  deviceKeyRef.current = deviceKey;
  const lastEvaluatedDeviceKeyRef = useRef("");
  const accountLanguageRef = useRef(accountLanguage);
  accountLanguageRef.current = accountLanguage;
  const accountLangLoadedRef = useRef(false);
  const busyRef = useRef(false);
  const probeAbortRef = useRef<AbortController | null>(null);
  const checkAbortRef = useRef<AbortController | null>(null);

  const makeScope = useCallback((signal: AbortSignal, generation: number) => {
    const token = getToken();
    return {
      headers: itemHeaders(activeManager),
      skipManagerSelection: true,
      signal,
      token,
      tokenOwner: owner,
      isAuthContextCurrent: () =>
        !signal.aborted &&
        mountedRef.current &&
        generationRef.current === generation &&
        activeManagerRef.current === activeManager &&
        (managerProp !== undefined || shownManager() === activeManager) &&
        owner === credentialOwner() &&
        token === getToken(),
    };
  }, [activeManager, managerProp, owner]);

  const readAccountLanguageOnce = useCallback(async (request: ReturnType<typeof makeScope>, refresh = false): Promise<string | undefined> => {
    if (!refresh && accountLangLoadedRef.current) return accountLanguageRef.current;
    try {
      const res = await api<unknown>(ACCOUNT_LANGUAGE_PATH, {
        signal: request.signal, token: request.token, tokenOwner: request.tokenOwner,
        isAuthContextCurrent: request.isAuthContextCurrent, skipManagerSelection: true,
      });
      if (!request.isAuthContextCurrent()) return undefined;
      accountLangLoadedRef.current = true;
      const locale = res && typeof res === "object" && "configured" in res && (res as { configured?: unknown }).configured === true
        && "locale" in res && isAllowedPrefScopeValue("device.language", (res as { locale?: unknown }).locale)
        ? (res as { locale: PrefScopeValue }).locale
        : undefined;
      accountLanguageRef.current = locale;
      setAccountLanguage(locale);
      return locale;
    } catch (cause) {
      if (!request.isAuthContextCurrent()) return undefined;
      if (cause instanceof ApiError && (cause.status === 404 || cause.status === 403)) {
        accountLangLoadedRef.current = true;
        accountLanguageRef.current = undefined;
        setAccountLanguage(undefined);
      } else throw cause;
    }
    return accountLanguageRef.current;
  }, []);

  const runEvaluation = useCallback(async (nextConfig: PrefScopeConfig, request: ReturnType<typeof makeScope>, refreshAccountLanguage = false) => {
    const seededLang = await readAccountLanguageOnce(request, refreshAccountLanguage);
    if (!request.isAuthContextCurrent()) return null;
    const evaluatedKey = deviceKeyRef.current;
    const body = buildPrefScopeRequest(nextConfig, deviceSnapshotRef.current, seededLang);
    const [resolved, drifted] = await Promise.all([
      api<unknown>(PREF_SCOPE_RESOLVE_PATH, { ...request, method: "POST", json: body }),
      api<unknown>(PREF_SCOPE_DRIFT_PATH, { ...request, method: "POST", json: body }),
    ]);
    if (!request.isAuthContextCurrent()) return null;
    if (!isPrefScopeResolveResponse(resolved) || !isPrefScopeDriftResponse(drifted) || resolved.items.length !== body.preferences.length) {
      throw new Error(t("settings-pref-scope.unconfirmed"));
    }
    lastEvaluatedDeviceKeyRef.current = evaluatedKey;
    return { resolutions: resolved.items, drift: drifted.items };
  }, [readAccountLanguageOnce]);

  const probe = useCallback(async (initialConfig: PrefScopeConfig) => {
    probeAbortRef.current?.abort();
    if (!getToken()) { setStatus("unsupported"); return; }
    const generation = generationRef.current;
    const controller = new AbortController();
    const request = makeScope(controller.signal, generation);
    if (!request.isAuthContextCurrent()) return;
    probeAbortRef.current = controller;
    setStatus("loading");
    try {
      if (initialConfig.enabled) {
        const result = await runEvaluation(initialConfig, request);
        if (!result || !request.isAuthContextCurrent()) return;
        setResolutions(result.resolutions);
        setDriftItems(result.drift);
        setWriteForbidden(false);
        setStatus("ready");
        return;
      }
      const probeRes = await api<unknown>(PREF_SCOPE_RESOLVE_PATH, { ...request, method: "POST", json: { preferences: [] } });
      if (!request.isAuthContextCurrent()) return;
      if (!isPrefScopeResolveResponse(probeRes)) { setStatus("unsupported"); return; }
      setWriteForbidden(false);
      setStatus("ready");
    } catch (cause) {
      if (!request.isAuthContextCurrent() || isAbort(cause)) return;
      if (cause instanceof ApiError && cause.status === 404) {
        setResolutions(null); setDriftItems(null); setStatus("unsupported");
      } else if (cause instanceof ApiError && cause.status === 403) {
        setResolutions(null); setDriftItems(null); setWriteForbidden(true); setStatus("forbidden");
      } else {
        setStatus("error");
      }
    } finally {
      if (probeAbortRef.current === controller) probeAbortRef.current = null;
    }
  }, [makeScope, runEvaluation]);

  useEffect(() => {
    mountedRef.current = true;
    generationRef.current += 1;
    probeAbortRef.current?.abort();
    checkAbortRef.current?.abort();
    probeAbortRef.current = null;
    checkAbortRef.current = null;
    busyRef.current = false;
    lastEvaluatedDeviceKeyRef.current = "";
    accountLangLoadedRef.current = false;
    accountLanguageRef.current = undefined;

    const loaded = readPrefScopeConfig(activeManager);
    setConfig(loaded);
    setAccountLanguage(undefined);
    setResolutions(null);
    setDriftItems(null);
    setWriteForbidden(false);
    setBusy(false);
    void probe(loaded);

    return () => {
      mountedRef.current = false;
      generationRef.current += 1;
      busyRef.current = false;
      probeAbortRef.current?.abort();
      checkAbortRef.current?.abort();
    };
  }, [activeManager, owner, probe]);

  const applyConfig = useCallback(async (nextConfig: PrefScopeConfig, refreshAccountLanguage = false) => {
    if (busyRef.current || readOnly || writeForbidden) return;
    const previous = config;
    if (!nextConfig.enabled) {
      if (!mountedRef.current || activeManagerRef.current !== activeManager || (managerProp === undefined && shownManager() !== activeManager) || owner !== credentialOwner()) return;
      checkAbortRef.current?.abort();
      checkAbortRef.current = null;
      lastEvaluatedDeviceKeyRef.current = "";
      writePrefScopeConfig(activeManager, nextConfig);
      setConfig(nextConfig);
      setResolutions(null);
      setDriftItems(null);
      return;
    }
    const generation = generationRef.current;
    const controller = new AbortController();
    const request = makeScope(controller.signal, generation);
    if (!request.isAuthContextCurrent()) return;
    checkAbortRef.current?.abort();
    checkAbortRef.current = controller;
    busyRef.current = true;
    setBusy(true);
    setConfig(nextConfig);
    try {
      const result = await runEvaluation(nextConfig, request, refreshAccountLanguage);
      if (!result || !request.isAuthContextCurrent()) return;
      writePrefScopeConfig(activeManager, nextConfig);
      setConfig(nextConfig);
      setResolutions(result.resolutions);
      setDriftItems(result.drift);
    } catch (cause) {
      if (!request.isAuthContextCurrent() || isAbort(cause)) return;
      setConfig(previous);
      writePrefScopeConfig(activeManager, previous);
      if (cause instanceof ApiError && cause.status === 403) {
        setWriteForbidden(true);
        toast(t("settings-pref-scope.read_only_notice"), "error");
      } else if (cause instanceof ApiError && cause.status === 404) {
        setResolutions(null); setDriftItems(null); setStatus("unsupported");
      } else {
        toast(t("settings-pref-scope.check_failed", { error: errorText(cause) }), "error");
      }
    } finally {
      if (checkAbortRef.current === controller) checkAbortRef.current = null;
      if (generationRef.current === generation) {
        busyRef.current = false;
        if (mountedRef.current) setBusy(false);
      }
    }
  }, [activeManager, config, makeScope, managerProp, owner, readOnly, runEvaluation, writeForbidden]);

  useEffect(() => {
    if (status !== "ready" || !configRef.current.enabled || busy || readOnly || writeForbidden || lastEvaluatedDeviceKeyRef.current === deviceKey) return;
    const generation = generationRef.current;
    const controller = new AbortController();
    const request = makeScope(controller.signal, generation);
    if (!request.isAuthContextCurrent()) return;
    checkAbortRef.current?.abort();
    checkAbortRef.current = controller;
    void runEvaluation(configRef.current, request)
      .then((result) => {
        if (!result || !request.isAuthContextCurrent()) return;
        setResolutions(result.resolutions);
        setDriftItems(result.drift);
      })
      .catch((cause) => {
        if (!request.isAuthContextCurrent() || isAbort(cause)) return;
        setResolutions(null);
        setDriftItems(null);
        if (cause instanceof ApiError && cause.status === 404) setStatus("unsupported");
        else if (cause instanceof ApiError && cause.status === 403) setWriteForbidden(true);
        else setStatus("error");
      })
      .finally(() => {
        if (checkAbortRef.current === controller) checkAbortRef.current = null;
      });
    return () => controller.abort();
  }, [deviceKey, status, busy, readOnly, writeForbidden, makeScope, runEvaluation]);

  if (status === "loading" || status === "unsupported") return null;

  if (status === "forbidden") {
    return (
      <Group anchor="preference-scope" title={t("settings-pref-scope.title")} right={<Pill>{t("settings-pref-scope.badge_read_only")}</Pill>}>
        <div data-testid="pref-scope-readonly" role="status">
          <SettingsHint>{t("settings-pref-scope.read_only_unavailable")}</SettingsHint>
        </div>
      </Group>
    );
  }

  if (status === "error") {
    return (
      <Group anchor="preference-scope" title={t("settings-pref-scope.title")}>
        <RowFailed text={t("settings-pref-scope.load_failed")} retry={t("settings-pref-scope.retry")} onRetry={() => void probe(config)} />
      </Group>
    );
  }

  const effectiveReadOnly = readOnly || writeForbidden;
  const driftCount = driftItems?.length ?? 0;
  const resolutionByKey = new Map(resolutions?.map((item) => [item.key, item]));
  const headerPill = effectiveReadOnly
    ? <Pill>{t("settings-pref-scope.badge_read_only")}</Pill>
    : !config.enabled
      ? <Pill>{t("settings-pref-scope.badge_off")}</Pill>
      : busy || !resolutions || !driftItems || lastEvaluatedDeviceKeyRef.current !== deviceKey
        ? <Pill>{t("settings-pref-scope.badge_checking")}</Pill>
        : driftCount > 0
          ? <Pill tone="orange">{t("settings-pref-scope.badge_drift", { count: driftCount })}</Pill>
          : <Pill tone="green">{t("settings-pref-scope.badge_in_sync")}</Pill>;

  const changePolicy = (key: PrefScopeKey, raw: string) => {
    if (isPrefScopePolicy(raw)) void applyConfig({ ...config, policies: { ...config.policies, [key]: raw } });
  };
  const changeAccountValue = (key: PrefScopeKey, raw: string) => {
    const nextValues = { ...config.accountValues };
    if (!raw) nextValues[key] = null;
    else if (isAllowedPrefScopeValue(key, raw)) nextValues[key] = raw;
    else return;
    void applyConfig({ ...config, accountValues: nextValues });
  };
  const selectedAccountValue = (key: PrefScopeKey): string => {
    const override = config.accountValues[key];
    if (override === null) return "";
    return override ?? (key === "device.language" && accountLanguage ? accountLanguage : "");
  };

  return (
    <CompactRowHints.Provider value={false}>
      <Group anchor="preference-scope" title={t("settings-pref-scope.title")} right={headerPill}>
        {effectiveReadOnly ? (
          <div data-testid="pref-scope-readonly-notice" role="status">
            <SettingsHint caution>{t("settings-pref-scope.read_only_notice")}</SettingsHint>
          </div>
        ) : (
          <SettingsHint>{t("settings-pref-scope.intro")}</SettingsHint>
        )}

        <Row anchor="preference-scope-toggle" label={t("settings-pref-scope.toggle_label")} hint={t("settings-pref-scope.toggle_hint")} wrapHint wrapLabel>
          <Switch on={config.enabled} disabled={busy || effectiveReadOnly} onChange={(on) => void applyConfig({ ...config, enabled: on })} label={t("settings-pref-scope.toggle_label")} />
        </Row>

        {config.enabled && (
          <>
            <div data-testid="pref-scope-drift" className="space-y-2 px-4 py-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h3 className="text-meta font-medium text-ink">{t("settings-pref-scope.drift_title")}</h3>
                {busy && !resolutions && <Loading />}
              </div>
              {driftItems && driftItems.length === 0 && <p className="text-meta text-ink-2">{t("settings-pref-scope.drift_none")}</p>}
              {driftItems && driftItems.length > 0 && (
                <div className="space-y-2">
                  {driftItems.map((entry) => (
                    <div key={entry.key} data-pref-scope-drift={entry.key} className="rounded-control bg-field px-3 py-2">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <span className="text-meta font-medium text-ink">{t(PREF_LABEL_KEY[entry.key])}</span>
                        <Pill tone="orange">{t("settings-pref-scope.effective_label", { value: valueLabel(entry.effective_value) })}</Pill>
                      </div>
                      <p className="mt-1 text-submeta text-ink-2">
                        {t("settings-pref-scope.drift_compare", { account: valueLabel(entry.account_value), device: valueLabel(entry.device_value) })}
                      </p>
                      <p className="mt-0.5 text-submeta text-ink-3">{t(REASON_LABEL_KEY[entry.reason])}</p>
                    </div>
                  ))}
                </div>
              )}
              <p className="text-submeta leading-snug text-ink-3">{t("settings-pref-scope.drift_note")}</p>
            </div>

            {PREF_SCOPE_KEYS.map((key) => {
              const resolved = resolutionByKey.get(key);
              const prefLabel = t(PREF_LABEL_KEY[key]);
              return (
                <div key={key} data-settings-row={`pref-scope-${key.replaceAll(".", "-")}`} className="space-y-2 px-4 py-3">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="min-w-0">
                      <div className="text-meta font-medium text-ink">{prefLabel}</div>
                      <div className="text-submeta text-ink-3">{t("settings-pref-scope.device_current", { value: valueLabel(deviceSnapshot[key]) })}</div>
                    </div>
                    {resolved && (
                      <div className="flex flex-wrap items-center gap-1.5">
                        <Pill tone={sourceTone(resolved.source)}>{t(SOURCE_LABEL_KEY[resolved.source])}</Pill>
                        <Pill>{t("settings-pref-scope.effective_label", { value: valueLabel(resolved.effective_value) })}</Pill>
                      </div>
                    )}
                  </div>
                  <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                    <label className="flex min-w-0 flex-col gap-1">
                      <span className="text-submeta text-ink-3">{t("settings-pref-scope.policy_label")}</span>
                      <select
                        value={config.policies[key]}
                        disabled={busy || effectiveReadOnly}
                        aria-label={`${prefLabel} — ${t("settings-pref-scope.policy_label")}`}
                        onChange={(e) => changePolicy(key, e.target.value)}
                        className={cx(settingsFieldClass, "w-full")}
                      >
                        {PREF_SCOPE_POLICIES.map((policy) => <option key={policy} value={policy}>{t(POLICY_LABEL_KEY[policy])}</option>)}
                      </select>
                    </label>
                    <label className="flex min-w-0 flex-col gap-1">
                      <span className="text-submeta text-ink-3">{t("settings-pref-scope.account_label")}</span>
                      <select
                        value={selectedAccountValue(key)}
                        disabled={busy || effectiveReadOnly}
                        aria-label={`${prefLabel} — ${t("settings-pref-scope.account_label")}`}
                        onChange={(e) => changeAccountValue(key, e.target.value)}
                        className={cx(settingsFieldClass, "w-full")}
                      >
                        <option value="">{t("settings-pref-scope.account_unset")}</option>
                        {PREF_SCOPE_ALLOWED_VALUES[key].map((val) => <option key={val} value={val}>{valueLabel(val)}</option>)}
                      </select>
                    </label>
                  </div>
                  {resolved && <p data-pref-scope-reason={key} className="text-submeta leading-snug text-ink-3">{t(REASON_LABEL_KEY[resolved.reason])}</p>}
                </div>
              );
            })}

            {!effectiveReadOnly && (
              <div className="flex flex-wrap items-center justify-end gap-2 px-4 py-2.5">
                <Button tone="quiet" size="sm" icon="retry" busy={busy} disabled={busy} testId="pref-scope-refresh" onClick={() => void applyConfig(config, true)}>
                  {t("settings-pref-scope.check_again")}
                </Button>
                <Button tone="quiet" size="sm" disabled={busy} testId="pref-scope-restore" onClick={() => void applyConfig(defaultPrefScopeConfig())}>
                  {t("settings-pref-scope.restore_defaults")}
                </Button>
              </div>
            )}
          </>
        )}
      </Group>
    </CompactRowHints.Provider>
  );
}
