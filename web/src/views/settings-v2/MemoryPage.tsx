// Settings v2 Memory page (#23508, #24153):
// Consolidates About me (user-authored persistent prompt), automatic memory cards,
// automatic memory curation policies (dreaming, standing memory budget, task lessons),
// and legacy fallback direction notes (Skills & Saved Prompts live on SkillsPage).
import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { moduleOn, useModuleStates } from "../../core/module-host";
import { t } from "../../i18n";
import { api, credentialOwner, errorText, isAbort, subscribeCredentialOwner } from "../../lib/api";
import { MANAGER_HEADER } from "../../lib/manager-choice";
import { memoryEntries, type MemoryEntry, type MemoryFile } from "../../lib/memory";
import { refreshAssistant } from "../../lib/store";
import { Button, cx, Loading, toast } from "../../ui/atoms";
import { textareaClass } from "../assistant/parts";
import { aboutMeSaves } from "../settings/about-me-saves";
import { MemoryDialog, MemoryRow } from "../settings/AssistantMemory";
import { ConfigurationManager } from "../settings/ConfigurationManager";
import { DirectionNotes, directionNotesDeps } from "../settings/DirectionNotes";
import { MemoryDreams } from "../settings/MemoryDreams";
import { MemoryQualityControls } from "../settings/MemoryQualityControls";
import { Group, Row, RowFailed, settingsFieldClass, SettingsHint, Switch } from "../settings/SettingsParts";

const STANDING_MEMORY_BYTES = [4096, 8192, 16384] as const;

interface MemoryProfileState {
  manager?: string;
  notes?: string;
  notes_effective?: string;
  memory_dreaming?: boolean;
  memory_extension_standing_bytes?: number;
  task_lessons?: boolean;
  tasks_kernel?: boolean;
}

export interface MemoryPageProps {
  manager?: string;
  onOpenPermissions: () => void;
}

export function MemoryPage({ manager, onOpenPermissions }: MemoryPageProps) {
  const owner = useSyncExternalStore(subscribeCredentialOwner, credentialOwner);
  return (
    <ConfigurationManager manager={manager}>
      {(target) => (
        <MemoryPageInner
          key={JSON.stringify([target, owner])}
          manager={target}
          owner={owner}
          onOpenPermissions={onOpenPermissions}
        />
      )}
    </ConfigurationManager>
  );
}

function MemoryPageInner({
  manager,
  owner,
  onOpenPermissions,
}: {
  manager: string;
  owner: string;
  onOpenPermissions: () => void;
}) {
  useModuleStates();
  const [info, setInfo] = useState<MemoryProfileState | null>(null);
  const [profileError, setProfileError] = useState("");
  const [files, setFiles] = useState<MemoryFile[] | null>(null);
  const [memoryError, setMemoryError] = useState("");
  const [open, setOpen] = useState<MemoryEntry | null>(null);
  const [dreamingBusy, setDreamingBusy] = useState(false);
  const [standingBusy, setStandingBusy] = useState(false);
  const [lessonsBusy, setLessonsBusy] = useState(false);
  const [qualityVersion, setQualityVersion] = useState(0);
  const [notesSaves] = useState(() => aboutMeSaves(manager, owner));
  const mountedRef = useRef(true);
  const dreamingBusyRef = useRef(false);
  const standingBusyRef = useRef(false);
  const lessonsBusyRef = useRef(false);
  const profileAbort = useRef<AbortController | null>(null);
  const memoryAbort = useRef<AbortController | null>(null);

  const scopedApi: typeof api = useCallback(
    (path, init) =>
      api(path, {
        ...init,
        headers: { ...Object.fromEntries(new Headers(init?.headers)), [MANAGER_HEADER]: manager },
      }),
    [manager],
  );

  const [directionNotes] = useState(() => directionNotesDeps(scopedApi));

  const loadProfile = useCallback(() => {
    if (!mountedRef.current) return;
    profileAbort.current?.abort();
    const ac = new AbortController();
    profileAbort.current = ac;
    setProfileError("");
    scopedApi<MemoryProfileState>("/assistant", { signal: ac.signal }).then(
      (r) => {
        if (!ac.signal.aborted && mountedRef.current) setInfo(r);
      },
      (e) => {
        if (!ac.signal.aborted && mountedRef.current && !isAbort(e)) setProfileError(errorText(e));
      },
    );
  }, [scopedApi]);

  const loadMemory = useCallback(async () => {
    if (!mountedRef.current) return;
    memoryAbort.current?.abort();
    const ac = new AbortController();
    memoryAbort.current = ac;
    setMemoryError("");
    try {
      const r = await scopedApi<{ files?: MemoryFile[] }>("/assistant/memory?view=cards", { signal: ac.signal });
      if (ac.signal.aborted || !mountedRef.current) return;
      setFiles(r.files ?? []);
      setMemoryError("");
    } catch (e) {
      if (ac.signal.aborted || !mountedRef.current || isAbort(e)) return;
      setMemoryError(errorText(e));
      setFiles((cur) => cur ?? []);
    }
  }, [scopedApi]);

  useEffect(() => {
    mountedRef.current = true;
    loadProfile();
    void loadMemory();
    return () => {
      mountedRef.current = false;
      dreamingBusyRef.current = false;
      standingBusyRef.current = false;
      lessonsBusyRef.current = false;
      profileAbort.current?.abort();
      memoryAbort.current?.abort();
    };
  }, [loadProfile, loadMemory]);

  const setMemoryDreaming = async (on: boolean) => {
    if (dreamingBusyRef.current || !mountedRef.current) return;
    dreamingBusyRef.current = true;
    const prev = info?.memory_dreaming;
    setDreamingBusy(true);
    setInfo((cur) => (cur ? { ...cur, memory_dreaming: on } : cur));
    try {
      const r = await scopedApi<MemoryProfileState>("/assistant", { method: "PUT", json: { memory_dreaming: on } });
      if (!mountedRef.current) return;
      if ((r.manager && r.manager !== manager) || r.memory_dreaming !== on) {
        throw new Error(t("settings-assistantsettings.memory_dreaming_unconfirmed"));
      }
      setInfo((cur) => (cur ? { ...cur, memory_dreaming: r.memory_dreaming } : cur));
      void refreshAssistant().catch(() => {});
    } catch (e) {
      if (!mountedRef.current) return;
      setInfo((cur) => (cur ? { ...cur, memory_dreaming: prev ?? !on } : cur));
      toast(t("settings-assistantsettings.save_failed", { error: errorText(e) }), "error");
    } finally {
      dreamingBusyRef.current = false;
      if (mountedRef.current) setDreamingBusy(false);
    }
  };

  const setStandingBytes = async (bytes: number) => {
    if (standingBusyRef.current || !mountedRef.current) return;
    standingBusyRef.current = true;
    setStandingBusy(true);
    try {
      const r = await scopedApi<MemoryProfileState>("/assistant", {
        method: "PUT",
        json: { memory_extension_standing_bytes: bytes },
      });
      if (!mountedRef.current) return;
      if ((r.manager && r.manager !== manager) || r.memory_extension_standing_bytes !== bytes) {
        throw new Error(t("settings-assistantsettings.standing_memory_unconfirmed"));
      }
      setInfo((cur) => (cur ? { ...cur, memory_extension_standing_bytes: r.memory_extension_standing_bytes } : cur));
      void refreshAssistant().catch(() => {});
    } catch (e) {
      if (!mountedRef.current) return;
      toast(t("settings-assistantsettings.save_failed", { error: errorText(e) }), "error");
    } finally {
      standingBusyRef.current = false;
      if (mountedRef.current) setStandingBusy(false);
    }
  };

  const setTaskLessons = async (on: boolean) => {
    if (lessonsBusyRef.current || !mountedRef.current) return;
    lessonsBusyRef.current = true;
    const prev = info?.task_lessons;
    setLessonsBusy(true);
    setInfo((cur) => (cur ? { ...cur, task_lessons: on } : cur));
    try {
      const r = await scopedApi<MemoryProfileState>("/assistant", { method: "PUT", json: { task_lessons: on } });
      if (!mountedRef.current) return;
      if ((r.manager && r.manager !== manager) || r.task_lessons !== on) {
        throw new Error(t("settings-assistantsettings.task_lessons_unconfirmed"));
      }
      setInfo((cur) => (cur ? { ...cur, task_lessons: r.task_lessons } : cur));
      void refreshAssistant().catch(() => {});
    } catch (e) {
      if (!mountedRef.current) return;
      setInfo((cur) => (cur ? { ...cur, task_lessons: prev ?? !on } : cur));
      toast(t("settings-assistantsettings.save_failed", { error: errorText(e) }), "error");
    } finally {
      lessonsBusyRef.current = false;
      if (mountedRef.current) setLessonsBusy(false);
    }
  };

  const entries = useMemo(() => memoryEntries(files ?? []), [files]);
  const openEntry = useMemo(
    () => (open ? (entries.find((e) => e.file.name === open.file.name) ?? open) : null),
    [entries, open],
  );
  const readOnly = Boolean(info?.manager && info.manager !== manager);
  const hasMemoryOptions =
    typeof info?.memory_dreaming === "boolean" ||
    typeof info?.memory_extension_standing_bytes === "number" ||
    typeof info?.task_lessons === "boolean";
  const hideDirections = info?.tasks_kernel === true && moduleOn("task-workspace", undefined, manager);
  const originalNotes = info?.notes ?? info?.notes_effective ?? "";
  const usingHubNotes = Boolean(info && info.notes === undefined && originalNotes);

  return (
    <>
      <Group
        anchor="knows"
        title={t("settings-assistantsettings.about_me")}
        right={usingHubNotes ? <span className="text-submeta text-ink-3">{t("settings-assistantsettings.from_hub")}</span> : undefined}
      >
        {info ? (
          <AboutMeEditor
            notesSaves={notesSaves}
            info={info}
            onSaved={(notes) => setInfo((cur) => (cur ? { ...cur, notes, notes_effective: notes.trim() } : cur))}
          />
        ) : profileError ? (
          <RowFailed
            text={profileError}
            retry={t("settings-assistantsettings.retry")}
            onRetry={loadProfile}
          />
        ) : (
          <div className="px-4 py-4">
            <Loading />
          </div>
        )}
      </Group>

      <Group
        anchor="memory-files"
        title={t("settings-assistantsettings.memory")}
        right={
          files && entries.length > 0 ? (
            <span className="text-submeta text-ink-3 tabular-nums">
              {t("settings-assistantsettings.memory_count", { count: entries.length })}
            </span>
          ) : undefined
        }
      >
        {files === null ? (
          <div className="px-4 py-4">
            <Loading />
          </div>
        ) : (
          <>
            {memoryError && (
              <RowFailed
                text={t("settings-assistantsettings.memory_load_failed", { error: memoryError })}
                retry={t("settings-assistantsettings.retry")}
                onRetry={() => void loadMemory()}
              />
            )}
            {entries.length === 0 ? (
              !memoryError && (
                <p className="px-4 py-3.5 text-label leading-relaxed text-ink-3">
                  {t("settings-assistantsettings.memory_empty")}
                </p>
              )
            ) : (
              entries.map((entry) => <MemoryRow key={entry.file.name} e={entry} onOpen={() => setOpen(entry)} />)
            )}
          </>
        )}
      </Group>

      {hasMemoryOptions && info && (
        <Group anchor="memory-dreaming" title={t("settings-v2.section_memory_curation")}>
          {typeof info.memory_dreaming === "boolean" && (
            <>
              <Row
                anchor="memory-dreaming-switch"
                label={t("settings-assistantsettings.memory_dreaming")}
                hint={t("settings-assistantsettings.memory_dreaming_hint")}
                wrapHint
              >
                <Switch
                  on={info.memory_dreaming}
                  disabled={dreamingBusy || readOnly}
                  onChange={(on) => void setMemoryDreaming(on)}
                  label={t("settings-assistantsettings.memory_dreaming")}
                />
              </Row>
              <MemoryDreams
                manager={manager}
                owner={owner}
                saving={dreamingBusy}
                readOnly={readOnly}
                refreshKey={qualityVersion}
                onMemoryChanged={() => void loadMemory()}
              />
              <SettingsHint>{t("settings-assistantsettings.memory_dreaming_footer")}</SettingsHint>
            </>
          )}
          {typeof info.memory_extension_standing_bytes === "number" && (
            <Row
              anchor="standing-memory"
              label={t("settings-assistantsettings.standing_memory")}
              hint={t("settings-assistantsettings.standing_memory_hint")}
              wrapHint
              stackOnNarrow
            >
              <select
                aria-label={t("settings-assistantsettings.standing_memory")}
                value={String(info.memory_extension_standing_bytes)}
                disabled={standingBusy || readOnly}
                className={settingsFieldClass}
                onChange={(e) => void setStandingBytes(Number(e.target.value))}
              >
                {!(STANDING_MEMORY_BYTES as readonly number[]).includes(info.memory_extension_standing_bytes) && (
                  <option value={String(info.memory_extension_standing_bytes)} disabled>
                    {info.memory_extension_standing_bytes}
                  </option>
                )}
                {STANDING_MEMORY_BYTES.map((bytes) => (
                  <option key={bytes} value={String(bytes)}>
                    {t(`settings-assistantsettings.standing_memory_${bytes / 1024}kb`)}
                  </option>
                ))}
              </select>
            </Row>
          )}
          {typeof info.task_lessons === "boolean" && (
            <Row
              anchor="task-lessons"
              label={t("settings-assistantsettings.task_lessons")}
              hint={t("settings-assistantsettings.task_lessons_hint")}
              wrapHint
            >
              <Switch
                on={info.task_lessons}
                disabled={lessonsBusy || readOnly}
                onChange={(on) => void setTaskLessons(on)}
                label={t("settings-assistantsettings.task_lessons")}
              />
            </Row>
          )}
        </Group>
      )}

      <MemoryQualityControls
        manager={manager}
        owner={owner}
        readOnly={readOnly}
        onSettingsChanged={() => setQualityVersion((version) => version + 1)}
      />

      {!hideDirections && <DirectionNotes deps={directionNotes} onOpenPermissions={onOpenPermissions} />}

      {openEntry && (
        <MemoryDialog
          scopedApi={scopedApi}
          key={openEntry.file.name}
          entry={openEntry}
          onClose={() => setOpen(null)}
          onChanged={() => void loadMemory()}
        />
      )}
    </>
  );
}

/** "About me": persisted via aboutMeSaves on Save or when leaving with edits. */
function AboutMeEditor({
  notesSaves,
  info,
  onSaved,
}: {
  notesSaves: ReturnType<typeof aboutMeSaves>;
  info: MemoryProfileState;
  onSaved: (notes: string) => void;
}) {
  const original = info.notes ?? info.notes_effective ?? "";
  const [text, setText] = useState(() => notesSaves.pending?.value ?? notesSaves.saved ?? original);
  const [base, setBase] = useState(() => notesSaves.saved ?? original);
  const [busy, setBusy] = useState(false);
  const changed = text !== base;
  const latest = useRef({ text, changed });
  latest.current = { text, changed };
  const editor = useRef({ generation: 0, mounted: false });
  const onSavedRef = useRef(onSaved);
  onSavedRef.current = onSaved;

  const acknowledge = useCallback(
    async (value: string, promise: Promise<boolean>, quiet: boolean, notify = true) => {
      const generation = editor.current.generation;
      if (editor.current.mounted) setBusy(true);
      const current = () => notesSaves.current(generation) && (quiet || editor.current.mounted);
      try {
        if (!(await promise) || !current()) return;
        if (editor.current.mounted) {
          setBase(value);
          onSavedRef.current(value);
          void refreshAssistant().catch(() => {});
        }
        if (notify) {
          toast(t(quiet ? "settings-assistantsettings.about_saved" : "settings-assistantsettings.saved_new_chats"), "ok");
        }
      } catch (e) {
        if (current() && (notify || latest.current.text === value)) {
          toast(t("settings-assistantsettings.about_save_failed", { error: errorText(e) }), "error");
        }
      } finally {
        if (current() && editor.current.mounted) setBusy(false);
      }
    },
    [notesSaves],
  );

  const save = useCallback(
    (value = text, quiet = false) => acknowledge(value, notesSaves.save(value), quiet),
    [acknowledge, notesSaves, text],
  );

  useEffect(() => {
    editor.current = { generation: notesSaves.attach(), mounted: true };
    const pending = notesSaves.pending;
    if (pending) {
      void acknowledge(pending.value, pending.promise, true, false);
    } else if (notesSaves.saved !== undefined) {
      setBase(notesSaves.saved);
      onSavedRef.current(notesSaves.saved);
    }
    return () => {
      editor.current.mounted = false;
      const { text: value, changed: dirty } = latest.current;
      if (dirty || (notesSaves.pending && notesSaves.pending.value !== value)) {
        void acknowledge(value, notesSaves.save(value), true);
      }
      notesSaves.detach();
    };
  }, [acknowledge, notesSaves]);

  return (
    <div className="px-4 py-3">
      <textarea
        className={cx(textareaClass, "min-h-32")}
        rows={5}
        value={text}
        aria-label={t("settings-assistantsettings.about_me")}
        placeholder={t("settings-assistantsettings.about_placeholder")}
        onChange={(e) => setText(e.target.value)}
      />
      <div className="mt-2.5 flex flex-wrap items-center gap-2.5">
        <p className="min-w-0 flex-1 text-submeta leading-snug text-ink-3">
          {t("settings-assistantsettings.about_note")}
          {info.notes === undefined && original ? ` ${t("settings-assistantsettings.about_note_hub")}` : ""}
        </p>
        <div className="flex shrink-0 items-center gap-2">
          {changed && (
            <Button tone="quiet" disabled={busy} onClick={() => setText(base)}>
              {t("settings-assistantsettings.revert")}
            </Button>
          )}
          <Button tone="primary" busy={busy} disabled={!changed} onClick={() => void save()}>
            {t("common.save")}
          </Button>
        </div>
      </div>
    </div>
  );
}
