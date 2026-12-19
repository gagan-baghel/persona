import { useId, useState } from "react";
import { formatDate, t } from "../i18n";
import { Button, Pill, Switch, writeClipboard } from "../ui/atoms";
import { Icon } from "../ui/icons";
import "../ui/share-tokens.css";
import { Field, inputClass } from "../views/assistant/parts";
import { buildSignedInviteURL, type ReviewInviteSummary, type ReviewSnapshotSummary } from "./review-client";
import { ShareChoice } from "./ShareChoice";
import "./review-share.css";

// Named reviewer invites for one review snapshot (#25936; one component since #29513): the snapshot's link to build full
// invite links from, a short form for a new invite, and each invite as a row with its link, Copy and Stop.

const label = (key: string, params?: Record<string, string | number>) => t(`review-sharing.${key}`, params);

/** Expiry choices in hours; 0 never expires. Publishing and inviting offer the same set. */
export const REVIEW_EXPIRY_HOURS = [24, 72, 168, 720, 0] as const;
export const reviewExpiryLabel = (hours: number) =>
  label(hours === 24 ? "expiry_24h" : hours === 72 ? "expiry_3d" : hours === 168 ? "expiry_7d" : hours === 720 ? "expiry_30d" : "expiry_never");

export function reviewTime(iso: string | null | undefined): string {
  if (!iso) return label("expiry_never");
  return formatDate(iso, { dateStyle: "medium", timeStyle: "short" }) || iso;
}

export function absoluteReviewURL(raw: string): string {
  if (/^https?:\/\//i.test(raw)) return raw;
  if (typeof window !== "undefined" && raw.startsWith("/")) return `${window.location.origin}${raw}`;
  return raw;
}

export interface NewReviewInvite {
  reviewer_label: string;
  bypass_passcode: boolean;
  expires_in_hours: number | null;
}

export function ReviewInvites({
  status,
  invites,
  knownBaseURL,
  pastedBaseURL,
  onPasteBaseURL,
  disabled = false,
  onCreate,
  onRevoke,
}: {
  status: ReviewSnapshotSummary["status"];
  invites: readonly ReviewInviteSummary[];
  /** The snapshot's link when this page made it (shown once, kept for this visit): invites build on it. */
  knownBaseURL?: string;
  pastedBaseURL: string;
  onPasteBaseURL: (value: string) => void;
  disabled?: boolean;
  /** Resolves true once the invite is made (the form then empties). */
  onCreate: (input: NewReviewInvite) => Promise<boolean>;
  onRevoke: (inviteId: string) => Promise<void>;
}) {
  const [name, setName] = useState("");
  const [bypass, setBypass] = useState(false);
  const [expiryHours, setExpiryHours] = useState<number>(168);
  const [busy, setBusy] = useState(false);
  const [copied, setCopied] = useState<{ id: string; ok: boolean } | null>(null);
  const bypassID = useId();
  const live = status !== "revoked" && status !== "expired";
  const rawBase = knownBaseURL || pastedBaseURL.trim();
  const baseURL = rawBase ? absoluteReviewURL(rawBase) : "";

  const create = async () => {
    const trimmed = name.trim();
    if (!trimmed || busy || disabled) return;
    setBusy(true);
    try {
      if (await onCreate({ reviewer_label: trimmed, bypass_passcode: bypass, expires_in_hours: expiryHours || null })) {
        setName("");
        setBypass(false);
      }
    } finally {
      setBusy(false);
    }
  };
  const revoke = async (id: string) => {
    setBusy(true);
    try {
      await onRevoke(id);
    } finally {
      setBusy(false);
    }
  };
  const copy = async (id: string, value: string) => setCopied({ id, ok: await writeClipboard(value) });

  return (
    <section className="share-stack" data-review-invites-section>
      <p className="share-label">{label("invites_help")}</p>

      {knownBaseURL ? (
        <div className="share-link-bar">
          <span className="share-link share-link-box" title={knownBaseURL}>
            <Icon name="link" size={14} className="share-link-icon" />
            <span className="share-link-text" data-review-known-base-url>{knownBaseURL}</span>
          </span>
        </div>
      ) : (
        <Field label={label("invite_base_url_label")}>
          <input
            className={inputClass}
            value={pastedBaseURL}
            disabled={disabled}
            placeholder={label("invite_base_url_placeholder")}
            onChange={(e) => onPasteBaseURL(e.target.value)}
          />
        </Field>
      )}

      {live && (
        <div className="share-box share-stack" data-review-invite-form>
          <Field label={label("invite_reviewer_label")}>
            <input
              className={inputClass}
              value={name}
              maxLength={40}
              disabled={disabled || busy}
              placeholder={label("invite_reviewer_placeholder")}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          <div className="share-stack share-setting">
            <strong>{label("invite_expiry_label")}</strong>
            <ShareChoice label={label("invite_expiry_label")} value={String(expiryHours)} disabled={disabled || busy}
              options={REVIEW_EXPIRY_HOURS.map((h) => ({ v: String(h), label: reviewExpiryLabel(h) }))}
              onChange={(v) => setExpiryHours(Number(v))} />
          </div>
          <div className="share-toggle review-share-toggle">
            <div id={bypassID}>
              <strong>{label("invite_bypass_passcode")}</strong>
              <p className="share-label">{label("invite_bypass_help")}</p>
            </div>
            <Switch label={label("invite_bypass_passcode")} describedBy={bypassID} on={bypass} disabled={disabled || busy} onChange={setBypass} />
          </div>
          <div className="flex">
            <Button tone="primary" busy={busy} onClick={() => void create()} disabled={disabled || name.trim().length === 0}>
              {label("invite_create")}
            </Button>
          </div>
        </div>
      )}

      {invites.length === 0 ? (
        <p className="share-label">{label("invites_empty")}</p>
      ) : (
        invites.map((inv) => {
          const queryParam = `?inv=${encodeURIComponent(inv.signed_token)}`;
          const fullURL = baseURL ? buildSignedInviteURL(baseURL, inv.signed_token) : "";
          const shown = fullURL || queryParam;
          return (
            <div key={inv.id} className="share-link-card" data-review-invite-id={inv.id}>
              <div className="share-link-row">
                <div className="review-share-row-head">
                  <strong className="review-share-row-title">{inv.reviewer_label}</strong>
                  <Pill tone={inv.status === "active" ? "green" : inv.status === "revoked" ? "red" : undefined}>{label(`status_${inv.status}`)}</Pill>
                  {inv.bypass_passcode && <Pill tone="outline">{label("invite_bypass_badge")}</Pill>}
                </div>
                <div className="share-link-bar">
                  <span className="share-link share-link-box" title={shown}>
                    <Icon name="link" size={14} className="share-link-icon" />
                    <span className="share-link-text" data-review-invite-url>{shown}</span>
                  </span>
                </div>
                <div className="share-link-meta">
                  <span className="share-label">
                    {inv.expires_at ? label("expires_on", { date: reviewTime(inv.expires_at) }) : label("expiry_never")}
                    {inv.last_used_at ? ` · ${label("invite_last_used", { time: reviewTime(inv.last_used_at) })}` : ""}
                  </span>
                  <div className="share-link-actions">
                    {fullURL && (
                      <Button size="sm" icon="copy" onClick={() => void copy(inv.id, fullURL)} disabled={disabled}>
                        {label("invite_copy_url")}
                      </Button>
                    )}
                    <Button size="sm" tone="quiet" onClick={() => void copy(inv.id, queryParam)} disabled={disabled}>
                      {label("invite_copy_param")}
                    </Button>
                    {inv.status === "active" && (
                      <Button size="sm" tone="quiet" className="share-stop" onClick={() => void revoke(inv.id)} disabled={disabled || busy}>
                        {label("invite_revoke")}
                      </Button>
                    )}
                  </div>
                </div>
                {copied?.id === inv.id && (
                  <p role="status" className={copied.ok ? "share-label" : "share-error share-label"}>
                    {label(copied.ok ? "copied" : "copy_failed")}
                  </p>
                )}
              </div>
            </div>
          );
        })
      )}
    </section>
  );
}
