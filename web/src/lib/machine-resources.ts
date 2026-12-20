// Every computer's load now and where to put new work (#29570): GET /api/v1/assistant/machine-resources, the hub's
// read-only view of the same samples the computers' cards draw, with its placement recommendations (docs/server/
// launcher-health.md, "machine-resources … recommendations"): the eligible computers ranked best first, then the ones it
// would not put work on, each with a summary and its reasons in the user's language. The page only draws them.
import { useEffect, useState } from "react";
import { api, ApiError } from "./api";
import { documentPage, visiblePoll } from "./visible-poll";

/** One computer's load as the hub last read it; a value the hub could not vouch for is null. */
export interface MachineResource {
  id: string;
  name: string;
  /** online | offline | unresponsive … */
  state: string;
  online: boolean;
  cores: number | null;
  cpu_busy_percent: number | null;
  load_1m: number | null;
  memory_available_bytes: number | null;
  memory_total_bytes: number | null;
  working_agents: number | null;
  is_hub: boolean;
}

/** Why the hub would not put work on a computer now, in the user's language. */
export interface PlacementExclusion {
  key: string;
  reason: string;
  args?: Record<string, unknown>;
}

/** Key resource readings used by the hub to rank and explain a placement candidate. */
export interface MachinePlacementHeadroom {
  memory_available_bytes?: number;
  memory_total_bytes?: number;
  disk_free_bytes?: number;
  disk_total_bytes?: number;
  disk_mount?: string;
  working_agents?: number;
  in_flight_claims?: number;
  cores?: number;
  load_1m?: number;
  load_per_core?: number;
  slot_ratio?: number;
}

/** One computer's place in the hub's ranking: eligible ones carry their rank (1 first), the others their reasons. */
export interface PlacementRecommendation {
  machine_id: string;
  name: string;
  eligible: boolean;
  rank?: number;
  is_hub?: boolean;
  summary: string;
  headroom?: MachinePlacementHeadroom | null;
  exclusions?: PlacementExclusion[];
}

export interface MachineResources {
  complete?: boolean;
  excluded_count?: number;
  machines: MachineResource[];
  recommendations?: PlacementRecommendation[];
}

/** Read-only task-aware placement recommendation input (POST /api/v1/assistant/placement/recommend). */
export interface PlacementRecommendRequest {
  plan_id?: string;
  task_index?: number;
  os?: string;
  capabilities?: string[];
  require_hub?: boolean;
  candidate_machines?: string[];
  required_clis?: string[];
  required_repo_origin?: string;
  required_egress_class?: string;
  required_skill_fingerprint?: string;
  launcher?: string;
  tier?: string;
  host?: string;
  pool?: string;
  cwd?: string;
  workspace_mode?: string;
  check_cwd?: boolean;
}

/** Ranked, read-only placement recommendation answer (POST /api/v1/assistant/placement/recommend). */
export interface PlacementRecommendResponse {
  auto_machine_id: string;
  auto_machine_name: string;
  auto_reason: string;
  hub_fallback: boolean;
  pinned_local: boolean;
  pinned_reason: string;
  recommendations: PlacementRecommendation[];
}

/** The hub's answer, read now and every 30 s while the page is in front; null until it comes and from a hub without
 *  the route (404, asked no more). */
export function useMachineResources(): MachineResources | null {
  const [answer, setAnswer] = useState<MachineResources | null>(null);
  useEffect(() => {
    let live = true;
    let gone = false;
    const read = () => {
      if (gone) return Promise.resolve();
      return api<MachineResources>("/assistant/machine-resources").then(
        (r) => live && Array.isArray(r?.machines) && setAnswer(r),
        (e) => {
          if (e instanceof ApiError && e.status === 404) {
            gone = true;
            if (live) setAnswer(null);
          }
        },
      );
    };
    const stop = visiblePoll(read, 30_000, documentPage);
    return () => {
      live = false;
      stop();
    };
  }, []);
  return answer;
}
