// A topic's knowledge points (docs/assistant/knowledge.md "Knowledge points"): the points directly under the topic, then
// one section per subtopic, a subtopic's own subtopics as headings inside its card. Each point shows its kind, its text,
// its reason or cause, where it came from (by name, opening that entry) and when it was last confirmed.
import { useSyncExternalStore } from "react";
import { t } from "../../i18n";
import { type KBDetail, type KBEntry } from "../../lib/kb";
import { groupPoints, pointDay, pointSources, pointWarns, type PointGroup, type TopicPoint, pointKindLabel } from "../../lib/kb-points";
import { supportOf } from "../../lib/kb-map-sources";
import { SUGGESTED_DEPTH } from "../../lib/kb-tree";
import { href } from "../../lib/router";
import { kbTopicTree, subscribeKbTopicTree } from "../../lib/labs-kb-topic-tree-store";
import { groupAskContext } from "../../lib/kb-map-ask";
import { giveContext } from "../link/handoff";
import { Button } from "../../ui/atoms";
import { Card, onPlainClick, SectionTitle, TonePill } from "./KBParts";

export function TopicPoints({ detail, onOpen }: { detail: KBDetail; onOpen: (e: KBEntry) => void }) {
  // The topic tree (Labs, browser-local): every subtopic level is drawn, none folded into the second.
  const nested = useSyncExternalStore(subscribeKbTopicTree, kbTopicTree, kbTopicTree);
  const root = groupPoints(detail.points);
  const links = detail.links;
  if (!root.points.length && !root.groups.length) {
    return (
      <section>
        <SectionTitle title={t("knowledge-topicpoints.title")} />
        <Card>
          <p className="px-4 py-3.5 text-[13px] leading-relaxed text-ink-3">{t("knowledge-topicpoints.empty")}</p>
        </Card>
      </section>
    );
  }
  return (
    <>
      {root.points.length > 0 && (
        <section>
          <SectionTitle title={t("knowledge-topicpoints.title")} count={root.points.length} />
          <Card>
            <Points points={root.points} links={links} onOpen={onOpen} />
          </Card>
        </section>
      )}
      {root.groups.map((g) => (
        <section key={g.path.join("/")}>
          <SectionTitle title={g.path[g.path.length - 1]} count={count(g)}
            right={nested && count(g) > 0 ? (
              // the topic tree only: this subtopic's points go to Persona's chat as a context card
              <Button tone="secondary" icon="spark" size="sm" className="min-h-11 pointer-fine:min-h-8" title={t("knowledge-topicpoints.ask_title")}
                onClick={() => giveContext(groupAskContext(detail.id, String(detail.meta?.name ?? detail.id), g))}>{t("knowledge-topicpoints.ask")}</Button>
            ) : undefined} />
          <Card>
            {nested && <Support g={g} links={links} />}
            <Points points={g.points} links={links} onOpen={onOpen} />
            {nested ? g.groups.map((sub) => <Nested key={sub.path.join("/")} g={sub} links={links} onOpen={onOpen} />) : g.groups.map((sub) => (
              <div key={sub.path.join("/")} className="border-t border-line first:border-t-0">
                <h4 className="px-4 pt-3 text-[12px] font-semibold text-ink-2">{sub.path[sub.path.length - 1]}</h4>
                <Points points={flat(sub)} links={links} onOpen={onOpen} />
              </div>
            ))}
          </Card>
        </section>
      ))}
    </>
  );
}

/** A subtopic inside a subtopic's card, and its own subtopics below it, at any depth (the topic tree). The indent stops
 *  growing at SUGGESTED_DEPTH; past it the heading names the whole way down and says the subtopic is deep, as the project
 *  tree does (lib/kb-tree.ts). */
function Nested({ g, links, onOpen }: { g: PointGroup; links?: KBEntry[] | null; onOpen: (e: KBEntry) => void }) {
  const levels = g.path.length;
  const deep = levels > SUGGESTED_DEPTH;
  const indent = ["", "", "pl-3", "pl-6"][Math.min(levels, SUGGESTED_DEPTH)];
  return (
    <div className="border-t border-line first:border-t-0" data-subtopic-depth={levels}>
      <div className={indent}>
        <h4 className="px-4 pt-3 text-label font-semibold text-ink-2">
          {g.path[g.path.length - 1]}
          <span className="ml-1.5 font-normal text-ink-3 tabular-nums">{count(g)}</span>
        </h4>
        {deep && (
          <>
            <p className="px-4 pt-0.5 text-submeta text-ink-3">{t("knowledge-topicpoints.deep_crumb", { path: g.path.slice(0, -1).join(" › ") })}</p>
            <p className="px-4 pt-0.5 text-label text-attention">{t("knowledge-topicpoints.deep_hint", { levels, suggested: SUGGESTED_DEPTH })}</p>
          </>
        )}
        <Points points={g.points} links={links} onOpen={onOpen} />
      </div>
      {g.groups.map((sub) => <Nested key={sub.path.join("/")} g={sub} links={links} onOpen={onOpen} />)}
    </div>
  );
}

/** The topic tree: how many points a subtopic holds and how many sources they came from (the sources a point names are
 *  under each point; this is the total for the subtopic, subtopics below it included). */
function Support({ g, links }: { g: PointGroup; links?: KBEntry[] | null }) {
  const all = flat(g);
  const n = supportOf(all.map((point) => ({ point, links }))).sources.length;
  if (!n) return null;
  return <p className="px-4 py-2 text-submeta text-ink-3" data-support="">{t("knowledge-topicpoints.support", { points: t("knowledge-topicpoints.support_points", { count: all.length }), count: n })}</p>;
}

/** A group's points with its subgroups' (the page nests once; deeper paths read as their subtopic). */
function flat(g: PointGroup): TopicPoint[] {
  return [...g.points, ...g.groups.flatMap(flat)];
}

function count(g: PointGroup): number {
  return flat(g).length;
}

function Points({ points, links, onOpen }: { points: TopicPoint[]; links?: KBEntry[] | null; onOpen: (e: KBEntry) => void }) {
  if (!points.length) return null;
  return (
    <ul className="divide-y divide-line">
      {points.map((p) => {
        const sources = pointSources(p, links);
        return (
          <li key={p.id} className="px-4 py-2.5">
            <p className="text-[13px] leading-relaxed text-ink">
              <span className="mr-1.5 inline-flex align-[1px]">
                <TonePill tone={pointWarns(p.kind) ? "orange" : "neutral"} strong>{pointKindLabel(p.kind)}</TonePill>
              </span>
              {p.text}
            </p>
            {p.why && <p className="mt-0.5 text-[12.5px] leading-relaxed text-ink-3">{t(p.kind === "pitfall" ? "knowledge-topicpoints.cause" : "knowledge-topicpoints.reason", { text: p.why })}</p>}
            {(sources.length > 0 || p.when) && (
              <p className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11.5px] text-ink-3">
                {sources.map((s) => (
                  <a
                    key={`${s.kind}/${s.id}`}
                    href={href({ name: "kb", kind: s.kind, id: s.id })}
                    onClick={(ev) => onPlainClick(ev, () => onOpen(s))}
                    className="max-w-[240px] truncate font-medium text-accent-ink hover:underline"
                    title={t("knowledge-topicpoints.source_title", { name: s.name })}
                  >
                    {s.name}
                  </a>
                ))}
                {p.when && <span className="tabular-nums">{t("knowledge-topicpoints.when", { day: pointDay(p.when) })}</span>}
              </p>
            )}
          </li>
        );
      })}
    </ul>
  );
}
