// A page that fails to render does not take the app down (#1996): the pages that load on demand can fail to load, the
// usual way being a hub redeployed under an open page (the old hashed chunk is gone). That one reloads the page once
// (it comes back with the new chunks); anything else, or a second time, shows what went wrong with a way to retry.
import { Component, type ErrorInfo, type ReactNode } from "react";
import { Button } from "../ui/atoms";
import { t } from "../i18n";
import { reportBoundary } from "../lib/error-hook";
import { isChunkError, reloadClearingShell, reloadForStaleChunk, reloadPage, reloadsFor } from "../lib/chunk-recovery";

export { isChunkError, reloadForStaleChunk, reloadPage, reloadsFor };

export class PageBoundary extends Component<{ children: ReactNode; page: string }, { error: unknown }> {
  state = { error: null as unknown };

  static getDerivedStateFromError(error: unknown) {
    return { error };
  }

  componentDidCatch(error: unknown, info: ErrorInfo) {
    if (reloadForStaleChunk(error)) return;
    // shown to the user: a render crash (fatal), or a chunk that still would not load after the reload (warning). The
    // first chunk failure, which only reloads, is the expected cost of a redeploy and not reported.
    reportBoundary(error, "page_boundary", isChunkError(error), info.componentStack);
  }

  componentDidUpdate(prev: { page: string }) {
    // another page: the error was this page's
    if (prev.page !== this.props.page && this.state.error) this.setState({ error: null });
  }

  render() {
    if (!this.state.error) return this.props.children;
    const chunk = isChunkError(this.state.error);
    return (
      <div role="alert" className="flex h-full flex-col items-center justify-center gap-3 px-6 text-center">
        <p className="text-[14px] font-medium text-ink">{chunk ? t("pageboundary.chunk_title") : t("pageboundary.error_title")}</p>
        <p className="max-w-[320px] text-[12.5px] text-ink-3">{chunk ? t("pageboundary.chunk_body") : t("pageboundary.error_body")}</p>
        <Button onClick={() => reloadClearingShell()}>{t("pageboundary.reload")}</Button>
      </div>
    );
  }
}
