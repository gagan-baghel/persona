// Pure Cron / command summary formatter shared by RunningStatusBar and lazy QueuePanel (#21108) without
// pulling RunningStatusBar's live hub subscriptions into QueuePanel's dependency graph.
import { t } from "../../i18n";

const CRON_WHAT = /^Cron:\s*([^\r\n]+?)(?:,\s*Prompt:\s*([\s\S]*))?$/i;

function formatCronSchedule(expr: string): string {
  const parts = expr.trim().split(/\s+/);
  if (parts.length !== 5) return "";
  const [min, hour, dom, mon, dow] = parts;
  if (dom !== "*" || mon !== "*" || dow !== "*") return "";
  const everyMin = /^\*\/(\d+)$/.exec(min);
  if (everyMin && hour === "*") {
    const count = Number(everyMin[1]);
    if (count > 0) return t("chat-runningstatusbar.every_minutes", { count });
  }
  if (min === "*" && hour === "*") return t("chat-runningstatusbar.every_minutes", { count: 1 });
  if (min === "0" && hour === "*") return t("chat-runningstatusbar.hourly");
  const everyHour = /^\*\/(\d+)$/.exec(hour);
  if (min === "0" && everyHour) {
    const count = Number(everyHour[1]);
    if (count === 1) return t("chat-runningstatusbar.hourly");
    if (count > 0) return t("chat-runningstatusbar.every_hours", { count });
  }
  if (/^\d{1,2}$/.test(min) && /^\d{1,2}$/.test(hour)) {
    const h = Number(hour);
    const m = Number(min);
    if (h >= 0 && h <= 23 && m >= 0 && m <= 59) {
      return t("chat-runningstatusbar.daily_at", { time: `${String(h).padStart(2, "0")}:${String(m).padStart(2, "0")}` });
    }
  }
  return "";
}

/** Cleans raw `Cron: ..., Prompt: ...` strings into a concise single-line summary. */
export function formatBackgroundWhat(raw: string): string {
  const trimmed = raw.trim();
  const match = CRON_WHAT.exec(trimmed);
  if (!match) return raw;
  const schedule = formatCronSchedule(match[1]);
  const prompt = (match[2] ?? "").replace(/\s+/g, " ").trim();
  if (schedule && prompt) return `${schedule} · ${prompt}`;
  if (prompt) return prompt;
  if (schedule) return schedule;
  return match[1].trim();
}
