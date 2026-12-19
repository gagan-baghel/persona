// Low-friction inline Enter-to-add control shared by Board column footers and List section footers (#19908 P4-15d).
// Preserves focus across consecutive Enter submissions for rapid multi-item entry and guards IME composition.
import { useEffect, useRef, useState } from "react";
import { t } from "../../i18n";
import { composing } from "../../lib/send-history";
import { IconButton, Spinner, cx } from "../../ui/atoms";
import { Icon } from "../../ui/icons";

export function InlineTodoQuickAdd({
  section,
  sectionLabel,
  variant,
  testIdPrefix,
  onCreate,
}: {
  section: string;
  sectionLabel: string;
  variant: "board" | "list";
  testIdPrefix: string;
  onCreate: (title: string, section: string) => Promise<boolean>;
}) {
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const inputRef = useRef<HTMLInputElement>(null);
  const mountedRef = useRef(true);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const openInput = () => {
    setOpen(true);
    setDraft("");
    requestAnimationFrame(() => inputRef.current?.focus());
  };

  const closeInput = () => {
    if (submitting) return;
    setOpen(false);
    setDraft("");
  };

  const submit = async () => {
    const title = draft.trim();
    if (!title || submitting) return;
    setSubmitting(true);
    try {
      const ok = await onCreate(title, section);
      if (!mountedRef.current) return;
      if (ok) {
        setDraft("");
      }
    } finally {
      if (mountedRef.current) {
        setSubmitting(false);
        requestAnimationFrame(() => inputRef.current?.focus());
      }
    }
  };

  if (!open) {
    return (
      <button
        type="button"
        data-testid={`${testIdPrefix}-add-btn`}
        data-section={section}
        onClick={openInput}
        className={cx(
          "pt-inline-add-trigger",
          variant === "list" && "pt-inline-add-trigger-list",
        )}
      >
        <Icon name="plus" size={13} stroke={2.1} className="shrink-0" />
        <span>{t("personal-todos.board_add_todo")}</span>
      </button>
    );
  }

  return (
    <div
      data-testid={`${testIdPrefix}-add-box`}
      data-section={section}
      className={cx(
        "pt-inline-add-box",
        variant === "list" && "pt-inline-add-box-list",
      )}
    >
      <input
        ref={inputRef}
        type="text"
        value={draft}
        disabled={submitting}
        data-testid={`${testIdPrefix}-add-input`}
        data-section={section}
        aria-label={t("personal-todos.board_add_label", { section: sectionLabel })}
        placeholder={t("personal-todos.board_add_placeholder")}
        onChange={(e) => setDraft(e.target.value)}
        onBlur={() => {
          if (!draft.trim() && !submitting) {
            setOpen(false);
          }
        }}
        onKeyDown={(e) => {
          if (composing(e.nativeEvent)) return;
          if (e.key === "Enter") {
            e.preventDefault();
            void submit();
          } else if (e.key === "Escape") {
            e.preventDefault();
            e.stopPropagation();
            closeInput();
          }
        }}
        className="pt-inline-add-input"
      />
      <div
        className="flex shrink-0 items-center gap-0.5"
        onMouseDown={(e) => e.preventDefault()}
      >
        {submitting ? (
          <Spinner size={12} />
        ) : (
          <>
            <IconButton
              icon="enter"
              size={24}
              iconSize={12}
              label={t("personal-todos.board_add_todo")}
              disabled={!draft.trim()}
              onClick={() => void submit()}
            />
            <IconButton
              icon="x"
              size={24}
              iconSize={12}
              label={t("personal-todos.cancel")}
              onClick={closeInput}
            />
          </>
        )}
      </div>
    </div>
  );
}
