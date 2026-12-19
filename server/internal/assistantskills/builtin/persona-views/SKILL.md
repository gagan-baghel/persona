---
name: persona-views
description: >-
  Use before constructing persona-view cards, live views, or sandboxed HTML for mechanisms, comparisons, trends,
  progress, or what-if scenarios. Prefer Markdown for static comparisons. Use ask_user
  for required or consequential decisions, with optional read-only context_view. Honor text_only.
---

# Building Persona views

Help people understand an answer or explore a scenario in Assistant.

| Channel | Use it for |
| --- | --- |
| Plain Markdown | Brief answers, prose, instructions, and lists. Use plain text when `text_only` is set. |
| Markdown table, Mermaid, or LaTeX | Static comparisons and exact values, simple flows, and equations that need no controls. |
| Native `persona-view` | Proactive visuals and local interactions that make an answer easier to understand or explore. |
| Sandboxed HTML | A custom visual that Markdown and native components cannot express, on a host that declares support. Use only with non-sensitive data. |

## Feishu / Lark delivery

Feishu draws a `persona-view` fence in the final answer as native Card 2.0 companion cards: `chart` (bar/line/pie; donut→pie, area→line), `stat_grid`/`metric` KPI rows, `table`, and static `diagram` components (rect/circle/line/path/text/group), which are rasterized to a PNG image in the owner's private chat. `html`, `control_bar`, `$expr`, non-reply actions, and pages still have no Feishu renderer and keep only the `fallback` text, as do diagrams in group, topic, push, and digest messages; `reply` actions become signed callback buttons in the owner DM. When the reader is on Feishu/Lark and a trend, comparison, KPI, or mechanism diagram helps, put ONE compact fence with those components in the final message (a `view_show` live card alone never reaches Feishu); keep the conclusion and key numbers in prose and the `fallback` truthful. For a `diagram`, use the exact geometry field names (`x`, `y`, `w`, `h` for `rect`; `x2`, `y2` for `line`; `text`/`text_anchor` for `text`) — see [Charts and diagrams](references/charts-and-diagrams.md#diagram), because unknown field names are silently dropped.

## Plan before building

1. **Question** — What does the reader need to understand, compare, or change?
2. **Visual form** — Choose a trend, topology, small multiples, local controls, or an exact values view.
3. **Component family** — Pick the smallest set that expresses the form. Open one reference below.
4. **Check the table** — If the main content is an unstyled, non-sortable table, use a Markdown table. A title or caption alone adds no reason to use a card.

## Pick a reference

- [Activation matrix and worked examples](references/activation.md) — choose chart, stat, table, diagram, or plain Markdown for the question, with compact patterns.
- [Charts and diagrams](references/charts-and-diagrams.md) for trends, KPIs, labeled graphs with steps, tile comparisons, and sortable tables.
- [Interactive views](references/ui-v14-interactive.md) for `View.model`, `control_bar`, `$expr`, and UI v15 `visible` in tabs, steppers, filters, calculators, and the assigned `todo_visual` canvas.
- [Optional follow-ups and live cards](references/forms-and-live.md) for forms, detail pages, read-only `context_view`, and live updates.
- [HTML sandbox](references/html-sandbox.md) for self-contained custom visuals beyond native components.

## Every card

- Put the conclusion and key figures in prose and a non-empty plain-text `fallback` of at most 2,000 characters.
  The fallback is required for shorthand too. In `compact` density, use a short card or an expandable summary.
- Keep each block at or below 64 KB, with up to three cards per reply, eight named pages at the root, four
  stacked page pushes, and 300 components per page. `display_mode` defaults to `inline`.
- Use native views for Feishu/Lark, mail, local files, private knowledge, and personal to-dos. Keep secrets
  out of all cards. Required choices, consequential confirmations, and missing inputs use `ask_user`.
  Tool approvals use the native approval flow. Card replies are optional.
- Follow Borderless Seamless Flat. Use spacing and soft surfaces for hierarchy, and avoid outer borders,
  shadows, nested boxes, and dividers. Keep titles short and readable at phone widths.
- Use neutral surfaces and text, with muted semantic color for emphasis and red for critical thresholds.
  Keep color meanings consistent and distinguish states in words. Use `tabular-nums` where supported and separate units from values.
- Fix schema errors or Stop validation feedback in the current turn. Keep completed actions and fall back to Markdown if needed.
