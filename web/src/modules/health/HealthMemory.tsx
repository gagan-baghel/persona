import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { t } from "../../i18n";
import { api, enc, errorText } from "../../lib/api";
import { memoryEntries, type MemoryEntry, type MemoryFile } from "../../lib/memory";
import { onHubEvent } from "../../lib/store";
import { Button, Dialog, Loading, toast } from "../../ui/atoms";
import { SectionTitle } from "../../views/assistant/parts";

/** The health space's own memory: what it remembers about you, apart from Persona's (view and delete). */
export function HealthMemory() {
  const [files, setFiles] = useState<MemoryFile[] | null>(null);
  const [error, setError] = useState("");
  const [open, setOpen] = useState<MemoryEntry | null>(null);
  const [busy, setBusy] = useState(false);
  const seq = useRef(0);
  const load = useCallback(async () => {
    const n = ++seq.current;
    try {
      const r = await api<{ files: MemoryFile[] }>(`/assistant/memory?space=health`);
      if (n !== seq.current) return;
      setFiles(r.files ?? []);
      setError("");
    } catch (e) {
      if (n !== seq.current) return;
      setError(errorText(e));
    }
  }, []);
  useEffect(() => {
    void load();
    const stop = onHubEvent("hello", () => void load());
    return () => {
      seq.current++;
      stop();
    };
  }, [load]);
  const entries = useMemo(() => memoryEntries(files ?? []), [files]);

  const remove = async (e: MemoryEntry) => {
    setBusy(true);
    try {
      await api(`/assistant/memory/${enc(e.file.name)}?space=health`, { method: "DELETE" });
      toast(t("health.memory_deleted", { title: e.title }), "ok");
      setOpen(null);
      await load();
    } catch (err) {
      toast(errorText(err), "error");
    } finally {
      setBusy(false);
    }
  };

  return (
    <section className="mt-7">
      <SectionTitle right={entries.length > 0 ? <span className="text-meta text-ink-3 tabular-nums">{t("health.memory_count", { count: entries.length })}</span> : undefined}>{t("health.memory")}</SectionTitle>
      <div className="overflow-hidden rounded-card bg-surface shadow-card">
        {files === null && !error ? (
          <div className="flex justify-center py-6"><Loading /></div>
        ) : entries.length === 0 ? (
          <p className="px-4 py-4 text-xs leading-relaxed text-ink-3">{error ? t("health.memory_load_failed", { error }) : t("health.memory_empty")}</p>
        ) : (
          <div className="divide-y divide-line">
            {entries.map((e) => (
              <button key={e.file.name} type="button" onClick={() => setOpen(e)} className="flex w-full min-w-0 flex-col items-start px-4 py-2.5 text-left transition-colors hover:bg-hover">
                <span className="w-full truncate text-sm font-medium text-ink">{e.title}</span>
                {e.detail && <span className="w-full truncate text-xs text-ink-3">{e.detail}</span>}
              </button>
            ))}
          </div>
        )}
      </div>
      <Dialog
        open={open !== null}
        onClose={() => setOpen(null)}
        title={open?.title}
        footer={open && (
          <>
            <Button tone="quiet" onClick={() => setOpen(null)}>{t("health.close")}</Button>
            <Button tone="danger" icon="trash" busy={busy} onClick={() => void remove(open)}>{t("health.memory_delete")}</Button>
          </>
        )}
      >
        <p className="whitespace-pre-wrap text-meta leading-relaxed text-ink-2">{open?.body}</p>
      </Dialog>
    </section>
  );
}
