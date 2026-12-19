package admissionline

import (
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/i18n"
)

// CardSide is one side of a changed admission-card line: whether the setting carries the line itself,
// the exact value as stored, the value as written on the card, and an optional fallback marker.
type CardSide struct {
	set   bool
	exact string
	value string
	from  func(value string) string
}

// CardOwn marks a line the setting explicitly carries.
func CardOwn(value string) CardSide {
	return CardSide{set: true, exact: value, value: value}
}

// CardOwnExact marks a line whose stored representation differs from its displayed text.
func CardOwnExact(value, exact string) CardSide {
	return CardSide{set: true, exact: exact, value: value}
}

// CardOwnBytes marks a byte-sized line the setting carries, keeping exact bytes beside binary units.
func CardOwnBytes(n int64) CardSide {
	return CardSide{set: true, exact: strconv.FormatInt(n, 10) + " B", value: HumanBytes(n)}
}

// CardBuiltIn marks a built-in default value in force when the setting omits the line.
func CardBuiltIn(l i18n.Lang, value string) CardSide {
	return CardSide{exact: value, value: value, from: func(value string) string {
		return i18n.T(l, "assistant-settings_tool.admission_default", i18n.Args{"value": value})
	}}
}

// CardBuiltInBytes is CardBuiltIn for a byte-sized line, keeping exact bytes like CardOwnBytes.
func CardBuiltInBytes(l i18n.Lang, n int64) CardSide {
	v := CardBuiltIn(l, HumanBytes(n))
	v.exact = strconv.FormatInt(n, 10) + " B"
	return v
}

// CardAbsent marks a line or named entry that the setting does not carry and has no built-in value for.
func CardAbsent(words string) CardSide { return CardSide{exact: words, value: words} }

// AsGeneral rewrites v as the fallback label for a computer's own line when it inherits the general line.
func (v CardSide) AsGeneral(l i18n.Lang) CardSide {
	if !v.set {
		return v
	}
	return CardSide{exact: v.exact, value: v.value, from: func(value string) string {
		return i18n.T(l, "assistant-settings_tool.admission_general", i18n.Args{"value": value})
	}}
}

// AsHub rewrites v as the fallback label for the hub computer's own line.
func (v CardSide) AsHub(l i18n.Lang) CardSide {
	if !v.set {
		return v
	}
	return CardSide{exact: v.exact, value: v.value, from: func(value string) string {
		return i18n.T(l, "assistant-settings_tool.admission_hub", i18n.Args{"value": value})
	}}
}

// AsEveryDirection rewrites v as the fallback label for a direction's or project's own cap.
func (v CardSide) AsEveryDirection(l i18n.Lang) CardSide {
	if !v.set {
		return v
	}
	return CardSide{exact: v.exact, value: v.value, from: func(value string) string {
		return i18n.T(l, "assistant-settings_tool.admission_direction_general", i18n.Args{"value": value})
	}}
}

// Changed reports whether a line moved between v and now.
func (v CardSide) Changed(now CardSide) bool {
	return v.set != now.set || v.set && v.exact != now.exact
}

// Shown renders one side of a changed line, adding exact values when precise is requested.
func (v CardSide) Shown(l i18n.Lang, precise bool) string {
	text := v.value
	if precise && v.exact != v.value {
		text = i18n.T(l, "assistant-settings_tool.admission_exact", i18n.Args{"value": v.value, "exact": v.exact})
	}
	if v.from != nil {
		return v.from(text)
	}
	return text
}

// CardSidesShown renders both sides of a changed line, showing exact values when rounded display matches.
func CardSidesShown(l i18n.Lang, was, now CardSide) (before, after string) {
	precise := was.value == now.value && was.exact != now.exact
	return was.Shown(l, precise), now.Shown(l, precise)
}

// CardBytesSide builds a byte-sized CardSide when v is positive, otherwise fallback.
func CardBytesSide(v *int64, fallback CardSide) CardSide {
	if v != nil && *v > 0 {
		return CardOwnBytes(*v)
	}
	return fallback
}

// CardCountSide builds an integer CardSide when v is positive, otherwise fallback.
func CardCountSide(v *int, fallback CardSide) CardSide {
	if v != nil && *v > 0 {
		return CardOwn(strconv.Itoa(*v))
	}
	return fallback
}

// CardLoadSide builds a load-per-core CardSide when v is positive, otherwise fallback.
func CardLoadSide(v *float64, fallback CardSide) CardSide {
	if v != nil && *v > 0 {
		return CardOwn(CardLoadText(*v))
	}
	return fallback
}

// CardLoadText formats a load-per-core threshold without trailing zeros.
func CardLoadText(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// CardSwapSide builds a swap percentage CardSide when v is in (0, 100], otherwise fallback.
func CardSwapSide(v *float64, fallback CardSide) CardSide {
	if v != nil && *v > 0 && *v <= 100 {
		return CardOwn(CardSwapText(*v))
	}
	return fallback
}

// CardSwapText formats a swap percentage threshold.
func CardSwapText(v float64) string { return CardLoadText(v) + "%" }

// CardName collapses whitespace so a user-supplied name stays on one row of the approval card.
func CardName(name string) i18n.Verbatim {
	return i18n.Verbatim(strings.Join(strings.Fields(name), " "))
}
