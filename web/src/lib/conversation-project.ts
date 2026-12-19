import { api, enc } from "./api";
import type { TodoProject } from "./todo-projects";

/** A conversation's knowledge-base project (#31854): the hub keeps one project per conversation (many conversations
 *  may share one), and what the conversation hands out without naming a project goes there. `project` is the slug, ""
 *  for none; `suggestions` come only while it has none, best first, from its title and tags. */
export interface ConversationProject {
  conversation_id: string;
  project: string;
  name?: string;
  suggestions?: { project: string; name: string }[];
}

const path = (id: string) => `/assistant/conversations/${enc(id)}/project`;

export function loadConversationProject(id: string, signal?: AbortSignal): Promise<ConversationProject> {
  return api<ConversationProject>(path(id), signal ? { signal } : {});
}

/** Binds the conversation to project (a slug); "" takes it out of its project. Answers the binding as now saved. */
export function saveConversationProject(id: string, project: string): Promise<ConversationProject> {
  return api<ConversationProject>(path(id), { method: "PUT", json: { project } });
}

/** What the picker lists: the suggested projects first, in the hub's order, then the others by name; the bound
 *  project stays even when the list does not have it. */
export function conversationProjectChoices(view: ConversationProject | undefined, list: TodoProject[]): TodoProject[] {
  const out: TodoProject[] = [];
  const seen = new Set<string>();
  const add = (p: TodoProject) => {
    if (!p.slug || seen.has(p.slug)) return;
    seen.add(p.slug);
    out.push(p);
  };
  if (view?.project) add(list.find((p) => p.slug === view.project) ?? { slug: view.project, name: view.name || view.project, long: false });
  for (const s of view?.suggestions ?? []) add(list.find((p) => p.slug === s.project) ?? { slug: s.project, name: s.name || s.project, long: false });
  for (const p of [...list].sort((a, b) => a.name.localeCompare(b.name))) add(p);
  return out;
}
