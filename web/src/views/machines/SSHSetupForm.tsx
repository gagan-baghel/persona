import { useEffect, useId, useRef, useState } from "react";
import { t } from "../../i18n";
import { Button, toast } from "../../ui/atoms";
import { Field, inputClass } from "../assistant/parts";
import type { SSHSetupActions } from "./SSHSetup";

export function SSHSetupForm({ test, add, errorText, onAdded, ownerName }: SSHSetupActions) {
  const [host, setHost] = useState("");
  const [name, setName] = useState("");
  const [id, setID] = useState("");
  const [busy, setBusy] = useState<"test" | "add" | null>(null);
  const [tested, setTested] = useState(false);
  const [error, setError] = useState("");
  const active = useRef<AbortController | null>(null);
  const title = useId();
  const hint = useId();
  useEffect(() => () => active.current?.abort(), []);

  const submit = async (action: "test" | "add") => {
    if (!host || active.current) return;
    const request = new AbortController();
    active.current = request;
    setBusy(action);
    setError("");
    setTested(false);
    try {
      if (action === "test") await test(host, request.signal);
      else await add({ ssh_host: host, name: name.trim() || undefined, id: id.trim() || undefined }, request.signal);
      if (request.signal.aborted) return;
      if (action === "test") setTested(true);
      else {
        toast(t("machines-ssh.added"), "ok");
        onAdded();
      }
    } catch (e) {
      if (!request.signal.aborted) setError(errorText(e));
    } finally {
      active.current = null;
      if (!request.signal.aborted) setBusy(null);
    }
  };

  return (
    <form className="flex max-w-lg flex-col gap-3 pb-3" aria-labelledby={title} onSubmit={(e) => {
      e.preventDefault();
      void submit("add");
    }}>
      <div>
        <h2 id={title} className="text-label font-semibold text-ink">{t("machines-ssh.title")}</h2>
        <p id={hint} className="mt-1 text-meta leading-relaxed text-ink-2">{t("machines-ssh.hint")}</p>
        {ownerName && <p className="mt-1 text-meta leading-relaxed text-ink-2">{t("machines-ssh.owner", { name: ownerName })}</p>}
      </div>
      <Field label={t("machines-ssh.host")}>
        <input className={inputClass + " min-h-11"} value={host} maxLength={253} spellCheck={false} autoCapitalize="none" autoComplete="off"
          disabled={!!busy} aria-describedby={hint} placeholder="linux-dev" onChange={(e) => {
            setHost(e.target.value);
            setTested(false);
            setError("");
          }} />
      </Field>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={t("machines-ssh.name")}><input className={inputClass + " min-h-11"} value={name} maxLength={40} disabled={!!busy} onChange={(e) => setName(e.target.value)} /></Field>
        <Field label={t("machines-ssh.id")}><input className={inputClass + " min-h-11"} value={id} maxLength={63} spellCheck={false} autoCapitalize="none" autoComplete="off" disabled={!!busy} onChange={(e) => setID(e.target.value)} /></Field>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <Button type="button" tone="secondary" className="min-h-11" busy={busy === "test"} disabled={!host || !!busy} onClick={() => void submit("test")}>
          {t(busy === "test" ? "machines-ssh.testing" : "machines-ssh.test")}
        </Button>
        <Button type="submit" tone="primary" className="min-h-11" busy={busy === "add"} disabled={!host || !!busy}>
          {t(busy === "add" ? "machines-ssh.adding" : "machines-ssh.add")}
        </Button>
      </div>
      {tested && <p role="status" className="text-meta text-green">{t("machines-ssh.tested")}</p>}
      {error && <p role="alert" className="rounded-control bg-red-tint px-3 py-2 text-meta leading-relaxed text-red">{error}</p>}
    </form>
  );
}
