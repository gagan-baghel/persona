// A subagent's report, folded to one line until the reader opens it (#6381): its first heading, or its first words.
// The reader's choice is kept per card in the browser (`report:<id>`), so a reload shows it as they left it.
import { useState } from "react";
import { cx } from "../../ui/atoms";
import { DisclosureButton } from "../../ui/Disclosure";

/** How much of the report's first line the folded card shows. */
const FOLDED_CHARS = 80;

/** The line Claude Code puts before a subagent's report for the model (2.1.319): the report follows it. */
const HANDBACK_FRAME = "[Subagent hand-back]";

/** Text that starts with Claude Code's hand-back frame: only for how it is drawn (a node tells hand-backs by their origin). */
export function isHandbackText(text: string): boolean {
  return text.trimStart().startsWith(HANDBACK_FRAME);
}

/** The folded line: the report's first Markdown heading, else its first line of text (after a hand-back's frame),
 *  cut to FOLDED_CHARS. */
export function reportLine(text: string): string {
  let lines = text.split("\n").map((l) => l.trim()).filter(Boolean);
  if (lines[0]?.startsWith(HANDBACK_FRAME)) lines = lines.slice(1);
  const heading = lines.find((l) => /^#{1,6}\s+\S/.test(l));
  const line = (heading ?? lines[0] ?? "").replace(/^#{1,6}\s+/, "").replace(/\*\*|__|`/g, "").trim();
  const chars = Array.from(line);
  return chars.length > FOLDED_CHARS ? chars.slice(0, FOLDED_CHARS - 1).join("") + "…" : line;
}

const storageKey = (id: string) => `report:${id}`;

function readOpen(id: string): boolean {
  try {
    return localStorage.getItem(storageKey(id)) === "1";
  } catch {
    return false;
  }
}

function writeOpen(id: string, open: boolean) {
  try {
    if (open) localStorage.setItem(storageKey(id), "1");
    else localStorage.removeItem(storageKey(id));
  } catch {
    // a browser that keeps nothing: the choice lasts until the page reloads
  }
}

export interface ReportOpenStorage {
  read: (id: string) => boolean;
  write: (id: string, open: boolean) => void;
}

/** The reader's choice for report `id`, kept across reloads (or in a supplied storage adapter). */
export function useReportOpen(id: string, storage?: ReportOpenStorage): [boolean, () => void] {
  const [seen, setSeen] = useState(id);
  const [open, setOpen] = useState(() => (storage ? storage.read(id) : readOpen(id)));
  if (seen !== id) {
    setSeen(id);
    setOpen(storage ? storage.read(id) : readOpen(id));
  }
  return [
    open,
    () => {
      const next = !open;
      if (storage) storage.write(id, next);
      else writeOpen(id, next);
      setOpen(next);
    },
  ];
}

export interface FoldedReportProps {
  id: string;
  text: string;
  className?: string;
  children: React.ReactNode;
  /** Controlled open state; skips browser localStorage persistence when supplied. */
  open?: boolean;
  /** Receives the next open state when the reader clicks Show full text or Show less. */
  onOpenChange?: (open: boolean) => void;
  /** Optional persistence adapter for uncontrolled mode; defaults to browser localStorage. */
  storage?: ReportOpenStorage;
}

/** A report, one line folded with the shared fold's "Show full text" under it (DESIGN_SYSTEM 3.10.1); open, the whole
 *  text (drawn by `children`) and "Show less". */
export function FoldedReport(props: FoldedReportProps) {
  if (props.open !== undefined) {
    return <FoldedReportView {...props} open={props.open} onToggle={() => props.onOpenChange?.(!props.open)} />;
  }
  return <UncontrolledFoldedReport {...props} />;
}

function UncontrolledFoldedReport(props: FoldedReportProps) {
  const [open, toggle] = useReportOpen(props.id, props.storage);
  return <FoldedReportView {...props} open={open} onToggle={() => { toggle(); props.onOpenChange?.(!open); }} />;
}

function FoldedReportView({ text, className, open, onToggle, children }: { text: string; className?: string; open: boolean; onToggle: () => void; children: React.ReactNode }) {
  const line = reportLine(text);
  if (!line) return null;
  return (
    <div className={cx("flex min-w-0 flex-col gap-1", className)} data-report={open ? "open" : "folded"}>
      {open ? children : <p className="min-w-0 truncate text-ink" data-report-line>{line}</p>}
      <DisclosureButton kind="full" open={open} onToggle={onToggle} className="self-start" testId="report-toggle" />
    </div>
  );
}
