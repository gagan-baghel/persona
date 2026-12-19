# Interactive views in UI v14 and v15

Use `model` on the View, `$expr` in bindable fields, and `control_bar` or `Action.set` for local changes with
no hub round trip. A `View.model` JSON object can contain up to 32 KB (32,768 UTF-8 bytes), 128 keys total across
all objects, and arrays of up to 256 elements. Containers can nest to depth four, counting the root as one.
Keys are 1–128 characters. Use finite numbers, strings up to 2,000 characters, booleans, and null at the leaves.

## Tabs, steppers, and filters

In UI v15, `visible` on a section or component is a boolean literal or a binding that returns a boolean.
Omit it to show the item by default. Use `control_bar` with `kind: "pills"` to set a model value, and read that
value with `get` in `visible` bindings. Choose a default that shows useful content immediately. Use an enum-like
string for tabs, a step number for a walkthrough, or a group plus an "All" option for a filter. Keep the control
visible and give the conditional content stable keys. On supporting clients, visibility changes without a request.
Older clients may display every panel, so label panels and summarize the full answer in prose and `fallback`.

```persona-view
{
  "title": "Morning and afternoon garden care",
  "fallback": "Water the herbs in the morning and check the seedlings in the afternoon.",
  "model": {"period": "morning"},
  "sections": [
    {"items": [{"type": "control_bar", "key": "period", "label": "Time of day", "kind": "pills", "bind": "period",
      "options": [{"label": "Morning", "value": "morning"}, {"label": "Afternoon", "value": "afternoon"}]}]},
    {"key": "morning", "title": "Morning", "visible": {"$expr": ["eq", {"$expr": ["get", "period"]}, "morning"]},
     "items": [{"type": "markdown", "text": "Water the herbs while the soil is cool."}]},
    {"key": "afternoon", "items": [{"type": "markdown", "key": "seedlings",
     "visible": {"$expr": ["eq", {"$expr": ["get", "period"]}, "afternoon"]},
     "text": "**Afternoon** — Check the seedlings for dry soil."}]}
  ]
}
```

For a stepper, use the same layout with pill values `1`, `2`, and so on. For a filter, show an item when its
group matches the selection or when the selection is `"all"` using `or` and `eq`. An ordinary static comparison
belongs in a Markdown table in the reply.

## Bindings

A call is `{"$expr": [op, ...args]}`. Use JSON scalars or nested calls as arguments. The array contains 1–16 items
including the operator. The AST has a maximum depth of eight and 200 nodes. Use only a single level of `map`.
Keys and paths cannot use `__proto__`, `constructor`, or `prototype`. Use bindings only where a field accepts them,
and return its expected number, string, boolean, tone, or color.

| Operator | Arguments and result |
| --- | --- |
| `add` | `a, b, ...` gives the sum. |
| `sub` | `a, b, ...` subtracts the following values from the first. A single value is negated. |
| `mul` | `a, b, ...` gives the product. |
| `div` | `a, b` divides by `b`. A zero divisor yields null. |
| `mod` | `a, b` gives the remainder. A zero divisor yields null. |
| `round` | `number, digits?` rounds to that many decimal places. The default is zero. |
| `clamp` | `number, low, high` bounds the number to that interval. |
| `min` | `a, b, ...` returns the smallest number. |
| `max` | `a, b, ...` returns the largest number. |
| `eq` | `a, b` tests equality. |
| `ne` | `a, b` tests inequality. |
| `lt` | `a, b` tests whether `a` is less than `b`. |
| `lte` | `a, b` tests whether `a` is less than or equal to `b`. |
| `gt` | `a, b` tests whether `a` is greater than `b`. |
| `gte` | `a, b` tests whether `a` is greater than or equal to `b`. |
| `and` | `a, b, ...` tests whether every argument is truthy. |
| `or` | `a, b, ...` tests whether any argument is truthy. |
| `not` | `condition` negates its truth value. |
| `if` | `condition, then, else?` evaluates the selected branch. The default otherwise is null. |
| `fmt` | `template, a, b, ...` replaces `{0}`, `{1}`, and so on with formatted arguments. |
| `concat` | `a, b, ...` joins arguments as strings. |
| `fixed` | `number, digits?` returns a string with that many decimal places. The default is zero. |
| `percent` | `ratio, digits?` multiplies the ratio by 100, formats it, and appends a percent sign. |
| `get` | `segment, ...` reads a model path. Use dotted object keys or zero-based numeric array positions. |
| `len` | `value` counts string characters, array elements, or object keys. |
| `map` | `array, expression` evaluates the expression for each element. Use `{"$expr": ["get", "$item"]}` to read that element. |
| `index` | `array, index` reads a zero-based array position or yields null if out of range. |
| `lookup` | `key, object, default?` reads a key in a model object or a literal lookup table. A missing key returns the default or null. |

Use these exact enums. Omit optional color fields for the renderer's default. Where an object accepts both tone
and color for the same part, choose one.

- **Tone** — `neutral`, `positive`, `caution`, `danger`.
- **Color** — `red`, `orange`, `amber`, `yellow`, `green`, `teal`, `blue`, `indigo`, `purple`, `pink`, `gray`.

## Controls, formulas, and cells

| Component or action | Contract |
| --- | --- |
| `control_bar` | Set `bind` to a model key of 1–64 characters. `kind: "pills"` takes 2–8 `options` with a 1–40 character `label` and a scalar `value` (string, number, or boolean). `kind: "slider"` takes finite numbers with `min` less than `max`. An optional `step` must be positive and finite. `unit` is optional and allows up to 16 characters. Provide a starting value among the options or within the slider range. |
| `Action.set` | Map 1–16 model keys (1–64 characters each) to scalars or expressions. It is exclusive of `reply`, `open`, `push`, and `pop` and cannot use `confirm` or `submit`. Local changes leave the card's persistent reply available. |
| `Action.reply` | Use `values` for at most eight string values or bindings returning strings. Use `fmt` or `fixed` to return numbers as strings. |
| `formula` | Give 1–32 `terms` with `kind` of `symbol`, `op`, `value`, `fraction`, or `group`. Leaf terms require `text` and can use `sub` or `sup`. Fractions require non-empty `num` and `den`, and groups require non-empty `children`. Use up to 16 terms per nested array and depth eight. |
| `cell_strip` | Give 1–64 cells to show a byte sequence, lanes, or a proportional split. Each cell needs a `label` and can carry `id`, `value`, `width_ratio`, `active`, and a semantic color. |
| `matrix_grid` | Give 1–16 `columns` and 1–256 cells in row-major order. Optional `row_labels` and `col_labels` each allow 16 entries. Use the same cell shape as a strip. |

For example, the user asks to explore processing 240 records with 4 workers that each handle 12 records per
second. Start at those values. The initial completion estimate is 5 seconds. The worker and rate controls update
the estimate locally. An optional button sends the explored values to the conversation for an explanation.

```persona-view
{
  "title": "Processing time",
  "fallback": "240 records take 5 seconds with 4 workers processing 12 records each per second. Explore the worker count and processing rate.",
  "model": {"records": 240, "workers": 4, "rate": 12},
  "sections": [{
    "items": [
      {
        "type": "control_bar", "key": "workers", "kind": "pills", "label": "Workers", "bind": "workers",
        "options": [{"label": "2", "value": 2}, {"label": "4", "value": 4}, {"label": "8", "value": 8}]
      },
      {
        "type": "control_bar", "key": "rate", "kind": "slider", "label": "Rate per worker",
        "bind": "rate", "min": 4, "max": 24, "step": 1, "unit": "records/s"
      },
      {"type": "formula", "terms": [
        {"kind": "symbol", "text": "Time"},
        {"kind": "op", "text": "="},
        {"kind": "fraction",
         "num": [{"kind": "value", "text": {"$expr": ["fmt", "{0}", {"$expr": ["get", "records"]}]}}],
         "den": [
           {"kind": "value", "text": {"$expr": ["fmt", "{0}", {"$expr": ["get", "workers"]}]}},
           {"kind": "op", "text": "×"},
           {"kind": "value", "text": {"$expr": ["fmt", "{0}", {"$expr": ["get", "rate"]}]}}
         ]}
      ]},
      {"type": "stat_grid", "stats": [
        {"label": "Time", "value": {"$expr": ["fixed", {"$expr": ["div",
          {"$expr": ["get", "records"]},
          {"$expr": ["mul", {"$expr": ["get", "workers"]}, {"$expr": ["get", "rate"]}]}
        ]}, 1]}, "detail": "seconds"}
      ]},
      {"type": "button", "title": "Reset settings", "action": {"id": "reset", "set": {"workers": 4, "rate": 12}}},
      {"type": "button", "title": "Explain this estimate", "action": {
        "id": "explain-estimate", "reply": "Explain this processing-time estimate.",
        "values": {
          "workers": {"$expr": ["fmt", "{0}", {"$expr": ["get", "workers"]}]},
          "rate": {"$expr": ["fmt", "{0}", {"$expr": ["get", "rate"]}]}
        }
      }}
    ]
  }]
}
```

This four-byte layout shows two header bytes followed by two payload bytes. The cells preserve the same roles
in both views.

```persona-view
{
  "title": "Packet layout",
  "fallback": "Offsets 0 and 1 contain version and length. Offsets 2 and 3 contain the two payload bytes.",
  "sections": [{
    "items": [
      {"type": "cell_strip", "title": "Byte ranges", "cells": [
        {"id": "header", "label": "Header", "value": "0–1", "width_ratio": 0.5, "active": true, "color": "indigo"},
        {"id": "payload", "label": "Payload", "value": "2–3", "width_ratio": 0.5, "color": "gray"}
      ]},
      {"type": "matrix_grid", "title": "Bytes", "columns": 2,
       "row_labels": ["Header", "Payload"], "col_labels": ["First byte", "Second byte"], "cells": [
        {"label": "Version", "value": "0", "color": "indigo"},
        {"label": "Length", "value": "1", "color": "indigo"},
        {"label": "Data", "value": "2", "color": "gray"},
        {"label": "Data", "value": "3", "color": "gray"}
      ]}
    ]
  }]
}
```

## Assigned to-do canvas

`todo_visual` takes `{view, summary, expected_hash}` for your assigned open to-do. Before composing, call
`todo_decisions` and use that same snapshot's todo fields (notes, completion, relationships), decisions, blockers,
external observations and exact `material_revision`; pass the token as `expected_hash`. If the server says the material or observations changed,
read again and recompose from the fresh snapshot.
An optional `todo_id` must match the assignment. Submit one declarative UI v14 canvas up to 32 KiB, without HTML,
named pages, secret fields, image refs, or row or tile controls. Use `model`, `$expr`, `control_bar`, and `Action.set`
for local exploration. Refresh the summary with the current conclusion and next step. Persona derives the source
conversation, Agent identity, and freshness. In `text_only`, keep the plain-text summary and factual timeline and
skip generating new visuals.
