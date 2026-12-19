// ReviewPanel's left changed-file tree (#19588): folded directory chains, search, status and line counts, and Viewed
// marks shared with the diff cards. The panel owns selection and mode; this component only draws the tree.
import { useEffect, useMemo, useState } from "react";
import { ancestors } from "../../lib/code-view";
import { t } from "../../i18n";
import { cx } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { buildReviewFileTree, reviewStatusMark, type ReviewTreeFile } from "./review-file-tree";

const STATUS_CLASS = {
  positive: "text-green",
  danger: "text-red",
  caution: "text-orange",
  neutral: "text-ink-3",
} as const;

export interface ReviewFileTreeProps {
  files: readonly ReviewTreeFile[];
  activePath?: string;
  query: string;
  onQueryChange: (query: string) => void;
  viewed: (path: string) => boolean;
  onSelect: (path: string) => void;
  onToggleViewed: (path: string, viewed: boolean) => void;
}

export function ReviewFileTree({ files, activePath, query, onQueryChange, viewed, onSelect, onToggleViewed }: ReviewFileTreeProps) {
  const tree = useMemo(() => buildReviewFileTree(files, query), [files, query]);
  const [closed, setClosed] = useState<ReadonlySet<string>>(() => new Set());
  const activeFolders = useMemo(() => new Set(activePath ? ancestors(activePath) : []), [activePath]);
  useEffect(() => {
    if (!activeFolders.size) return;
    setClosed((current) => {
      const next = new Set(current);
      activeFolders.forEach((path) => next.delete(path));
      return next;
    });
  }, [activeFolders]);

  const toggleFolder = (path: string) => {
    setClosed((current) => {
      const next = new Set(current);
      if (next.has(path)) next.delete(path);
      else next.add(path);
      return next;
    });
  };

  const rows: React.ReactNode[] = [];
  const walk = (nodes: ReturnType<typeof buildReviewFileTree>, depth: number) => {
    for (const node of nodes) {
      const paddingLeft = 10 + depth * 14;
      if (node.dir) {
        const open = Boolean(query) || (!closed.has(node.path) && !activeFolders.has(node.path)) || activeFolders.has(node.path);
        rows.push(
          <button
            key={`dir:${node.path}`}
            type="button"
            role="treeitem"
            aria-expanded={open}
            onClick={() => toggleFolder(node.path)}
            className="flex h-7 w-full items-center gap-1.5 pr-2.5 text-left text-tree-row whitespace-nowrap text-ink-2 transition-colors hover:bg-hover [@media(pointer:coarse)]:min-h-11"
            style={{ paddingLeft }}
          >
            <Icon name="chevronRight" size={11} stroke={2.2} className={cx("shrink-0 text-ink-3 transition-transform duration-150", open && "rotate-90")} />
            <Icon name="folder" size={13} className="shrink-0 text-ink-3" />
            <span className="min-w-0 flex-1 truncate">{node.name}</span>
          </button>,
        );
        if (open) walk(node.children, depth + 1);
        continue;
      }

      const entry = node.entry;
      if (!entry) continue;
      const mark = reviewStatusMark(entry.status);
      const isViewed = viewed(node.path);
      const isActive = node.path === activePath;
      rows.push(
        <div
          key={`file:${node.path}`}
          className={cx(
            "flex h-7 items-center gap-1 pr-2.5 text-tree-row whitespace-nowrap transition-colors [@media(pointer:coarse)]:min-h-11",
            isActive && "bg-accent-tint",
          )}
          style={{ paddingLeft: paddingLeft + 17 }}
        >
          <button
            type="button"
            aria-current={isActive ? "true" : undefined}
            title={node.path}
            onClick={() => onSelect(node.path)}
            className="flex min-w-0 flex-1 items-center gap-1.5 self-stretch text-left text-ink-2 transition-colors hover:text-ink"
          >
            <Icon name="read" size={13} className="shrink-0 text-ink-3" />
            <span className={cx("min-w-0 flex-1 truncate", (entry.status === "deleted" || isViewed) && "text-ink-3", entry.status === "deleted" && "line-through")}>{node.name}</span>
            <span className="shrink-0 font-mono text-submeta tabular-nums">
              <span className="text-green">+{entry.additions ?? 0}</span>
              <span className="ml-1 text-red">−{entry.deletions ?? 0}</span>
            </span>
            {mark && (
              <span className={cx("w-3 shrink-0 text-center font-mono text-submeta font-semibold", STATUS_CLASS[mark.tone])} aria-label={entry.status}>
                {mark.letter}
              </span>
            )}
          </button>
          <button
            type="button"
            role="checkbox"
            aria-checked={isViewed}
            aria-label={`${t("review.viewed")}: ${node.path}`}
            title={t("review.viewed")}
            onClick={() => onToggleViewed(node.path, !isViewed)}
            className={cx(
              "flex size-7 shrink-0 items-center justify-center rounded-[8px] transition-colors hover:bg-hover",
              isViewed ? "text-green" : "text-ink-3",
            )}
          >
            <span className={cx("flex size-3.5 items-center justify-center rounded-[4px]", isViewed ? "bg-green-tint text-green" : "border border-line-strong")}>
              {isViewed && <Icon name="check" size={10} stroke={3} />}
            </span>
          </button>
        </div>,
      );
    }
  };
  walk(tree, 0);

  return (
    <div className="flex min-h-0 flex-1 flex-col" data-review-file-tree>
      <div className="border-b border-line p-2">
        <label className="relative block">
          <Icon name="filter" size={12} className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-ink-3" />
          <input
            type="search"
            value={query}
            onChange={(event) => onQueryChange(event.target.value)}
            onKeyDown={(event) => event.key === "Escape" && (event.currentTarget.blur(), onQueryChange(""))}
            placeholder={t("review.filter_files")}
            aria-label={t("review.filter_files")}
            spellCheck={false}
            className="h-7 w-full rounded-control bg-field pr-7 pl-7 text-label text-ink shadow-inset-field outline-none placeholder:text-ink-3 focus:shadow-[inset_0_0_0_1px_var(--accent)]"
          />
          {query && (
            <button
              type="button"
              aria-label={t("review.clear_search")}
              title={t("review.clear_search")}
              onClick={() => onQueryChange("")}
              className="absolute top-1/2 right-1 flex size-7 -translate-y-1/2 items-center justify-center rounded-[8px] text-ink-3 hover:bg-hover hover:text-ink"
            >
              <Icon name="x" size={12} />
            </button>
          )}
        </label>
      </div>
      <div role="tree" aria-label={t("review.files_label")} className="scrollbar-thin min-h-0 flex-1 overflow-auto py-1.5">
        {rows}
        {!rows.length && <p className="px-3 py-3 text-center text-label text-ink-3">{t("review.no_match")}</p>}
      </div>
    </div>
  );
}
