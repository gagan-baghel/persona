// Settings › Records sent as you › Auto-allow rules (#30587): the "always allow" choices the owner made on approval
// cards, with one-tap revoke and revoke all. The hub makes and checks every rule; this list only shows and revokes.
import { useEffect, useRef, useState } from "react";
import { t } from "../../i18n";
import { autoAllowRuleDuration, autoAllowRuleScope, listAutoAllowRules, revokeAllAutoAllowRules, revokeAutoAllowRule, type AutoAllowRule } from "../../lib/auto-allow";
import type { ScopedAssistantClient } from "../../lib/scoped-assistant-api";
import { connectorName, whenText } from "../../lib/sent";
import { documentPage, visiblePoll } from "../../lib/visible-poll";
import { Button, Dialog, Loading } from "../../ui/atoms";
import { Group } from "./SettingsParts";

export function AutoAllowRules({ client, ownerCurrent }: { client: ScopedAssistantClient; ownerCurrent: () => boolean }) {
  const [rules, setRules] = useState<AutoAllowRule[] | null>(null);
  const [problem, setProblem] = useState("");
  const [busy, setBusy] = useState<string | null>(null);
  const [confirmAll, setConfirmAll] = useState(false);
  const life = useRef({ live: false, seq: 0, busy: false, controller: null as AbortController | null });
  const current = () => life.current.live && ownerCurrent();
  const read = async (keepProblem = false) => {
    const seq = ++life.current.seq;
    life.current.controller?.abort();
    const controller = new AbortController();
    life.current.controller = controller;
    try {
      const value = await listAutoAllowRules(client, controller.signal);
      if (current() && seq === life.current.seq) {
        setRules(value.rules);
        if (!keepProblem) setProblem("");
      }
    } catch {
      if (current() && seq === life.current.seq && !controller.signal.aborted && !keepProblem) {
        setProblem(t("settings-sent.auto_rules_error"));
      }
    } finally {
      if (life.current.controller === controller) life.current.controller = null;
    }
  };
  useEffect(() => {
    const l = life.current;
    l.live = true;
    const stop = visiblePoll(() => { void read(); }, 0, documentPage);
    return () => {
      l.live = false;
      l.seq++;
      l.busy = false;
      l.controller?.abort();
      l.controller = null;
      stop();
    };
    // Keyed by the owning settings lifetime; props do not restart reads.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  const revoke = async (id: string | null) => {
    if (life.current.busy || !current()) return;
    life.current.busy = true;
    setBusy(id ?? "all");
    let failed = false;
    try {
      if (id) await revokeAutoAllowRule(client, id);
      else await revokeAllAutoAllowRules(client);
      if (current()) { setProblem(""); setConfirmAll(false); }
    } catch {
      failed = true;
      if (current()) { setProblem(t("settings-sent.auto_rules_revoke_error")); setConfirmAll(false); }
    } finally {
      try {
        if (current()) await read(failed);
      } finally {
        life.current.busy = false;
        if (current()) setBusy(null);
      }
    }
  };
  return <>
    <Group title={t("settings-sent.auto_rules_title")} footer={t("settings-sent.auto_rules_footer")}>
      <div className="flex flex-col gap-3 px-4 py-3 text-sm text-ink-2">
        {problem && <p role="alert">{problem}</p>}
        {!rules && !problem && <Loading />}
        {rules && !rules.length && <p>{t("settings-sent.auto_rules_empty")}</p>}
        {rules?.map(rule => <div key={rule.id} className="flex flex-col items-start gap-1 border-t border-line pt-3 first:border-t-0 first:pt-0">
          <p className="max-w-full break-words font-medium text-ink">{connectorName(rule.connector)} · {rule.action}</p>
          <p className="max-w-full break-words">{autoAllowRuleScope(rule)} · {autoAllowRuleDuration(rule)}</p>
          {rule.summary && <p className="max-w-full break-words text-ink-3">{rule.summary}</p>}
          {rule.at && <time className="text-ink-3" dateTime={rule.at}>{whenText(rule.at)}</time>}
          <Button busy={busy === rule.id} disabled={busy !== null} onClick={() => { void revoke(rule.id); }}>{t("settings-sent.auto_rules_revoke")}</Button>
        </div>)}
        {rules && rules.length > 1 && (
          <Button tone="quiet" disabled={busy !== null} onClick={() => setConfirmAll(true)}>{t("settings-sent.auto_rules_revoke_all")}</Button>
        )}
      </div>
    </Group>
    <Dialog open={confirmAll} onClose={() => { if (!busy) setConfirmAll(false); }} title={t("settings-sent.auto_rules_revoke_all")} footer={<>
      <Button tone="quiet" disabled={busy !== null} onClick={() => setConfirmAll(false)}>{t("common.cancel")}</Button>
      <Button tone="primary" busy={busy === "all"} onClick={() => { void revoke(null); }}>{t("settings-sent.auto_rules_revoke_all")}</Button>
    </>}>
      <p className="text-meta text-ink-2">{t("settings-sent.auto_rules_revoke_all_confirm")}</p>
    </Dialog>
  </>;
}
