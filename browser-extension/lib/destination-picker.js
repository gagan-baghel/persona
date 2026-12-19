// Shared by the popup module and the isolated classic content scripts.
(() => {
  const groupLabels = {
    pinned: "destinationPinned",
    recent: "destinationRecent",
    agents: "destinationAgents",
  };
  const stateLabels = {
    needs_you: "destinationNeedsYou",
    working: "destinationWorking",
    unread: "destinationUnread",
    idle: "destinationIdle",
    done: "destinationDone",
    offline: "destinationOffline",
  };
  const day = 86_400_000;
  let instance = 0;
  const keyOf = (target) => target ? JSON.stringify([target.hubUrl, target.machineId, target.sessionId]) : "";
  const labelOf = (target, text) => target ? target.label || text("destinationUntitled") : text("draftMain");

  function filterGroups(targets, query, text, selectedKey = "", now = Date.now()) {
    const term = query.trim().toLowerCase();
    const main = { group: "main", label: text("draftMain") };
    const matches = (...values) => values.some((value) => typeof value === "string" && value.toLowerCase().includes(term));
    const groups = [{ name: "", items: matches(main.label) ? [main] : [] }];
    for (const [name, label] of Object.entries(groupLabels)) {
      const heading = text(label);
      const items = targets.filter((row) => {
        if (row.group !== name) return false;
        if (term) {
          return matches(labelOf(row, text), heading, row.machineName, row.spaceName,
            row.automated ? text("destinationAutomated") : "");
        }
        // Keep the current destination and active work visible, even in an older automated chat.
        const active = ["working", "needs_you"].includes(stateOf(row));
        return name !== "recent" || !row.automated || active || keyOf(row) === selectedKey ||
          now - (Date.parse(row.updatedAt) || 0) < 7 * day;
      });
      if (items.length) groups.push({ name: heading, items });
    }
    return groups;
  }

  function stateOf(row) {
    return Object.hasOwn(stateLabels, row.state) ? row.state : row.status === "blocked" ? "needs_you" : row.status;
  }

  function relativeAge(at, formatter, now) {
    const age = now - Date.parse(at);
    if (!Number.isFinite(age)) return "";
    for (const [unit, ms] of [["year", 365 * day], ["month", 30 * day], ["day", day], ["hour", 3_600_000], ["minute", 60_000]]) {
      if (age >= ms) return formatter.format(-Math.floor(age / ms), unit);
    }
    return formatter.format(0, "second");
  }

  const css = `
    .destination-picker { display: grid; gap: 4px; min-width: 0; font: 13px/1.4 var(--ext-font); }
    .destination-picker-label { color: var(--ext-ink-2); font-size: 12px; font-weight: 500; }
    .destination-trigger, .destination-clear {
      border: 1px solid var(--ext-line-strong);
      border-radius: var(--ext-radius-control);
      background: var(--ext-field);
      color: var(--ext-ink);
      font: inherit;
      cursor: pointer;
    }
    .destination-trigger {
      display: flex; align-items: center; justify-content: space-between; gap: 10px;
      min-width: 0; width: 100%; min-height: 34px; padding: 4px 10px; text-align: start;
    }
    .destination-trigger::after {
      content: ""; width: 7px; height: 7px; flex: none; margin: -3px 2px 0 0;
      border: solid var(--ext-ink-3); border-width: 0 1.5px 1.5px 0; transform: rotate(45deg);
    }
    .destination-trigger:disabled, .destination-trigger[aria-disabled="true"] { opacity: .55; cursor: default; }
    .destination-trigger:hover:not(:disabled, [aria-disabled="true"]) { background: var(--ext-hover); }
    .destination-panel {
      position: fixed; z-index: 2147483647;
      display: flex; flex-direction: column; gap: 4px;
      max-height: var(--destination-room); padding: 5px; overflow: hidden;
      color: var(--ext-ink); background: var(--ext-surface); border: var(--ext-border);
      border-radius: var(--ext-radius-card); box-shadow: var(--ext-shadow-overlay);
    }
    .destination-search-row {
      display: flex; align-items: center; flex: none; min-width: 0;
      background: var(--ext-field); border: var(--ext-border); border-radius: var(--ext-radius-control);
    }
    .destination-search-row:focus-within { outline: var(--ext-focus); outline-offset: -1px; }
    .destination-search {
      width: 100%; min-width: 0; min-height: 34px; padding: 5px 9px;
      font: inherit; color: inherit; background: transparent; border: 0; outline: none;
    }
    .destination-search:focus-visible { outline: none; }
    .destination-search::placeholder { color: var(--ext-ink-3); }
    .destination-clear {
      flex: none; width: 30px; height: 30px; margin-inline-end: 2px;
      padding: 0; border: 0; font-size: 18px; line-height: 1;
    }
    .destination-clear:hover { background: var(--ext-hover); }
    .destination-results { min-height: 0; overflow-y: auto; overscroll-behavior: contain; }
    .destination-group-label {
      margin: 3px 0 1px; padding: 3px 8px; color: var(--ext-ink-2); font-size: 11px; font-weight: 600;
    }
    .destination-option {
      display: flex; align-items: center; gap: 7px; min-height: 32px; padding: 6px 8px;
      border-radius: var(--ext-radius-control); cursor: pointer;
    }
    .destination-option[aria-selected="true"] { background: var(--ext-accent-tint); }
    .destination-option:hover, .destination-option[data-active] { background: var(--ext-hover); }
    .destination-option[data-active] { outline: var(--ext-focus); outline-offset: -2px; }
    .destination-option-copy { display: grid; flex: 1; min-width: 0; }
    .destination-clip { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
    .destination-hint, .destination-time { color: var(--ext-ink-2); font-size: 11px; }
    .destination-time { white-space: nowrap; }
    .destination-dot { width: 7px; height: 7px; flex: none; border-radius: 50%; background: var(--ext-ink-3); }
    .destination-dot[data-state="working"] { background: var(--ext-orange); }
    .destination-dot[data-state="needs_you"] { background: var(--ext-needs); }
    .destination-dot:is([data-state="unread"], [data-state="done"]) { background: var(--ext-green); }
    .destination-check { color: var(--ext-accent-ink); }
    .destination-feedback { color: var(--ext-ink-2); font-size: 12px; overflow-wrap: anywhere; }
    .destination-panel .destination-feedback { padding: 3px 8px; }
    .destination-feedback:empty { display: none; }
  `;

  function create({ text, loadTargets, onSelect, selected = null, locale, doc = document }) {
    const id = `destination-picker-${++instance}`;
    const formatter = new Intl.RelativeTimeFormat(locale, { style: "narrow", numeric: "auto" });
    const node = (tag, cls, content) => {
      const el = doc.createElement(tag);
      el.className = cls;
      if (content) el.textContent = content;
      return el;
    };
    const section = node("div", "destination-picker");
    const label = node("span", "destination-picker-label", text("draftSendTo"));
    label.id = `${id}-label`;
    const trigger = node("button", "destination-trigger");
    const value = node("span", "destination-clip");
    value.id = `${id}-value`;
    trigger.type = "button";
    trigger.append(value);
    trigger.setAttribute("aria-labelledby", `${label.id} ${value.id}`);
    trigger.setAttribute("aria-haspopup", "listbox");
    const panel = node("div", "destination-panel");
    panel.hidden = true;
    const searchRow = node("div", "destination-search-row");
    const search = node("input", "destination-search");
    search.type = "text";
    search.placeholder = text("destinationSearch");
    search.autocomplete = "off";
    search.spellcheck = false;
    search.setAttribute("role", "combobox");
    search.setAttribute("aria-label", text("destinationSearch"));
    search.setAttribute("aria-autocomplete", "list");
    const clear = node("button", "destination-clear", "×");
    clear.type = "button";
    clear.setAttribute("aria-label", text("destinationClearSearch"));
    searchRow.append(search, clear);
    const list = node("div", "destination-results");
    list.id = `${id}-list`;
    list.setAttribute("role", "listbox");
    list.setAttribute("aria-labelledby", label.id);
    for (const control of [trigger, search]) {
      control.setAttribute("aria-controls", list.id);
      control.setAttribute("aria-expanded", "false");
    }
    const feedback = node("div", "destination-feedback");
    feedback.setAttribute("role", "status");
    const error = node("div", "destination-feedback");
    error.setAttribute("role", "status");
    panel.append(searchRow, list, feedback);
    section.append(label, trigger, panel, error);

    let targets = [], rows = [], active = -1;
    let loading = false, selecting = false, disposed = false, version = 0;
    let refreshError = "";
    const view = doc.defaultView;

    function renderValue() {
      const latest = selected && targets.find((row) => keyOf(row) === keyOf(selected));
      value.textContent = labelOf(latest || selected, text);
      trigger.title = value.textContent;
    }

    function activate(index, scroll = false) {
      rows[active]?.element.removeAttribute("data-active");
      active = index;
      const current = rows[active]?.element;
      if (current) {
        current.setAttribute("data-active", "");
        search.setAttribute("aria-activedescendant", current.id);
        if (scroll) current.scrollIntoView({ block: "nearest" });
      } else search.removeAttribute("aria-activedescendant");
    }

    function renderResults(resetActive = false) {
      const previous = rows[active]?.key;
      active = -1;
      rows = [];
      const now = Date.now();
      const selectedKey = keyOf(selected);
      const groups = filterGroups(targets, search.value, text, selectedKey, now);
      const options = doc.createDocumentFragment();
      for (const { name, items } of groups) {
        const group = name ? node("div", "destination-group") : options;
        if (name) {
          group.setAttribute("role", "group");
          group.setAttribute("aria-label", name);
          const heading = node("div", "destination-group-label", name);
          heading.setAttribute("aria-hidden", "true");
          group.append(heading);
          options.append(group);
        }
        for (const row of items) {
          const target = row.group === "main" ? null : row;
          const key = keyOf(target);
          const title = labelOf(target, text);
          const hint = [row.spaceName, row.machineName].filter(Boolean).join(" · ");
          const age = relativeAge(row.updatedAt, formatter, now);
          const state = stateOf(row);
          const status = Object.hasOwn(stateLabels, state) ? text(stateLabels[state]) : "";
          const item = node("div", "destination-option");
          item.id = `${id}-option-${rows.length}`;
          item.setAttribute("role", "option");
          item.setAttribute("aria-selected", String(key === selectedKey));
          item.setAttribute("aria-label", [title, hint, status, age].filter(Boolean).join(", "));
          if (status) {
            const dot = node("span", "destination-dot");
            dot.setAttribute("data-state", state);
            dot.title = status;
            item.append(dot);
          }
          const copy = node("span", "destination-option-copy");
          copy.append(node("span", "destination-clip", title));
          if (hint) copy.append(node("span", "destination-hint destination-clip", hint));
          item.append(copy);
          if (age) {
            const time = node("time", "destination-time", age);
            time.dateTime = row.updatedAt;
            time.title = new Date(row.updatedAt).toLocaleString(locale);
            item.append(time);
          }
          if (key === selectedKey) item.append(node("span", "destination-check", "✓"));
          group.append(item);
          rows.push({ key, target, element: item });
          item.addEventListener("mousedown", (event) => { if (event.isTrusted) event.preventDefault(); });
          item.addEventListener("click", (event) => {
            if (event.isTrusted && list.contains(item)) void choose(target);
          });
        }
      }
      list.replaceChildren(options);
      clear.hidden = !search.value;
      feedback.textContent = refreshError || (loading ? text("destinationLoading") : rows.length ? "" : text("destinationNoMatches"));
      const firstMatch = search.value.trim() && rows.length && (resetActive || previous === undefined);
      const index = firstMatch ? 0 : rows.findIndex((row) => row.key === previous);
      activate(index);
      if (resetActive) list.scrollTop = 0;
    }

    function placePanel() {
      const { top, bottom, left, width } = trigger.getBoundingClientRect();
      const gap = 6;
      const maxHeight = 360;
      const height = doc.documentElement.clientHeight;
      const below = height - bottom - gap;
      const above = top - gap;
      const flip = below < maxHeight && above > below;
      panel.style.left = `${left}px`;
      panel.style.width = `${width}px`;
      panel.style.top = flip ? "auto" : `${bottom + gap}px`;
      panel.style.bottom = flip ? `${height - top + gap}px` : "auto";
      panel.style.setProperty("--destination-room", `${Math.max(0, Math.min(maxHeight, (flip ? above : below) - gap))}px`);
    }

    function close(restoreFocus = false) {
      if (panel.hidden) return;
      panel.hidden = true;
      activate(-1);
      trigger.setAttribute("aria-expanded", "false");
      search.setAttribute("aria-expanded", "false");
      view.removeEventListener("resize", placePanel);
      view.removeEventListener("scroll", placePanel, true);
      if (restoreFocus) trigger.focus({ preventScroll: true });
    }

    async function open() {
      if (trigger.disabled || selecting || disposed || !panel.hidden) return;
      const opened = ++version;
      error.textContent = refreshError = "";
      loading = true;
      search.value = "";
      panel.hidden = false;
      trigger.setAttribute("aria-expanded", "true");
      search.setAttribute("aria-expanded", "true");
      placePanel();
      renderResults(true);
      view.addEventListener("resize", placePanel);
      view.addEventListener("scroll", placePanel, true);
      search.focus({ preventScroll: true });
      let reply;
      try { reply = await loadTargets(); } catch { /* Show the local fallback below. */ }
      if (disposed || opened !== version) return;
      loading = false;
      if (reply?.ok && Array.isArray(reply.targets)) targets = reply.targets;
      else refreshError = reply?.error || text("errorTargetUnavailable");
      renderValue();
      if (!panel.hidden) renderResults();
    }

    async function choose(target) {
      if (panel.hidden || trigger.disabled || selecting || disposed) return;
      selecting = true;
      close(true);
      trigger.setAttribute("aria-disabled", "true");
      error.textContent = "";
      let reply;
      try { reply = await onSelect(target); } catch { /* Keep the current destination. */ }
      if (disposed) return;
      if (reply?.ok) selected = reply.target;
      else error.textContent = reply?.error || text("errorTargetUnavailable");
      selecting = false;
      trigger.removeAttribute("aria-disabled");
      renderValue();
    }

    trigger.addEventListener("click", (event) => {
      if (!event.isTrusted) return;
      if (panel.hidden) void open();
      else close(true);
    });
    trigger.addEventListener("keydown", (event) => {
      if (!event.isTrusted || event.isComposing || event.keyCode === 229 || !["ArrowDown", "ArrowUp"].includes(event.key)) return;
      event.preventDefault();
      event.stopPropagation();
      void open();
      if (!panel.hidden) activate(event.key === "ArrowDown" ? 0 : rows.length - 1, true);
    });
    section.addEventListener("focusout", (event) => {
      if (!section.contains(event.relatedTarget)) close();
    });
    clear.addEventListener("click", (event) => {
      if (!event.isTrusted) return;
      search.focus();
      search.value = "";
      renderResults(true);
    });
    search.addEventListener("input", (event) => {
      if (event.isTrusted && !event.isComposing) renderResults(true);
    });
    search.addEventListener("compositionend", (event) => {
      if (event.isTrusted) renderResults(true);
    });
    panel.addEventListener("keydown", (event) => {
      if (!event.isTrusted || event.isComposing || event.keyCode === 229) return;
      if (event.key === "Escape") close(true);
      else if (event.target !== search) return;
      else if (event.key === "Enter") {
        if (rows[active]) void choose(rows[active].target);
      } else if (event.key === "ArrowDown") activate(Math.min(active + 1, rows.length - 1), true);
      else if (event.key === "ArrowUp") activate(active < 0 ? rows.length - 1 : Math.max(active - 1, 0), true);
      else return;
      event.preventDefault();
      event.stopPropagation();
    });

    renderValue();
    return {
      section,
      setSelected(target) {
        selected = target;
        renderValue();
        if (!panel.hidden) renderResults();
      },
      setDisabled(disabled) {
        if (disabled) close();
        trigger.disabled = disabled;
      },
      dispose() {
        close();
        disposed = true;
      },
    };
  }

  globalThis.PersonaDestinationPicker = { create, css, filterGroups };
})();
