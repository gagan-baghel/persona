import type { ConnectorPrompt } from "../../lib/connectors";
import { safeLink } from "../../lib/extension-auth";
import { t } from "../../i18n";
import { Button, copyText, IconButton, Spinner } from "../../ui/atoms";
import { QRCode } from "./LoginSteps";

/** Browser authorization with a fixed redirect URI the owner can register at the provider. */
export function OAuthStep({ prompt }: { prompt: ConnectorPrompt }) {
 const url = safeLink(prompt.url);
 return <div className="flex flex-col gap-3 px-4 py-3">
  {prompt.qr?.rows.length ? <QRCode rows={prompt.qr.rows} /> : null}
  {prompt.link && <div className="flex items-center gap-2">
   <div className="min-w-0 flex-1"><p className="text-meta text-ink-2">{t("settings-loginsteps.redirect_uri")}</p><p className="break-all font-mono text-meta select-all">{prompt.link}</p></div>
   <IconButton icon="copy" label={t("settings-loginsteps.copy_link")} onClick={() => void copyText(prompt.link!, {done: t("settings-loginsteps.link_copied"), failed: t("settings-loginsteps.copy_failed")})} />
  </div>}
  {url && <Button tone="accent" icon="external" onClick={() => window.open(url,"_blank","noopener,noreferrer")}>{t("settings-loginsteps.open_authorization")}</Button>}
  <p role="status" className="flex items-center gap-2 text-meta text-ink-3"><Spinner size={11}/>{t("settings-loginsteps.waiting_authorization")}</p>
 </div>;
}
