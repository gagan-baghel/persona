package promisecheck

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/cronrule"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
)

var daily = lazyre.New(`(?i)每天|每日|天天|毎日|日々|\b(?:daily|every day|each day)\b`)              // i18n-ignore: cadence in source prose
var weekly = lazyre.New(`(?i)每周|每星期|毎週|\b(?:weekly|every week|each week)\b`)               // i18n-ignore: cadence in source prose
var hourly = lazyre.New(`(?i)每小时|毎時|毎時間|\b(?:hourly|every hour)\b`)                        // i18n-ignore: cadence in source prose
var monthly = lazyre.New(`(?i)每月|毎月|\b(?:monthly|every month)\b`)                          // i18n-ignore: cadence in source prose
var recurring = lazyre.New(`(?i)定期|周期性|反复|繰り返し|\b(?:regularly|periodically|repeatedly)\b`) // i18n-ignore: cadence in source prose
var clock = lazyre.New(`(?:^|[^0-9])([01]?[0-9]|2[0-3]):([0-5][0-9])(?:[^0-9]|$)`)
var followAction = lazyre.New(`(?i)核查|核对|跟进|检查|复查|查看|巡检|监控|汇报|提醒|追踪|确认|回查|盯|確認|点検|報告|フォロー|チェック|監視|\b(?:check|review|monitor|track|report|verify|remind|follow[ -]?up)\b`) // i18n-ignore: action in source prose
var self = lazyre.New(`(?i)我(?:们)?(?:会|将|来|接下来|每天|每日|每周|定期|负责|都|再|每月|每小时|每星期|也会|都会|一直|方将)|\b(?:i|we)(?:['’]ll| will)\b|私(?:たち)?[がは]|こちらで`)                                // i18n-ignore: speaker in source prose
// Remove attributive frequencies independently, so a real frequency in the
// same sentence (for example, reviewing the daily logs weekly) still counts.
var frequencyNoun = lazyre.New(`(?i)\b(?:the|a|an|this|that|today['’]s|my|our|your)\s+(?:daily|weekly|monthly|hourly)\s+[\p{L}\p{N}_-]+|(?:每日|每周|每月|每星期|毎日|毎週|毎月)(?:简报|报告|报表|账单|总结|日志|周报|日报|月报|摘要|清单|新闻|の報告|の請求書|のログ)`)       // i18n-ignore: frequency used as an adjective
var attributed = lazyre.New(`(?i)^(?:你|您|用户|主管|あなた|ユーザー|上司|(?:the )?(?:user|supervisor|agent)\b|you\b)|\b(?:said|suggested|would|might)\b|ました|しない|しません|なら|場合|とは限`)                                                            // i18n-ignore: speaker and conditional or past forms
var deniedAction = lazyre.New(`(?i)\b(?:not|never)\s+(?:(?:regularly|daily|weekly|monthly)\s+)?(?:check|review|monitor|track|report|verify|remind|follow)\b|(?:不再|不会|无需|不用|不)(?:每天|每日|每周|每月|定期)?(?:核查|检查|复查|查看|跟进|汇报|提醒|监控)`) // i18n-ignore: refusal of the action itself

func cadence(s string) string {
	s = frequencyNoun.ReplaceAllString(s, " ")
	switch {
	case daily.MatchString(s):
		return "daily check"
	case weekly.MatchString(s):
		return "weekly check"
	case hourly.MatchString(s):
		return "hourly"
	case monthly.MatchString(s):
		return "monthly"
	case recurring.MatchString(s):
		return "recurring check"
	}
	return ""
}

func ownedFollowUp(s string) bool {
	return self.MatchString(s) && followAction.MatchString(s) && !attributed.MatchString(s) && !reportedPlan.MatchString(s) && !userChecklist.MatchString(s) && !deniedAction.MatchString(s)
}
func actionLabel(s string) string {
	if !ownedFollowUp(s) {
		return "follow-up"
	}
	switch want := cadence(s); want {
	case "":
		return "follow-up"
	case "daily check", "weekly check":
		return want
	default:
		return "recurring check"
	}
}
func clockMatches(promise string, at time.Time) bool {
	match := clock.FindStringSubmatch(promise)
	if match == nil {
		return true
	}
	hour, _ := strconv.Atoi(match[1])
	minute, _ := strconv.Atoi(match[2])
	return hour == at.Hour() && minute == at.Minute()
}

func toolCall(it proto.Item) (string, json.RawMessage) {
	name, input := it.ToolName, it.ToolInput
	if inner, args, ok := compat.FoldInnerCall(name, input); ok {
		name, input = inner, args
	}
	if i := strings.LastIndex(name, "__"); i >= 0 {
		name = name[i+2:]
	}
	return name, input
}

func matchesSchedule(name string, input json.RawMessage, promise string) bool {
	return matchesCadence(name, input, cadence(promise), promise)
}
func matchesCadence(name string, input json.RawMessage, want, promise string) bool {
	var a struct {
		At, Every, Cron, Time string
		Weekdays              []int
		Enabled               *bool
	}
	if json.Unmarshal(input, &a) != nil || a.Enabled != nil && !*a.Enabled {
		return false
	}
	interval := 24 * time.Hour
	switch want {
	case "weekly check":
		interval *= 7
	case "hourly":
		interval = time.Hour
	case "monthly":
		interval = 0
	}
	switch {
	case a.Cron != "":
		if a.At != "" || a.Every != "" || a.Time != "" || len(a.Weekdays) > 0 {
			return false
		}
		rule, err := cronrule.Parse(a.Cron, 1)
		if err != nil {
			return false
		}
		if want == "recurring check" {
			return true
		}
		// Compare successive wall-clock runs across a full week and a month boundary.
		runs := rule.NextRuns(time.Date(2024, 1, 25, 0, 0, 0, 0, time.UTC), time.UTC, 10)
		if len(runs) != 10 || !clockMatches(promise, runs[0]) {
			return false
		}
		for i := 1; i < len(runs); i++ {
			if want == "monthly" {
				if !nextMonthlyRun(runs[i-1], runs[i]) {
					return false
				}
			} else if runs[i].Sub(runs[i-1]) != interval {
				return false
			}
		}
		return true
	case name == "schedule_routine":
		v := strings.TrimSpace(a.Time)
		if len(v) == 4 && v[1] == ':' {
			v = "0" + v
		}
		at, err := time.Parse("15:04", v)
		if err != nil || !clockMatches(promise, at) {
			return false
		}
		return want == "recurring check" || want == "daily check" && (len(a.Weekdays) == 0 || len(a.Weekdays) == 7) || want == "weekly check" && len(a.Weekdays) == 1
	case a.Every != "":
		if at, err := time.Parse(time.RFC3339, a.At); err == nil && !clockMatches(promise, at) {
			return false
		}
		value := strings.ToLower(strings.TrimSpace(a.Every))
		if value == "1d" {
			value = "24h"
		} else if value == "7d" || value == "1w" {
			value = "168h"
		}
		d, err := time.ParseDuration(value)
		return err == nil && d > 0 && (want == "recurring check" || d == interval)
	}
	return false
}

func scheduled(items []proto.Item, promise string) bool {
	for _, it := range successfulCalls(items) {
		name, input := toolCall(it)
		if (name == "schedule_followup" || name == "schedule_routine") && matchesSchedule(name, input, promise) {
			return true
		}
	}
	return false
}

// A fixed day such as the 31st skips months in which that day does not exist.
func nextMonthlyRun(prev, next time.Time) bool {
	if prev.Day() != next.Day() || prev.Hour() != next.Hour() || prev.Minute() != next.Minute() {
		return false
	}
	months := (next.Year()-prev.Year())*12 + int(next.Month()-prev.Month())
	if months == 1 {
		return true
	}
	return months == 2 && time.Date(prev.Year(), prev.Month()+2, 0, 0, 0, 0, 0, time.UTC).Day() < prev.Day()
}
