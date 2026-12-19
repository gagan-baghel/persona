package main

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

// importPublic makes <out>/meeting.pcm and <out>/script.json, which a run then reuses, from a public corpus meeting
// (docs/operations/testing.md "Speakers from the final pass"): a 16-bit PCM WAV, of which the first channel is taken
// and resampled to 16 kHz, and its Praat TextGrid in the long text format with one interval tier per speaker (as
// AliMeeting and AISHELL-4 ship them). Each non-empty interval is a line said by its tier's speaker, in lang ("en…":
// English, else Chinese). With minutes > 0 the meeting is cut to its first minutes, keeping the lines that end by
// then. Quiet audio is raised (louder). It returns the lines and the seconds of audio.
func importPublic(wavPath, gridPath, lang string, minutes float64, out string) ([]line, float64, error) {
	wb, err := os.ReadFile(wavPath)
	if err != nil {
		return nil, 0, err
	}
	pcm, err := wavFirstChannel16k(wb)
	if err != nil {
		return nil, 0, fmt.Errorf("%s: %w", wavPath, err)
	}
	gb, err := os.ReadFile(gridPath)
	if err != nil {
		return nil, 0, err
	}
	lineLang := "zh"
	if strings.HasPrefix(strings.ToLower(lang), "en") {
		lineLang = "en"
	}
	lines, err := parseTextGrid(gb, lineLang)
	if err != nil {
		return nil, 0, fmt.Errorf("%s: %w", gridPath, err)
	}
	if minutes > 0 {
		limit := minutes * 60
		pcm = pcm[:min(len(pcm), 2*int(limit*16000))]
		kept := lines[:0]
		for _, l := range lines {
			if l.End <= limit {
				kept = append(kept, l)
			}
		}
		lines = kept
	}
	if len(lines) == 0 {
		return nil, 0, errors.New("no line in the meeting's span")
	}
	pcm, gain := louder(pcm)
	if gain > 1 {
		log.Printf("raised %.1f times", gain)
	}
	if err := os.MkdirAll(out, 0o700); err != nil {
		return nil, 0, err
	}
	if err := os.WriteFile(filepath.Join(out, "meeting.pcm"), pcm, 0o600); err != nil {
		return nil, 0, err
	}
	sb, err := json.MarshalIndent(lines, "", " ")
	if err != nil {
		return nil, 0, err
	}
	if err := os.WriteFile(filepath.Join(out, "script.json"), sb, 0o600); err != nil {
		return nil, 0, err
	}
	return lines, float64(len(pcm)) / 32000, nil
}

// wavPCMSubFormat is KSDATAFORMAT_SUBTYPE_PCM in WAVE_FORMAT_EXTENSIBLE.
var wavPCMSubFormat = []byte{0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x10, 0x00, 0x80, 0x00, 0x00, 0xAA, 0x00, 0x38, 0x9B, 0x71}

// wavFirstChannel16k is a RIFF WAVE file's first channel as PCM16 at 16 kHz. Only 16-bit integer PCM is read
// (format 1, or WAVE_FORMAT_EXTENSIBLE with KSDATAFORMAT_SUBTYPE_PCM).
func wavFirstChannel16k(b []byte) ([]byte, error) {
	if len(b) < 12 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, errors.New("not a RIFF WAVE file")
	}
	var channels, bits, format int
	var rate int
	var data []byte
	for p := uint64(12); p+8 <= uint64(len(b)); {
		id, size := string(b[p:p+4]), uint64(binary.LittleEndian.Uint32(b[p+4:p+8]))
		body := b[p+8 : min(uint64(len(b)), p+8+size)]
		switch id {
		case "fmt ":
			if len(body) < 16 {
				return nil, errors.New("short fmt chunk")
			}
			format = int(binary.LittleEndian.Uint16(body[0:2]))
			channels = int(binary.LittleEndian.Uint16(body[2:4]))
			rate = int(binary.LittleEndian.Uint32(body[4:8]))
			bits = int(binary.LittleEndian.Uint16(body[14:16]))
			if format == 0xFFFE {
				if len(body) < 40 || binary.LittleEndian.Uint16(body[16:18]) < 22 {
					return nil, errors.New("short WAVE_FORMAT_EXTENSIBLE fmt chunk")
				}
				if !bytes.Equal(body[24:40], wavPCMSubFormat) {
					return nil, fmt.Errorf("WAVE_FORMAT_EXTENSIBLE subformat %x: only 16-bit PCM is read (convert it first)", body[24:40])
				}
				if valid := int(binary.LittleEndian.Uint16(body[18:20])); valid != 0 && valid != 16 {
					return nil, fmt.Errorf("WAVE_FORMAT_EXTENSIBLE with %d valid bits: only 16-bit PCM is read (convert it first)", valid)
				}
			}
		case "data":
			data = body
		}
		p += 8 + size + size%2
	}
	switch {
	case format != 1 && format != 0xFFFE, bits != 16:
		return nil, fmt.Errorf("format %d with %d bits: only 16-bit PCM is read (convert it first)", format, bits)
	case channels < 1 || rate <= 0 || data == nil:
		return nil, errors.New("no fmt or data chunk")
	}
	frame := 2 * channels
	mono := make([]byte, 0, len(data)/channels)
	for p := 0; p+frame <= len(data); p += frame {
		mono = append(mono, data[p], data[p+1])
	}
	return to16k(mono, rate), nil
}

// fullGain caps how much louder makes a recording, so that a near-silent one is not made all noise.
const fullGain = 16

// louder raises PCM16 whose loudest sample is under half of full scale to it, at most fullGain times, as a phone's
// automatic gain would: a far-field channel of a meeting corpus is often far quieter than a phone on the table. It
// returns the audio and the gain (1: unchanged).
func louder(pcm []byte) ([]byte, float64) {
	peak := 0
	for p := 0; p+1 < len(pcm); p += 2 {
		v := int(int16(binary.LittleEndian.Uint16(pcm[p:])))
		peak = max(peak, v, -v)
	}
	const half = 1 << 14
	if peak == 0 || peak >= half {
		return pcm, 1
	}
	gain := min(float64(half)/float64(peak), fullGain)
	out := make([]byte, len(pcm))
	for p := 0; p+1 < len(pcm); p += 2 {
		v := float64(int16(binary.LittleEndian.Uint16(pcm[p:]))) * gain
		binary.LittleEndian.PutUint16(out[p:], uint16(int16(max(-32768, min(32767, math.Round(v))))))
	}
	return out, gain
}

// parseTextGrid reads a Praat TextGrid in the long text format: every non-empty interval of an interval tier is a
// line said by the tier's name, in time order.
func parseTextGrid(b []byte, lang string) ([]line, error) {
	text, err := decodeText(b)
	if err != nil {
		return nil, err
	}
	var lines []line
	var class, tier string
	var cur *line
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		s := strings.TrimSpace(sc.Text())
		key, val, ok := strings.Cut(s, "=")
		key, val = strings.TrimSpace(key), strings.TrimSpace(val)
		switch {
		case strings.HasPrefix(s, "item ["):
			class, tier, cur = "", "", nil
		case strings.HasPrefix(s, "intervals ["):
			cur = &line{Voice: tier, Lang: lang}
		case !ok:
		case key == "class":
			class = unquote(val)
		case key == "name" && cur == nil:
			tier = unquote(val)
		case key == "xmin" && cur != nil:
			cur.Start, _ = strconv.ParseFloat(val, 64)
		case key == "xmax" && cur != nil:
			cur.End, _ = strconv.ParseFloat(val, 64)
		case key == "text" && cur != nil:
			cur.Text = strings.TrimSpace(unquote(val))
			if class == "IntervalTier" && cur.Text != "" && cur.End > cur.Start {
				lines = append(lines, *cur)
			}
			cur = nil
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(lines) == 0 {
		return nil, errors.New("no labelled interval: a TextGrid in the long text format, with interval tiers, is expected")
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].Start < lines[j].Start })
	return lines, nil
}

// decodeText is b as UTF-8 text: UTF-16 with a byte order mark is decoded, a UTF-8 one dropped.
func decodeText(b []byte) (string, error) {
	switch {
	case bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}):
		return string(b[3:]), nil
	case bytes.HasPrefix(b, []byte{0xFF, 0xFE}), bytes.HasPrefix(b, []byte{0xFE, 0xFF}):
		order := binary.ByteOrder(binary.LittleEndian)
		if b[0] == 0xFE {
			order = binary.BigEndian
		}
		u := make([]uint16, 0, len(b)/2)
		for p := 2; p+1 < len(b); p += 2 {
			u = append(u, order.Uint16(b[p:]))
		}
		return string(utf16.Decode(u)), nil
	}
	return string(b), nil
}

// unquote is a TextGrid string's value: the quotes taken off, a doubled quote made one.
func unquote(s string) string {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		s = s[1 : len(s)-1]
	}
	return strings.ReplaceAll(s, `""`, `"`)
}
