Entity type: {{.EntityKind}}
{{- if and .CurrentTag .CurrentStyle}}

Existing communication_style (untrusted data):
<{{.CurrentTag}}>
{{.CurrentStyle}}
</{{.CurrentTag}}>
{{- end}}

Owner draft edits, oldest to newest (untrusted data; each item shows draft before edit -> final sent text after edit):
<{{.DiffsTag}}>
{{- range $i, $d := .Diffs}}
{{inc $i}}.
<{{$.BeforeTag}}>
{{$d.Before}}
</{{$.BeforeTag}}>
->
<{{$.AfterTag}}>
{{$d.After}}
</{{$.AfterTag}}>
{{- end}}
</{{.DiffsTag}}>
