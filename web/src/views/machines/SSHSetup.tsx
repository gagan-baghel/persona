import { Suspense } from "react";
import { t } from "../../i18n";
import { lazyPage } from "../../lib/lazy-page";
import { cx, Spinner } from "../../ui/atoms";
import { DisclosureBody, DisclosureHeader } from "../../ui/DisclosureSection";
import { OverlayBoundary } from "../LazyOverlay";

export interface SSHSetupInput {
  ssh_host: string;
  name?: string;
  id?: string;
}

export interface SSHSetupActions {
  test: (host: string, signal: AbortSignal) => Promise<unknown>;
  add: (input: SSHSetupInput, signal: AbortSignal) => Promise<unknown>;
  errorText: (error: unknown) => string;
  onAdded: () => void;
  ownerName?: string;
}

const SSHSetupForm = lazyPage(() => import("./SSHSetupForm").then((m) => m.SSHSetupForm));

export function SSHSetup({ open, onToggle, className, ...actions }: SSHSetupActions & {
  open: boolean;
  onToggle: (open: boolean) => void;
  className?: string;
}) {
  return (
    <div className={cx("rounded-control bg-inset px-3", className)} data-ssh-setup>
      <DisclosureHeader open={open} onToggle={() => onToggle(!open)} className="flex min-h-11 w-full min-w-0 items-center gap-2 rounded-control text-label font-medium text-ink">
        {t("machines-ssh.advanced")}
      </DisclosureHeader>
      {/* lazy: the form's own chunk loads only once Advanced is opened */}
      <DisclosureBody open={open} lazy>
        <OverlayBoundary open={open} onClose={() => onToggle(false)}>
          <Suspense fallback={<div className="pb-3" role="status" aria-label={t("machines-ssh.loading")}><Spinner /></div>}>
            <SSHSetupForm {...actions} />
          </Suspense>
        </OverlayBoundary>
      </DisclosureBody>
    </div>
  );
}
