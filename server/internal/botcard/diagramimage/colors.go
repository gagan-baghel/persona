package diagramimage

import (
	"image/color"
	"strconv"
	"strings"
)

// Fixed light-mode palette matching the web v14 diagram tokens
// (web/src/styles.css light block and resolveSvgPaint in ViewBody14.tsx). The
// PNG is rendered on a white background for Feishu, so the light values are
// the faithful choice; the wire color names are semantic, not hex.
var (
	paletteInk  = mustHexNRGBA("#5a5a63") // --ink-3: default text fill
	paletteLine = mustHexNRGBA("#d0d0d8") // --line-strong: default line stroke

	namedPalette = map[string]string{
		"red":    "#b42b33", // --red / v14-ridge
		"orange": "#9c4700", // --orange / v14-ochre
		"amber":  "#855500", // --attention
		"yellow": "#b8860b",
		"green":  "#0e6e34", // --green / v14-sage
		"teal":   "#0a6b7d",
		"blue":   "#0285ff", // --accent / v14-indigo
		"indigo": "#3730a3",
		"purple": "#5347cc", // --ai / v14-iris
		"pink":   "#c2388a",
		"gray":   "#5a5a63", // --ink-3
	}

	tonePalette = map[string]string{
		"danger":   "#b42b33",
		"positive": "#0e6e34",
		"caution":  "#9c4700",
		"neutral":  "#5a5a63",
	}
)

func mustHexNRGBA(h string) color.NRGBA {
	c, ok := parseHex(h)
	if !ok {
		panic("diagramimage: bad palette hex " + h)
	}
	return c
}

// namedColor resolves a wire Color enum literal (case-insensitive, trimmed).
func namedColor(s string) (color.NRGBA, bool) {
	if s == "" {
		return color.NRGBA{}, false
	}
	c, ok := namedPalette[strings.ToLower(strings.TrimSpace(s))]
	if !ok {
		return color.NRGBA{}, false
	}
	return parseHex(c)
}

// toneColor resolves a wire Tone enum literal.
func toneColor(s string) (color.NRGBA, bool) {
	if s == "" {
		return color.NRGBA{}, false
	}
	c, ok := tonePalette[strings.ToLower(strings.TrimSpace(s))]
	if !ok {
		return color.NRGBA{}, false
	}
	return parseHex(c)
}

// hexColorValue accepts only strict #rgb/#rrggbb/#rrggbbaa literals, so a
// model-supplied color can never carry CSS injection or external references.
func hexColorValue(s string) (color.NRGBA, bool) {
	s = strings.TrimSpace(s)
	if !hexColorRE.MatchString(s) {
		return color.NRGBA{}, false
	}
	return parseHex(s)
}

func parseHex(s string) (color.NRGBA, bool) {
	if len(s) == 0 || s[0] != '#' {
		return color.NRGBA{}, false
	}
	h := s[1:]
	var r, g, b, a uint64
	var err error
	switch len(h) {
	case 3:
		if r, err = strconv.ParseUint(string(h[0])+string(h[0]), 16, 8); err != nil {
			return color.NRGBA{}, false
		}
		if g, err = strconv.ParseUint(string(h[1])+string(h[1]), 16, 8); err != nil {
			return color.NRGBA{}, false
		}
		if b, err = strconv.ParseUint(string(h[2])+string(h[2]), 16, 8); err != nil {
			return color.NRGBA{}, false
		}
		a = 255
	case 6:
		if r, err = strconv.ParseUint(h[0:2], 16, 8); err != nil {
			return color.NRGBA{}, false
		}
		if g, err = strconv.ParseUint(h[2:4], 16, 8); err != nil {
			return color.NRGBA{}, false
		}
		if b, err = strconv.ParseUint(h[4:6], 16, 8); err != nil {
			return color.NRGBA{}, false
		}
		a = 255
	case 8:
		if r, err = strconv.ParseUint(h[0:2], 16, 8); err != nil {
			return color.NRGBA{}, false
		}
		if g, err = strconv.ParseUint(h[2:4], 16, 8); err != nil {
			return color.NRGBA{}, false
		}
		if b, err = strconv.ParseUint(h[4:6], 16, 8); err != nil {
			return color.NRGBA{}, false
		}
		if a, err = strconv.ParseUint(h[6:8], 16, 8); err != nil {
			return color.NRGBA{}, false
		}
	default:
		return color.NRGBA{}, false
	}
	return color.NRGBA{R: uint8(r), G: uint8(g), B: uint8(b), A: uint8(a)}, true
}
