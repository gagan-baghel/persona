import { parseRetryAPIError } from "../../lib/api-errors";
import type { RunStep } from "../../lib/run-step";
import { toolDisplayName } from "../../lib/turns";
import type { SessionLive } from "../../lib/types";
import { formatNumber, t } from "../../i18n";

const EDIT_TOOLS = new Set(["Edit", "Write", "MultiEdit", "NotebookEdit", "apply_patch"]);
const READ_TOOLS = new Set(["Read", "NotebookRead"]);
const SEARCH_TOOLS = new Set(["Grep", "Glob", "LS"]);
const START: RunStep = { kind: "start" };

/** The left side's words, and whether they say the context is being compacted (cindy's Layers mark). `plain`: the
 *  Persona conversation's everyday words, which never name a tool. */
export function statusWords(live: SessionLive | null, step: RunStep = START, plain = false): { text: string; compacting: boolean } {
  if (live?.verb && /^compact/i.test(live.verb)) return { text: plain ? t("chat-runningstatusbar.organizing") : t("chat-runningstatusbar.compacting"), compacting: true };
  return { text: live?.thinking ? t("chat-runningstatusbar.thinking") : (plain ? plainWord : agentWord)(step), compacting: false };
}

function agentWord(step: RunStep): string {
  switch (step.kind) {
    case "streaming":
      return t("chat-runningstatusbar.generating");
    case "text":
    case "after":
      return t("chat-runningstatusbar.working");
    case "tool": {
      const tool = step.tool ?? "";
      if (EDIT_TOOLS.has(tool)) return t("chat-runningstatusbar.editing_files");
      if (tool === "WebSearch") return t("chat-runningstatusbar.searching_web");
      if (step.spawning) return t("chat-runningstatusbar.spawning_agent");
      return t("chat-runningstatusbar.running_tool", { tool: toolDisplayName(tool) });
    }
    default:
      return t("chat-runningstatusbar.thinking");
  }
}

/** cindy's plain phases (publicToolPhase): only what everyone can follow, nothing of the tool or its target. */
function plainWord(step: RunStep): string {
  switch (step.kind) {
    case "streaming":
      return t("chat-runningstatusbar.replying");
    case "text":
    case "after":
      return t("chat-runningstatusbar.processing");
    case "tool": {
      const tool = step.tool ?? "";
      if (READ_TOOLS.has(tool)) return t("chat-runningstatusbar.reading_files");
      if (EDIT_TOOLS.has(tool)) return t("chat-runningstatusbar.updating_files");
      if (SEARCH_TOOLS.has(tool)) return t("chat-runningstatusbar.searching_files");
      if (tool === "WebSearch") return t("chat-runningstatusbar.searching_web");
      if (tool === "WebFetch") return t("chat-runningstatusbar.reading_web");
      return t("chat-runningstatusbar.processing");
    }
    default:
      return t("chat-runningstatusbar.thinking");
  }
}

/** A model retry's words, or null when the line is no retry: the attempt out of the maximum when the runtime knows it
 *  ("Retrying 2/10 · …"), else which retry this is ("Retrying (#1) · …"; agy does not say how many it makes, #30411).
 *  The reason is always the everyday one, never the raw error. */
export function retryWords(live: SessionLive | null | undefined): string | null {
  const attempt = live?.retry_attempt ?? 0;
  if (!live?.retry_error || !(attempt > 0)) return null;
  const reason = parseRetryAPIError(live.retry_error)?.reason ?? t("lib-api-errors.failed");
  const max = live.retry_max ?? 0;
  if (max > 0) return t("chat-runningstatusbar.retrying", { attempt: formatNumber(attempt), max: formatNumber(max), reason });
  return t("chat-runningstatusbar.retrying_count", { n: formatNumber(Math.max(1, attempt - 1)), reason });
}
