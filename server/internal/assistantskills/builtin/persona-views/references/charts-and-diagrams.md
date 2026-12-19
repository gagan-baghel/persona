# Charts and diagrams

| Intent | Component |
| --- | --- |
| Lead with context | `header` with a `title`, up to four `badges`, and up to eight short `facts` with `label` and `value`. |
| Feature one figure or a few related figures | `metric` or `stat_grid` with 1–6 `stats`. Each metric or stat uses a string `label` and `value`, with optional `detail` for units or context and a `spark` for a short trend. |
| Compare static values | Markdown table in the reply. Use a native table when sorting or highlighting supports exploration and the card also provides a summary, chart, or controls. |
| Show progress toward a goal | `progress` with `label` and `ratio` from 0 to 1. Use `ratio` for the fraction and optional `detail` for the count. The component has no `value` field. |
| Explain or show a state | `markdown` with `text` for short explanations, `empty` with `title` when there are no results, or `loading` with an optional `title` while results are pending. |

A `spark` is a trend without axes. Give it 2–60 numeric `values` in reading order and optional `tone` or `color`.
Use a full `chart` when labels or units matter. State the takeaway in prose and provide exact figures there if needed.

## Chart

Use `type: "chart"`, a `kind`, and 1–4 `series`. Name each series when there is more than one.
Each point needs a string `label` and a numeric `value`; `display` can override the formatted number.
Series must share the same labels in the same order. A series `name`, point `label`, and point `display` each
allow up to 40 characters. Use semantic `tone` or `color` per series. The optional chart `unit` keeps the figure
and its unit separate. Label important differences in words so they remain clear without color.

| `kind` | Shape |
| --- | --- |
| `line`, `bar`, `area` | 1–120 points per series. Use `kind: "bar"` with `stacked: true` for stacked bars. |
| `candlestick` | One unstacked series with 1–240 points, each with `open`, `high`, `low`, and `close`. Set `value` to `close`. The low and high must bound both open and close. Optionally include nonnegative `volume` on every point and set `rising` to `green` or `red`. |
| `donut`, `pie` | One unstacked series with 2–8 distinct labels, nonnegative values, and a positive total. A donut can also use `center` for up to 20 characters. |

## Diagram

Use a `diagram` for algorithm flows, pipelines, architecture, and spatial comparisons. Give it an `alt` of
1–300 characters, `view_box: [x, y, width, height]` with positive dimensions, and 1–128 `nodes`.

- Each node has a `kind` of `rect`, `circle`, `line`, `path`, `text`, or `group`. A group takes up to 64 `children`.
- Use numeric geometry, SVG path data in `d` for a path, and `text` plus an optional `text_anchor` for text.
- Use `fill_tone` and `stroke_tone` for semantic tones, or `fill_color` and `stroke_color` for named colors.
  The geometry and semantic styles support bindings where allowed. Keep scripts, external `href` and `url()`
  references, and `<foreignObject>` out of the diagram.

```persona-view
{
  "title": "Order processing",
  "fallback": "The pipeline received 30 orders, validated 27, and packed 24. Six orders have not reached packing.",
  "sections": [{
    "items": [
      {"type": "stat_grid", "stats": [
        {"label": "Received", "value": "30", "detail": "orders"},
        {"label": "Packed", "value": "24", "detail": "orders", "tone": "positive"}
      ]},
      {"type": "chart", "kind": "bar", "unit": "orders", "series": [{
        "name": "Orders", "points": [
          {"label": "Received", "value": 30},
          {"label": "Validated", "value": 27},
          {"label": "Packed", "value": 24}
        ]
      }]},
      {
        "type": "diagram",
        "alt": "Orders move from intake to validation and then to packing.",
        "view_box": [0, 0, 320, 64],
        "nodes": [
          {"kind": "circle", "x": 45, "y": 20, "r": 4, "fill_tone": "neutral"},
          {"kind": "circle", "x": 160, "y": 20, "r": 4, "fill_tone": "neutral"},
          {"kind": "circle", "x": 275, "y": 20, "r": 4, "fill_tone": "positive"},
          {"kind": "path", "d": "M 58 20 H 145 M 140 16 L 145 20 L 140 24", "stroke_tone": "neutral", "stroke_width": 1},
          {"kind": "path", "d": "M 173 20 H 260 M 255 16 L 260 20 L 255 24", "stroke_tone": "neutral", "stroke_width": 1},
          {"kind": "text", "x": 45, "y": 48, "text": "Intake", "text_anchor": "middle", "fill_tone": "neutral"},
          {"kind": "text", "x": 160, "y": 48, "text": "Validation", "text_anchor": "middle", "fill_tone": "neutral"},
          {"kind": "text", "x": 275, "y": 48, "text": "Packing", "text_anchor": "middle", "fill_tone": "neutral"}
        ]
      }
    ]
  }]
}
```

## Graph and steps

Use `graph` for relationships and topology. Give nodes unique IDs, make `edges` point from parent to child, and keep
the graph acyclic. Use `layout: "layered"` when a node has several parents. Use a `diagram` when positions carry
meaning, or Mermaid in the reply for a simple static flow.

Write a flow or a layered graph top to bottom: set `direction: "down"` on flows, and on layered graphs whose parents
have several children. Most people read the reply on a phone, where a left-to-right graph runs off the side and has
to be pinched to be read, while a top-to-bottom one can be read as it opens. Leave `direction` out only when the
shape itself wants width, such as a two- or three-step pipeline in a single row.

Keep a top-to-bottom graph thin and its nodes short. The title of a node stays on one line in the card on a phone,
so keep it to about 12 characters and put the detail in `subtitle` or in the node's `detail`. A node with more than
six children of its own reads as a wall on a phone: group its children by `group`, or split the graph into one for
the outline and one for the crowded part. A step of the walkthrough points at one to three nodes, so each step is
one thing to look at rather than the whole graph again.

In UI v15, a graph edge can have a `label` up to 40 characters and a semantic `tone`. Use up to 20 `steps` to
walk through the same graph. Each step has a `title` (1–120 characters), optional `detail` (up to 500 characters),
up to 60 distinct node IDs, and up to 120 distinct directed `{from, to}` edges. Each listed node and edge must
already exist in the graph. Keep the whole story understandable when clients show only the base graph.

```persona-view
{
  "title": "How orders reach packing",
  "fallback": "Intake sends 30 orders to validation. Validation clears 27 for packing and sends three to review.",
  "sections": [{"items": [{
    "type": "graph",
    "nodes": [
      {"id": "intake", "title": "Intake"}, {"id": "validate", "title": "Validation"},
      {"id": "pack", "title": "Packing"}, {"id": "review", "title": "Review"}
    ],
    "edges": [
      {"from": "intake", "to": "validate", "label": "30 received"},
      {"from": "validate", "to": "pack", "label": "27 cleared", "tone": "positive"},
      {"from": "validate", "to": "review", "label": "3 need review", "tone": "caution"}
    ],
    "steps": [
      {"title": "Receive", "detail": "All orders enter validation.", "nodes": ["intake", "validate"],
       "edges": [{"from": "intake", "to": "validate"}]},
      {"title": "Route", "detail": "Cleared orders proceed to packing.", "nodes": ["validate", "pack", "review"],
       "edges": [{"from": "validate", "to": "pack"}, {"from": "validate", "to": "review"}]}
    ]
  }]}]
}
```

## Small multiples

Use a `grid` for tiles viewed together and a `carousel` for a horizontal sequence. Compare the same measure, unit,
and time range in each tile. Use a `badge` for a short state label, `active` when a tile is actually on, and `spark`
for a trend. Use `grid.max_columns` to keep the tiles legible. For a carousel, use `width` of `narrow`, `regular`, or `wide`.

```persona-view
{
  "title": "Water use by zone",
  "fallback": "The active Herb bed used 8 L today. The Flower bed finished at 5 L.",
  "sections": [{"items": [
    {"type": "header", "title": "Garden water use", "badges": [{"text": "Updated today"}],
     "facts": [{"label": "Window", "value": "Three days"}]},
    {"type": "grid", "max_columns": 2, "tiles": [
      {"title": "Herb bed", "value": "8 L", "active": true,
       "badge": {"text": "Watering", "tone": "positive"}, "spark": {"values": [4, 6, 8]}},
      {"title": "Flower bed", "value": "5 L", "badge": {"text": "Finished"}, "spark": {"values": [4, 5, 5]}}
    ]}
  ]}]
}
```

## Sortable table and cell styles

Use 1–8 `columns` (each has a `title`) and up to 100 `rows`. Keep `rows` as arrays of strings with one cell per
column. In UI v15, set `sortable: true` for sortable columns. In optional `cell_styles` (up to 200 entries), use
unique, zero-based `{row, col}` positions within the original data. Set a `tone`, a `badge`, or both, with either
`tone` or `color` inside a badge. The meaning should still be clear in the original string cells.

```persona-view
{
  "title": "Order delays",
  "fallback": "Two of three routes are on time. Hillside is delayed by 12 minutes.",
  "sections": [{"items": [
    {"type": "header", "title": "Order delays", "facts": [{"label": "Window", "value": "This morning"}]},
    {"type": "stat_grid", "stats": [{"label": "On time", "value": "2 of 3", "spark": {"values": [3, 3, 2]}}]},
    {"type": "chart", "kind": "bar", "unit": "min", "series": [{"name": "Delay", "points": [
      {"label": "Hillside", "value": 12}, {"label": "Lakeside", "value": 0}, {"label": "Market", "value": 0}
    ]}]},
    {"type": "table", "sortable": true, "columns": [{"title": "Route"}, {"title": "Delay (min)"}],
     "rows": [["Hillside", "12"], ["Lakeside", "0"], ["Market", "0"]],
     "cell_styles": [{"row": 0, "col": 0, "badge": {"text": "Delayed", "tone": "caution"}},
                     {"row": 0, "col": 1, "tone": "caution"}]}
  ]}]
}
```
