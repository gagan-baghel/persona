<persona-context kind="engine-switch" title="Handoff" from="{{attr .From}}" to="{{attr .To}}"{{with .Model}} model="{{attr .}}"{{end}}{{if .Resumed}} resumed="1"{{end}}{{with .HandoffID}} handoff_id="{{attr .}}"{{end}}{{with .TodoID}} todo_id="{{attr .}}"{{end}}{{with .FromTier}} from_tier="{{attr .}}"{{end}}{{with .ToTier}} to_tier="{{attr .}}"{{end}}>
{{ctx .Text}}
</persona-context>

{{.Message}}
