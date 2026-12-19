// Overview: the morning glance before work (docs/web/web.md "Overview"). One sentence of what got done since yesterday and
// what today holds; on the left the day as a story (cross-direction owner decisions when any wait, since yesterday, to follow
// up, today by the clock), on the right the computers, the tokens, the knowledge base and Persona's own running, with the
// extensions' cards; Arrange moves and hides those (lib/overview-cards.ts). Everything is read from what the hub already
// sends (lib/morning.ts).
import { Suspense, useEffect, useMemo, useRef, useState } from "react";
import { formatDate, t } from "../i18n";
import { tRich } from "../i18n/rich";
import { isPending, machineErrorText } from "../lib/add-computer";
import { api } from "../lib/api";
import { classifyConnection } from "../lib/connection-failure";
import { useScopedAgentSessions, useScopedInteractions, useScopedMachines, useScopedTodos } from "../lib/current-assistant";
import { loadFeed, loadToday, useFeed, type TodayBody } from "../lib/feed";
import { homeNeedsYouDecisions, partitionDecisionTodos } from "../lib/home-needs-you";
import { homeTasks } from "../lib/home-tasks";
import { lazyPage } from "../lib/lazy-page";
import { disconnectExpected } from "../lib/machine-connection-state";
import { stampedHeaders, chosenManager } from "../lib/manager-choice";
import { agendaRows, briefConversations, followRows, latestBrief, recapRows } from "../lib/morning";
import { href, onLinkClick } from "../lib/router";
import type { Task } from "../lib/routines";
import { useScrollMemory } from "../lib/scroll-memory";
import { useStore, withTaskRows } from "../lib/store";
import { userCards } from "../lib/supervisor-held";
import { makeSessionLookup } from "../lib/todos";
import type { Machine } from "../lib/types";
import { usePublicUIPlacements } from "../lib/ui-placements-client";
import { NARROW, useMedia } from "../lib/viewport";
import { cx, IconButton, useNow } from "../ui/atoms";
import { Icon } from "../ui/icons";
import { OverviewArrangeButton } from "./extensions/ExtensionPlaces";
import { OVERVIEW_FOLLOW_ALL, projectOverviewHeader } from "./overview-header-placements";
import { OverviewBody, type OverviewSections } from "./OverviewBody";
import { Rule } from "./overview/MorningParts";
// Keep the existing routines chunk in its original position in the first-screen preload map.
import { Computers, Knowledge, PersonaRunning, Tokens } from "./overview/MorningSystem";
import { FollowUps, Today, Yesterday } from "./overview/MorningStory";
import { AttentionCard } from "./overview/attention/AttentionCard.lazy";
import { OverviewDigest } from "./overview/digest/OverviewDigest";

const SupervisorProgress = lazyPage(() => import("./overview/SupervisorProgress").then((m) => m.default));

const OverviewNeedsYouDecisions = lazyPage(() => import("./OverviewNeedsYouDecisions").then((m) => m.default));
const DecisionRevalidationGroup = lazyPage(() => import("./OverviewNeedsYouDecisions").then((m) => m.DecisionRevalidationGroup));

function greeting(now: Date) {
  const h = now.getHours();
  return h < 5 ? t("home.greeting_late") : h < 11 ? t("home.greeting_morning") : h < 13 ? t("home.greeting_noon") : h < 18 ? t("home.greeting_afternoon") : t("home.greeting_evening");
}

/** The assistant's routines (GET /assistant/tasks), read when Overview opens and every five minutes after. */
function useRoutines(): Task[] | null {
  const [tasks, setTasks] = useState<Task[] | null>(null);
  useEffect(() => {
    let alive = true;
    const read = () => void api<{ tasks: Task[] }>("/assistant/tasks", { headers: stampedHeaders(chosenManager() ?? undefined) }).then((r) => { if (alive) setTasks(r.tasks ?? []); }, () => { if (alive) setTasks((x) => x ?? []); });
    read();
    const every = setInterval(read, 5 * 60_000);
    return () => {
      alive = false;
      clearInterval(every);
    };
  }, []);
  return tasks;
}

export function Home({ onToggleSidebar }: { onToggleSidebar: () => void }) {
  const nowMs = useNow(60_000);
  const now = new Date(nowMs);
  const machines = useScopedMachines();
  const todos = useScopedTodos();
  const agentSessions = useScopedAgentSessions();
  const taskRows = useStore((s) => s.taskRows);
  const interactions = useScopedInteractions();
  const ownerInteractions = useMemo(() => userCards(interactions), [interactions]);
  const decisionTodos = useMemo(() => homeNeedsYouDecisions(todos, ownerInteractions), [todos, ownerInteractions]);
  // Split the same selected rows into urgent current decisions and a lower revalidation group. Nothing is removed
  // or closed; the partition only changes presentation and the urgent count.
  const decisionGroups = useMemo(() => partitionDecisionTodos(decisionTodos, nowMs), [decisionTodos, nowMs]);
  const currentDecisions = decisionGroups.current;
  const recheckDecisions = decisionGroups.recheck;
  // An Agent's question already contributes to the interaction count. Only current (fresh) decisions feed the
  // headline; stale/expired-source rows have their own separate revalidation count.
  const needs = ownerInteractions.length + currentDecisions.filter((todo) => todo.view?.reason !== "agent_asks").length;
  const routines = useRoutines();
  const main = useStore((s) => s.assistant?.main);

  // the briefing routines' chats hold this morning's brief; the main chat holds today's card (made on the first ask)
  const briefChats = useMemo(() => briefConversations(routines ?? []), [routines]);
  const briefKey = briefChats.join("\n");
  useEffect(() => {
    for (const c of briefKey ? briefKey.split("\n") : []) void loadFeed(c);
  }, [briefKey]);
  useEffect(() => {
    if (main) void loadToday(main);
  }, [main]);
  const feeds = useFeed((s) => s.feeds);
  const brief = latestBrief(briefChats.map((c) => feeds[c]), now.getTime());
  const todayDate = now.toLocaleDateString("sv");
  const today = (main ? feeds[main] : undefined)?.findLast((it) => it.kind === "today" && (it.body as TodayBody | undefined)?.date === todayDate)?.body as TodayBody | undefined;

  const tasks = useMemo(() => homeTasks(todos, withTaskRows(makeSessionLookup(agentSessions), taskRows), Number.MAX_SAFE_INTEGER).rows, [todos, agentSessions, taskRows]);
  const recap = useMemo(() => recapRows(brief, today), [brief, today]);
  const follow = useMemo(() => followRows(tasks, now), [tasks, todayDate]); // eslint-disable-line react-hooks/exhaustive-deps -- by the day
  const agenda = agendaRows(today, todos, routines ?? [], now);

  const scroller = useRef<HTMLDivElement>(null);
  useScrollMemory(scroller, "/overview");
  const [arranging, setArranging] = useState(false);
  const publicPlacements = usePublicUIPlacements();
  const narrow = useMedia(NARROW);
  const overviewHeaderPlacement = useMemo(
    () => projectOverviewHeader(publicPlacements, narrow ? "compact" : "regular"),
    [publicPlacements, narrow],
  );

  const done = recap.filter((r) => r.ok).length;
  const failed = recap.length - done;
  const meetings = agenda.filter((r) => r.kind === "meeting").length;
  const pressing = failed > 0 || currentDecisions.length > 0 || follow.rows.some((r) => r.due === "today" || r.due === "overdue");
  // the page's light takes the colour of what matters most this morning: something to see to, else all calm
  const glow = pressing ? "var(--attention)" : "var(--green)";

  const sections: OverviewSections = {
    computers: machines.length > 0 && <Computers machines={machines} offlineText={offlineLine} />,
    tokens: <Tokens />,
    knowledge: <Knowledge />,
    persona: <PersonaRunning routines={routines} now={now} />,
  };

  return (
    <div className="flex h-full flex-col" style={{ background: `radial-gradient(1000px 360px at 8% -10%, color-mix(in srgb, ${glow} 12%, transparent), transparent 72%)` }}>
      <header className="flex h-14 shrink-0 items-center gap-2 px-3 sm:px-4">
        {/* keeps the sidebar reachable on narrow Overview screens */}
        <IconButton icon="sidebar" label={t("home.sidebar")} onClick={onToggleSidebar} className="lg:hidden" />
        <span className="flex-1" />
        <a
          data-overview-notifications-link
          data-ui-protected="true"
          href={href({ name: "inbox", view: "history" })}
          onClick={(e) => onLinkClick(e, { name: "inbox", view: "history" })}
          className="inline-flex h-8 items-center gap-1.5 rounded-control bg-field px-2.5 text-label font-medium text-ink-2 transition-colors hover:bg-hover hover:text-ink"
        >
          <Icon name="bell" size={14} stroke={2.1} className="shrink-0" />
          <span>{t("notifications.entry_link")}</span>
        </a>
        <OverviewArrangeButton on={arranging} onClick={() => setArranging((on) => !on)} />
      </header>
      <div ref={scroller} className="min-h-0 flex-1 overflow-y-auto">
        <div className="mx-auto flex max-w-6xl flex-col px-5 pt-2 pb-16 sm:px-10">
          <Headline greeting={greeting(now)} date={now} done={done} meetings={meetings} follow={follow.rows.length} failed={failed} needs={needs} />
          <div className="grid gap-x-10 gap-y-10 lg:grid-cols-5">
            <div className="flex min-w-0 flex-col gap-10 lg:col-span-3">
              {decisionTodos.length > 0 && (
                <section data-overview-needs-you>
                  <Rule
                    title={t("lib-state-labels.needs_you")}
                    count={currentDecisions.length}
                    tone="text-status-needs-ink"
                    link={overviewHeaderPlacement.showFollowAll ? { to: { name: "todos" }, label: t("overview-morning.follow_all"), placementId: OVERVIEW_FOLLOW_ALL } : undefined}
                  />
                  <div className="flex flex-col gap-1.5">
                    <Suspense fallback={null}>
                      {currentDecisions.length > 0 && (
                        <OverviewNeedsYouDecisions todos={currentDecisions} interactions={ownerInteractions} />
                      )}
                      {recheckDecisions.length > 0 && (
                        <DecisionRevalidationGroup todos={recheckDecisions} interactions={ownerInteractions} />
                      )}
                    </Suspense>
                  </div>
                </section>
              )}
              <Yesterday rows={recap} fromBrief={Boolean(brief)} />
              <FollowUps rows={follow.rows} moreOverdue={follow.moreOverdue} showFollowAll={overviewHeaderPlacement.showFollowAll} />
              <Today rows={agenda} now={now} />
            </div>
            <div className="@container flex min-w-0 flex-col gap-10 lg:col-span-2 lg:border-l lg:border-line lg:pl-10">
              <OverviewBody editing={arranging} onDone={() => setArranging(false)} sections={sections} />
            </div>
          </div>
          <Suspense fallback={null}><SupervisorProgress /></Suspense>
          <OverviewDigest />
          <Suspense fallback={null}>
            <AttentionCard />
          </Suspense>
        </div>
      </div>
    </div>
  );
}

/** The page's sentence: what got done since yesterday, today's meetings and what to follow up (the numbers in their
 *  colours), or a calm start; under it, what did not go through and how much waits in the main chat. */
function Headline({ greeting, date, done, meetings, follow, failed, needs }: { greeting: string; date: Date; done: number; meetings: number; follow: number; failed: number; needs: number }) {
  const n = (count: number, tone: string) => <span className={tone}>{count}</span>;
  const parts = [
    done > 0 && tRich("overview-morning.head_done", { count: done, n: n(done, "text-green") }),
    meetings > 0 && tRich("overview-morning.head_meetings", { count: meetings, n: n(meetings, "text-accent") }),
    follow > 0 && tRich("overview-morning.head_follow", { count: follow, n: n(follow, "text-attention") }),
  ].filter((x) => x !== false);
  const mainChat = { name: "persona" as const };
  return (
    <div className="mb-10">
      <p className="text-meta text-ink-3">{greeting} · {formatDate(date, { month: "long", day: "numeric", weekday: "long" })}</p>
      <h1 className="mt-1.5 text-2xl leading-snug font-semibold tracking-tight text-ink">
        {parts.length ? parts.map((p, i) => <span key={i}>{i > 0 && t("overview-morning.head_separator")}{p}</span>) : t("overview-morning.head_quiet")}
      </h1>
      {(failed > 0 || needs > 0) && (
        <div className="mt-3 flex flex-wrap gap-x-5 gap-y-1.5 text-meta text-ink-2">
          {failed > 0 && <span className="inline-flex items-center gap-1.5"><Icon name="x" size={13} stroke={2.6} className="text-red" />{t("overview-morning.failed", { count: failed })}</span>}
          {needs > 0 && (
            <a href={href(mainChat)} onClick={(e) => onLinkClick(e, mainChat)} className={cx("inline-flex items-center gap-1.5 hover:text-ink")}>
              <span aria-hidden className="size-1.5 rounded-full bg-status-needs" />
              {t("overview-morning.needs", { count: needs })}
              <Icon name="arrowRight" size={12} stroke={2.2} />
            </a>
          )}
        </div>
      )}
    </div>
  );
}

/** An offline computer's line (#4038): waiting to be confirmed, the hub's error_code in our words, a planned restart,
 *  then the plain reason from the error text (#3633); else the raw error or "Offline". */
export function offlineLine(m: Machine): string {
  if (isPending(m)) return t("machines.never_connected");
  const coded = machineErrorText(m.error_code);
  if (coded) return coded;
  if (disconnectExpected(m)) return t("machines.waiting_node");
  return classifyConnection(m)?.title ?? (m.error || t("home.offline"));
}
