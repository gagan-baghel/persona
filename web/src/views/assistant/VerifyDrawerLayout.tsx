import type { ReactNode } from "react";

export function VerifyDrawerLayout({ children, actions, footerStart }: { children: ReactNode; actions: ReactNode; footerStart?: ReactNode }) {
  return <div data-verify-drawer-scroll className="min-h-0 grow overflow-y-auto overscroll-contain">
    <div className="flex min-w-0 flex-col gap-2 p-3 sm:gap-3">{children}</div>
    <div data-verify-drawer-actions className="sticky bottom-0 z-1 flex flex-wrap items-center justify-end gap-2 border-t border-line bg-surface px-3 py-2">
      {footerStart && <div data-verify-drawer-footer-start className="mr-auto flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2 empty:hidden">
        {footerStart}
      </div>}
      <div className="ml-auto flex shrink-0 items-center gap-2">{actions}</div>
    </div>
  </div>;
}
