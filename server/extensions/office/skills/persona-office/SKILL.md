---
name: persona-office
description: Create Word documents, PowerPoint slides and Excel workbooks from local files, or inspect an existing Office file.
---

Run the program in this skill's `bin/office` (`bin/office.exe` on Windows) directly, using its absolute path. It reads a named file, not standard input.

- `docx report.md -o report.docx --title "Report"` converts Markdown to a Word document.
- `pptx deck.md -o deck.pptx` starts a slide at each `---` or, if there are no breaks, each level-one or level-two heading.
- `xlsx data.csv -o data.xlsx` reads CSV. For multiple sheets, use a JSON file such as `{"sheets":[{"name":"Sales","header":["Month","Total"],"rows":[["Jan",12]]}]}` instead.
- `check report.docx` inspects a document, presentation or workbook without changing it.

Omit `-o` to write beside the input. Check the returned JSON before sharing the absolute output path from `file`.
