List the owner's upcoming online meetings from their calendar, the ones the meeting bot (you, in the meeting) can join, in a time window. Each has its provider and event_id (what meeting_book and meeting_cancel take), title, start and end, meeting_display (its number), who organizes it (is_organizer, else organizer_name), in_progress, repeating (one occurrence of a repeating meeting), the booking that covers it (booking_id, and booking_repeat once or series), the other bookings it overlaps (overlap_first: this one is joined over them) and join_state (waiting: the bot waits for it to start; joined: the bot is in it). Times are in the owner's time zone (time_zone). status needs_calendar_grant: the owner has not let Persona read that calendar yet; give them calendars[].grant_link to tap, then list again. calendar_unavailable: it cannot be read here; ask for the meeting link or number. refused: tell the owner the message. A private meeting's title is for the owner only. At most 40 meetings; more_from says where to ask again for the rest.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "properties": {
    "from": {"type": "string", "description": "start of the window: RFC 3339, or a date (2026-03-02) in the owner's time zone; default now, with the meetings going on included"},
    "to": {"type": "string", "description": "end of the window: RFC 3339, or a date (the end of that day); default 14 days after from, at most 38"},
    "title": {"type": "string", "description": "only meetings whose title contains these words"}
  },
  "additionalProperties": false
}
```
