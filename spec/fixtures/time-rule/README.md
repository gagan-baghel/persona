# Time rule fixtures

How a past moment reads on every client (`docs/design/DESIGN_SYSTEM.md`, "5.8 Times"; decided in the card audit of
2026-12-05): within today a relative time, before today the date, split by the calendar day in the device's time zone,
never by 24 hours, so all the records of one day read alike. The exact time is the long-press, tooltip and screen-reader
text, not part of the rule.

| Rule | Cases |
| --- | --- |
| Under 45 seconds: Just now. | `seconds_ago` |
| Within today, under an hour: whole minutes, rounded to the nearest. | `minutes_ago` |
| Within today, from an hour: whole hours, rounded to the nearest; a rounding that reaches 60 minutes moves up to hours. | `hours_ago`, `hours_round_to_the_nearest`, `rounding_moves_up_a_unit` |
| Within today the hours stay under a day: at most 23. | `late_tonight_stays_under_a_day` |
| Before today: the date, never Yesterday, a weekday or a clock time, even minutes before midnight. | `yesterday_within_24_hours`, `yesterday_early`, `earlier_this_year`, `minutes_before_midnight` |
| A date in another year than now's carries the year. | `last_year` |
| A time later today than now (another computer's clock) reads Just now. | `a_clock_ahead` |

- Structure: `{"version": 1, "cases": [...]}`. `input.now` and `input.at` are ISO 8601 times with an offset;
  `input.time_zone` is the IANA zone the calendar day is read in. `expected.form` is `just_now`, `minutes` or `hours`
  (with `count`), or `date` (with the local `date`, `YYYY-MM-DD`, and `shows_year`).
- The words are each client's own (its platform's relative-time and date formats in en, zh-Hans and ja); the fixture
  pins only the form, so a client's test asserts its texts beside the replay.
- The first eight cases are the card audit's table ("now" 2026-12-05 09:41); the cases marked `derived` pin the edges.
- All data is made up.
- Run: Apple's `PersonaTests/WhenTextTests` (`WhenText.form`). The web replays it with its own helper.
- A new case: add it to `cases.json` with its rule in the table above; every replay picks it up.
