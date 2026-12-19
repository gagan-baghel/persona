{{- /* The room's role during the meeting (docs/assistant/meeting-minutes.md "The room conversation", #28665), message
source meeting: the role as its first message (meeting/room_header) words it, so the room goes by the role it has now.
Changed: the role changed since the room was last told; otherwise it is told the role it has once (a room started before
the role it was told was kept). Why: the role is participant but the meeting bot cannot speak now (an open set of
reasons: voice_outdated, realtime_refused), so it only listens for now and answers show on screen. */ -}}
{{if .Changed}}Your role in this meeting changed. Go by this role from now on, not the one named before.{{else}}This is your role in this meeting; go by it from now on.{{end}} Write nothing in reply.

<persona-context kind="context" title="{{attr .Title}}" url="">
Role: {{if and (eq .Role "participant") .Why}}participant, listening for now: answers are shown on screen only, because {{if eq .Why "voice_outdated"}}the voice extension needs an update before Persona can speak in meetings{{else if eq .Why "realtime_refused"}}the meeting service did not open the meeting's live audio to Persona{{else}}Persona cannot speak in this meeting right now{{end}}; you will be told when answers may be said aloud again{{else if eq .Role "participant"}}participant: answers may be said aloud{{else if eq .Role "notes"}}notes: you keep the topics and highlights only, and nobody asks you anything until the role changes{{else}}listener: answers are shown on screen only{{end}}
</persona-context>
