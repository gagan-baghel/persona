import { useEffect, useState } from "react";
import { currentLanguage } from "../../i18n";
import { api } from "../../lib/api";
import { defaultManager, MANAGER_HEADER, sameManager } from "../../lib/manager-choice";
import { useStore } from "../../lib/store";
import type { Interaction } from "../../lib/types";

export function useApprovalExplanation(ix: Interaction, complex: boolean): string | undefined {
  const manager = ix.manager ?? defaultManager();
  const enabled = useStore(s => s.assistant?.approval_plain_explain === true && sameManager(s.assistant.manager, manager));
  const lang = currentLanguage();
  const id = ix.mirror_of ?? ix.id;
  const created = ix.created_at;
  const key = enabled && complex && created && !ix.private && !ix.secret && !ix.fields?.length && ix.editable_text === undefined
    ? JSON.stringify([manager, id, created, lang]) : undefined;
  const [result, setResult] = useState<{ key: string; explanation: string }>();
  useEffect(() => {
    if (!key || !created) return;
    const controller = new AbortController();
    void api<{ explanation?: string }>(`/assistant/approvals/${encodeURIComponent(id)}/explanation`, {
      method: "POST",
      headers: { [MANAGER_HEADER]: manager, "Accept-Language": lang },
      query: { created_at: created },
      signal: controller.signal,
    }).then(value => {
      if (!controller.signal.aborted && typeof value.explanation === "string" && value.explanation) {
        setResult({ key, explanation: value.explanation });
      }
    }).catch(() => {}); // A missing or unavailable provider leaves the original details usable.
    return () => controller.abort();
  }, [key, id, created, manager, lang]);
  return key && result?.key === key ? result.explanation : undefined;
}
