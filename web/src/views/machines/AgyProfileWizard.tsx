import { useEffect, useId, useRef, useState, type FormEvent } from "react";
import { t } from "../../i18n";
import { addAgyProfile, isValidAgyProfileID, isValidAgyProfileName, loadAgyProfiles, type AgyProfilesResponse, type AgyProfileView } from "../../lib/agy-profiles";
import { errorText } from "../../lib/api";
import { Button, copyText, Dialog, Switch } from "../../ui/atoms";

export function AgyProfileWizard({ mid, machineName = mid, initialProfile, onChange, onClose }: {
  machineName?: string;
  mid: string;
  initialProfile?: AgyProfileView;
  onChange: (profiles: AgyProfilesResponse) => void;
  onClose: () => void;
}) {
  const inputId = useId();
  const [id, setID] = useState("");
  const [name, setName] = useState("");
  const [profile, setProfile] = useState(initialProfile);
  const [busy, setBusy] = useState(false);
  const [headless, setHeadless] = useState(false);
  const [failure, setFailure] = useState("");
  const activeMid = useRef(mid);
  const request = useRef(0);
  const valid = isValidAgyProfileID(id) && isValidAgyProfileName(name.trim());
  const verified = profile?.signed_in === true;
  const command = headless ? profile?.headless_login_command : profile?.login_command;
  const pendingId = verified ? undefined : profile?.id;

  useEffect(() => {
    activeMid.current = mid;
    return () => {
      activeMid.current = "";
      request.current++;
    };
  }, [mid]);

  useEffect(() => {
    if (!pendingId) return;
    const controller = new AbortController();
    let timer: number;
    const check = async () => {
      try {
        const profiles = await loadAgyProfiles(mid, controller.signal);
        if (controller.signal.aborted) return;
        const signedIn = profiles.profiles?.find((entry) => entry.id === pendingId && entry.signed_in);
        if (signedIn) {
          onChange(profiles);
          setProfile(signedIn);
          return;
        }
      } catch {
        if (controller.signal.aborted) return;
      }
      timer = window.setTimeout(check, 3000);
    };
    timer = window.setTimeout(check, 3000);
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [mid, onChange, pendingId]);

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!valid || busy) return;
    const token = ++request.current;
    setBusy(true);
    setFailure("");
    try {
      const profiles = await addAgyProfile(mid, { id, display_name: name.trim() || undefined });
      if (token !== request.current || mid !== activeMid.current) return;
      const created = profiles.profiles?.find((entry) => entry.id === id);
      if (!created) throw new Error(t("agy-profile-login.missing_profile"));
      setProfile(created);
      onChange(profiles);
    } catch (error) {
      if (token !== request.current || mid !== activeMid.current) return;
      setFailure(errorText(error));
    } finally {
      if (token === request.current && mid === activeMid.current) setBusy(false);
    }
  }

  const title = verified ? t("agy-profile-login.verify") : profile ? t("agy-profile-login.sign_in") : t("agy-profile-login.identify", { machine: machineName });
  return (
    <Dialog open onClose={() => { if (!busy) onClose(); }} title={title}>
      {!profile && <p className="mb-3 text-meta text-ink-2">{t("agy-profile-login.isolation")}</p>}
      {verified ? (
        <div className="space-y-3">
          <p role="status" className="text-meta text-green">{t("agy-profile-login.ready", { launcher: profile?.launcher || `agy@${id}` })}</p>
          <div className="flex justify-end"><Button tone="primary" onClick={onClose}>{t("agy-profile-login.done")}</Button></div>
        </div>
      ) : profile ? (
        <div className="space-y-3">
          <p className="text-meta text-ink-2">{t("agy-profile-login.run_command")}</p>
          <Switch on={headless} onChange={setHeadless} label={t("agy-profile-login.headless")} />
          {command && (
            <div className="flex flex-wrap items-center gap-2">
              <code className="min-w-0 flex-1 break-all rounded-control bg-inset p-2 text-meta text-ink">{command}</code>
              <Button onClick={() => void copyText(command, { done: t("agy-profile-login.copied"), failed: t("agy-profiles.copy_failed") })}>
                {t("agy-profile-login.copy")}
              </Button>
            </div>
          )}
          <p role="status" className="text-meta text-ink-2">{t("agy-profiles.poll_waiting")}</p>
        </div>
      ) : (
        <form onSubmit={submit} className="space-y-3">
          <div>
            <label htmlFor={inputId} className="mb-1 block text-meta text-ink-2">{t("agy-profiles.add_id_label")}</label>
            <input id={inputId} data-add-id value={id} onChange={(event) => setID(event.target.value)} required autoFocus
              disabled={busy} spellCheck={false}
              className="w-full rounded-control bg-inset px-3 py-2 text-sm outline-none focus-visible:ring-2 focus-visible:ring-accent" />
            <p className="mt-1 text-xs text-ink-3">{t("agy-profiles.add_id_hint")}</p>
            {id && <output htmlFor={inputId} className="mt-1 block break-all font-mono text-xs text-ink-2">{`agy@${id}`}</output>}
          </div>
          <label className="block text-meta text-ink-2">
            {t("agy-profiles.add_name_label")}
            <input data-add-name value={name} onChange={(event) => setName(event.target.value)} disabled={busy}
              className="mt-1 w-full rounded-control bg-inset px-3 py-2 text-sm outline-none focus-visible:ring-2 focus-visible:ring-accent" />
          </label>
          {failure && <p role="alert" className="text-meta text-red">{failure}</p>}
          <div className="flex justify-end gap-2">
            <Button type="button" onClick={onClose} disabled={busy}>{t("agy-profiles.cancel")}</Button>
            <Button type="submit" tone="primary" busy={busy} disabled={!valid}>{t("agy-profile-login.next")}</Button>
          </div>
        </form>
      )}
    </Dialog>
  );
}
