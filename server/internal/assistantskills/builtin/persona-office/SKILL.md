---
name: persona-office
description: Create Word (.docx), PowerPoint (.pptx) or Excel (.xlsx) files, or inspect an existing Office file. Use when the user asks for a report, document, meeting notes, proposal, presentation, deck, slides, spreadsheet or Excel, or to "export to Word / PPT / Excel". Generates with personad on this computer; needs no Office, Python or Node. Not for PDFs, and does not edit an existing Office file (generate a new one).
---

# Office files (persona-office)

Write the content as Markdown (documents, presentations) or JSON / CSV (spreadsheets), then convert it with `scripts/office.sh` in this skill directory.
The script calls `personad office` on this computer; details are in the Persona repository's `docs/assistant/office.md`.

## Steps

1. Write the content to a file in the current working directory (for example `report.md`), and put any images beside it.
2. Generate it: **one command generates one file**, written as `sh <absolute path to this skill directory>/scripts/office.sh docx report.md -o report.docx --title "Weekly report"`.
   The same for pptx and xlsx: `… pptx launch.md`, `… xlsx sales.json`. Without `-o`, the output goes beside the source file.
   Persona allows commands written this way without user approval. Do not build paths with shell variables, and do not join several commands with `;`, `&&` or newlines: that opens an approval card on the user's phone.
   `-o` must name a file of the same kind (`.docx` / `.pptx` / `.xlsx`).
3. Read the `check` field in the command's output: whether the title, page count, page titles, tables and formula count are what you intended. If not, fix the source and generate again.
4. When replying to the user, **write the generated file's absolute path on a line of its own** (the output's `file`). The Persona App shows it as a file; tapping opens the preview, so do not paste the content again.

To inspect an existing Office file, use `sh <this skill's directory>/scripts/office.sh check <file>`; it lists the title, sheets, page titles and so on.

## Word (docx): write Markdown

- Supported:
  - `#` / `##` / `###` headings and paragraphs; **bold**, *italic*, `code`, ~~strikethrough~~, [links](https://…).
  - Ordered and unordered lists, nested; an ordered list starts from the first number you write.
  - GitHub tables: the first row is the header; `:---:` controls alignment.
  - Code blocks, `>` quotes, `- [ ]` / `- [x]` checkboxes.
- `---` is a page break.
- Images: `![caption](image.png)`, with paths relative to the Markdown file. Only PNG / JPEG / GIF, at most the page width. Remote images are not downloaded; only their caption text remains.
- Pages are A4. Body text, headings, tables, code and quotes share one style; do not tune font sizes or colors yourself, and Markdown cannot do it either.

## PowerPoint (pptx): write Markdown, 16:9

- Page breaks: with `---`, split at each `---`; without, each `#` / `##` starts a slide. The first heading on a slide is its title.
- Cover: when the first slide has only a `#` heading and one or two paragraphs, it becomes a cover and the text is the subtitle.
- Use lists for each slide's points; numbered lists keep their numbers. Other paragraphs are lines without bullets. A slide holds at most one image and one table (extras are dropped): with text, the image goes on the right and the table below; with both an image and a table, the image is on the right and the text and table stack on the left.
- Do not put too much on one slide: about 3–6 points, one line each. Text shrinks with the amount (24 pt to 14 pt); split a crowded slide into two.
- There are no speaker notes.

## Excel (xlsx): write JSON or CSV

```json
{"sheets":[{"name":"Sales","header":["Month","Revenue","Cost","Profit","Date"],
  "rows":[["Jan",1200.5,800,"=B2-C2","2026-01-31"],
          ["Feb",1350,900,"=B3-C3","2026-02-28"],
          ["Total","=SUM(B2:B3)","=SUM(C2:C3)","=SUM(D2:D3)",null]],
  "formats":["","#,##0.00","#,##0.00","#,##0.00","yyyy-mm-dd"],
  "widths":[8,12,12,12,12]}]}
```

- A cell may be text, a number, `true` / `false`, `null` (empty), or a formula starting with `=`. Rows are numbered from 1; the header is row 1.
- **Write totals, differences and shares as formulas; do not compute them yourself and enter the number**: when the user changes the data, the result follows.
- Formula values are computed at generation time and written into the file, so previews (including the App's) show them. These are computed:
  - `+ - * / ^ & %` and comparisons;
  - cells, ranges and other sheets: `Sales!B2`; quote a name with spaces as `'Q1 Sales'!B2`;
  - SUM AVERAGE MIN MAX COUNT COUNTA ROUND ABS IF IFERROR AND OR NOT.
  - Other functions (VLOOKUP and so on) can be written, but they calculate only when opened in Excel / Numbers; the preview shows them empty.
- `formats` is each column's Excel number format (`0.00`, `#,##0`, `0%`, `yyyy-mm-dd`). Write `"2026-01-31"` in a date-formatted column and it becomes a real date.
- The header is bold and frozen by default (`"freeze": false` turns that off), and column widths follow the content.
- CSV: the first row is the header; values that look like numbers become numbers, and identifiers such as `007` stay text. A CSV cell starting with `=` (the header included) stays text and is not a formula: write formulas in JSON.

## Not supported

- Editing an existing docx / pptx / xlsx: generate a new file.
- PDF, charts, speaker notes, custom fonts and themes, merged cells, multi-level headers.
- For a chart, draw it as a PNG another way first, then embed it in the document or slide.
