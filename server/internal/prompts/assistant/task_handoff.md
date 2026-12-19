{{.Text}}

<todo-handoff>
{{- with .Stage}}
Stage: {{handoffText .}}
{{- end}}
{{- with .ArtifactRef}}
Gate artifact: {{handoffText .}} (verify this exact artifact; the receiver must name it in the receipt)
{{- end}}
{{- with .Summary}}
Contract summary: {{handoffText .}}
{{- end}}
{{- if .Deliverables}}
Deliverables:
{{- range .Deliverables}}
- {{handoffText .}}
{{- end}}
{{- end}}
{{- if .OpenRisks}}
Open risks:
{{- range .OpenRisks}}
- {{handoffText .}}
{{- end}}
{{- end}}
Report this specific check with report_to_supervisor. Use kind "done" with the result and its evidence, or kind "blocked" if the check failed or cannot be completed. Return the receipt before {{.Until}}. Copy these handoff_receipt fields, using the head or artifact_ref you actually checked:
{{.ReceiptJSON}}
</todo-handoff>
