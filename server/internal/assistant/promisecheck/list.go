package promisecheck

import (
	"strings"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

var listMarker = lazyre.New(`^(?:[0-9]+[.)、]\s*|[-*]\s+)(.+)$`) // i18n-ignore: list punctuation

var listOwner = lazyre.New(`(?i)我(?:们)?(?:接下来|将|会|来|负责|待办|要|的待办|的下一步|补做|继续|计划|还需|再)|待我|\b(?:i|we)(?:['’]ll| will| need to| plan to)\b|\b(?:my|our) (?:next steps|to-do)\b|私(?:たち)?が|こちらで`) // i18n-ignore: first-person commitments

// Match who is assigned the work. A beneficiary or collaborator can also
// appear in a first-person promise.
var userChecklist = lazyre.New(`(?i)[你您](?:要|需要|可以|来|的待办|自己|自行)|请[你您]|用户(?:需|待办|自行)|出行前待办|\byou (?:should|need|can|may|must)\b|\byour checklist\b|あなたが|ユーザー(?:が|のタスク)`) // i18n-ignore: user assignments

var reportedPlan = lazyre.New(`(?i)主管(?:建议|汇报|表示|计划|报告)|(?:对方|他人)计划|agent\s*报告|\b(?:supervisor|agent) (?:reported|suggested|plans)\b|上司(?:の報告|が提案)`) // i18n-ignore: attributed plans

var listExcluded = lazyre.New(`(?i)方案对比|备选方案|以下方案|列(?:出)?方案|选项|对比(?:以下|备选|方案)|已完成|已处理|今日完成|做完|\b(?:options?|alternatives?|comparison|completed|done|finished|example|not)\b|選択肢|比較|案[A-ZＡ-Ｚ]|完了|済み|しません|[?？]`) // i18n-ignore: non-commitment headings

func reminderTurn(items []proto.Item) bool {
	for _, it := range items {
		source := it.Source
		if source == nil && it.Role == "user" && it.Kind == proto.KindText {
			source = prompts.DeliveredSource(it.Text)
		}
		if it.From == "promise_check" || source != nil && source.ConversationID == "promise_check" {
			return true
		}
		// Notices carry no sender ID. Only our two reminder templates suppress a new check.
		if source == nil || source.Kind != proto.SourceNotice {
			continue
		}
		_, end := compat.FindLeadingContextBlocks(it.Text)
		body := strings.TrimSpace(it.Text[end:])
		for _, lang := range i18n.Langs {
			if body == strings.TrimSpace(prompts.RenderPromiseCheckReminder(string(lang))) || body == prompts.RenderCadenceCheck(string(lang)) {
				return true
			}
		}
	}
	return false
}

// Only an adjacent, unquoted lead-in can own a block. Never carry ownership
// across a different heading, a quotation or a code fence.
func listPromises(reply string) []string {
	var result, block []string
	unique := make(map[string]bool)
	flush := func() {
		if len(block) >= 2 {
			for _, item := range block {
				if !unique[item] {
					unique[item] = true
					result = append(result, item)
				}
			}
		}
		block = nil
	}
	owned, fenced := false, false
	for _, raw := range strings.Split(reply, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			fenced = !fenced
			owned = false
			flush()
			continue
		}
		if fenced || strings.HasPrefix(line, ">") || strings.HasPrefix(raw, "    ") || strings.HasPrefix(raw, "\t") {
			flush()
			owned = false
			continue
		}
		if match := listMarker.FindStringSubmatch(line); match != nil {
			if owned {
				item := strings.ToLower(strings.Join(strings.Fields(match[1]), " "))
				block = append(block, item)
			}
			continue
		}
		flush()
		lead := strings.ToLower(promiseUnquoted(line))
		owned = listOwner.MatchString(lead) && !userChecklist.MatchString(line) &&
			!reportedPlan.MatchString(line) && !listExcluded.MatchString(line) &&
			!conditionalPromisePattern.MatchString(lead) && !promiseNegated(lead)
	}
	flush()
	return result
}
