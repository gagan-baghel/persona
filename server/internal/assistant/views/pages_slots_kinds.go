package views

import (
	"encoding/json"
	"strings"
	"sync"
	"unicode"

	"github.com/nwverse/persona/server/internal/jsonsubset"
	"github.com/nwverse/persona/server/internal/lazyre"
)

// The components a dashboard's bound routine may replace (#33627; docs/assistant/dashboards.md, "Choosing what a routine
// can refresh"), one closed shape per type: plain text, and the data-visualization components a page draws at UI version
// 10 with nothing to tap in them (metric with detail and spark, progress, stat_grid, chart, read-only table and graph).
// Each shape lists every field it allows, nested ones included, so actions, controls, links, icons, badges, images,
// HTML and bindings are absent by construction; its tones leave out danger and its colors red, which draws as danger.
// Its limits are the page floor's (wire.ParseAgentPage): a line, bar or area series has at most 120 points, a pie or a
// donut one series of 2 to 8 slices, a graph node at most 8 facts, a table at least one row. The same shapes, with
// slotPlainWords and slotBlank, decide which stored components are slots at all (safeSlotFields) and what the routine
// may send in their place (pageSlotSchema, validatePageSlotArgs): a component offered as a slot can be sent back as
// it is, and a slot is always replaced by a component of the same closed shape.

// pageSlotDefs are the shapes' shared parts, the routine tool schema's $defs.
var pageSlotDefs = json.RawMessage(`{
	"key":{"type":"string","minLength":1,"maxLength":128,"pattern":"\\S"},
	"words":{"type":"string","minLength":1,"maxLength":2000,"pattern":"\\S"},
	"note":{"type":"string","maxLength":2000},
	"short":{"type":"string","maxLength":40},
	"tone":{"type":"string","enum":["neutral","positive","caution"]},
	"color":{"type":"string","enum":["orange","amber","yellow","green","teal","blue","indigo","purple","pink","gray"]},
	"spark":{"type":"object","additionalProperties":false,"required":["values"],"properties":{
		"values":{"type":"array","minItems":2,"maxItems":60,"items":{"type":"number"}},
		"tone":{"$ref":"#/$defs/tone"},"color":{"$ref":"#/$defs/color"},"fill":{"type":"boolean"}}},
	"stat":{"type":"object","additionalProperties":false,"required":["label","value"],"properties":{
		"label":{"$ref":"#/$defs/words"},"value":{"$ref":"#/$defs/words"},"detail":{"$ref":"#/$defs/note"},
		"tone":{"$ref":"#/$defs/tone"},"spark":{"$ref":"#/$defs/spark"}}},
	"point":{"type":"object","additionalProperties":false,"required":["label","value"],"properties":{
		"label":{"$ref":"#/$defs/short"},"value":{"type":"number"},"display":{"$ref":"#/$defs/short"}}},
	"series":{"type":"object","additionalProperties":false,"required":["points"],"properties":{
		"name":{"$ref":"#/$defs/short"},"tone":{"$ref":"#/$defs/tone"},"color":{"$ref":"#/$defs/color"},
		"points":{"type":"array","minItems":1,"maxItems":120,"items":{"$ref":"#/$defs/point"}}}},
	"slices":{"type":"object","additionalProperties":false,"required":["points"],"properties":{
		"name":{"$ref":"#/$defs/short"},"tone":{"$ref":"#/$defs/tone"},"color":{"$ref":"#/$defs/color"},
		"points":{"type":"array","minItems":2,"maxItems":8,"items":{"type":"object","additionalProperties":false,"required":["label","value"],"properties":{
			"label":{"$ref":"#/$defs/short"},"value":{"type":"number","minimum":0},"display":{"$ref":"#/$defs/short"}}}}}},
	"column":{"type":"object","additionalProperties":false,"required":["title"],"properties":{
		"title":{"type":"string","maxLength":200},"align":{"type":"string","enum":["start","end"]}}},
	"node":{"type":"object","additionalProperties":false,"required":["id","title"],"properties":{
		"id":{"$ref":"#/$defs/key"},"title":{"type":"string","minLength":1,"maxLength":200},"subtitle":{"type":"string","maxLength":200},
		"tone":{"$ref":"#/$defs/tone"},"color":{"$ref":"#/$defs/color"},"progress":{"type":"number","minimum":0,"maximum":1},
		"group":{"type":"string","minLength":1,"maxLength":60},"started_at":{"type":"number","minimum":0},"ended_at":{"type":"number","minimum":0},
		"detail":{"$ref":"#/$defs/note"},
		"facts":{"type":"array","maxItems":8,"items":{"type":"object","additionalProperties":false,"required":["value"],"properties":{
			"label":{"type":"string","maxLength":200},"value":{"type":"string","minLength":1,"maxLength":2000}}}}}},
	"edge":{"type":"object","additionalProperties":false,"required":["from","to"],"properties":{"from":{"$ref":"#/$defs/key"},"to":{"$ref":"#/$defs/key"}}}
}`)

// pageSlotItems is one replaceable component: exactly one of the closed shapes, told apart by type (and a chart by kind).
var pageSlotItems = json.RawMessage(`{"oneOf":[
	{"type":"object","additionalProperties":false,"required":["type","key","text"],"properties":{"type":{"const":"text"},"key":{"$ref":"#/$defs/key"},"text":{"$ref":"#/$defs/words"}}},
	{"type":"object","additionalProperties":false,"required":["type","key","label","value"],"properties":{"type":{"const":"metric"},"key":{"$ref":"#/$defs/key"},
		"label":{"$ref":"#/$defs/words"},"value":{"$ref":"#/$defs/words"},"detail":{"$ref":"#/$defs/note"},"tone":{"$ref":"#/$defs/tone"},"spark":{"$ref":"#/$defs/spark"}}},
	{"type":"object","additionalProperties":false,"required":["type","key","label","ratio"],"properties":{"type":{"const":"progress"},"key":{"$ref":"#/$defs/key"},
		"label":{"$ref":"#/$defs/words"},"ratio":{"type":"number","minimum":0,"maximum":1},"detail":{"$ref":"#/$defs/note"},"tone":{"$ref":"#/$defs/tone"},
		"style":{"type":"string","enum":["bar","ring"]}}},
	{"type":"object","additionalProperties":false,"required":["type","key","stats"],"properties":{"type":{"const":"stat_grid"},"key":{"$ref":"#/$defs/key"},
		"stats":{"type":"array","minItems":1,"maxItems":6,"items":{"$ref":"#/$defs/stat"}}}},
	{"type":"object","additionalProperties":false,"required":["type","key","kind","series"],"properties":{"type":{"const":"chart"},"key":{"$ref":"#/$defs/key"},
		"kind":{"type":"string","enum":["line","bar","area"]},"series":{"type":"array","minItems":1,"maxItems":4,"items":{"$ref":"#/$defs/series"}},
		"title":{"$ref":"#/$defs/note"},"unit":{"$ref":"#/$defs/note"},"stacked":{"type":"boolean"},"detail":{"$ref":"#/$defs/note"}}},
	{"type":"object","additionalProperties":false,"required":["type","key","kind","series"],"properties":{"type":{"const":"chart"},"key":{"$ref":"#/$defs/key"},
		"kind":{"const":"pie"},"series":{"type":"array","minItems":1,"maxItems":1,"items":{"$ref":"#/$defs/slices"}},
		"title":{"$ref":"#/$defs/note"},"unit":{"$ref":"#/$defs/note"},"detail":{"$ref":"#/$defs/note"}}},
	{"type":"object","additionalProperties":false,"required":["type","key","kind","series"],"properties":{"type":{"const":"chart"},"key":{"$ref":"#/$defs/key"},
		"kind":{"const":"donut"},"series":{"type":"array","minItems":1,"maxItems":1,"items":{"$ref":"#/$defs/slices"}},
		"title":{"$ref":"#/$defs/note"},"unit":{"$ref":"#/$defs/note"},"detail":{"$ref":"#/$defs/note"},"center":{"type":"string","maxLength":20}}},
	{"type":"object","additionalProperties":false,"required":["type","key","columns","rows"],"properties":{"type":{"const":"table"},"key":{"$ref":"#/$defs/key"},
		"columns":{"type":"array","minItems":1,"maxItems":8,"items":{"$ref":"#/$defs/column"}},
		"rows":{"type":"array","minItems":1,"maxItems":100,"items":{"type":"array","maxItems":8,"items":{"type":"string","maxLength":2000}}},"caption":{"$ref":"#/$defs/note"}}},
	{"type":"object","additionalProperties":false,"required":["type","key","nodes"],"properties":{"type":{"const":"graph"},"key":{"$ref":"#/$defs/key"},
		"nodes":{"type":"array","minItems":1,"maxItems":300,"items":{"$ref":"#/$defs/node"}},"edges":{"type":"array","maxItems":600,"items":{"$ref":"#/$defs/edge"}},
		"layout":{"type":"string","enum":["tree","layered"]},"direction":{"type":"string","enum":["right","down"]},
		"selected":{"type":"string","maxLength":128},"folded":{"type":"array","maxItems":300,"items":{"$ref":"#/$defs/key"}}}}
]}`)

// pageSlotItemSchema is pageSlotItems compiled on its own, with the shared parts at its root as in the tool schema.
var pageSlotItemSchema = sync.OnceValue(func() map[string]any {
	schema, err := jsonsubset.Compile(json.RawMessage(`{"$defs":` + string(pageSlotDefs) + `,"allOf":[` + string(pageSlotItems) + `]}`))
	if err != nil {
		panic("page slot schema: " + err.Error())
	}
	return schema
})

// pageSlotBranches are pageSlotItems' shapes, one by one, as compiled in pageSlotItemSchema.
func pageSlotBranches() []map[string]any {
	all, _ := pageSlotItemSchema()["allOf"].([]any)
	items, _ := all[0].(map[string]any)
	oneOf, _ := items["oneOf"].([]any)
	branches := make([]map[string]any, 0, len(oneOf))
	for _, branch := range oneOf {
		if shape, ok := branch.(map[string]any); ok {
			branches = append(branches, shape)
		}
	}
	return branches
}

// slotMarkup is the start of an HTML or XML tag (`<a`, `</`, `<!`, `<?`): page text is drawn as text, and a slot's
// words never look like markup either.
var slotMarkup = lazyre.New(`<[A-Za-z!/?]`)

// slotLinkish is a link without `://`: a script, data, mail or phone address, a protocol-relative address, or a Markdown
// reference link. "data:" and "tel:" count only as addresses ("data:text/…", "tel:+1…"), so "Raw data: 5" stays words.
var slotLinkish = lazyre.New(`(?i)(?:^|[^a-z0-9+.\-])(?:(?:javascript|vbscript|mailto):|data:[a-z]+/|(?:tel|sms):\s*\+?[0-9])|(?:^|\s)//[^\s/]|\]\[|(?m:^\s*\[[^\]]+\]:)`)

// slotHiddenRune is a character a slot's words never have: control characters other than tabs and line breaks, format
// characters (direction marks and overrides, zero-width spaces, the byte-order mark), private-use and surrogate code
// points, and the other characters that draw nothing (Hangul fillers). The zero-width joiner and the emoji variation
// selectors stay: emoji are drawn with them.
func slotHiddenRune(r rune) bool {
	switch r {
	case '\t', '\n', '\r', '\u200d', '\ufe0e', '\ufe0f':
		return false
	}
	return unicode.In(r, unicode.Cc, unicode.Cf, unicode.Co, unicode.Cs, unicode.Zl, unicode.Zp, unicode.Other_Default_Ignorable_Code_Point)
}

// slotPlainWords says whether every string in value, at any depth, is plain words: no link or Markdown link target
// (`://`, `](`, slotLinkish), nothing that reads as markup and no hidden characters (slotHiddenRune).
func slotPlainWords(value any) bool {
	switch data := value.(type) {
	case string:
		return !strings.Contains(data, "://") && !strings.Contains(data, "](") && !slotMarkup.MatchString(data) &&
			!slotLinkish.MatchString(data) && !strings.ContainsFunc(data, slotHiddenRune)
	case map[string]any:
		for _, child := range data {
			if !slotPlainWords(child) {
				return false
			}
		}
	case []any:
		for _, child := range data {
			if !slotPlainWords(child) {
				return false
			}
		}
	}
	return true
}

// safeSlotFields says whether item, decoded with its numbers as json.Number (jsonsubset.Decode), is a component a
// bound routine may replace: one of the closed shapes, in plain words, with visible words where the routine must write
// them (slotBlank), so that the routine can always send it back as `get` shows it.
func safeSlotFields(item map[string]any) bool {
	return jsonsubset.Validate(pageSlotItemSchema(), item) == "" && slotPlainWords(item) && !slotBlank(item)
}
