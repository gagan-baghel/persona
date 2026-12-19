// "Fork from checkpoint" dialog (Labs: workspace_checkpoint_rewind): a lazy chunk opened from a message's checkpoint
// action menu. It optionally resolves an @role through the unified /model-roles catalog when collaboration_roles is on,
// takes an optional first instruction, starts a candidate worktree session and opens that new session.
import { createElement, useEffect, useRef, useState } from "react";
import { createRoot } from "react-dom/client";
import { t } from "../../i18n";
import { Button, Dialog, toast } from "../../ui/atoms";
import { roleMention } from "../../lib/collaboration-roles";
import { conversationPage } from "../../lib/conversation-page";
import { checkpointForkFailure, forkCheckpoint, type CheckpointForkRequest, type CheckpointForkResponse } from "../../lib/checkpoint-fork";
import { uuid } from "../../lib/format";
import { modelRoleKind, modelRoles, type ModelRole } from "../../lib/model-profiles";
import { navigate } from "../../lib/router";
import { refresh } from "../../lib/store";

export interface CheckpointForkDialogProps {
  open: boolean;
  onClose: () => void;
  mid: string;
  sid: string;
  turn: number;
  manager?: string;
  assistant?: boolean;
  /** True while collaboration_roles is on; the role selector then reads the unified /model-roles catalog. */
  rolesEnabled?: boolean;
  onStarted?: (response: CheckpointForkResponse) => void;
}

interface RoleOption {
  value: string;
  label: string;
}

function roleOptions(roles: Record<string, ModelRole> | undefined): RoleOption[] {
  return Object.entries(roles ?? {})
    .filter(([id, role]) => modelRoleKind(id, role) === "worker")
    .map(([id, role]) => ({
      value: `@${id}`,
      label: roleMention(role.display_name?.trim() || id),
    }));
}

export function CheckpointForkDialog({
  open,
  onClose,
  mid,
  sid,
  turn,
  manager,
  assistant,
  rolesEnabled,
  onStarted,
}: CheckpointForkDialogProps) {
  const [prompt, setPrompt] = useState("");
  const [role, setRole] = useState("");
  const [roles, setRoles] = useState<RoleOption[] | undefined>(undefined);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const idempotencyKey = useRef("");
  if (!idempotencyKey.current) idempotencyKey.current = uuid();

  useEffect(() => {
    if (!open || !rolesEnabled) return;
    const controller = new AbortController();
    let active = true;
    void modelRoles(manager, { signal: controller.signal })
      .then((catalog) => {
        if (active) setRoles(roleOptions(catalog?.roles));
      })
      .catch(() => {
        if (active) setRoles([]);
      });
    return () => {
      active = false;
      controller.abort();
    };
  }, [open, rolesEnabled, manager]);

  const confirm = async () => {
    if (busy || turn <= 0) return;
    setBusy(true);
    setError("");
    try {
      const body: CheckpointForkRequest = { turn, idempotency_key: idempotencyKey.current };
      if (role) body.role = role;
      if (prompt.trim()) body.prompt = prompt.trim();
      const response = await forkCheckpoint(mid, sid, body);
      onClose();
      if (onStarted) {
        onStarted(response);
        return;
      }
      const candidate = response.session?.session_id || response.fork.candidate_session_id;
      void refresh().catch(() => {});
      if (candidate) {
        navigate(assistant ? conversationPage(candidate, mid, manager) : { name: "session", mid, sid: candidate });
      }
      toast(t("rewind.fork_started"), "ok");
    } catch (e) {
      setError(checkpointForkFailure(e));
    } finally {
      setBusy(false);
    }
  };

  const close = () => {
    if (!busy) onClose();
  };

  return (
    <Dialog
      open={open}
      onClose={close}
      title={t("rewind.fork_dialog_title")}
      width={480}
      footer={
        <>
          {/* dismisses the fork dialog without starting a candidate */}
          <Button tone="quiet" disabled={busy} onClick={close}>{t("common.cancel")}</Button>
          {/* starts the candidate worktree session from the chosen checkpoint */}
          <Button tone="primary" busy={busy} disabled={turn <= 0} onClick={() => void confirm()}>
            {t("rewind.fork_submit")}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3">
        <p className="text-meta leading-relaxed text-ink-2">{t("rewind.fork_dialog_description", { turn })}</p>
        {rolesEnabled && (roles === undefined || roles.length > 0) && (
          <label className="flex flex-col gap-1 text-label text-ink-2">
            <span className="font-medium">{t("rewind.fork_role_label")}</span>
            <select
              value={role}
              disabled={busy || roles === undefined}
              onChange={(event) => setRole(event.target.value)}
              className="min-w-0 max-w-full rounded-control border border-line-strong bg-page px-2.5 py-2 text-sm text-ink disabled:opacity-50"
            >
              {roles === undefined
                ? createElement("option", { value: "" }, t("common.loading"))
                : createElement("option", { value: "" }, t("rewind.fork_role_inherit"))}
              {(roles ?? []).map((option) => createElement("option", { key: option.value, value: option.value }, option.label))}
            </select>
          </label>
        )}
        <label className="flex flex-col gap-1 text-label text-ink-2">
          <span className="font-medium">{t("rewind.fork_prompt_label")}</span>
          <textarea
            rows={3}
            value={prompt}
            disabled={busy}
            onChange={(event) => setPrompt(event.target.value)}
            placeholder={t("rewind.fork_prompt_placeholder")}
            className="min-h-20 w-full resize-y rounded-control border border-line-strong bg-page px-2.5 py-2 text-sm text-ink placeholder:text-ink-3 disabled:opacity-50"
          />
        </label>
        {error && <p role="alert" className="text-label break-words text-red">{error}</p>}
      </div>
    </Dialog>
  );
}

/** Opens the fork dialog over the page in its own chunk; the dialog and its host are removed once it closes. */
export function openCheckpointForkDialog(props: Omit<CheckpointForkDialogProps, "open" | "onClose">) {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  function Host() {
    const [open, setOpen] = useState(true);
    useEffect(() => {
      if (open) return;
      const gone = setTimeout(() => {
        root.unmount();
        host.remove();
      }, 400);
      return () => clearTimeout(gone);
    }, [open]);
    return createElement(CheckpointForkDialog, { open, onClose: () => setOpen(false), ...props });
  }
  root.render(createElement(Host));
}
