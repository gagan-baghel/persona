import { useEffect, useState } from "react";
import { t } from "../../i18n";
import { api, errorText } from "../../lib/api";
import { MANAGER_HEADER } from "../../lib/manager-choice";
import { toast } from "../../ui/atoms";
import { Group, Row, settingsFieldClass, Switch } from "./SettingsParts";

interface WatchStallProfile {
  manager?: string;
  watch_stall_guard?: boolean;
  watch_max_wait_minutes?: number;
  watch_stall_after_minutes?: number;
  watch_stall_escalate_minutes?: number;
}

interface Draft {
  maxWait: string;
  stallAfter: string;
  escalate: string;
}

/** Watch stall bounds are server-owned effective values; this page writes the four settings. */
export function WatchStallSettings({ manager, profile, onSaved }: {
  manager: string;
  profile: object | null;
  onSaved?: (profile: WatchStallProfile) => void;
}) {
  const current = profile as WatchStallProfile | null;
  const stored = current;
  const [on, setOn] = useState<boolean | undefined>(stored?.watch_stall_guard);
  const [draft, setDraft] = useState<Draft>({ maxWait: "", stallAfter: "", escalate: "" });
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    setOn(stored?.watch_stall_guard);
    setDraft({
      maxWait: String(stored?.watch_max_wait_minutes ?? 240),
      stallAfter: String(stored?.watch_stall_after_minutes ?? 90),
      escalate: String(stored?.watch_stall_escalate_minutes ?? 30),
    });
  }, [stored, manager]);

  if (!stored || typeof stored.watch_stall_guard !== "boolean") return null;
  const readOnly = current?.manager !== manager;
  const label = t("settings-watch-stall.title");

  const savePatch = async (patch: Partial<WatchStallProfile>, onError?: () => void) => {
    if (busy || readOnly) return;
    setBusy(true);
    try {
      const saved = await api<WatchStallProfile>("/assistant", {
        method: "PUT",
        headers: { [MANAGER_HEADER]: manager },
        json: patch,
      });
      if (saved.manager !== manager) throw new Error(t("settings-watch-stall.unconfirmed"));
      onSaved?.(saved);
    } catch (e) {
      onError?.();
      toast(t("settings-assistantsettings.save_failed", { error: errorText(e) }), "error");
    } finally {
      setBusy(false);
    }
  };

  const saveNumber = (field: keyof Draft, raw: string, key: keyof WatchStallProfile, min: number, max: number) => {
    // A cleared field must not become 0 (Number("") === 0), which the server treats as
    // "disable this detector". Reject blanks before numeric conversion and restore the saved
    // (or built-in default) value, matching the initial draft.
    const trimmed = raw.trim();
    if (trimmed === "") {
      const fallback = key === "watch_max_wait_minutes" ? 240
        : key === "watch_stall_after_minutes" ? 90
          : 30;
      setDraft((d) => ({ ...d, [field]: String(stored?.[key] ?? fallback) }));
      return;
    }
    const value = Number(trimmed);
    if (!Number.isInteger(value) || value < min || value > max) return;
    void savePatch({ [key]: value } as Partial<WatchStallProfile>);
  };

  const numberRow = (field: keyof Draft, key: keyof WatchStallProfile, labelKey: string, min: number, max: number) => (
    <Row label={t(labelKey)} hint={t("settings-watch-stall.minutes_hint", { min, max })} wrapHint>
      <input
        type="number" inputMode="numeric" step={1} min={min} max={max}
        className={`w-24 ${settingsFieldClass}`}
        value={draft[field]} disabled={busy || readOnly || !on}
        aria-label={t(labelKey)}
        onChange={(e) => setDraft((d) => ({ ...d, [field]: e.target.value }))}
        onBlur={(e) => saveNumber(field, e.target.value, key, min, max)}
      />
    </Row>
  );

  return (
    <Group title={label}>
      <Row anchor="watch-stall-guard" label={t("settings-watch-stall.enable")} hint={t("settings-watch-stall.hint")} wrapHint>
        <Switch
          on={on === true}
          disabled={busy || readOnly}
          label={t("settings-watch-stall.enable")}
          onChange={(next) => {
            const before = on === true;
            setOn(next);
            // Roll the optimistic switch back if the hub rejects the write, so the control keeps
            // showing the effective setting instead of an unsaved state.
            void savePatch({ watch_stall_guard: next }, () => setOn(before));
          }}
        />
      </Row>
      {numberRow("maxWait", "watch_max_wait_minutes", "settings-watch-stall.max_wait", 0, 1440)}
      {numberRow("stallAfter", "watch_stall_after_minutes", "settings-watch-stall.stall_after", 0, 1440)}
      {numberRow("escalate", "watch_stall_escalate_minutes", "settings-watch-stall.escalate", 1, 120)}
    </Group>
  );
}
