{{- /* A heard question for a meeting's room (docs/assistant/meeting-minutes.md "Asking the room"), message source
meeting: the lines of the 45 seconds before the tap in a context block, each through ctx, and a line asking for the
question just asked in the room. Captions: no tap, a caption that named Persona (meetingbot captions_ask.go); only a
line that speaks to Persona is answered, anything else is answered with NoAnswer alone. */ -}}
{{if .Captions}}A line of the meeting's captions just named Persona. Answer only if the last of these lines speaks to Persona itself: asks it a question, or asks it to do something. A question for {{if .Owner}}{{.Owner}} or for {{end}}anyone else, or a line that only mentions Persona, is not for you: then reply with exactly {{.NoAnswer}} and nothing else.{{else}}Someone in the room just asked a question. Answer the latest question in these lines that is addressed to Persona or to {{.Owner}}; if they hold none, say in one sentence that you did not catch a question.{{end}}

<persona-context kind="context" title="What was just said ({{.At}})" url="">
{{range .Lines}}[{{.At}}] {{ctx .Text}}
{{end}}</persona-context>
