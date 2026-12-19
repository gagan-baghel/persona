// A name edited where it is shown (a usage account's alias, #23695): the text turns into an input that looks and
// answers like a menu's rename row (ui/atoms.tsx RenameRow, which "New group" uses): Enter saves, Esc or leaving it
// cancels, what is wrong with the text is said under it. Never the browser's prompt() (src/no-native-confirm.test.ts).
import { useId, useState } from "react";
import { cx } from "./atoms";

function composing(e: KeyboardEvent): boolean {
  return e.isComposing || e.keyCode === 229;
}

/** `value` is what it starts with (selected); `onCommit` gets the trimmed text when Enter finds it changed and fine
 *  (an empty one too, for a caller that clears with it), else Enter cancels. */
export function InlineRename({ value, label, placeholder, validate, onCommit, onCancel, className }: {
  value: string;
  /** The input's accessible name ("Edit alias for …"). */
  label: string;
  placeholder?: string;
  /** Why the text cannot be saved, "" when it can. */
  validate?: (text: string) => string;
  onCommit: (text: string) => void;
  onCancel: () => void;
  className?: string;
}) {
  const [text, setText] = useState(value);
  const hintId = useId();
  const problem = validate?.(text) ?? "";
  return (
    <span className={cx("flex min-w-0 flex-col gap-0.5", className)}>
      <input
        autoFocus
        data-inline-rename
        value={text}
        aria-label={label}
        aria-invalid={problem ? true : undefined}
        aria-describedby={problem ? hintId : undefined}
        placeholder={placeholder}
        onChange={(e) => setText(e.target.value)}
        onFocus={(e) => e.currentTarget.select()}
        onBlur={onCancel}
        onClick={(e) => e.stopPropagation()}
        onKeyDown={(e) => {
          if (composing(e.nativeEvent)) return;
          e.stopPropagation();
          if (e.key === "Enter") {
            e.preventDefault();
            if (problem) return;
            const next = text.trim();
            if (next === value.trim()) onCancel();
            else onCommit(next);
          } else if (e.key === "Escape") {
            e.preventDefault();
            onCancel();
          }
        }}
        className={cx(
          "h-7 w-full min-w-0 rounded-control bg-inset px-2 text-tree-row text-ink outline-none placeholder:text-ink-3 pointer-coarse:h-9",
          problem ? "ring-1 ring-red" : "shadow-hairline",
        )}
      />
      {problem && <span id={hintId} role="alert" className="px-0.5 text-submeta leading-snug text-red">{problem}</span>}
    </span>
  );
}
