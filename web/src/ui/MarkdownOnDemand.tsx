import { useContext, useLayoutEffect, useRef, useState } from "react";
import { onDemand } from "../lib/on-demand";
import type { MarkdownProps } from "./Markdown";
import { MarkdownOverride } from "./markdown-context";
import { MarkdownText } from "./markdown-text";

const renderer = onDemand(() => import("./Markdown"));
export const loadMarkdown = renderer.load;

export function warmMarkdown() {
  void loadMarkdown().catch(() => {});
}

export function MarkdownOnDemand(props: MarkdownProps) {
  const override = useContext(MarkdownOverride);
  const module = renderer.useModule(Boolean(props.text));
  const [skipFade] = useState(() => !module);
  const [rich, setRich] = useState(() => Boolean(module));
  const plain = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const el = plain.current;
    if (!module || rich || !el) return;
    // Wait for the reader to finish using a selection before replacing its text nodes.
    const doc = el.ownerDocument;
    const upgrade = () => {
      const selection = doc.getSelection();
      if (selection && !selection.isCollapsed && selection.rangeCount && selection.getRangeAt(0).intersectsNode(el)) return;
      setRich(true);
    };
    upgrade();
    doc.addEventListener("selectionchange", upgrade);
    return () => doc.removeEventListener("selectionchange", upgrade);
  }, [module, rich]);

  if (module && rich) return <module.Markdown {...props} skipFade={skipFade} />;
  const text = override?.source === props.text ? override.text : props.text;
  return <MarkdownText ref={plain} text={text} small={props.small} compact={props.compact} />;
}
