// The Resources page's token section while it loads (#29410): the finished layout's shapes (the Each day card with its
// two totals over a year of squares, then By project beside the hours) instead of a spinner, so nothing jumps when the
// numbers come. The Machines page's Suspense fallback for the section's chunk, and the section's own until its first
// read answers. Its styles are in ResourcesSummary.css.
import { t } from "../../i18n";

const PULSE = "animate-pulse busy-motion rounded bg-field";

export function TokenSkeleton() {
  return (
    <div role="status" aria-label={t("tokencalendar.loading")} className="rs-tokens rs-skel" data-token-skeleton>
      <div className="rs-skel-head"><span className={PULSE} style={{ width: 40, height: 10 }} /></div>
      <div className="rs-skel-card">
        <div className="rs-skel-stats">
          {[0, 1].map((i) => (
            <div key={i}>
              <span className={PULSE} style={{ width: 44, height: 10 }} />
              <span className={PULSE} style={{ width: 64, height: 16, marginTop: 6 }} />
            </div>
          ))}
        </div>
        <span className={PULSE} style={{ height: 126, marginTop: 22 }} />
      </div>
      <div className="rs-skel-pair">
        {[0, 1].map((i) => (
          <div key={i}>
            <div className="rs-skel-head"><span className={PULSE} style={{ width: 96, height: 10 }} /></div>
            <div className="rs-skel-card">
              {[0, 1, 2, 3, 4].map((r) => (
                <span key={r} className={PULSE} style={{ height: 12, marginTop: r ? 14 : 4, width: `${92 - r * 12}%` }} />
              ))}
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}
