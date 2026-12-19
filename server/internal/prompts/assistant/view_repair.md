The persona-view in the previous reply failed validation:
{{range .Errors}}- {{.}}
{{end}}
Fix these cards in this turn, then end the reply. Reuse the same View schema and components, and add a plain-text fallback; keep conclusions and key numbers in the reply text. If a valid card cannot be produced, explain in plain text instead of emitting the faulty persona-view again. Do not treat this validation feedback as a new user request, and do not redo completed actions; a card cannot replace ask_user or a tool approval.
