import { useEffect, useRef, useState } from "react";
import { t } from "../i18n";
import { Button, cx } from "./atoms";

export const QUOTA_RECHECK_COOLDOWN_MS = 30_000;
export const QUOTA_RECHECK_DONE_CLEAR_MS = 4_000;
export const QUOTA_RECHECK_FAILED_CLEAR_MS = 8_000;

export function QuotaRecheckButton({ onCheck }: { onCheck: () => Promise<void> }) {
  const [busy, setBusy] = useState(false);
  const [cooling, setCooling] = useState(false);
  const [status, setStatus] = useState<"done" | "failed">();
  const until = useRef(0);
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; };
  }, []);
  useEffect(() => {
    if (!cooling) return;
    const timer = setTimeout(() => setCooling(false), Math.max(0, until.current - Date.now()));
    return () => clearTimeout(timer);
  }, [cooling]);
  useEffect(() => {
    if (!status) return;
    const timer = setTimeout(() => setStatus(undefined), status === "done" ? QUOTA_RECHECK_DONE_CLEAR_MS : QUOTA_RECHECK_FAILED_CLEAR_MS);
    return () => clearTimeout(timer);
  }, [status]);
  const check = async () => {
    if (Date.now() < until.current) return;
    until.current = Infinity;
    setBusy(true);
    setStatus(undefined);
    try {
      await onCheck();
      if (mounted.current) setStatus("done");
    } catch (error) {
      if (mounted.current) {
        setStatus(error instanceof DOMException && error.name === "AbortError" ? undefined : "failed");
      }
    } finally {
      until.current = Date.now() + QUOTA_RECHECK_COOLDOWN_MS;
      if (mounted.current) {
        setBusy(false);
        setCooling(true);
      }
    }
  };
  return (
    <div data-quota-recheck className="inline-flex min-w-0 items-center gap-1.5">
      {status && (
        <span
          role="status"
          aria-live="polite"
          className={cx("truncate text-submeta", status === "failed" ? "text-orange" : "text-ink-3")}
        >
          {t(status === "done" ? "ui-modelpanel.quota_check_done" : "ui-modelpanel.quota_check_failed")}
        </span>
      )}
      <Button
        size="sm"
        tone="quiet"
        className="touch-hit shrink-0 whitespace-nowrap"
        icon="retry"
        disabled={busy || cooling}
        onClick={() => void check()}
      >
        {t(busy ? "ui-modelpanel.quota_checking" : "ui-modelpanel.quota_check_now")}
      </Button>
    </div>
  );
}
