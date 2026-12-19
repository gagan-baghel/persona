// Settings › Assistant › Meeting Transcription (the web calls plan's M12; the hub's settings,
// docs/protocol/protocol.md "Meeting conversation (#3862)" phase 5, shared with the iPhone's Settings › Meetings): which
// speech service transcribes meetings on the hub (`meeting_transcription_extension`: Built-In, or an installed
// `transcription` contribution) and the glossary it is told to prefer (`meeting_glossary`: at most 200 terms of 40
// characters). Each row only where the hub's settings carry it; a change is the hub's once it answers with it.
import { useState } from "react";
import { t } from "../../i18n";
import { Button, Dialog } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { Row, settingsInputClass } from "./SettingsParts";

/** An installed extension and the transcription contributions it offers. */
export interface SpeechService {
  id: string;
  name: string;
  manager?: string;
  contributes?: { transcription?: string[] };
}

/** The glossary's limits, as the hub keeps them. */
export const GLOSSARY_MOST = 200;
export const TERM_MOST = 40;

export function MeetingServiceRow({ value, services, manager, disabled, onChange }: {
  value: string; services: readonly SpeechService[]; manager: string; disabled: boolean; onChange: (v: string) => void;
}) {
  const options = services
    .filter((ext) => !ext.manager || ext.manager === manager)
    .flatMap((ext) => (ext.contributes?.transcription ?? []).map((id) => ({ value: `${ext.id}/${id}`, label: (ext.contributes?.transcription?.length ?? 0) > 1 ? `${ext.name} · ${id}` : ext.name })));
  const missing = value !== "" && !options.some((o) => o.value === value);
  return (
    <Row label={t("settings-assistantsettings.meeting_service")}>
      <select aria-label={t("settings-assistantsettings.meeting_service")} data-testid="meeting-service" className={settingsInputClass} disabled={disabled} value={value} onChange={(e) => onChange(e.target.value)}>
        <option value="">{t("settings-assistantsettings.meeting_service_built_in")}</option>
        {options.map((o) => <option key={o.value} value={o.value}>{o.label}</option>)}
        {missing && <option value={value}>{t("settings-assistantsettings.dictation_service_missing")}</option>}
      </select>
    </Row>
  );
}

export function MeetingGlossaryRow({ terms, disabled, onSave }: { terms: readonly string[]; disabled: boolean; onSave: (terms: string[]) => Promise<boolean> }) {
  const [editing, setEditing] = useState<string[] | null>(null);
  const [draft, setDraft] = useState("");
  const [saving, setSaving] = useState(false);
  const add = () => {
    const term = draft.trim();
    if (!term || !editing) return;
    if (!editing.some((x) => x.toLowerCase() === term.toLowerCase()) && editing.length < GLOSSARY_MOST) setEditing([...editing, term.slice(0, TERM_MOST)]);
    setDraft("");
  };
  const save = async () => {
    if (!editing) return;
    setSaving(true);
    const ok = await onSave(editing);
    setSaving(false);
    if (ok) setEditing(null);
  };
  return (
    <>
      <Row label={t("settings-assistantsettings.meeting_glossary")}>
        <div className="flex min-w-0 items-center gap-2">
          <span className="truncate text-meta text-ink-2" data-testid="meeting-glossary-count">
            {terms.length ? t("settings-assistantsettings.meeting_glossary_count", { count: terms.length }) : t("settings-assistantsettings.meeting_glossary_none")}
          </span>
          <Button size="sm" testId="meeting-glossary-edit" disabled={disabled} onClick={() => { setEditing([...terms]); setDraft(""); }}>
            {t("settings-assistantsettings.meeting_glossary_edit")}
          </Button>
        </div>
      </Row>
      <Dialog
        open={editing !== null}
        onClose={() => setEditing(null)}
        title={t("settings-assistantsettings.meeting_glossary_title")}
        width={460}
        footer={
          <>
            <Button tone="quiet" onClick={() => setEditing(null)}>{t("settings-assistantsettings.meeting_glossary_cancel")}</Button>
            <Button tone="primary" testId="meeting-glossary-save" busy={saving} onClick={() => void save()}>{t("settings-assistantsettings.meeting_glossary_save")}</Button>
          </>
        }
      >
        <p className="mb-3 text-meta leading-relaxed text-ink-2">{t("settings-assistantsettings.meeting_glossary_hint", { most: GLOSSARY_MOST, chars: TERM_MOST })}</p>
        <form className="mb-3 flex items-center gap-2" onSubmit={(e) => { e.preventDefault(); add(); }}>
          <input
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            maxLength={TERM_MOST}
            placeholder={t("settings-assistantsettings.meeting_glossary_placeholder")}
            aria-label={t("settings-assistantsettings.meeting_glossary_placeholder")}
            data-testid="meeting-glossary-input"
            className={`${settingsInputClass} min-w-0 flex-1`}
          />
          <Button type="submit" disabled={!draft.trim() || (editing?.length ?? 0) >= GLOSSARY_MOST}>{t("settings-assistantsettings.meeting_glossary_add")}</Button>
        </form>
        <ul className="flex max-h-64 flex-wrap gap-1.5 overflow-y-auto" data-testid="meeting-glossary-terms">
          {(editing ?? []).map((term) => (
            <li key={term} className="flex items-center gap-1 rounded-full bg-field py-1 pl-3 pr-1 text-meta text-ink">
              <span className="max-w-60 truncate">{term}</span>
              <button type="button" aria-label={t("settings-assistantsettings.meeting_glossary_remove", { term })} onClick={() => setEditing((e) => e?.filter((x) => x !== term) ?? null)}
                className="flex size-5 items-center justify-center rounded-full text-ink-3 hover:bg-hover">
                <Icon name="x" size={11} stroke={2.2} />
              </button>
            </li>
          ))}
        </ul>
      </Dialog>
    </>
  );
}
