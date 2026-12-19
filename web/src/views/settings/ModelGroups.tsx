// Settings › Models › Connections › Model groups (docs/web/web.md "The user's own groups"): the user's own groups in the
// model panel (lib/model-group-rules.ts), tried before the series it recognizes by itself (Claude, GPT, DeepSeek…,
// lib/model-families.ts), which a gateway's own model IDs can defeat. An advanced item, folded until opened (principle
// 2), with nothing in it the panel groups as it always did. A rule is a pattern and a group name, and the first rule
// that matches wins, so a rule moves up and down; it is changed in its own row, and Remove offers Undo. The focus stays
// with the rule a control moved, changed or removed. Kept in this browser, like the panel's favorites
// (ui/model-panel/store.ts).
import { useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";
import { t } from "../../i18n";
import {
  cleanModelGroupRule,
  MODEL_GROUP_MATCH_MAX,
  MODEL_GROUP_NAME_MAX,
  MODEL_GROUP_RULES_MAX,
  type ModelGroupRule,
} from "../../lib/model-group-rules";
import { composing } from "../../lib/send-history";
import { Button, IconButton, toast } from "../../ui/atoms";
import { modelGroupRules, saveModelGroupRules, useModelGroupRules } from "../../ui/model-panel/store";
import { Disclosure, Group, Row, SettingsHint, settingsInputClass } from "./SettingsParts";

/** Each rule's row key: its text, counted among equal rules. A rule keeps its key wherever the list moves it, so its row
 *  keeps its elements; a change to its text gives it another. */
function ruleKeys(rules: readonly ModelGroupRule[]): string[] {
  const seen = new Map<string, number>();
  return rules.map((r) => {
    const text = `${r.match}\n${r.group}`;
    const n = seen.get(text) ?? 0;
    seen.set(text, n + 1);
    return `${text}\n${n}`;
  });
}

/** A row's controls the focus can be handed to; `editing` is the pattern field of a rule being changed. */
type Control = "up" | "down" | "edit" | "remove" | "editing";

/** Where the focus goes once the list is drawn again: the first of a row's controls that can take it, or the new rule's
 *  pattern. */
type FocusTarget = { key: string; controls: Control[] } | "new";

/** A rule being changed in its own row: which one, and its fields as typed. */
interface Editing {
  key: string;
  match: string;
  group: string;
}

export function ModelGroups() {
  const rules = useModelGroupRules();
  const keys = ruleKeys(rules);
  const [open, setOpen] = useState(false);
  const [match, setMatch] = useState("");
  const [group, setGroup] = useState("");
  const [editing, setEditing] = useState<Editing | null>(null);
  const full = rules.length >= MODEL_GROUP_RULES_MAX;
  const draft = cleanModelGroupRule({ match, group });
  const editIndex = editing ? keys.indexOf(editing.key) : -1;

  // A moved row keeps its elements, but the focus can still be lost: Move up goes off on the first row, the browser
  // may drop the focus of an element it moves, and a changed rule is drawn anew. So the control that acted names where
  // the focus goes, and it is put there once the list is drawn.
  const controls = useRef(new Map<string, HTMLElement>());
  const newPattern = useRef<HTMLInputElement>(null);
  const focusNext = useRef<FocusTarget | null>(null);
  const control = (key: string, c: Control) => (el: HTMLElement | null) => {
    if (el) controls.current.set(`${key}\n${c}`, el);
    else controls.current.delete(`${key}\n${c}`);
  };
  useLayoutEffect(() => {
    const want = focusNext.current;
    if (!want) return;
    focusNext.current = null;
    if (want === "new") {
      newPattern.current?.focus();
      return;
    }
    const el = want.controls
      .map((c) => controls.current.get(`${want.key}\n${c}`))
      .find((x) => x && !(x as HTMLButtonElement).disabled);
    el?.focus();
  });

  const add = () => {
    if (!draft || full) return;
    // ready for the next one
    focusNext.current = "new";
    saveModelGroupRules([...rules, draft]);
    setMatch("");
    setGroup("");
  };
  const move = (i: number, by: -1 | 1) => {
    const j = i + by;
    if (j < 0 || j >= rules.length) return;
    const next = [...rules];
    [next[i], next[j]] = [next[j], next[i]];
    focusNext.current = { key: keys[i], controls: by < 0 ? ["up", "down", "edit"] : ["down", "up", "edit"] };
    saveModelGroupRules(next);
  };
  const startEdit = (key: string, rule: ModelGroupRule) => {
    focusNext.current = { key, controls: ["editing"] };
    setEditing({ key, match: rule.match, group: rule.group });
  };
  const saveEdit = () => {
    const rule = editing && cleanModelGroupRule(editing);
    if (editIndex < 0 || !rule) return;
    const next = rules.map((r, n) => (n === editIndex ? rule : r));
    focusNext.current = { key: ruleKeys(next)[editIndex], controls: ["edit"] };
    setEditing(null);
    saveModelGroupRules(next);
  };
  const cancelEdit = () => {
    if (!editing) return;
    focusNext.current = { key: editing.key, controls: ["edit"] };
    setEditing(null);
  };
  const remove = (i: number) => {
    const rule = rules[i];
    const next = rules.filter((_, n) => n !== i);
    const after = ruleKeys(next);
    const neighbour = after[i] ?? after[i - 1];
    focusNext.current = neighbour ? { key: neighbour, controls: ["remove"] } : "new";
    saveModelGroupRules(next);
    toast(t("settings-modelgroups.removed", { pattern: rule.match }), "ok", {
      label: t("settings-modelgroups.undo"),
      run: () => {
        // back where it was, among the rules as they are by then. A list that has filled up meanwhile is left as it is,
        // and says so: putting the rule back would push the last one out.
        const now = modelGroupRules();
        if (now.length >= MODEL_GROUP_RULES_MAX) {
          toast(t("settings-modelgroups.full", { count: MODEL_GROUP_RULES_MAX }), "error");
          return;
        }
        saveModelGroupRules([...now.slice(0, i), rule, ...now.slice(i)]);
      },
    });
  };
  const onNewKey = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "Enter" && !composing(e.nativeEvent)) add();
  };
  const onEditKey = (e: KeyboardEvent<HTMLInputElement>) => {
    if (composing(e.nativeEvent)) return;
    if (e.key === "Enter") {
      saveEdit();
    } else if (e.key === "Escape") {
      e.preventDefault();
      cancelEdit();
    }
  };

  return (
    <Disclosure
      title={t("settings-modelgroups.title")}
      badge={rules.length ? t("settings-modelgroups.count", { count: rules.length }) : undefined}
      open={open}
      onToggle={() => setOpen((o) => !o)}
    >
      <Group footer={t("settings-modelgroups.footer")}>
        {rules.map((rule, i) => {
          const key = keys[i];
          if (editing && i === editIndex) {
            return (
              <div key={key} data-model-group-rule={rule.match} data-editing="">
                <Row label={t("settings-modelgroups.edit_rule")} stackOnNarrow>
                  <input
                    ref={control(key, "editing")}
                    className={`${settingsInputClass} font-mono`}
                    aria-label={t("settings-modelgroups.pattern")}
                    value={editing.match}
                    maxLength={MODEL_GROUP_MATCH_MAX}
                    onChange={(e) => {
                      const value = e.target.value;
                      setEditing((d) => d && { ...d, match: value });
                    }}
                    onKeyDown={onEditKey}
                    spellCheck={false}
                    autoComplete="off"
                  />
                  <input
                    className={settingsInputClass}
                    aria-label={t("settings-modelgroups.group")}
                    value={editing.group}
                    maxLength={MODEL_GROUP_NAME_MAX}
                    onChange={(e) => {
                      const value = e.target.value;
                      setEditing((d) => d && { ...d, group: value });
                    }}
                    onKeyDown={onEditKey}
                    autoComplete="off"
                  />
                  <Button tone="secondary" disabled={!cleanModelGroupRule(editing)} onClick={saveEdit}>
                    {t("common.save")}
                  </Button>
                  <Button tone="quiet" onClick={cancelEdit}>
                    {t("common.cancel")}
                  </Button>
                </Row>
              </div>
            );
          }
          return (
            <div key={key} data-model-group-rule={rule.match}>
              <Row label={<span className="font-mono">{rule.match}</span>} hint={t("settings-modelgroups.goes_to", { group: rule.group })}>
                <IconButton icon="arrowUp" label={t("settings-modelgroups.up", { pattern: rule.match })} disabled={i === 0} onClick={() => move(i, -1)} buttonRef={control(key, "up")} />
                <IconButton icon="arrowDown" label={t("settings-modelgroups.down", { pattern: rule.match })} disabled={i === rules.length - 1} onClick={() => move(i, 1)} buttonRef={control(key, "down")} />
                <Button tone="quiet" ref={control(key, "edit")} onClick={() => startEdit(key, rule)}>
                  {t("settings-modelgroups.edit")}
                  <span className="sr-only"> {rule.match}</span>
                </Button>
                <Button tone="quiet" ref={control(key, "remove")} onClick={() => remove(i)}>
                  {t("settings-modelgroups.remove")}
                  <span className="sr-only"> {rule.match}</span>
                </Button>
              </Row>
            </div>
          );
        })}
        {rules.length === 0 && <SettingsHint>{t("settings-modelgroups.empty")}</SettingsHint>}
        {full ? (
          <SettingsHint>{t("settings-modelgroups.full", { count: MODEL_GROUP_RULES_MAX })}</SettingsHint>
        ) : (
          <Row label={t("settings-modelgroups.new_rule")} stackOnNarrow>
            <input ref={newPattern} className={`${settingsInputClass} font-mono`} aria-label={t("settings-modelgroups.pattern")} placeholder={t("settings-modelgroups.pattern_placeholder")} value={match} maxLength={MODEL_GROUP_MATCH_MAX} onChange={(e) => setMatch(e.target.value)} onKeyDown={onNewKey} spellCheck={false} autoComplete="off" />
            <input className={settingsInputClass} aria-label={t("settings-modelgroups.group")} placeholder={t("settings-modelgroups.group_placeholder")} value={group} maxLength={MODEL_GROUP_NAME_MAX} onChange={(e) => setGroup(e.target.value)} onKeyDown={onNewKey} autoComplete="off" />
            <Button tone="secondary" disabled={!draft} onClick={add}>
              {t("settings-modelgroups.add")}
            </Button>
          </Row>
        )}
      </Group>
    </Disclosure>
  );
}
