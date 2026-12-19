package screen

import "strings"

// CodexRateLimitPicker reads only the live model suggestion, not a quoted or completed prompt.
func CodexRateLimitPicker(text string) *Dialog {
	if !strings.Contains(text, "Approaching rate limits") || CodexDialogHead(text) != "Approaching rate limits" {
		return nil
	}
	lines := dialogLines(text)
	start := -1
	for i := len(lines) - 1; i >= dialogTop(lines); i-- {
		if codexFirstOptionRE.MatchString(lines[i]) {
			start = i
			break
		}
	}
	if start < 0 {
		return nil
	}
	opts, _ := codexOptions(lines, start, true)
	if len(opts) != 3 || !strings.HasPrefix(opts[0].Label, "Switch to ") || opts[1].Label != "Keep current model" ||
		opts[2].Label != "Keep current model (never show again)" {
		return nil
	}
	d := &Dialog{Question: "Approaching rate limits"}
	for i, o := range opts {
		if o.Key != string(rune('1'+i)) {
			return nil
		}
		if o.Selected {
			d.Cursor = o.Key
		}
		d.Options = append(d.Options, Option{Key: o.Key, Label: o.Label, Detail: o.Description, Keys: []string{o.Key}})
	}
	if d.Cursor == "" {
		return nil
	}
	heading := start - 1
	for heading >= 0 && strings.TrimSpace(lines[heading]) != d.Question {
		heading--
	}
	if heading < 0 {
		return nil
	}
	d.Detail = strings.TrimSpace(strings.Join(lines[heading+1:start], "\n"))
	hash(d, d.Question+"\n"+d.Detail, "")
	return d
}
