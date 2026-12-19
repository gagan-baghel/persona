// Persona's profile (/assistant), opened from the main conversation and conversation menus.
import { lazy, Suspense, useEffect, useMemo, useState, useSyncExternalStore, type ReactNode } from "react";
import { api, credentialOwner, subscribeCredentialOwner } from "../../lib/api";
import { conversationPage } from "../../lib/conversation-page";
import { stampedHeaders, useChosenManager, useShownManager } from "../../lib/manager-choice";
import { managerOf, useRoster, type Manager } from "../../lib/managers";
import { href, navigate, type Route } from "../../lib/router";
import { dayLabel, hm, nextRun, untilLabel, upcoming, type Task, type Upcoming } from "../../lib/routines";
import { onHubEvent, useStore } from "../../lib/store";
import { IconButton, Loading, Pill, useNow, type PillTone } from "../../ui/atoms";
import { Icon, type IconName } from "../../ui/icons";
import { AssistantSettings } from "../settings/AssistantSettings";
import { Group } from "../settings/SettingsParts";
import { lazyDialog } from "../LazyOverlay";
import { PersonaAvatar, usePersona } from "./Persona";
import { PersonaPicker } from "./PersonaPicker";
import { t } from "../../i18n";
import { stateName } from "../../lib/state-labels";
import { useScopedMachines } from "../../lib/current-assistant";
import { useReviewsUnread } from "../../sharing/review-unread";
import { BASE } from "../../lib/base";
import type { ProfileLinkProps } from "./ProfileAccess";

const RenameAssistantDialog = lazyDialog(() => import("./RenameAssistantDialog").then((m) => m.RenameAssistantDialog));
const ProfilePanels = lazy(() => import("./ProfilePanels").then((m) => ({ default: m.ProfilePanels })));
const ROUTINES = { name: "routines" } as const;
const COMPUTERS = { name: "machines" } as const;
const SETTINGS = { name: "settings" } as const;
const ROW = "flex min-h-11 items-center gap-3 px-4 py-2.5 text-left focus-visible:-outline-offset-2 hover:bg-hover";

function useProfileRoutines(online: boolean) {
  const manager = useChosenManager();
  const [tasks, setTasks] = useState<Task[] | null>();

  useEffect(() => {
    let request: AbortController | undefined;
    const read = () => {
      request?.abort();
      request = new AbortController();
      const { signal } = request;
      void api<{ tasks: Task[] }>("/assistant/tasks", { headers: stampedHeaders(manager ?? undefined), signal }).then(
        (reply) => { if (!signal.aborted) setTasks(reply.tasks ?? []); },
        () => { if (!signal.aborted) setTasks(null); },
      );
    };
    read();
    const off = onHubEvent("assistant_schedule", read);
    return () => { off(); request?.abort(); };
  }, [manager, online]);

  return tasks;
}

export function Profile({ onToggleSidebar }: { onToggleSidebar: () => void }) {
  const managerId = useShownManager();
  const owner = useSyncExternalStore(subscribeCredentialOwner, credentialOwner, credentialOwner);
  const hub = useStore((s) => s.mesh.find((item) => item.self)?.hub_id);
  return <ProfilePage key={JSON.stringify([owner, hub, managerId])} managerId={managerId} onToggleSidebar={onToggleSidebar} />;
}

function ProfilePage({ managerId, onToggleSidebar }: { managerId: string; onToggleSidebar: () => void }) {
  const persona = usePersona();
  const roster = useRoster();
  const manager = roster ? managerOf(roster, managerId) : null;
  const displayName = manager?.name || persona.name;
  const assistant = useStore((s) => s.assistant);
  const machine = useScopedMachines().find((m) => m.id === assistant?.machine_id);
  const online = useStore((s) => s.conn === "online");
  const managerOnline = online && manager?.online !== false;
  const working = managerOnline && (assistant?.conversations ?? []).some((c) => c.state === "working");
  const tasks = useProfileRoutines(managerOnline);
  const nowMs = useNow(30_000);
  const now = useMemo(() => new Date(nowMs), [nowMs]);
  const next = useMemo(() => upcoming((tasks ?? []).filter((task) => {
    const at = nextRun(task);
    return at !== null && at.getTime() > nowMs;
  }), 3), [tasks, nowMs]);
  const reviewsUnread = useReviewsUnread();
  const machineLabel = machine?.name
    ? t("assistant-profile.subtitle", { machine: machine.name })
    : assistant && !assistant.machine_id ? t("assistant-profile.subtitle_no_machine") : t("assistant-profile.reach_machines");
  const connection = managerOnline && machine ? t(machine.online ? "assistant-profile.online" : "assistant-profile.offline") : null;

  return (
    <div className="flex h-full flex-col">
      <header className="flex h-14 shrink-0 items-center gap-2 border-b border-line px-3 sm:px-4">
        <IconButton icon="sidebar" label={t("assistant-profile.sidebar")} onClick={onToggleSidebar} className="lg:hidden" />
        <h1 className="min-w-0 flex-1 truncate text-card-title font-semibold text-ink">{displayName}</h1>
        {assistant?.main && <IconButton icon="chat" label={t("assistant-profile.main_chat")} onClick={() => navigate(conversationPage(assistant.main!, assistant.machine_id, managerId))} />}
        <IconButton icon="gear" label={t("assistant-profile.open_settings")} onClick={() => navigate(SETTINGS)} />
      </header>
      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="mx-auto max-w-[760px] px-5 py-6 sm:px-8">
          <div className="mb-3 flex flex-col items-center gap-1 text-center">
            <PersonaAvatar size={72} className="shadow-raised" />
            <EditableAssistantName name={displayName} manager={manager} />
            <div className="flex flex-wrap justify-center gap-x-2">
              <StatusLink to={COMPUTERS} icon="machine" tone={connection && machine?.online ? "green" : undefined}>
                {machineLabel}{connection && <> · {connection}</>}
              </StatusLink>
              {working && <StatusLink to={{ name: "tasks" }} icon="loop" tone="accent">{stateName("working")}</StatusLink>}
              {next[0] && (
                <StatusLink to={ROUTINES} icon="calendar">
                  {t("assistant-profile.next_up", { day: dayLabel(next[0].at, now), time: hm(next[0].at) })}
                </StatusLink>
              )}
            </div>
          </div>

          <Suspense fallback={<Loading />}>
            <ProfilePanels
              online={online}
              managerOnline={managerOnline}
              Link={ProfileLink}
              overview={
                <>
                  <UpcomingRoutines items={next} now={now} status={tasks === undefined ? "loading" : tasks === null ? "unavailable" : "empty"} />
                  <Group>
                    <ProfileLink to={{ name: "review-center" }} className={ROW}>
                      <span className="flex size-7 shrink-0 items-center justify-center rounded-control bg-field text-ink-3">
                        <Icon name="read" size={14} />
                      </span>
                      <span className="min-w-0 flex-1">
                        <span className="block text-meta font-medium text-ink">{t("review-sharing.nav_title")}</span>
                        <span className="block text-submeta text-ink-3">{t("review-sharing.assistant_entry_desc")}</span>
                      </span>
                      {reviewsUnread > 0 && <Pill tone="accent" wrap>{t("review-sharing.unread_comments", { count: reviewsUnread })}</Pill>}
                      <Icon name="chevronRight" size={14} className="shrink-0 text-ink-3" />
                    </ProfileLink>
                  </Group>
                </>
              }
              appearance={
                <Group footer={t("assistant-profile.avatar_footer")}>
                  <PersonaPicker compact />
                </Group>
              }
              settings={
                <>
                  <Group>
                    <ProfileLink to={SETTINGS} className={ROW}>
                      <span className="flex size-7 shrink-0 items-center justify-center rounded-control bg-field text-ink-3">
                        <Icon name="gear" size={14} />
                      </span>
                      <span className="min-w-0 flex-1">
                        <span className="block text-meta font-medium text-ink">{t("assistant-profile.global_settings")}</span>
                        <span className="block text-submeta text-ink-3">{t("assistant-profile.global_settings_hint")}</span>
                      </span>
                      <Icon name="chevronRight" size={14} className="shrink-0 text-ink-3" />
                    </ProfileLink>
                  </Group>
                  <AssistantSettings bare />
                </>
              }
            />
          </Suspense>
        </div>
      </div>
    </div>
  );
}

function ProfileLink({ to, ...props }: ProfileLinkProps) {
  return (
    <a
      {...props}
      href={typeof to === "string" ? BASE + to : href(to)}
      onClick={(event) => {
        if (event.defaultPrevented || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button !== 0) return;
        event.preventDefault();
        navigate(to);
      }}
    />
  );
}

function StatusLink({ to, icon, tone, children }: { to: Route; icon: IconName; tone?: PillTone; children: ReactNode }) {
  return (
    <ProfileLink to={to} className="flex min-h-11 min-w-0 max-w-full items-center rounded-full hover:underline">
      <Pill tone={tone} wrap className="gap-1">
        <Icon name={icon} size={12} className="shrink-0" />
        {children}
      </Pill>
    </ProfileLink>
  );
}

function UpcomingRoutines({ items, now, status }: { items: Upcoming[]; now: Date; status: "loading" | "unavailable" | "empty" }) {
  const none = status === "loading" ? t("common.loading") : status === "unavailable"
    ? t("assistant-profile.routines_unavailable") : t("assistant-profile.routines_empty");
  const all = (
    <ProfileLink to={ROUTINES} className="touch-hit inline-flex items-center gap-1 text-label text-accent-ink hover:underline">
      {t("assistant-profile.view_all_routines")}
      <Icon name="chevronRight" size={12} />
    </ProfileLink>
  );
  return (
    <Group title={t("assistant-profile.upcoming")} right={all}>
      {items.map((item) => (
        <ProfileLink key={item.id} to={ROUTINES} className={ROW}>
          <span className="w-12 shrink-0">
            <span className="block text-meta font-semibold text-ink tabular-nums">{hm(item.at)}</span>
            <span className="block text-submeta text-ink-3">{dayLabel(item.at, now)}</span>
          </span>
          <span className="min-w-0 flex-1">
            <span className="flex items-center gap-1.5">
              <Icon name={item.repeating ? "loop" : "bell"} size={12} className="shrink-0 text-accent-ink" />
              <span className="truncate text-meta font-medium text-ink">{item.title}</span>
            </span>
            <span className="block truncate text-submeta text-ink-3">{item.detail} · {untilLabel(item.at, now)}</span>
          </span>
          <Icon name="chevronRight" size={14} className="shrink-0 text-ink-3" />
        </ProfileLink>
      ))}
      {!items.length && <p className="px-4 py-3 text-meta text-ink-2">{none}</p>}
    </Group>
  );
}

// The assistant's name with an edit affordance; the dialog itself is lazy-loaded. A hub without a roster (manager is
// null) shows the look's own name, read-only.
function EditableAssistantName({ name, manager }: { name: string; manager: Manager | null }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <h2 className="mt-2 flex items-center gap-1.5 text-[24px] font-semibold tracking-tight text-ink">
        <span className="min-w-0 truncate">{name}</span>
        {manager && (
          <button
            type="button"
            onClick={() => setOpen(true)}
            aria-label={t("assistant-profile.edit_name")}
            title={t("assistant-profile.edit_name")}
            className="flex size-7 shrink-0 items-center justify-center rounded-control text-ink-3 transition-colors hover:bg-hover hover:text-ink"
          >
            <Icon name="pencil" size={15} />
          </button>
        )}
      </h2>
      <RenameAssistantDialog open={open} onClose={() => setOpen(false)} manager={manager} currentName={name} />
    </>
  );
}
