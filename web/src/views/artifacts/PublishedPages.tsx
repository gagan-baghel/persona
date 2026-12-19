import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { formatDate, t } from "../../i18n";
import { errorText } from "../../lib/api";
import {
  createArtifactDraftJSON,
  createArtifactDraftUpload,
  declineArtifactDraft,
  downloadArtifactStateExport,
  EXPIRY_CHOICES,
  formatArtifactBytes,
  getArtifactDraft,
  getArtifactLink,
  getArtifactsConfig,
  isArtifactErrorCode,
  listArtifactDrafts,
  listArtifacts,
  listArtifactVersions,
  mintArtifactPreviewToken,
  NETWORK_CHOICES,
  normalizeDraftExpiryChoice,
  normalizeExpiryDays,
  openArtifactAsOwner,
  permanentDeleteArtifact,
  publishArtifactDraft,
  republishArtifact,
  restoreArtifactVersion,
  revokeAllArtifactOwnerSessions,
  revokeArtifact,
  updateArtifact,
  type ArtifactConfigResponse,
  type ArtifactDraftDTO,
  type ArtifactDTO,
  type ArtifactExpiryChoice,
  type ArtifactExpiryDays,
  type ArtifactNetworkLevel,
  type ArtifactVersionDTO,
} from "../../lib/artifacts";
import { shortTime } from "../../lib/format";
import { Button, copyText, cx, Dialog, IconButton, Loading, toast } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { SearchField } from "../../ui/SearchField";
import { onSegmentKey } from "../../ui/Segmented";
import { ArtifactPreviewFrame } from "./ArtifactPreviewFrame";
import { ArtifactStateDialog } from "./ArtifactStateDialog";
import { ArtifactOriginLine, DraftWarningsBox, expiryChoiceLabel, ExpirySelectionNote, networkHint, networkLabel, NetworkBadge, versionKindLabel } from "./artifact-labels";

type StatusFilter = "all" | "active" | "expired" | "revoked";

function effectiveStatus(art: ArtifactDTO): "active" | "expired" | "revoked" {
  if (art.status === "revoked") return "revoked";
  if (art.expired) return "expired";
  return "active";
}

function searchNorm(s: string): string {
  return s.normalize("NFKC").toLocaleLowerCase();
}

export function PublishedPages({
  onToggleSidebar,
  initialDraftId,
}: {
  onToggleSidebar?: () => void;
  initialDraftId?: string;
}) {
  const [config, setConfig] = useState<ArtifactConfigResponse | null>(null);
  const [artifacts, setArtifacts] = useState<ArtifactDTO[]>([]);
  const [drafts, setDrafts] = useState<ArtifactDraftDTO[]>([]);
  const [globallyPaused, setGloballyPaused] = useState(false);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState("");
  // This device is signed in but still needs an owner's approval (a hub with more than one owner); the hub says so
  // with owner_enrollment_required, and the page explains what to do instead of showing an error.
  const [needsApproval, setNeedsApproval] = useState(false);
  const [query, setQuery] = useState("");
  const [statusFilter, setStatusFilter] = useState<StatusFilter>("all");

  // Preview modal state
  const [previewModal, setPreviewModal] = useState<{ title: string; url: string; allowDownloads: boolean } | null>(null);
  // Upload & publish modal (new page, or new version targeting an existing published page)
  const [uploadOpen, setUploadOpen] = useState(false);
  const [updatingArtifact, setUpdatingArtifact] = useState<ArtifactDTO | null>(null);
  // Pending draft review modal
  const [reviewDraft, setReviewDraft] = useState<{ draft: ArtifactDraftDTO; previewUrl: string } | null>(null);
  // Permanent delete confirmation modal (revoked pages only)
  const [deletingArtifactId, setDeletingArtifactId] = useState<string | null>(null);
  const [deleteBusy, setDeleteBusy] = useState(false);
  const [deleteExportBusy, setDeleteExportBusy] = useState(false);
  const [deleteExportDone, setDeleteExportDone] = useState(false);
  const [deleteError, setDeleteError] = useState("");
  // Page data inspection dialog (online, expired, and revoked pages)
  const [stateArtifactId, setStateArtifactId] = useState<string | null>(null);
  // Sign out of all published pages confirmation modal
  const [revokeAllOpen, setRevokeAllOpen] = useState(false);
  const [revokeAllBusy, setRevokeAllBusy] = useState(false);
  const [revokeAllError, setRevokeAllError] = useState("");

  const deletingArtifact = useMemo(
    () => (deletingArtifactId ? artifacts.find((a) => a.artifact_id === deletingArtifactId) ?? null : null),
    [artifacts, deletingArtifactId],
  );
  const stateArtifact = useMemo(
    () => (stateArtifactId ? artifacts.find((a) => a.artifact_id === stateArtifactId) ?? null : null),
    [artifacts, stateArtifactId],
  );

  const loadAll = useCallback(async (isRefresh = false) => {
    if (isRefresh) setRefreshing(true);
    else setLoading(true);
    setError("");
    try {
      const cfg = await getArtifactsConfig();
      setNeedsApproval(false);
      setConfig(cfg);
      setGloballyPaused(cfg.globally_paused);
      if (!cfg.enabled) {
        setArtifacts([]);
        setDrafts([]);
        return;
      }
      const [listRes, draftsRes] = await Promise.all([listArtifacts(), listArtifactDrafts()]);
      setArtifacts(listRes.artifacts ?? []);
      setGloballyPaused(listRes.globally_paused || cfg.globally_paused);
      setDrafts((draftsRes.drafts ?? []).filter((d) => d.status === "pending"));
    } catch (e) {
      const approval = isArtifactErrorCode(e, "owner_enrollment_required");
      setNeedsApproval(approval);
      if (!approval) setError(errorText(e));
    } finally {
      setLoading(false);
      setRefreshing(false);
    }
  }, []);

  useEffect(() => {
    void loadAll(false);
  }, [loadAll]);

  // Auto-open a specific pending draft when navigated from HtmlPreview (/published?draft=<id>).
  const openedDraftRef = useRef<string>("");
  useEffect(() => {
    if (!initialDraftId || !config?.enabled || openedDraftRef.current === initialDraftId) return;
    openedDraftRef.current = initialDraftId;
    void getArtifactDraft(initialDraftId)
      .then((res) => {
        if (res.draft.status === "pending") {
          setReviewDraft({ draft: res.draft, previewUrl: res.preview_url });
        }
      })
      .catch((e) => {
        toast(errorText(e), "error");
      });
  }, [initialDraftId, config?.enabled]);

  const replaceArtifact = useCallback((updated: ArtifactDTO) => {
    setArtifacts((prev) => {
      const exists = prev.some((a) => a.artifact_id === updated.artifact_id);
      return exists
        ? prev.map((a) => (a.artifact_id === updated.artifact_id ? updated : a))
        : [updated, ...prev];
    });
  }, []);

  const updateArtifactStateSummary = useCallback((artifactId: string, stateBytes: number, stateKeyCount: number, locked: boolean) => {
    setArtifacts((prev) =>
      prev.map((a) =>
        a.artifact_id === artifactId
          ? { ...a, state_bytes: stateBytes, state_key_count: stateKeyCount, owner_state_locked: locked }
          : a,
      ),
    );
  }, []);

  const filtered = useMemo(() => {
    const terms = searchNorm(query.trim()).split(/\s+/).filter(Boolean);
    return artifacts.filter((a) => {
      const st = effectiveStatus(a);
      if (statusFilter !== "all" && st !== statusFilter) return false;
      if (!terms.length) return true;
      const hay = searchNorm(`${a.title}\n${a.summary ?? ""}\n${a.source_session_title ?? ""}\n${a.source_machine_name ?? ""}\n${a.source_todo_title ?? ""}\n${a.artifact_id}`);
      return terms.every((term) => hay.includes(term));
    });
  }, [artifacts, query, statusFilter]);

  const counts = useMemo(() => {
    let active = 0;
    let expired = 0;
    let revoked = 0;
    for (const a of artifacts) {
      const st = effectiveStatus(a);
      if (st === "active") active++;
      else if (st === "expired") expired++;
      else revoked++;
    }
    return { all: artifacts.length, active, expired, revoked };
  }, [artifacts]);

  const openPreview = async (art: ArtifactDTO) => {
    try {
      const res = await mintArtifactPreviewToken(art.artifact_id);
      setPreviewModal({ title: art.title, url: res.preview_url, allowDownloads: art.allow_downloads });
    } catch (e) {
      toast(errorText(e), "error");
    }
  };

  const openDraftReview = async (draftId: string) => {
    try {
      const res = await getArtifactDraft(draftId);
      setReviewDraft({ draft: res.draft, previewUrl: res.preview_url });
    } catch (e) {
      toast(errorText(e), "error");
    }
  };

  const declinePendingDraft = async (draft: ArtifactDraftDTO) => {
    try {
      await declineArtifactDraft(draft.draft_id, draft.revision);
      setDrafts((prev) => prev.filter((d) => d.draft_id !== draft.draft_id));
      toast(t("artifacts.draft_declined"), "info");
    } catch (e) {
      toast(errorText(e), "error");
    }
  };

  const handleConfirmPermanentDelete = async () => {
    if (!deletingArtifact || deleteBusy) return;
    setDeleteBusy(true);
    setDeleteError("");
    try {
      await permanentDeleteArtifact(deletingArtifact.artifact_id, deletingArtifact.revision);
      const deletedId = deletingArtifact.artifact_id;
      setArtifacts((prev) => prev.filter((a) => a.artifact_id !== deletedId));
      setDrafts((prev) => prev.filter((d) => d.target_artifact_id !== deletedId));
      setDeletingArtifactId(null);
      setDeleteExportDone(false);
      toast(t("artifacts.permanent_deleted_toast"), "ok");
    } catch (e) {
      setDeleteError(errorText(e));
      if (isArtifactErrorCode(e, "revision_conflict") || isArtifactErrorCode(e, "not_revoked") || isArtifactErrorCode(e, "not_found")) {
        void loadAll(true);
      }
    } finally {
      setDeleteBusy(false);
    }
  };

  const handleExportBeforeDelete = async () => {
    if (!deletingArtifact || deleteExportBusy) return;
    setDeleteExportBusy(true);
    setDeleteError("");
    try {
      await downloadArtifactStateExport(deletingArtifact.artifact_id, "all");
      setDeleteExportDone(true);
      toast(t("artifacts.state_exported_toast"), "ok");
    } catch (e) {
      setDeleteError(errorText(e));
    } finally {
      setDeleteExportBusy(false);
    }
  };

  const handleConfirmRevokeAllSessions = async () => {
    if (revokeAllBusy) return;
    setRevokeAllBusy(true);
    setRevokeAllError("");
    try {
      await revokeAllArtifactOwnerSessions();
      setRevokeAllOpen(false);
      toast(t("artifacts.sign_out_all_pages_toast"), "ok");
    } catch (e) {
      setRevokeAllError(errorText(e));
    } finally {
      setRevokeAllBusy(false);
    }
  };

  return (
    <div className="flex h-full min-h-0 flex-col bg-page">
      <header className="flex h-14 shrink-0 items-center gap-2 border-b border-line bg-surface px-3 sm:px-4">
        {onToggleSidebar && <IconButton icon="sidebar" label={t("app.sidebar")} onClick={onToggleSidebar} className="lg:hidden" />}
        <div className="flex min-w-0 flex-1 items-center gap-2">
          <h1 className="truncate text-base font-semibold text-ink">{t("artifacts.page_title")}</h1>
          {config?.enabled && config.public_origin && (
            <span className="hidden truncate rounded-full bg-field px-2.5 py-0.5 font-mono text-submeta text-ink-2 md:inline-block">
              {config.public_origin}
            </span>
          )}
        </div>
        <div className="flex shrink-0 items-center gap-1.5">
          {config?.enabled && (
            <>
              <span className="hidden sm:inline-flex">
                <Button
                  tone="secondary"
                  icon="logout"
                  data-action="revoke-all-sessions"
                  onClick={() => {
                    setRevokeAllError("");
                    setRevokeAllOpen(true);
                  }}
                >
                  {t("artifacts.sign_out_all_pages_action")}
                </Button>
              </span>
              <Button tone="primary" icon="plus" data-action="open-upload" onClick={() => setUploadOpen(true)}>
                {t("artifacts.upload_action")}
              </Button>
            </>
          )}
          <IconButton icon="retry" label={t("artifacts.refresh")} disabled={loading || refreshing} onClick={() => void loadAll(true)} />
        </div>
      </header>

      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="mx-auto flex max-w-4xl flex-col gap-4 px-4 py-5 sm:px-6">
          {loading && !error && (
            <div className="flex justify-center py-12">
              <Loading />
            </div>
          )}

          {error && (
            <div role="alert" className="flex flex-wrap items-center justify-between gap-2 rounded-card border border-line bg-surface px-4 py-3">
              <p className="min-w-0 break-words text-sm text-ink-2">{error}</p>
              <Button icon="retry" onClick={() => void loadAll(true)} busy={refreshing}>
                {t("artifacts.retry")}
              </Button>
            </div>
          )}

          {!loading && needsApproval && (
            <div
              role="status"
              data-published-needs-approval=""
              className="flex flex-col items-center gap-2 rounded-card border border-line bg-surface px-6 py-12 text-center"
            >
              <Icon name="lock" size={30} className="text-ink-3" />
              <h2 className="text-base font-semibold text-ink">{t("artifacts.owner_enrollment_title")}</h2>
              <p className="max-w-md text-sm text-ink-2">{t("artifacts.owner_enrollment_detail")}</p>
              <Button icon="retry" className="mt-2" onClick={() => void loadAll(true)} busy={refreshing}>
                {t("artifacts.retry")}
              </Button>
            </div>
          )}

          {!loading && config && !config.enabled && (
            <div className="flex flex-col items-center gap-2 rounded-card border border-line bg-surface px-6 py-12 text-center">
              <Icon name="web" size={30} className="text-ink-3" />
              <h2 className="text-base font-semibold text-ink">{t("artifacts.disabled_title")}</h2>
              <p className="max-w-md text-sm text-ink-2">{t("artifacts.disabled_detail")}</p>
            </div>
          )}

          {!loading && config?.enabled && (
            <>
              <div className="flex flex-wrap items-center justify-between gap-2 sm:hidden">
                {config.public_origin ? (
                  <span className="min-w-0 truncate rounded-full bg-field px-2.5 py-0.5 font-mono text-submeta text-ink-2">
                    {config.public_origin}
                  </span>
                ) : (
                  <span />
                )}
                <Button
                  size="sm"
                  tone="secondary"
                  icon="logout"
                  data-action="revoke-all-sessions-mobile"
                  onClick={() => {
                    setRevokeAllError("");
                    setRevokeAllOpen(true);
                  }}
                >
                  {t("artifacts.sign_out_all_pages_action")}
                </Button>
              </div>

              {globallyPaused && (
                <div role="status" className="flex items-start gap-2.5 rounded-card border border-orange/40 bg-orange-tint/40 px-4 py-3 text-sm text-ink">
                  <Icon name="shieldAlert" size={18} className="mt-0.5 shrink-0 text-orange" />
                  <p className="min-w-0 leading-snug">{t("artifacts.paused_banner")}</p>
                </div>
              )}

              {drafts.length > 0 && (
                <section aria-label={t("artifacts.pending_drafts_heading")} className="flex flex-col gap-2">
                  <h2 className="text-xs font-semibold uppercase tracking-wide text-ink-3">
                    {t("artifacts.pending_drafts_heading")}
                  </h2>
                  <ul className="flex flex-col gap-2">
                    {drafts.map((d) => (
                      <li key={d.draft_id} className="flex flex-wrap items-center justify-between gap-3 rounded-card border border-line bg-surface px-4 py-3">
                        <div className="min-w-0 flex-1">
                          <div className="flex flex-wrap items-center gap-2">
                            <span className="truncate text-sm font-semibold text-ink">{d.title}</span>
                            <NetworkBadge level={d.network_level} />
                            <span className="text-xs text-ink-2">
                              {t("artifacts.files_and_size", { count: d.file_count, size: formatArtifactBytes(d.total_bytes) })}
                            </span>
                          </div>
                          {d.summary && <p className="mt-0.5 truncate text-xs text-ink-2">{d.summary}</p>}
                          <ArtifactOriginLine origin={d} variant="draft" className="mt-1" />
                        </div>
                        <div className="flex shrink-0 items-center gap-1.5">
                          <Button size="sm" tone="quiet" onClick={() => void declinePendingDraft(d)}>
                            {t("artifacts.decline_action")}
                          </Button>
                          <Button size="sm" tone="primary" onClick={() => void openDraftReview(d.draft_id)}>
                            {t("artifacts.review_draft")}
                          </Button>
                        </div>
                      </li>
                    ))}
                  </ul>
                </section>
              )}

              <div className="flex flex-wrap items-center gap-3">
                <div className="min-w-48 flex-1">
                  <SearchField size="md" value={query} onChange={setQuery} placeholder={t("artifacts.search_placeholder")} />
                </div>
                <div className="flex flex-wrap items-center gap-1" role="radiogroup" aria-label={t("artifacts.filter_label")}>
                  {(["all", "active", "expired", "revoked"] as const).map((st, i, all) => {
                    const active = statusFilter === st;
                    const label = st === "all"
                      ? t("artifacts.filter_all")
                      : st === "active"
                        ? t("artifacts.status_active")
                        : st === "expired"
                          ? t("artifacts.status_expired")
                          : t("artifacts.status_revoked");
                    return (
                      <button
                        key={st}
                        type="button"
                        role="radio"
                        aria-checked={active}
                        tabIndex={active ? 0 : -1}
                        data-filter-status={st}
                        onClick={() => setStatusFilter(st)}
                        onKeyDown={(e) => onSegmentKey(e, i, all.length, (j) => setStatusFilter(all[j]!))}
                        className={cx(
                          "rounded-control px-2.5 py-1.5 text-xs font-medium transition-colors",
                          active ? "bg-ink text-surface" : "bg-surface text-ink-2 shadow-hairline hover:bg-hover hover:text-ink",
                        )}
                      >
                        {label} ({counts[st]})
                      </button>
                    );
                  })}
                </div>
              </div>

              {!filtered.length ? (
                <div className="flex flex-col items-center gap-2 rounded-card border border-line bg-surface px-6 py-12 text-center">
                  <Icon name={query.trim() || statusFilter !== "all" ? "search" : "web"} size={28} className="text-ink-3" />
                  <h2 className="text-base font-semibold text-ink">
                    {query.trim() || statusFilter !== "all" ? t("artifacts.empty_filtered") : t("artifacts.empty_title")}
                  </h2>
                  {!query.trim() && statusFilter === "all" && (
                    <p className="max-w-sm text-sm text-ink-2">{t("artifacts.empty_detail")}</p>
                  )}
                </div>
              ) : (
                <ol aria-label={t("artifacts.page_title")} className="flex min-w-0 flex-col gap-3">
                  {filtered.map((art) => (
                    <ArtifactCard
                      key={art.artifact_id}
                      artifact={art}
                      onUpdated={replaceArtifact}
                      onPreview={() => void openPreview(art)}
                      onOpenState={() => setStateArtifactId(art.artifact_id)}
                      onUploadNewVersion={() => setUpdatingArtifact(art)}
                      onRequestPermanentDelete={() => {
                        setDeletingArtifactId(art.artifact_id);
                        setDeleteExportDone(false);
                        setDeleteError("");
                      }}
                    />
                  ))}
                </ol>
              )}
            </>
          )}
        </div>
      </div>

      {previewModal && (
        <Dialog
          open
          title={previewModal.title}
          width={860}
          onClose={() => setPreviewModal(null)}
          footer={
            <Button tone="secondary" onClick={() => setPreviewModal(null)}>
              {t("artifacts.close")}
            </Button>
          }
        >
          <ArtifactPreviewFrame
            previewUrl={previewModal.url}
            title={previewModal.title}
            allowDownloads={previewModal.allowDownloads}
            heightClass="h-[62vh]"
          />
        </Dialog>
      )}

      {(uploadOpen || updatingArtifact) && config && (
        <UploadDraftDialog
          key={updatingArtifact?.artifact_id ?? "new-page"}
          config={config}
          targetArtifact={updatingArtifact ?? undefined}
          onClose={() => {
            setUploadOpen(false);
            setUpdatingArtifact(null);
          }}
          onPublished={(art, draftId) => {
            replaceArtifact(art);
            if (draftId) setDrafts((prev) => prev.filter((d) => d.draft_id !== draftId));
          }}
          onDraftDiscarded={(draftId) => {
            setDrafts((prev) => prev.filter((d) => d.draft_id !== draftId));
          }}
        />
      )}

      {reviewDraft && (
        <ReviewDraftDialog
          initialDraft={reviewDraft.draft}
          initialPreviewUrl={reviewDraft.previewUrl}
          onClose={() => setReviewDraft(null)}
          onPublished={(art) => {
            replaceArtifact(art);
            setDrafts((prev) => prev.filter((d) => d.draft_id !== reviewDraft.draft.draft_id));
          }}
          onDeclined={(draftId) => {
            setDrafts((prev) => prev.filter((d) => d.draft_id !== draftId));
            setReviewDraft(null);
          }}
        />
      )}

      {stateArtifact && (
        <ArtifactStateDialog
          artifact={stateArtifact}
          onClose={() => setStateArtifactId(null)}
          onArtifactUpdated={replaceArtifact}
          onUsageChanged={updateArtifactStateSummary}
        />
      )}

      {revokeAllOpen && (
        <Dialog
          open
          title={t("artifacts.sign_out_all_pages_dialog_title")}
          width={440}
          onClose={() => !revokeAllBusy && setRevokeAllOpen(false)}
          footer={
            <>
              <Button tone="quiet" disabled={revokeAllBusy} onClick={() => setRevokeAllOpen(false)}>
                {t("common.cancel")}
              </Button>
              <Button
                tone="danger"
                data-action="confirm-revoke-all-sessions"
                busy={revokeAllBusy}
                disabled={revokeAllBusy}
                onClick={() => void handleConfirmRevokeAllSessions()}
              >
                {t("artifacts.sign_out_all_pages_confirm")}
              </Button>
            </>
          }
        >
          <div className="flex flex-col gap-3">
            <p className="text-meta leading-relaxed text-ink-2">
              {t("artifacts.sign_out_all_pages_dialog_body")}
            </p>
            {revokeAllError && (
              <p role="alert" className="text-xs text-red">
                {revokeAllError}
              </p>
            )}
          </div>
        </Dialog>
      )}

      {deletingArtifact && (
        <Dialog
          open
          title={t("artifacts.permanent_delete_dialog_title")}
          width={460}
          onClose={() => !deleteBusy && !deleteExportBusy && setDeletingArtifactId(null)}
          footer={
            <>
              <Button tone="quiet" disabled={deleteBusy || deleteExportBusy} onClick={() => setDeletingArtifactId(null)}>
                {t("common.cancel")}
              </Button>
              <Button
                tone="danger"
                data-action="confirm-permanent-delete"
                busy={deleteBusy}
                disabled={deleteBusy || deleteExportBusy}
                onClick={() => void handleConfirmPermanentDelete()}
              >
                {t("artifacts.permanent_delete_confirm")}
              </Button>
            </>
          }
        >
          <div className="flex flex-col gap-3">
            <p className="text-meta leading-relaxed text-ink-2">
              {t("artifacts.permanent_delete_dialog_body", { title: deletingArtifact.title })}
            </p>
            {((deletingArtifact.state_key_count ?? 0) > 0 || (deletingArtifact.state_bytes ?? 0) > 0) && (
              <div
                role="status"
                data-delete-data-warning=""
                className="flex flex-col gap-2.5 rounded-control border border-orange/40 bg-orange-tint/40 px-3.5 py-3"
              >
                <div className="flex items-start gap-2 text-xs text-ink">
                  <Icon name="warning" size={16} className="mt-0.5 shrink-0 text-orange" />
                  <p className="min-w-0 leading-relaxed">
                    {t("artifacts.permanent_delete_data_warning", {
                      count: deletingArtifact.state_key_count ?? 0,
                      size: formatArtifactBytes(deletingArtifact.state_bytes ?? 0),
                    })}
                  </p>
                </div>
                <div className="flex flex-wrap items-center gap-2">
                  <Button
                    size="sm"
                    tone="secondary"
                    icon="download"
                    data-action="export-before-delete"
                    busy={deleteExportBusy}
                    disabled={deleteBusy || deleteExportBusy}
                    onClick={() => void handleExportBeforeDelete()}
                  >
                    {t("artifacts.permanent_delete_export_first")}
                  </Button>
                  {deleteExportDone && (
                    <span className="inline-flex items-center gap-1 text-xs font-medium text-green">
                      <Icon name="check" size={13} />
                      {t("artifacts.permanent_delete_exported_note")}
                    </span>
                  )}
                </div>
              </div>
            )}
            {deleteError && (
              <p role="alert" className="text-xs text-red">
                {deleteError}
              </p>
            )}
          </div>
        </Dialog>
      )}
    </div>
  );
}

function ArtifactCard({
  artifact,
  onUpdated,
  onPreview,
  onOpenState,
  onUploadNewVersion,
  onRequestPermanentDelete,
}: {
  artifact: ArtifactDTO;
  onUpdated: (updated: ArtifactDTO) => void;
  onPreview: () => void;
  onOpenState: () => void;
  onUploadNewVersion: () => void;
  onRequestPermanentDelete: () => void;
}) {
  const status = effectiveStatus(artifact);
  const [busy, setBusy] = useState<string | null>(null);
  const [actionError, setActionError] = useState("");
  const [republishedUrl, setRepublishedUrl] = useState("");
  const [confirmingRevoke, setConfirmingRevoke] = useState(false);
  const [confirmRestoreVersion, setConfirmRestoreVersion] = useState<ArtifactVersionDTO | null>(null);
  const [versionsOpen, setVersionsOpen] = useState(false);
  const [versions, setVersions] = useState<ArtifactVersionDTO[] | null>(null);
  const [versionsLoading, setVersionsLoading] = useState(false);
  const prevVersionRef = useRef(artifact.current_version);

  const handleOpenPage = async () => {
    setBusy("open");
    setActionError("");
    try {
      await openArtifactAsOwner(artifact.artifact_id);
    } catch (e) {
      if (isArtifactErrorCode(e, "link_key_unavailable")) {
        setActionError(t("artifacts.link_key_unavailable"));
      } else {
        setActionError(errorText(e));
      }
    } finally {
      setBusy(null);
    }
  };

  const handleCopyLink = async () => {
    setBusy("copy");
    setActionError("");
    try {
      const res = await getArtifactLink(artifact.artifact_id);
      await copyText(res.url, { done: t("artifacts.link_copied") });
    } catch (e) {
      if (isArtifactErrorCode(e, "link_key_unavailable")) {
        setActionError(t("artifacts.link_key_unavailable"));
      } else {
        setActionError(errorText(e));
      }
    } finally {
      setBusy(null);
    }
  };

  const handleExtend = async (days: ArtifactExpiryDays) => {
    setBusy(`extend-${days}`);
    setActionError("");
    try {
      const res = await updateArtifact(artifact.artifact_id, {
        expected_revision: artifact.revision,
        expires_in_days: days,
      });
      onUpdated(res.artifact);
      toast(t("artifacts.expiry_updated"), "ok");
    } catch (e) {
      setActionError(errorText(e));
    } finally {
      setBusy(null);
    }
  };

  const handleDisableAutoUpdate = async () => {
    setBusy("auto-off");
    setActionError("");
    try {
      const res = await updateArtifact(artifact.artifact_id, {
        expected_revision: artifact.revision,
        auto_update_enabled: false,
      });
      onUpdated(res.artifact);
      toast(t("artifacts.auto_update_disabled_toast"), "ok");
    } catch (e) {
      setActionError(errorText(e));
    } finally {
      setBusy(null);
    }
  };

  const handleRevoke = async () => {
    setBusy("revoke");
    setActionError("");
    try {
      const res = await revokeArtifact(artifact.artifact_id, artifact.revision);
      onUpdated(res.artifact);
      setConfirmingRevoke(false);
      setConfirmRestoreVersion(null);
      setRepublishedUrl("");
      toast(t("artifacts.revoked_toast"), "ok");
    } catch (e) {
      setActionError(errorText(e));
    } finally {
      setBusy(null);
    }
  };

  const handleRepublish = async () => {
    setBusy("republish");
    setActionError("");
    try {
      const res = await republishArtifact(artifact.artifact_id, artifact.revision, 7);
      onUpdated(res.artifact);
      if (res.artifact.url) setRepublishedUrl(res.artifact.url);
      toast(t("artifacts.republished_toast"), "ok");
    } catch (e) {
      setActionError(errorText(e));
    } finally {
      setBusy(null);
    }
  };

  const loadVersions = useCallback(async () => {
    setVersionsLoading(true);
    setActionError("");
    try {
      const res = await listArtifactVersions(artifact.artifact_id);
      setVersions(res.versions ?? []);
    } catch (e) {
      setActionError(errorText(e));
    } finally {
      setVersionsLoading(false);
    }
  }, [artifact.artifact_id]);

  useEffect(() => {
    if (prevVersionRef.current === artifact.current_version) return;
    prevVersionRef.current = artifact.current_version;
    if (versionsOpen) {
      void loadVersions();
    } else {
      setVersions(null);
    }
  }, [artifact.current_version, versionsOpen, loadVersions]);

  const toggleVersions = () => {
    const next = !versionsOpen;
    setVersionsOpen(next);
    if (next && versions === null) void loadVersions();
  };

  const handleRestore = async (version: number) => {
    setBusy(`restore-${version}`);
    setActionError("");
    try {
      const res = await restoreArtifactVersion(artifact.artifact_id, version, artifact.revision);
      onUpdated(res.artifact);
      setConfirmRestoreVersion(null);
      toast(t("artifacts.restored_toast", { version }), "ok");
      void loadVersions();
    } catch (e) {
      setActionError(errorText(e));
    } finally {
      setBusy(null);
    }
  };

  const statusPillClass = status === "active"
    ? "bg-green-tint text-green"
    : status === "expired"
      ? "bg-orange-tint text-orange"
      : "bg-danger-wash text-red";
  const statusText = status === "active"
    ? t("artifacts.status_active")
    : status === "expired"
      ? t("artifacts.status_expired")
      : artifact.revoked_by_kind === "admin"
        ? t("artifacts.status_forced_offline")
        : artifact.revoked_by_kind === "assistant"
          ? t("artifacts.status_revoked_assistant")
          : t("artifacts.status_revoked");

  return (
    <li className="min-w-0 rounded-card border border-line bg-surface">
      <article className="flex min-w-0 flex-col gap-3 px-4 py-3.5">
        <header className="flex flex-wrap items-start justify-between gap-2">
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="truncate text-sm font-semibold text-ink" title={artifact.title}>
                {artifact.title}
              </h2>
              <span className={cx("inline-flex items-center rounded-full px-2 py-0.5 text-submeta font-medium", statusPillClass)}>
                {statusText}
              </span>
              <span className="rounded-full bg-field px-2 py-0.5 font-mono text-submeta text-ink-2">
                v{artifact.current_version}
              </span>
              <NetworkBadge level={artifact.network_level} />
              {artifact.allow_downloads && (
                <span className="rounded-full bg-field px-2 py-0.5 text-submeta font-medium text-ink-2">
                  {t("artifacts.downloads_on")}
                </span>
              )}
              {artifact.auto_update_enabled && status === "active" && (
                <span className="rounded-full bg-ai-tint px-2 py-0.5 text-submeta font-medium text-accent-ink">
                  {t("artifacts.auto_update_on_badge")}
                </span>
              )}
              {artifact.owner_state_locked && (
                <span className="inline-flex items-center gap-1 rounded-full bg-orange-tint px-2 py-0.5 text-submeta font-medium text-orange">
                  <Icon name="lock" size={11} />
                  {t("artifacts.state_locked_badge")}
                </span>
              )}
            </div>
            {artifact.summary && <p className="mt-1 text-xs text-ink-2">{artifact.summary}</p>}
            <ArtifactOriginLine origin={artifact} variant="published" className="mt-1.5" />
            <p className="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-ink-3">
              <span>{t("artifacts.files_and_size", { count: artifact.file_count, size: formatArtifactBytes(artifact.total_bytes) })}</span>
              <span data-artifact-data-size={artifact.artifact_id}>
                {(artifact.state_key_count ?? 0) > 0 || (artifact.state_bytes ?? 0) > 0
                  ? t("artifacts.card_data_summary", {
                    count: artifact.state_key_count ?? 0,
                    size: formatArtifactBytes(artifact.state_bytes ?? 0),
                  })
                  : t("artifacts.card_data_empty")}
              </span>
              <span>{t("artifacts.views_count", { count: artifact.view_count })}</span>
              <span>
                {artifact.expires_at
                  ? t("artifacts.expires_at", { date: formatDate(artifact.expires_at, { dateStyle: "medium", timeStyle: "short" }) })
                  : t("artifacts.expiry_long_term")}
              </span>
              <span>{t("artifacts.updated_at", { time: shortTime(artifact.updated_at) })}</span>
            </p>
          </div>
        </header>

        {artifact.revoked_by_kind === "admin" && artifact.revoked_reason && (
          <div role="status" className="flex items-start gap-2 rounded-control border border-red/30 bg-danger-wash/60 px-3 py-2 text-xs text-ink">
            <Icon name="shieldAlert" size={14} className="mt-0.5 shrink-0 text-red" />
            <span>{t("artifacts.admin_revoke_reason", { reason: artifact.revoked_reason })}</span>
          </div>
        )}

        {republishedUrl && status === "active" && (
          <div role="status" className="flex flex-wrap items-center justify-between gap-2 rounded-control border border-line bg-inset px-3 py-2 text-xs">
            <div className="min-w-0 flex-1">
              <p className="font-medium text-green">{t("artifacts.republished_new_link")}</p>
              <code className="mt-0.5 block truncate font-mono text-label text-ink">{republishedUrl}</code>
            </div>
            <div className="flex shrink-0 items-center gap-1.5">
              <Button size="sm" tone="secondary" icon="copy" onClick={() => void copyText(republishedUrl, { done: t("artifacts.link_copied") })}>
                {t("artifacts.copy_link")}
              </Button>
              <Button
                size="sm"
                tone="primary"
                icon="external"
                busy={busy === "open"}
                disabled={busy !== null}
                onClick={() => void handleOpenPage()}
              >
                {t("artifacts.open_page")}
              </Button>
            </div>
          </div>
        )}

        <div className="flex flex-wrap items-center gap-1.5">
          {status === "active" && (
            <>
              <Button
                size="sm"
                tone="primary"
                icon="external"
                data-action="open-page"
                data-artifact-id={artifact.artifact_id}
                busy={busy === "open"}
                disabled={busy !== null}
                onClick={() => void handleOpenPage()}
              >
                {t("artifacts.open_page")}
              </Button>
              <Button
                size="sm"
                tone="secondary"
                icon="copy"
                data-action="copy-link"
                data-artifact-id={artifact.artifact_id}
                busy={busy === "copy"}
                disabled={busy !== null}
                onClick={() => void handleCopyLink()}
              >
                {t("artifacts.copy_link")}
              </Button>
            </>
          )}

          <Button
            size="sm"
            tone="secondary"
            icon="layers"
            data-action="open-state"
            data-artifact-id={artifact.artifact_id}
            disabled={busy !== null}
            onClick={onOpenState}
          >
            {(artifact.state_key_count ?? 0) > 0
              ? t("artifacts.data_action_count", { count: artifact.state_key_count ?? 0 })
              : t("artifacts.data_action")}
          </Button>

          <Button
            size="sm"
            tone="secondary"
            icon="eye"
            data-action="preview"
            data-artifact-id={artifact.artifact_id}
            disabled={busy !== null}
            onClick={onPreview}
          >
            {t("artifacts.preview_action")}
          </Button>

          {status === "active" && (
            <Button
              size="sm"
              tone="secondary"
              icon="upload"
              data-action="upload-new-version"
              data-artifact-id={artifact.artifact_id}
              disabled={busy !== null}
              onClick={onUploadNewVersion}
            >
              {t("artifacts.upload_new_version_action")}
            </Button>
          )}

          {status === "active" && (
            <div className="inline-flex flex-wrap items-center gap-1 rounded-control bg-inset px-1.5 py-0.5">
              <span className="px-1 text-submeta font-medium text-ink-3">{t("artifacts.extend_label")}</span>
              {EXPIRY_CHOICES.map((days) => (
                <button
                  key={days}
                  type="button"
                  data-action={`extend-${days}`}
                  data-artifact-id={artifact.artifact_id}
                  disabled={busy !== null}
                  onClick={() => void handleExtend(days)}
                  className="rounded px-1.5 py-0.5 text-label font-medium text-ink-2 transition-colors hover:bg-hover hover:text-ink disabled:opacity-40"
                >
                  {expiryChoiceLabel(days)}
                </button>
              ))}
            </div>
          )}

          {status === "active" && artifact.auto_update_enabled && (
            <Button
              size="sm"
              tone="quiet"
              data-action="disable-auto-update"
              data-artifact-id={artifact.artifact_id}
              busy={busy === "auto-off"}
              disabled={busy !== null}
              onClick={() => void handleDisableAutoUpdate()}
            >
              {t("artifacts.disable_auto_update")}
            </Button>
          )}

          <Button
            size="sm"
            tone="quiet"
            icon="clock"
            expanded={versionsOpen}
            data-action="versions"
            data-artifact-id={artifact.artifact_id}
            onClick={toggleVersions}
          >
            {t("artifacts.versions_action")}
          </Button>

          {status !== "active" && (
            <Button
              size="sm"
              tone="primary"
              icon="retry"
              data-action="republish"
              data-artifact-id={artifact.artifact_id}
              busy={busy === "republish"}
              disabled={busy !== null}
              onClick={() => void handleRepublish()}
            >
              {t("artifacts.republish_action")}
            </Button>
          )}

          {artifact.status !== "revoked" ? (
            confirmingRevoke ? (
              <div className="inline-flex items-center gap-1.5">
                <Button
                  size="sm"
                  tone="danger"
                  data-action="confirm-revoke"
                  data-artifact-id={artifact.artifact_id}
                  busy={busy === "revoke"}
                  disabled={busy !== null}
                  onClick={() => void handleRevoke()}
                >
                  {t("artifacts.confirm_revoke")}
                </Button>
                <Button size="sm" tone="quiet" disabled={busy !== null} onClick={() => setConfirmingRevoke(false)}>
                  {t("common.cancel")}
                </Button>
              </div>
            ) : (
              <Button
                size="sm"
                tone="quiet"
                icon="trash"
                data-action="revoke"
                data-artifact-id={artifact.artifact_id}
                disabled={busy !== null}
                onClick={() => setConfirmingRevoke(true)}
                className="text-red hover:bg-danger-wash hover:text-red"
              >
                {t("artifacts.revoke_action")}
              </Button>
            )
          ) : (
            <Button
              size="sm"
              tone="quiet"
              icon="trash"
              data-action="permanent-delete"
              data-artifact-id={artifact.artifact_id}
              disabled={busy !== null}
              onClick={onRequestPermanentDelete}
              className="text-red hover:bg-danger-wash hover:text-red"
            >
              {t("artifacts.permanent_delete_action")}
            </Button>
          )}
        </div>

        {actionError && (
          <p role="alert" className="text-xs text-red">
            {actionError}
          </p>
        )}

        {versionsOpen && (
          <div className="rounded-control border border-line bg-inset px-3 py-2.5">
            <div className="mb-2 flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
              <h3 className="text-xs font-semibold text-ink">{t("artifacts.versions_heading")}</h3>
              {status === "active" && <span className="text-submeta text-ink-3">{t("artifacts.restore_hint")}</span>}
            </div>
            {versionsLoading ? (
              <Loading />
            ) : !versions?.length ? (
              <p className="text-xs text-ink-3">{t("artifacts.versions_empty")}</p>
            ) : (
              <ul className="flex flex-col divide-y divide-line">
                {versions.map((v) => {
                  const isCurrent = v.version === artifact.current_version;
                  return (
                    <li key={v.version} className="flex flex-wrap items-center justify-between gap-2 py-2 first:pt-0 last:pb-0">
                      <div className="min-w-0 flex-1 text-xs">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="font-mono font-semibold text-ink">v{v.version}</span>
                          <span className="rounded bg-surface px-1.5 py-0.5 text-submeta text-ink-2">
                            {versionKindLabel(v.by_kind)}
                          </span>
                          <span className="text-ink-3">{shortTime(v.created_at)}</span>
                          <span className="text-ink-3">
                            {t("artifacts.files_and_size", { count: v.file_count, size: formatArtifactBytes(v.total_bytes) })}
                          </span>
                        </div>
                        {v.note && <p className="mt-0.5 text-label text-ink-2">{v.note}</p>}
                      </div>
                      {isCurrent ? (
                        <span className="rounded-full bg-green-tint px-2 py-0.5 text-submeta font-medium text-green">
                          {t("artifacts.current_version")}
                        </span>
                      ) : status === "active" ? (
                        <Button
                          size="sm"
                          tone="secondary"
                          icon="undo"
                          data-action="restore-version"
                          data-version={String(v.version)}
                          busy={busy === `restore-${v.version}`}
                          disabled={busy !== null}
                          onClick={() => setConfirmRestoreVersion(v)}
                        >
                          {t("artifacts.restore_action")}
                        </Button>
                      ) : null}
                    </li>
                  );
                })}
              </ul>
            )}
          </div>
        )}

        {confirmRestoreVersion && status === "active" && (
          <Dialog
            open
            title={t("artifacts.restore_confirm_title", { version: confirmRestoreVersion.version })}
            width={440}
            onClose={() => !busy && setConfirmRestoreVersion(null)}
            footer={
              <>
                <Button tone="quiet" disabled={busy !== null} onClick={() => setConfirmRestoreVersion(null)}>
                  {t("common.cancel")}
                </Button>
                <Button
                  tone="primary"
                  icon="undo"
                  data-action="confirm-restore-version"
                  data-version={String(confirmRestoreVersion.version)}
                  busy={busy === `restore-${confirmRestoreVersion.version}`}
                  disabled={busy !== null}
                  onClick={() => void handleRestore(confirmRestoreVersion.version)}
                >
                  {t("artifacts.restore_confirm_action", { version: confirmRestoreVersion.version })}
                </Button>
              </>
            }
          >
            <div className="flex flex-col gap-2.5">
              <p className="text-meta leading-relaxed text-ink-2">
                {t("artifacts.restore_confirm_body", {
                  version: confirmRestoreVersion.version,
                  nextVersion: artifact.current_version + 1,
                })}
              </p>
              <div className="flex flex-wrap items-center gap-2 rounded-control border border-line bg-inset px-3 py-2 text-xs text-ink-2">
                <span className="font-mono font-semibold text-ink">v{confirmRestoreVersion.version}</span>
                <span>{versionKindLabel(confirmRestoreVersion.by_kind)}</span>
                <span>·</span>
                <span>{shortTime(confirmRestoreVersion.created_at)}</span>
                <span>·</span>
                <span>
                  {t("artifacts.files_and_size", {
                    count: confirmRestoreVersion.file_count,
                    size: formatArtifactBytes(confirmRestoreVersion.total_bytes),
                  })}
                </span>
              </div>
              {actionError && (
                <p role="alert" className="text-xs text-red">
                  {actionError}
                </p>
              )}
            </div>
          </Dialog>
        )}
      </article>
    </li>
  );
}

function isSupportedArtifactFile(candidate: File): boolean {
  const lower = candidate.name.toLowerCase();
  return (
    lower.endsWith(".html")
    || lower.endsWith(".htm")
    || lower.endsWith(".zip")
    || candidate.type === "text/html"
    || candidate.type === "application/zip"
    || candidate.type === "application/x-zip-compressed"
  );
}

function UploadDraftDialog({
  config,
  targetArtifact,
  onClose,
  onPublished,
  onDraftDiscarded,
}: {
  config: ArtifactConfigResponse;
  targetArtifact?: ArtifactDTO;
  onClose: () => void;
  onPublished: (artifact: ArtifactDTO, draftId?: string) => void;
  onDraftDiscarded?: (draftId: string) => void;
}) {
  const isUpdate = Boolean(targetArtifact);
  const [title, setTitle] = useState(targetArtifact?.title ?? "");
  const [summary, setSummary] = useState(targetArtifact?.summary ?? "");
  const [network, setNetwork] = useState<ArtifactNetworkLevel>(targetArtifact?.network_level ?? config.default_network);
  const [allowDownloads, setAllowDownloads] = useState(targetArtifact?.allow_downloads ?? config.default_allow_downloads);
  const [expiryDays, setExpiryDays] = useState<ArtifactExpiryDays>(normalizeExpiryDays(config.default_expiry_days));
  const [expiryOverride, setExpiryOverride] = useState<ArtifactExpiryChoice>(null);
  const [file, setFile] = useState<File | null>(null);
  const [fileError, setFileError] = useState("");
  const [isDragging, setIsDragging] = useState(false);
  const dragDepthRef = useRef(0);
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const [htmlText, setHtmlText] = useState("");
  const [step, setStep] = useState<"form" | "preview" | "published">("form");
  const [draft, setDraft] = useState<ArtifactDraftDTO | null>(null);
  const [previewUrl, setPreviewUrl] = useState("");
  const [published, setPublished] = useState<ArtifactDTO | null>(null);
  const [openingPublished, setOpeningPublished] = useState(false);
  const [busy, setBusy] = useState<"draft" | "publish" | null>(null);
  const [error, setError] = useState("");

  // Guard near-miss drops while the upload form is visible so the browser never navigates away.
  useEffect(() => {
    if (step !== "form") return;
    const stopNav = (e: DragEvent) => {
      if (e.dataTransfer?.types.includes("Files")) {
        e.preventDefault();
      }
    };
    window.addEventListener("dragover", stopNav);
    window.addEventListener("drop", stopNav);
    return () => {
      window.removeEventListener("dragover", stopNav);
      window.removeEventListener("drop", stopNav);
    };
  }, [step]);

  const selectFile = (candidate: File | null) => {
    setFileError("");
    setError("");
    if (!candidate) {
      setFile(null);
      if (fileInputRef.current) fileInputRef.current.value = "";
      return;
    }
    if (!isSupportedArtifactFile(candidate)) {
      setFileError(t("artifacts.dropzone_invalid_type"));
      return;
    }
    setFile(candidate);
  };

  const handleDropZoneDragEnter = (e: React.DragEvent) => {
    if (!e.dataTransfer.types.includes("Files")) return;
    e.preventDefault();
    dragDepthRef.current += 1;
    setIsDragging(true);
  };

  const handleDropZoneDragOver = (e: React.DragEvent) => {
    if (!e.dataTransfer.types.includes("Files")) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = "copy";
  };

  const handleDropZoneDragLeave = (e: React.DragEvent) => {
    if (!e.dataTransfer.types.includes("Files")) return;
    e.preventDefault();
    dragDepthRef.current = Math.max(0, dragDepthRef.current - 1);
    if (dragDepthRef.current === 0) setIsDragging(false);
  };

  const handleDropZoneDrop = (e: React.DragEvent) => {
    e.preventDefault();
    dragDepthRef.current = 0;
    setIsDragging(false);
    const dropped = e.dataTransfer.files?.[0] ?? null;
    if (dropped) selectFile(dropped);
  };

  const handleClose = () => {
    if (busy !== null) return;
    if (draft && step !== "published") {
      const discardId = draft.draft_id;
      const discardRev = draft.revision;
      void declineArtifactDraft(discardId, discardRev).catch(() => {});
      onDraftDiscarded?.(discardId);
    }
    onClose();
  };

  const handleOpenPublished = async () => {
    if (!published || openingPublished) return;
    setOpeningPublished(true);
    try {
      await openArtifactAsOwner(published.artifact_id);
    } catch (e) {
      toast(errorText(e), "error");
    } finally {
      setOpeningPublished(false);
    }
  };

  const createOrUpdateDraft = async (reuseDraftId?: string): Promise<{ draft: ArtifactDraftDTO; preview_url: string }> => {
    const effectiveTitle = title.trim() || targetArtifact?.title || file?.name.replace(/\.(html?|zip)$/i, "") || t("artifacts.untitled_page");
    const trimmedSummary = summary.trim();
    const effectiveExpiry = isUpdate ? expiryOverride : expiryDays;
    if (file) {
      const isZip = file.name.toLowerCase().endsWith(".zip") || file.type === "application/zip" || file.type === "application/x-zip-compressed";
      return createArtifactDraftUpload(file, isZip ? "application/zip" : "text/html", {
        ...(reuseDraftId ? { draft_id: reuseDraftId } : {}),
        title: effectiveTitle,
        summary: isUpdate ? trimmedSummary : (trimmedSummary || undefined),
        network_level: network,
        allow_downloads: allowDownloads,
        ...(effectiveExpiry !== null ? { expires_in_days: effectiveExpiry } : {}),
        ...(targetArtifact ? { target_artifact_id: targetArtifact.artifact_id } : {}),
      });
    }
    return createArtifactDraftJSON({
      ...(reuseDraftId ? { draft_id: reuseDraftId } : {}),
      title: effectiveTitle,
      summary: isUpdate ? trimmedSummary : (trimmedSummary || undefined),
      network_level: network,
      allow_downloads: allowDownloads,
      ...(effectiveExpiry !== null ? { suggested_expiry_days: effectiveExpiry } : {}),
      ...(targetArtifact ? { target_artifact_id: targetArtifact.artifact_id } : {}),
      html: htmlText,
    });
  };

  const saveDraftReusingExisting = async (): Promise<{ draft: ArtifactDraftDTO; preview_url: string }> => {
    const existingId = draft?.draft_id;
    try {
      return await createOrUpdateDraft(existingId);
    } catch (e) {
      if (existingId && (isArtifactErrorCode(e, "draft_changed") || isArtifactErrorCode(e, "not_found"))) {
        setDraft(null);
        return createOrUpdateDraft(undefined);
      }
      throw e;
    }
  };

  const handleCreateDraft = async () => {
    setBusy("draft");
    setError("");
    try {
      const res = await saveDraftReusingExisting();
      setDraft(res.draft);
      setPreviewUrl(res.preview_url);
      setStep("preview");
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(null);
    }
  };

  const publishGivenDraft = async (targetDraft: ArtifactDraftDTO) => {
    const effectiveExpiry = isUpdate ? expiryOverride : expiryDays;
    const res = await publishArtifactDraft(targetDraft.draft_id, {
      expected_revision: targetDraft.revision,
      content_sha256: targetDraft.content_sha256,
      confirmed: true,
      ...(effectiveExpiry !== null ? { expires_in_days: effectiveExpiry } : {}),
      auto_update: false,
    });
    setPublished(res.artifact);
    setStep("published");
    onPublished(res.artifact, targetDraft.draft_id);
    toast(
      isUpdate
        ? t("artifacts.version_published_toast", { version: res.artifact.current_version })
        : t("artifacts.published_toast"),
      "ok",
    );
  };

  const handleDirectPublish = async () => {
    setBusy("publish");
    setError("");
    try {
      const res = await saveDraftReusingExisting();
      setDraft(res.draft);
      setPreviewUrl(res.preview_url);
      if (res.draft.warnings.length > 0) {
        setStep("preview");
        return;
      }
      await publishGivenDraft(res.draft);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(null);
    }
  };

  const handleConfirmPublish = async () => {
    if (!draft) return;
    setBusy("publish");
    setError("");
    try {
      await publishGivenDraft(draft);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(null);
    }
  };

  const canCreate = Boolean(file || htmlText.trim());
  const selectedExpiry: ArtifactExpiryChoice = isUpdate ? expiryOverride : expiryDays;
  const currentExpiresAt = targetArtifact?.expires_at ?? draft?.current_expires_at;
  const currentExpiryLongTerm = targetArtifact ? !targetArtifact.expires_at : draft?.current_expiry_long_term;

  const lifetimePicker = (
    <div className="flex flex-col gap-2 rounded-control border border-line bg-inset px-3 py-2.5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="text-xs font-medium text-ink">{t("artifacts.lifetime_label")}</span>
        <div className="flex flex-wrap items-center gap-1" role="group" aria-label={t("artifacts.lifetime_label")}>
          {isUpdate && (
            <button
              type="button"
              data-upload-expiry="keep"
              aria-pressed={expiryOverride === null}
              disabled={busy !== null}
              onClick={() => setExpiryOverride(null)}
              className={cx(
                "rounded-control px-2 py-1 text-xs font-medium transition-colors",
                expiryOverride === null ? "bg-ink text-surface" : "bg-surface text-ink-2 shadow-hairline hover:bg-hover hover:text-ink",
              )}
            >
              {t("artifacts.keep_current_lifetime")}
            </button>
          )}
          {EXPIRY_CHOICES.map((days) => {
            const selected = selectedExpiry === days;
            return (
              <button
                key={days}
                type="button"
                data-upload-expiry={String(days)}
                aria-pressed={selected}
                disabled={busy !== null}
                onClick={() => (isUpdate ? setExpiryOverride(days) : setExpiryDays(days))}
                className={cx(
                  "rounded-control px-2 py-1 text-xs font-medium transition-colors",
                  selected ? "bg-ink text-surface" : "bg-surface text-ink-2 shadow-hairline hover:bg-hover hover:text-ink",
                )}
              >
                {expiryChoiceLabel(days)}
              </button>
            );
          })}
        </div>
      </div>
      <ExpirySelectionNote
        isUpdate={isUpdate}
        selected={selectedExpiry}
        currentExpiresAt={currentExpiresAt}
        currentExpiryLongTerm={currentExpiryLongTerm}
      />
    </div>
  );

  return (
    <Dialog
      open
      title={isUpdate ? t("artifacts.upload_new_version_title") : t("artifacts.upload_dialog_title")}
      width={720}
      onClose={handleClose}
      footer={
        step === "published" && published ? (
          <Button tone="primary" onClick={onClose}>
            {t("artifacts.done")}
          </Button>
        ) : step === "preview" && draft ? (
          <>
            <Button
              tone="quiet"
              data-action="upload-back"
              disabled={busy !== null}
              onClick={() => {
                setError("");
                setStep("form");
              }}
            >
              {t("artifacts.back")}
            </Button>
            <Button
              tone="primary"
              icon="web"
              data-action="confirm-draft-publish"
              busy={busy === "publish"}
              disabled={busy !== null}
              onClick={() => void handleConfirmPublish()}
            >
              {t("artifacts.publish_action")}
            </Button>
          </>
        ) : (
          <div className="flex w-full flex-wrap items-center justify-end gap-2">
            {!canCreate && (
              <span data-upload-missing-hint="" className="mr-auto text-xs text-ink-3">
                {t("artifacts.upload_missing_content_hint")}
              </span>
            )}
            <Button tone="quiet" disabled={busy !== null} onClick={handleClose}>
              {t("common.cancel")}
            </Button>
            <Button
              tone="secondary"
              icon="eye"
              data-action="create-draft"
              busy={busy === "draft"}
              disabled={!canCreate || busy !== null}
              onClick={() => void handleCreateDraft()}
            >
              {t("artifacts.preview_action")}
            </Button>
            <Button
              tone="primary"
              icon="web"
              data-action="upload-and-publish"
              busy={busy === "publish"}
              disabled={!canCreate || busy !== null}
              onClick={() => void handleDirectPublish()}
            >
              {t("artifacts.publish_action")}
            </Button>
          </div>
        )
      }
    >
      {step === "published" && published ? (
        <div className="flex flex-col gap-3">
          <p className="text-meta text-green">
            {isUpdate
              ? t("artifacts.version_published_success", { version: published.current_version })
              : t("artifacts.published_success")}
          </p>
          {published.url && (
            <>
              <code className="block truncate rounded-control border border-line bg-inset px-3 py-2 font-mono text-xs text-ink">
                {published.url}
              </code>
              <div className="flex flex-wrap items-center gap-2">
                <Button tone="secondary" icon="copy" onClick={() => void copyText(published.url!, { done: t("artifacts.link_copied") })}>
                  {t("artifacts.copy_link")}
                </Button>
                <Button
                  tone="primary"
                  icon="external"
                  busy={openingPublished}
                  disabled={openingPublished}
                  onClick={() => void handleOpenPublished()}
                >
                  {t("artifacts.open_page")}
                </Button>
              </div>
            </>
          )}
        </div>
      ) : step === "preview" && draft ? (
        <div className="flex flex-col gap-3">
          {isUpdate && (
            <p className="rounded-control border border-line bg-inset px-3 py-2 text-xs text-ink-2">
              {t("artifacts.upload_new_version_hint")}
            </p>
          )}
          <ArtifactOriginLine origin={draft} variant="draft" className="rounded-control border border-line bg-inset px-2.5 py-1.5" />
          <div className="flex flex-wrap items-center gap-2 text-xs text-ink-2">
            <span className="font-semibold text-ink">{draft.title}</span>
            <NetworkBadge level={draft.network_level} />
            <span>{t("artifacts.files_and_size", { count: draft.file_count, size: formatArtifactBytes(draft.total_bytes) })}</span>
          </div>
          {draft.warnings.length > 0 && <DraftWarningsBox warnings={draft.warnings} />}
          {lifetimePicker}
          <ArtifactPreviewFrame
            previewUrl={previewUrl}
            title={draft.title}
            allowDownloads={draft.allow_downloads}
            heightClass="h-64"
          />
          {error && <p role="alert" className="text-xs text-red">{error}</p>}
        </div>
      ) : (
        <div className="flex flex-col gap-3">
          {isUpdate && (
            <p className="rounded-control border border-line bg-inset px-3 py-2 text-xs text-ink-2">
              {t("artifacts.upload_new_version_hint")}
            </p>
          )}
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label className="flex flex-col gap-1 text-xs">
              <span className="font-medium text-ink">{t("artifacts.field_title")}</span>
              <input
                type="text"
                data-upload-title=""
                value={title}
                onChange={(e) => setTitle(e.target.value)}
                placeholder={t("artifacts.field_title_placeholder")}
                className="h-9 rounded-control border border-line bg-surface px-3 text-sm text-ink outline-none focus:border-accent-ink"
              />
            </label>

            <label className="flex flex-col gap-1 text-xs">
              <span className="font-medium text-ink">{t("artifacts.field_summary")}</span>
              <input
                type="text"
                value={summary}
                onChange={(e) => setSummary(e.target.value)}
                placeholder={t("artifacts.field_summary_placeholder")}
                className="h-9 rounded-control border border-line bg-surface px-3 text-sm text-ink outline-none focus:border-accent-ink"
              />
            </label>
          </div>

          <div className="flex flex-col gap-1 text-xs">
            <span className="font-medium text-ink">{t("artifacts.field_file")}</span>
            <input
              ref={fileInputRef}
              type="file"
              data-upload-file=""
              accept=".html,.htm,.zip,text/html,application/zip"
              onChange={(e) => selectFile(e.target.files?.[0] ?? null)}
              className="sr-only"
            />
            {file ? (
              <div
                data-upload-dropzone=""
                data-upload-selected-file=""
                onDragEnter={handleDropZoneDragEnter}
                onDragOver={handleDropZoneDragOver}
                onDragLeave={handleDropZoneDragLeave}
                onDrop={handleDropZoneDrop}
                className={cx(
                  "flex items-center justify-between gap-3 rounded-control border px-3 py-2.5 transition-colors",
                  isDragging ? "border-accent bg-accent-tint/50" : "border-line bg-inset",
                )}
              >
                <div className="flex min-w-0 items-center gap-2.5">
                  <span className="flex size-8 shrink-0 items-center justify-center rounded-control bg-surface text-ink-2 shadow-hairline">
                    <Icon name="read" size={15} />
                  </span>
                  <div className="min-w-0">
                    <p className="truncate font-medium text-ink" title={file.name}>{file.name}</p>
                    <p className="text-submeta text-ink-3">{formatArtifactBytes(file.size)}</p>
                  </div>
                </div>
                <div className="flex shrink-0 items-center gap-1">
                  <Button
                    size="sm"
                    tone="quiet"
                    disabled={busy !== null}
                    onClick={() => fileInputRef.current?.click()}
                  >
                    {t("artifacts.dropzone_replace")}
                  </Button>
                  <IconButton
                    icon="x"
                    label={t("artifacts.dropzone_remove")}
                    disabled={busy !== null}
                    onClick={() => selectFile(null)}
                  />
                </div>
              </div>
            ) : (
              <div
                role="button"
                tabIndex={0}
                data-upload-dropzone=""
                aria-label={t("artifacts.dropzone_prompt")}
                onClick={() => fileInputRef.current?.click()}
                onKeyDown={(e) => {
                  if (e.key === "Enter" || e.key === " ") {
                    e.preventDefault();
                    fileInputRef.current?.click();
                  }
                }}
                onDragEnter={handleDropZoneDragEnter}
                onDragOver={handleDropZoneDragOver}
                onDragLeave={handleDropZoneDragLeave}
                onDrop={handleDropZoneDrop}
                className={cx(
                  "flex cursor-pointer flex-col items-center justify-center gap-1.5 rounded-card border border-dashed px-4 py-5 text-center transition-colors outline-none focus-visible:border-accent-ink",
                  isDragging
                    ? "border-accent bg-accent-tint/50"
                    : "border-line bg-inset/60 hover:border-ink-3 hover:bg-inset",
                )}
              >
                <span className="flex size-9 items-center justify-center rounded-full bg-surface text-ink-2 shadow-hairline">
                  <Icon name="upload" size={16} />
                </span>
                <span className="text-xs font-medium text-ink">
                  {isDragging ? t("artifacts.dropzone_drop_now") : t("artifacts.dropzone_prompt")}
                </span>
                <span className="max-w-sm text-submeta text-ink-3">{t("artifacts.field_file_hint")}</span>
              </div>
            )}
            {fileError && <p role="alert" className="text-xs text-red">{fileError}</p>}
          </div>

          {!file && (
            <label className="flex flex-col gap-1 text-xs">
              <span className="font-medium text-ink">{t("artifacts.field_html")}</span>
              <textarea
                data-upload-html=""
                rows={4}
                value={htmlText}
                onChange={(e) => setHtmlText(e.target.value)}
                placeholder={t("artifacts.field_html_placeholder")}
                className="rounded-control border border-line bg-surface p-2.5 font-mono text-xs text-ink outline-none focus:border-accent-ink"
              />
            </label>
          )}

          <div className="flex flex-col gap-1.5 text-xs">
            <span className="font-medium text-ink">{t("artifacts.network_label")}</span>
            <div className="grid grid-cols-1 gap-1.5 sm:grid-cols-3">
              {NETWORK_CHOICES.map((lvl) => (
                <button
                  key={lvl}
                  type="button"
                  aria-pressed={network === lvl}
                  onClick={() => setNetwork(lvl)}
                  className={cx(
                    "flex flex-col items-start rounded-control border px-2.5 py-2 text-left transition-colors",
                    network === lvl ? "border-ink bg-ink text-surface" : "border-line bg-surface text-ink hover:bg-hover",
                  )}
                >
                  <span className="font-medium">{networkLabel(lvl)}</span>
                  <span className={cx("mt-0.5 text-submeta", network === lvl ? "text-surface/80" : "text-ink-3")}>
                    {networkHint(lvl)}
                  </span>
                </button>
              ))}
            </div>
          </div>

          {lifetimePicker}

          <label className="flex cursor-pointer items-center gap-2 text-xs text-ink">
            <input
              type="checkbox"
              checked={allowDownloads}
              onChange={(e) => setAllowDownloads(e.target.checked)}
              className="size-3.5 rounded accent-accent-ink"
            />
            <span>{t("artifacts.allow_downloads_label")}</span>
          </label>

          {error && <p role="alert" className="text-xs text-red">{error}</p>}
        </div>
      )}
    </Dialog>
  );
}

function ReviewDraftDialog({
  initialDraft,
  initialPreviewUrl,
  onClose,
  onPublished,
  onDeclined,
}: {
  initialDraft: ArtifactDraftDTO;
  initialPreviewUrl: string;
  onClose: () => void;
  onPublished: (artifact: ArtifactDTO) => void;
  onDeclined: (draftId: string) => void;
}) {
  const [draft, setDraft] = useState(initialDraft);
  const [previewUrl, setPreviewUrl] = useState(initialPreviewUrl);
  const [expiryChoice, setExpiryChoice] = useState<ArtifactExpiryChoice>(() =>
    normalizeDraftExpiryChoice(initialDraft.suggested_expiry_days, Boolean(initialDraft.target_artifact_id)),
  );
  const [autoUpdate, setAutoUpdate] = useState(false);
  const [published, setPublished] = useState<ArtifactDTO | null>(null);
  const [openingPublished, setOpeningPublished] = useState(false);
  const [busy, setBusy] = useState<"publish" | "decline" | null>(null);
  const [error, setError] = useState("");
  const isUpdate = Boolean(draft.target_artifact_id);

  const handleOpenPublished = async () => {
    if (!published || openingPublished) return;
    setOpeningPublished(true);
    try {
      await openArtifactAsOwner(published.artifact_id);
    } catch (e) {
      toast(errorText(e), "error");
    } finally {
      setOpeningPublished(false);
    }
  };

  const handlePublish = async () => {
    setBusy("publish");
    setError("");
    try {
      const res = await publishArtifactDraft(draft.draft_id, {
        expected_revision: draft.revision,
        content_sha256: draft.content_sha256,
        confirmed: true,
        ...(expiryChoice !== null ? { expires_in_days: expiryChoice } : {}),
        auto_update: draft.allow_auto_update_opt_in ? autoUpdate : false,
      });
      setPublished(res.artifact);
      onPublished(res.artifact);
      toast(t("artifacts.published_toast"), "ok");
    } catch (e) {
      if (isArtifactErrorCode(e, "draft_changed") || isArtifactErrorCode(e, "revision_conflict")) {
        setError(t("artifacts.draft_changed"));
        const latest = await getArtifactDraft(draft.draft_id).catch(() => null);
        if (latest) {
          setDraft(latest.draft);
          setPreviewUrl(latest.preview_url);
        }
      } else {
        setError(errorText(e));
      }
    } finally {
      setBusy(null);
    }
  };

  const handleDecline = async () => {
    setBusy("decline");
    setError("");
    try {
      await declineArtifactDraft(draft.draft_id, draft.revision);
      onDeclined(draft.draft_id);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(null);
    }
  };

  return (
    <Dialog
      open
      title={draft.title}
      width={800}
      onClose={onClose}
      footer={
        published ? (
          <Button tone="primary" onClick={onClose}>
            {t("artifacts.done")}
          </Button>
        ) : (
          <>
            <Button tone="quiet" busy={busy === "decline"} disabled={busy !== null} onClick={() => void handleDecline()}>
              {t("artifacts.decline_action")}
            </Button>
            <Button tone="primary" icon="web" busy={busy === "publish"} disabled={busy !== null} onClick={() => void handlePublish()}>
              {t("artifacts.publish_action")}
            </Button>
          </>
        )
      }
    >
      {published ? (
        <div className="flex flex-col gap-3">
          <p className="text-meta text-green">{t("artifacts.published_success")}</p>
          {published.url && (
            <>
              <code className="block truncate rounded-control border border-line bg-inset px-3 py-2 font-mono text-xs text-ink">
                {published.url}
              </code>
              <div className="flex flex-wrap items-center gap-2">
                <Button tone="secondary" icon="copy" onClick={() => void copyText(published.url!, { done: t("artifacts.link_copied") })}>
                  {t("artifacts.copy_link")}
                </Button>
                <Button
                  tone="primary"
                  icon="external"
                  busy={openingPublished}
                  disabled={openingPublished}
                  onClick={() => void handleOpenPublished()}
                >
                  {t("artifacts.open_page")}
                </Button>
              </div>
            </>
          )}
        </div>
      ) : (
        <div className="flex flex-col gap-3">
          <ArtifactOriginLine origin={draft} variant="draft" className="rounded-control border border-line bg-inset px-2.5 py-1.5" />
          <div className="flex flex-wrap items-center gap-2 text-xs text-ink-2">
            <NetworkBadge level={draft.network_level} />
            <span>{t("artifacts.files_and_size", { count: draft.file_count, size: formatArtifactBytes(draft.total_bytes) })}</span>
            <span>{draft.allow_downloads ? t("artifacts.downloads_on") : t("artifacts.downloads_off")}</span>
          </div>
          {draft.warnings.length > 0 && <DraftWarningsBox warnings={draft.warnings} />}
          <div className="flex flex-col gap-2 rounded-control border border-line bg-inset px-3 py-2.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-xs font-medium text-ink">{t("artifacts.lifetime_label")}</span>
              <div className="flex flex-wrap items-center gap-1" role="group" aria-label={t("artifacts.lifetime_label")}>
                {isUpdate && (
                  <button
                    type="button"
                    data-review-expiry="keep"
                    aria-pressed={expiryChoice === null}
                    onClick={() => setExpiryChoice(null)}
                    className={cx(
                      "rounded-control px-2 py-1 text-xs font-medium",
                      expiryChoice === null ? "bg-ink text-surface" : "bg-surface text-ink-2 shadow-hairline hover:bg-hover",
                    )}
                  >
                    {t("artifacts.keep_current_lifetime")}
                  </button>
                )}
                {EXPIRY_CHOICES.map((days) => (
                  <button
                    key={days}
                    type="button"
                    data-review-expiry={String(days)}
                    aria-pressed={expiryChoice === days}
                    onClick={() => setExpiryChoice(days)}
                    className={cx(
                      "rounded-control px-2 py-1 text-xs font-medium",
                      expiryChoice === days ? "bg-ink text-surface" : "bg-surface text-ink-2 shadow-hairline hover:bg-hover",
                    )}
                  >
                    {expiryChoiceLabel(days)}
                  </button>
                ))}
              </div>
            </div>
            <ExpirySelectionNote
              isUpdate={isUpdate}
              selected={expiryChoice}
              currentExpiresAt={draft.current_expires_at}
              currentExpiryLongTerm={draft.current_expiry_long_term}
            />
            {draft.allow_auto_update_opt_in && (
              <label className="flex cursor-pointer items-start gap-2 pt-1 text-xs text-ink">
                <input
                  type="checkbox"
                  checked={autoUpdate}
                  onChange={(e) => setAutoUpdate(e.target.checked)}
                  className="mt-0.5 size-3.5 rounded accent-accent-ink"
                />
                <span>
                  <span className="font-medium text-ink">
                    {draft.source_kind === "agent_session"
                      ? t("artifacts.auto_update_opt_in_agent")
                      : t("artifacts.auto_update_opt_in")}
                  </span>
                  <span className="mt-0.5 block text-label text-ink-2">
                    {draft.source_kind === "agent_session"
                      ? t("artifacts.auto_update_opt_in_agent_hint")
                      : t("artifacts.auto_update_opt_in_hint")}
                  </span>
                </span>
              </label>
            )}
          </div>
          <ArtifactPreviewFrame
            previewUrl={previewUrl}
            title={draft.title}
            allowDownloads={draft.allow_downloads}
            heightClass="h-60"
          />
          {error && <p role="alert" className="text-xs text-red">{error}</p>}
        </div>
      )}
    </Dialog>
  );
}
