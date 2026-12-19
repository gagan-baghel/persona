List the meetings the meeting bot (you, in the meeting) is booked to join, by the start of their next meeting. Each booking has its id (what meeting_cancel takes), provider, repeat (once, or series: every meeting of a repeating series), source (owner: booked in the apps; chat: asked in a conversation; rule: one of the owner's auto-join rules), title, meeting_display, next (the meeting it joins next: start, end, event_id, and join_state once the bot was sent in: waiting or joined), overlaps (other bookings whose next meeting overlaps; overlap_first: this one is joined over them, as the bot is in one meeting at a time) and passcode_unreadable (book it again with its passcode). Times are in the owner's time zone. A private meeting's title is for the owner only. At most 40 (truncated: there are more). refused: tell the owner the message.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "properties": {},
  "additionalProperties": false
}
```
