// Settings › Labs "Multi-role orchestration & workspace": live Before / After miniatures beside the three switches
// (docs/design/PRINCIPLES.md, "Visual and layout switches"). Both sides are drawn in code from design-system tokens,
// with no image asset; the side the switch currently selects is ringed and marked current. The component is imported
// only by the lazily loaded Labs page, so its code and copy add nothing to the first screen. Nothing moves, so reduced
// motion needs nothing of its own.
import type { ReactNode } from "react";
import { t } from "../../i18n";
import { cx } from "../../ui/atoms";
import { Icon, type IconName } from "../../ui/icons";

export type CollaborationWorkspacePreviewField =
  | "collaboration_roles"
  | "workspace_checkpoint_rewind"
  | "worktree_build_cache";

const FRAME = "mt-2 rounded-control border border-line bg-inset p-2.5 text-submeta leading-snug text-ink-2";
const SIDES = { gridTemplateColumns: "repeat(auto-fit, minmax(min(100%, 14rem), 1fr))" };

function Side({ label, option, current, children }: { label: string; option: "before" | "after"; current: boolean; children: ReactNode }) {
  return (
    <div
      data-preview-side={current ? "current" : undefined}
      data-preview-option={option}
      aria-current={current ? "true" : undefined}
      className={cx("flex min-w-0 flex-col gap-1.5 rounded-control bg-surface p-2", current ? "ring-1 ring-accent" : "border border-line")}
    >
      <span className={cx("text-submeta font-medium", current ? "text-accent-ink" : "text-ink-3")}>{label}</span>
      <div className="min-w-0">{children}</div>
    </div>
  );
}

function Stage({ name, state }: { name: string; state: "done" | "active" | "waiting" }) {
  return (
    <span className={cx("inline-flex min-w-0 max-w-full items-center gap-1 rounded-chip border px-1 py-0.5 text-submeta font-medium",
      state === "active" ? "border-accent/40 bg-accent-tint/50 text-ink" : "border-line bg-surface text-ink-2")}>
      <span className="min-w-0 break-words">{name}</span>
      {state === "done" && <Icon name="check" size={10} className="shrink-0 text-green" aria-hidden />}
      {state === "active" && <span className="size-1.5 shrink-0 rounded-full bg-accent" aria-hidden />}
      {state === "waiting" && <Icon name="circle" size={7} className="shrink-0 text-ink-3" aria-hidden />}
    </span>
  );
}

function RolesVisual({ after }: { after: boolean }) {
  if (!after) {
    return (
      <div className="flex min-w-0 flex-col gap-1.5">
        <div className="flex min-w-0 items-center gap-2 rounded-control border border-line bg-inset p-1.5">
          <span className="flex size-6 shrink-0 items-center justify-center rounded-full bg-surface text-ink-3">
            <Icon name="agent" size={13} aria-hidden />
          </span>
          <span className="min-w-0">
            <span className="block break-words text-meta font-medium text-ink">{t("settings-labs.collaboration_roles_preview_single_agent")}</span>
            <span className="block break-words text-ink-3">{t("settings-labs.collaboration_roles_preview_single_run")}</span>
          </span>
        </div>
        <span className="h-1 w-full rounded-full bg-ink-3/20" aria-hidden />
      </div>
    );
  }
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <div className="flex min-w-0 flex-wrap items-center gap-x-1 gap-y-1 rounded-control border border-line bg-inset p-1.5 text-submeta">
        <Stage name="@codeinsight" state="done" />
        <span className="inline-flex min-w-0 items-center gap-1">
          <Icon name="arrow-right" size={10} className="shrink-0 text-ink-3" aria-hidden />
          <Stage name="@dev" state="active" />
        </span>
        <span className="inline-flex min-w-0 items-center gap-1">
          <Icon name="arrow-right" size={10} className="shrink-0 text-ink-3" aria-hidden />
          <Stage name="@review" state="waiting" />
        </span>
      </div>
      <div className="flex flex-wrap gap-1">
        <span className="rounded-full border border-line bg-surface px-1.5 py-0.5 text-ink-2">{t("settings-labs.collaboration_roles_preview_handoff")}</span>
        <span className="rounded-full border border-line bg-surface px-1.5 py-0.5 text-ink-2">{t("settings-labs.collaboration_roles_preview_rework")}</span>
      </div>
    </div>
  );
}

function MenuRow({ icon, text, highlight = false }: { icon: IconName; text: string; highlight?: boolean }) {
  return (
    <span className={cx("flex min-w-0 items-start gap-1.5 rounded-chip px-1.5 py-1 text-meta", highlight ? "bg-accent-tint/50 text-ink" : "bg-surface text-ink-2")}>
      <Icon name={icon} size={12} className={cx("mt-0.5 shrink-0", highlight ? "text-accent-ink" : "text-ink-3")} aria-hidden />
      <span className="min-w-0 break-words">{text}</span>
    </span>
  );
}

function CheckpointVisual({ after }: { after: boolean }) {
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <div className="flex min-w-0 flex-col gap-1 rounded-control border border-line bg-inset p-1.5">
        <span className="text-submeta font-medium text-ink-3">{t("settings-labs.checkpoint_rewind_preview_title")}</span>
        <MenuRow icon="message-circle" text={t("settings-labs.checkpoint_rewind_preview_conversation")} />
        {after && <MenuRow icon="rotate-ccw" text={t("settings-labs.checkpoint_rewind_preview_files")} highlight />}
      </div>
      {after && <p className="min-w-0 break-words text-ink-3">{t("settings-labs.checkpoint_rewind_preview_snapshot")}</p>}
    </div>
  );
}

function WorktreeVisual({ after }: { after: boolean }) {
  const card = (label: string) => (
    <div className="flex min-w-0 flex-col gap-1 rounded-control border border-line bg-inset p-1.5">
      <span className="flex min-w-0 items-start gap-1 text-meta font-medium text-ink">
        <Icon name="git-branch" size={12} className="mt-0.5 shrink-0 text-ink-3" aria-hidden />
        <span className="min-w-0 break-words">{label}</span>
      </span>
      {!after && (
        <span className="flex min-w-0 flex-col gap-1">
          <span className="h-1 w-full rounded-full bg-ink-3/20" aria-hidden />
          <span className="min-w-0 break-words text-ink-3">{t("settings-labs.worktree_build_cache_preview_cold_build")}</span>
        </span>
      )}
    </div>
  );
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <div className="grid min-w-0 grid-cols-2 gap-1.5">
        {card(t("settings-labs.worktree_build_cache_preview_worktree_a"))}
        {card(t("settings-labs.worktree_build_cache_preview_worktree_b"))}
      </div>
      {after && (
        <>
          <div className="flex justify-center text-ink-3"><Icon name="arrow-down" size={12} aria-hidden /></div>
          <div className="flex min-w-0 items-start gap-1.5 rounded-control border border-accent/40 bg-accent-tint/50 p-1.5 text-meta text-ink">
            <Icon name="database" size={12} className="mt-0.5 shrink-0 text-accent-ink" aria-hidden />
            <span className="min-w-0 break-words">{t("settings-labs.worktree_build_cache_preview_shared_cache")}</span>
          </div>
        </>
      )}
    </div>
  );
}

function visual(field: CollaborationWorkspacePreviewField, after: boolean): ReactNode {
  switch (field) {
    case "collaboration_roles": return <RolesVisual after={after} />;
    case "workspace_checkpoint_rewind": return <CheckpointVisual after={after} />;
    case "worktree_build_cache": return <WorktreeVisual after={after} />;
  }
}

export function CollaborationWorkspacePreview({ field, on }: { field: CollaborationWorkspacePreviewField; on: boolean }) {
  const labels = field === "workspace_checkpoint_rewind"
    ? [t("settings-labs.checkpoint_rewind_preview_before"), t("settings-labs.checkpoint_rewind_preview_after")]
    : [t("settings-labs.graph_preview_before"), t("settings-labs.graph_preview_after")];
  return (
    <div className={FRAME} data-settings-preview={field} data-preview-value={on ? "on" : "off"}>
      <p className="mb-1.5 font-medium">{t("settings-labs.preview")}</p>
      <div className="grid gap-2" style={SIDES}>
        {[false, true].map((after) => (
          <Side key={String(after)} label={labels[after ? 1 : 0]} option={after ? "after" : "before"} current={after === on}>
            {visual(field, after)}
          </Side>
        ))}
      </div>
    </div>
  );
}
