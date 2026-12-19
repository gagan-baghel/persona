// The shared, capability-driven stage composer for the plan card and the empty pipeline starter. It reads the owner's
// dynamic role catalog, offers presets that exist in it, and builds one to six stages with each role's ceilings and
// default contract. It never invents a role the catalog does not define.
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { t } from "../../i18n";
import { errorText } from "../../lib/api";
import { readCollaborationRoles, readRoleAgents, type RolePersonalAgent, type CollaborationRole, type RolePipelineStage, type RoleStageContract, type RoleStageKind } from "../../lib/role-pipeline";
import { Button, cx, Loading } from "../../ui/atoms";
import { Icon } from "../../ui/icons";

const MAX_STAGES = 6;
const MAX_PARALLEL_ROLES = 4;

const KIND_PROMPT: Record<RoleStageKind, string> = {
  investigate: "Investigate the task read-only, record the failing path and the smallest safe fix, and hand the findings on as an artifact.",
  design: "Shape the design: the approach, the boundaries and the verification plan. Hand the design on as an artifact.",
  implement: "Implement the change in this task's isolated worktree, add the tests that prove it, and commit it. Report the full commit SHA.",
  verify: "Verify the exact produced commit and its evidence. Pass it, or list every blocking problem and send it back.",
  review: "Review exactly the produced commit: correctness, regressions, tests and scope. Pass it, or list every blocking problem and send it back.",
  custom: "Complete this stage and report what it produced in a summary or an artifact.",
};

function contractOf(role: CollaborationRole, kind: RoleStageKind): RoleStageContract {
  const c = role.default_contract ?? {};
  if (c.commit || c.artifact || c.verdict || c.summary) return { ...c };
  if (kind === "investigate" || kind === "design") return { artifact: true };
  if (kind === "implement") return { commit: true };
  if (kind === "verify" || kind === "review") return { commit: true, verdict: true };
  return { summary: true };
}

export function stageFromRole(role: CollaborationRole): RolePipelineStage {
  const kind = role.capability ?? role.kind ?? "custom";
  return {
    id: `${role.role.slice(1)}-${kind}`,
    kind,
    role: role.role,
    runtime: role.runtime,
    model: role.model,
    worktree: role.worktree && !role.readonly,
    readonly: role.readonly,
    prompt: KIND_PROMPT[kind] ?? KIND_PROMPT.custom,
    contract: contractOf(role, kind),
  };
}

/** The presets that can be expressed with the roles the owner actually has. */
export function pipelinePresets(roles: readonly CollaborationRole[]): { key: string; label: string; stages: RolePipelineStage[] }[] {
  const of = (slug: string) => roles.find((r) => r.role === slug);
  const out: { key: string; label: string; stages: RolePipelineStage[] }[] = [];
  const full = ["@codeinsight", "@dev", "@review"].map(of).filter((r): r is CollaborationRole => Boolean(r));
  if (full.length >= 2) out.push({ key: "full", label: t("role-pipeline.preset_full"), stages: full.map(stageFromRole) });
  const quick = [of("@fast"), of("@review")].filter((r): r is CollaborationRole => Boolean(r));
  if (quick.length >= 2) out.push({ key: "quick", label: t("role-pipeline.preset_quick"), stages: quick.map(stageFromRole) });
  const research = [of("@codeinsight"), of("@architect")].filter((r): r is CollaborationRole => Boolean(r));
  if (research.length >= 2) out.push({ key: "research", label: t("role-pipeline.preset_research"), stages: research.map(stageFromRole) });
  const custom = roles.filter((r) => r.custom);
  if (custom.length) out.push({ key: "custom", label: t("role-pipeline.preset_custom"), stages: custom.slice(0, 4).map(stageFromRole) });
  return out;
}

// Keep a single role picker per stage. Personal variants run the selected
// role with exactly the contract the user has already composed.
interface StageChoice { role: string; name: string; agent?: RolePersonalAgent }
const executorKey = (agent: RolePersonalAgent) => JSON.stringify([agent.account_id, agent.session_key]);

function stageChoices(stage: RolePipelineStage, roles: CollaborationRole[], agents: RolePersonalAgent[], search: string) {
  const defaults: StageChoice[] = roles.map((r) => ({ role: r.role, name: `${r.role} · ${r.name}` }));
  const groups = [{ label: t("role-pipeline.role_default"), entries: defaults }];
  if (stage.worktree || stage.kind === "implement") return groups;
  const selected = stage.personal_agent;
  const query = search.trim().toLocaleLowerCase();
  const available = agents.filter((a) => !query || a.name.toLocaleLowerCase().includes(query));
  if (selected && !available.some((a) => executorKey(a) === executorKey(selected))) available.unshift(selected);
  if (available.length) {
    groups.push({
      label: `${t("role-pipeline.personal_agents")} · ${stage.role}`,
      entries: available.map((agent) => ({
        role: executorKey(agent), agent,
        name: `${stage.role} · ${agent.name}${agent.session_key ? "" : " · " + t("role-pipeline.new_session")}`,
      })),
    });
  }
  return groups;
}

function ContractPills({ stage, role, onChange }: { stage: RolePipelineStage; role?: CollaborationRole; onChange: (contract: RoleStageContract) => void }) {
  const commitBlocked = Boolean(role?.readonly) && !["review", "verify"].includes(stage.kind);
  const pills: { key: keyof RoleStageContract; label: string; blocked?: string }[] = [
    { key: "artifact", label: t("role-pipeline.contract_artifact") },
    { key: "commit", label: t("role-pipeline.contract_commit"), blocked: commitBlocked ? t("role-pipeline.readonly_commit_blocked") : undefined },
    { key: "verdict", label: t("role-pipeline.contract_verdict") },
    { key: "summary", label: t("role-pipeline.contract_summary") },
  ];
  return (
    <div className="flex flex-wrap items-center gap-1">
      {pills.map((pill) => {
        const on = stage.contract[pill.key] === true;
        return (
          <button key={pill.key} type="button" disabled={Boolean(pill.blocked)} title={pill.blocked}
            aria-pressed={on} data-composer-contract={pill.key}
            onClick={() => onChange({ ...stage.contract, [pill.key]: !on })}
            className={cx("rounded-full px-1.5 py-px text-xs", on ? "bg-accent-tint/60 text-ink" : "bg-field text-ink-3", pill.blocked && "cursor-not-allowed opacity-40")}>
            {pill.label}
          </button>
        );
      })}
    </div>
  );
}

type RoleOption = { role: string; name: string };

function parallelCandidates(roles: readonly CollaborationRole[], seats: readonly string[]): CollaborationRole[] {
  const seen = new Set<string>();
  return roles.filter((r) => {
    if (seats.includes(r.role) || seen.has(r.role)) return false;
    const kind = r.capability ?? r.kind;
    if (!(r.readonly || kind === "review" || kind === "verify" || r.default_contract?.verdict)) return false;
    seen.add(r.role);
    return true;
  });
}

export default function RolePipelineStageComposer({
  manager, initial, onChange, onStart, busy = false, compact = false,
}: {
  manager?: string;
  initial?: readonly RolePipelineStage[];
  onChange?: (stages: RolePipelineStage[]) => void;
  onStart?: (stages: RolePipelineStage[]) => void;
  busy?: boolean;
  compact?: boolean;
}) {
  const [roles, setRoles] = useState<CollaborationRole[] | null>(null);
  const [search, setSearch] = useState("");
  const [agents, setAgents] = useState<RolePersonalAgent[]>([]);
  useEffect(() => {
    // Discovery must never hold up the local roles or change the selection.
    const controller = new AbortController();
    setAgents([]);
    void readRoleAgents(manager, controller.signal).then((list) => {
      if (!controller.signal.aborted) setAgents(list);
    }).catch(() => {});
    return () => controller.abort();
  }, [manager]);
  const [stages, setStages] = useState<RolePipelineStage[]>(initial ? [...initial] : []);
  const [error, setError] = useState("");

  useEffect(() => {
    let alive = true;
    void readCollaborationRoles(manager).then((list) => {
      if (!alive) return;
      setRoles(list);
      if (!initial?.length && list.length) {
        const presets = pipelinePresets(list);
        if (presets.length) setStages(presets[0].stages);
      }
    }).catch((e) => { if (alive) setError(errorText(e)); });
    return () => { alive = false; };
  }, [manager, initial?.length]);

  const onChangeRef = useRef(onChange);
  onChangeRef.current = onChange;
  useEffect(() => { onChangeRef.current?.(stages); }, [stages]);

  const byRole = useMemo(() => new Map((roles ?? []).map((r) => [r.role, r])), [roles]);
  const update = useCallback((index: number, next: RolePipelineStage) => {
    setStages((cur) => cur.map((stage, i) => i === index ? next : stage));
  }, []);
  const move = (index: number, delta: number) => setStages((cur) => {
    const to = index + delta;
    if (to < 0 || to >= cur.length) return cur;
    const out = [...cur];
    [out[index], out[to]] = [out[to], out[index]];
    return out;
  });
  const add = () => {
    const role = roles?.[0];
    if (!role || stages.length >= MAX_STAGES) return;
    setStages((cur) => [...cur, { ...stageFromRole(role), id: `${role.role.slice(1)}-${cur.length + 1}` }]);
  };

  if (error) return <div role="alert" className="text-submeta text-red">{error}</div>;
  if (!roles) return <Loading />;
  const presets = pipelinePresets(roles);
  const renderRoleOptions = (rows: readonly RoleOption[]) => rows.map((r) => (
    <option key={r.role} value={r.role}>{r.role ? `${r.role} · ${r.name}` : r.name}</option>
  ));
  const singleOption = (label: string): RoleOption => ({ role: "", name: label });
  const parallelSeats = (stage: RolePipelineStage) => (stage.parallel_roles?.length ?? 0) >= 2 ? stage.parallel_roles! : [stage.role];
  const setParallel = (stage: RolePipelineStage, extras: string[]): RolePipelineStage => {
    const cleaned = Array.from(new Set(extras.filter((s) => s && s !== stage.role))).slice(0, MAX_PARALLEL_ROLES - 1);
    if (cleaned.length === 0) return { ...stage, readonly: true, worktree: false, parallel_roles: undefined };
    return { ...stage, parallel_roles: [stage.role, ...cleaned], readonly: true, worktree: false };
  };
  return (
    <div data-role-stage-composer className={cx("flex flex-col gap-2", compact && "gap-1.5")} >
      {presets.length > 0 && (
        <div className="flex flex-wrap items-center gap-1" data-composer-presets>
          {presets.map((preset) => (
            <button key={preset.key} type="button" data-composer-preset={preset.key} onClick={() => setStages(preset.stages)}
              className="rounded-full bg-field px-2 py-0.5 text-xs text-ink-2 hover:bg-hover">
              {preset.label}
            </button>
          ))}
        </div>
      )}
      {agents.length > 8 && (
        <input type="search" placeholder={t("role-pipeline.search_agents")} aria-label={t("role-pipeline.search_agents")}
          value={search} onChange={(e) => setSearch(e.target.value)}
          className="w-full rounded-control border border-line bg-field px-2 py-1 text-xs text-ink" />
      )}
      <div className="flex flex-col gap-1.5">
        {stages.map((stage, i) => {
          const role = byRole.get(stage.role);
          const assigned = stage.personal_agent;
          const groups = stageChoices(stage, roles, agents, search);
          const seats = parallelSeats(stage);
          const extras = seats.slice(1);
          const parallelOptions = parallelCandidates(roles, seats);
          return (
            <div key={`${stage.id}-${i}`} data-composer-stage={i} className="flex min-w-0 flex-col gap-1 rounded-control bg-inset p-2">
              <div className="flex min-w-0 items-center gap-1.5">
                <span className="w-4 shrink-0 text-center text-xs text-ink-3">{i + 1}</span>
                <select aria-label={t("role-pipeline.composer_role")} value={assigned ? executorKey(assigned) : stage.role} onChange={(e) => {
                  const choice = groups.flatMap((group) => group.entries).find((entry) => entry.role === e.target.value);
                  if (!choice) return;
                  // A personal Agent runs one stage on its own; it never joins a parallel verification group.
                  if (choice.agent) update(i, { ...stage, personal_agent: choice.agent, parallel_roles: undefined });
                  else if (choice.role === stage.role) update(i, { ...stage, personal_agent: undefined });
                  else {
                    const r = byRole.get(choice.role);
                    if (!r) return;
                    const next = { ...stageFromRole(r), id: stage.id };
                    if ((stage.parallel_roles?.length ?? 0) >= 2 && (next.kind === "review" || next.kind === "verify")) {
                      const seats = Array.from(new Set([r.role, ...stage.parallel_roles!])).slice(0, MAX_PARALLEL_ROLES);
                      if (seats.length >= 2) {
                        next.parallel_roles = seats;
                        next.readonly = true;
                        next.worktree = false;
                      }
                    }
                    update(i, next);
                  }
                }} className="min-w-0 max-w-[45%] rounded-control border border-line bg-field px-1.5 py-0.5 text-xs text-ink">
                  {groups.map((group) => {
                    const choices = group.entries.map((r) => <option key={r.role} value={r.role}>{r.name}</option>);
                    return groups.length === 1 ? choices : <optgroup key={group.label} label={group.label}>{choices}</optgroup>;
                  })}
                </select>
                <span className="min-w-0 flex-1 truncate text-xs text-ink-3">
                  {t(`role-pipeline.kind_${stage.kind}`)}{role?.readonly ? ` · ${t("role-pipeline.readonly")}` : stage.worktree ? ` · ${t("role-pipeline.worktree")}` : ""}{!assigned && role?.runtime ? ` · ${role.runtime}` : ""}
                </span>
                <button type="button" aria-label={t("role-pipeline.composer_up")} disabled={i === 0} onClick={() => move(i, -1)} className="touch-hit text-ink-3 hover:text-ink disabled:opacity-30">↑</button>
                <button type="button" aria-label={t("role-pipeline.composer_down")} disabled={i === stages.length - 1} onClick={() => move(i, 1)} className="touch-hit text-ink-3 hover:text-ink disabled:opacity-30">↓</button>
                <button type="button" aria-label={t("role-pipeline.composer_remove")} disabled={stages.length === 1} onClick={() => setStages((cur) => cur.filter((_, j) => j !== i))} className="touch-hit text-ink-3 hover:text-red disabled:opacity-30"><Icon name="x" size={11} /></button>
              </div>
              {assigned && <span className="truncate text-xs text-ink-2">{t("role-pipeline.executor")} · {t("role-pipeline.personal_agents")} · {assigned.name}</span>}
              <ContractPills stage={stage} role={role} onChange={(contract) => update(i, { ...stage, contract })} />
              {!assigned && (stage.kind === "review" || stage.kind === "verify") && (
                <div data-composer-parallel className="flex min-w-0 flex-wrap items-center gap-1" title={t("role-pipeline.parallel_hint")}>
                  <span className="text-xs text-ink-3">{t("role-pipeline.parallel_label")}</span>
                  {extras.map((seat, slot) => (
                    <select key={`${seat}-${slot}`} data-composer-parallel-seat={seat} aria-label={t("role-pipeline.parallel_remove", { role: seat })}
                      value={seat}
                      onChange={(e) => {
                        const picked = e.target.value;
                        if (!picked) {
                          update(i, setParallel(stage, extras.filter((_, j) => j !== slot)));
                          return;
                        }
                        update(i, setParallel(stage, extras.map((s, j) => j === slot ? picked : s)));
                      }}
                      className="min-w-0 max-w-[45%] rounded-control border border-line bg-field px-1.5 py-0.5 text-xs text-ink">
                      {renderRoleOptions([singleOption(t("role-pipeline.parallel_single")), ...roles])}
                    </select>
                  ))}
                  {seats.length < MAX_PARALLEL_ROLES && parallelOptions.length > 0 && (
                    <select data-composer-parallel-add aria-label={t("role-pipeline.parallel_add")} value=""
                      onChange={(e) => { if (e.target.value) update(i, setParallel(stage, [...extras, e.target.value])); }}
                      className="min-w-0 max-w-[45%] rounded-control border border-line bg-field px-1.5 py-0.5 text-xs text-ink">
                      {renderRoleOptions([singleOption(t("role-pipeline.parallel_add")), ...parallelOptions.map((r) => ({ role: r.role, name: r.name }))])}
                    </select>
                  )}
                </div>
              )}
            </div>
          );
        })}
      </div>
      <div className="flex items-center gap-2">
        <Button size="sm" tone="quiet" icon="plus" disabled={stages.length >= MAX_STAGES} onClick={add}>{t("role-pipeline.composer_add")}</Button>
        {onStart && <Button size="sm" tone="accent" icon="workflow" busy={busy} disabled={busy || !stages.length} onClick={() => onStart(stages)}>{t("role-pipeline.start")}</Button>}
      </div>
    </div>
  );
}
