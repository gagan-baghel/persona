// The presenter's address, /reviews/<id> (docs/assistant/weekly-review.md): the review while the hub prepares it, why it
// failed with Try again, or its pages. Back opens the integration detail with past reviews.
// /reviews/<id>/call/<call id> is the review meeting's call answered here (call.ts): Persona walks the review there; a
// call this page does not hold (a reload) shows the review as it is.
import { useEffect, useRef, useState } from "react";
import { hubServes, useModuleStates, type ModulePageProps } from "../../core/module-host";
import { t } from "../../i18n";
import { credentialOwner, errorText } from "../../lib/api";
import { navigate } from "../../lib/router";
import { Button, IconButton, Loading, toast } from "../../ui/atoms";
import { reviewPath, reviewSettingsHref, startReview, useReview } from "./api";
import { reviewCall } from "./call";
import { weeklyReviewFeature } from "./module";
import { Presenter } from "./Presenter";
import { ReviewCall } from "./ReviewCall";

export function ReviewPage({ path, manager, onToggleSidebar }: ModulePageProps) {
  const id = path[0];
  if (!id) return null;
  const callId = path[1] === "call" ? path[2] : undefined;
  return <ReviewView key={JSON.stringify([manager, id, callId])} id={id} callId={callId} manager={manager} onToggleSidebar={onToggleSidebar} />;
}

function ReviewView({ id, callId, manager, onToggleSidebar }: { id: string; callId?: string; manager?: string; onToggleSidebar?: () => void }) {
  useModuleStates();
  const active = hubServes(weeklyReviewFeature, undefined, manager);
  const call = callId ? reviewCall(callId) : undefined;
  const { review, error, reload, replace } = useReview(id, active, manager);
  const [starting, setStarting] = useState(false);
  const alive = useRef(true);
  const startingRef = useRef(false);
  useEffect(() => {
    alive.current = true;
    return () => { alive.current = false; };
  }, []);
  const again = async () => {
    if (startingRef.current) return;
    const owner = credentialOwner();
    const current = () => alive.current && credentialOwner() === owner;
    startingRef.current = true;
    setStarting(true);
    try {
      const r = await startReview(manager);
      if (!current()) return;
      if (r.id === id) reload();
      else navigate(reviewPath(r.id, manager));
    } catch (e) {
      if (current()) toast(t("weekly-review.start_failed", { error: errorText(e) }), "error");
    } finally {
      startingRef.current = false;
      if (alive.current) setStarting(false);
    }
  };
  if (review?.state === "ready" && call && review.pages?.length) return <ReviewCall review={review} call={call} manager={manager} onToggleSidebar={onToggleSidebar} />;
  if (review?.state === "ready") return <Presenter review={review} manager={manager} onToggleSidebar={onToggleSidebar} onReview={active ? replace : undefined} onStale={active ? reload : undefined} />;
  return (
    <div className="flex h-full flex-col">
      <header className="flex h-14 shrink-0 items-center gap-2 px-3 sm:px-4">
        {onToggleSidebar && <IconButton icon="sidebar" label={t("weekly-review.sidebar")} onClick={onToggleSidebar} className="lg:hidden" />}
        <IconButton icon="arrowLeft" label={t("weekly-review.back")} onClick={() => navigate(reviewSettingsHref(manager))} />
        {review && <h1 className="min-w-0 flex-1 truncate text-card-title font-semibold text-ink">{review.title}</h1>}
      </header>
      <div className="flex min-h-0 flex-1 flex-col items-center justify-center gap-3 px-5 text-center" role={error || review?.state === "failed" ? "alert" : "status"}>
        {error ? (
          <>
            <p className="max-w-md text-meta break-words text-ink-2">{t("weekly-review.load_failed", { error })}</p>
            <Button onClick={reload} icon="retry">{t("weekly-review.retry")}</Button>
          </>
        ) : !review ? (
          <Loading />
        ) : review.state === "failed" ? (
          <>
            <p className="max-w-md text-meta break-words text-ink-2">{review.problem || t("weekly-review.failed")}</p>
            {active && <Button onClick={() => void again()} busy={starting} icon="retry">{t("weekly-review.try_again")}</Button>}
          </>
        ) : !active ? (
          <p className="max-w-md text-meta text-ink-3">{t("weekly-review.state_preparing")}</p>
        ) : (
          <>
            <Loading label={t("weekly-review.preparing")} />
            <p className="max-w-md text-meta text-ink-3">{t("weekly-review.preparing_hint")}</p>
          </>
        )}
      </div>
    </div>
  );
}
