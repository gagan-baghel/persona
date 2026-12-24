package outboundcompose

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/visiblewrite"
)

const (
	// MinVoiceCalibrationSamples is the minimum number of valid pure hand-typed owner messages
	// required to build a VoiceCalibration profile (strict fail-open omission on cold start).
	MinVoiceCalibrationSamples = 3

	// MaxVoiceExemplars caps the number of sanitized short style exemplars carried into prompts.
	MaxVoiceExemplars = 3

	// MaxVoiceExemplarRunes caps every sanitized style exemplar in runes.
	MaxVoiceExemplarRunes = 80
)

// --- VoiceBucket ---

const (
	voiceBucketInvalid uint8 = iota
	voiceBucketPeerDM
	voiceBucketTeamGroup
	voiceBucketManagerExec
	voiceBucketExternalSupport
)

// VoiceBucket partitions IM voice calibration by relationship and surface shape.
type VoiceBucket struct{ value uint8 }

var (
	VoiceBucketPeerDM          = VoiceBucket{value: voiceBucketPeerDM}
	VoiceBucketTeamGroup       = VoiceBucket{value: voiceBucketTeamGroup}
	VoiceBucketManagerExec     = VoiceBucket{value: voiceBucketManagerExec}
	VoiceBucketExternalSupport = VoiceBucket{value: voiceBucketExternalSupport}
)

var voiceBucketNames = [...]string{
	voiceBucketPeerDM:          "peer_dm",
	voiceBucketTeamGroup:       "team_group",
	voiceBucketManagerExec:     "manager_or_exec",
	voiceBucketExternalSupport: "external_support",
}

func AllVoiceBuckets() []VoiceBucket {
	return []VoiceBucket{
		VoiceBucketPeerDM,
		VoiceBucketTeamGroup,
		VoiceBucketManagerExec,
		VoiceBucketExternalSupport,
	}
}

func ParseVoiceBucket(raw string) (VoiceBucket, bool) {
	norm := asciiLower(strings.TrimSpace(raw))
	for i := voiceBucketPeerDM; i <= voiceBucketExternalSupport; i++ {
		if voiceBucketNames[i] == norm {
			return VoiceBucket{value: i}, true
		}
	}
	return VoiceBucket{}, false
}

func (b VoiceBucket) Valid() bool {
	return b.value >= voiceBucketPeerDM && b.value <= voiceBucketExternalSupport
}

func (b VoiceBucket) String() string {
	if !b.Valid() {
		return ""
	}
	return voiceBucketNames[b.value]
}

func (b VoiceBucket) MarshalJSON() ([]byte, error) {
	return marshalClosedEnum("VoiceBucket", b.Valid(), b.String())
}

func (b *VoiceBucket) UnmarshalJSON(data []byte) error {
	return unmarshalClosedEnum("VoiceBucket", data, ParseVoiceBucket, b)
}

// ResolveVoiceBucket maps an IM AudienceKind and AudienceRegister to a VoiceBucket.
// Non-IM surfaces (such as AudienceDoc) and invalid audiences return the zero VoiceBucket.
func ResolveVoiceBucket(audience AudienceKind, register visiblewrite.AudienceRegister) VoiceBucket {
	if audience != AudienceIMDM && audience != AudienceIMGroup {
		return VoiceBucket{}
	}
	switch register {
	case visiblewrite.RegisterExecutive:
		return VoiceBucketManagerExec
	case visiblewrite.RegisterExternal:
		return VoiceBucketExternalSupport
	}
	if audience == AudienceIMGroup {
		return VoiceBucketTeamGroup
	}
	return VoiceBucketPeerDM
}

// --- PunctuationHabit ---

const (
	punctInvalid uint8 = iota
	punctMinimal
	punctStandard
	punctExclamatory
)

// PunctuationHabit classifies the owner's typical sentence-ending punctuation style in IM.
type PunctuationHabit struct{ value uint8 }

var (
	PunctMinimal     = PunctuationHabit{value: punctMinimal}
	PunctStandard    = PunctuationHabit{value: punctStandard}
	PunctExclamatory = PunctuationHabit{value: punctExclamatory}
)

var punctuationHabitNames = [...]string{
	punctMinimal:     "minimal",
	punctStandard:    "standard",
	punctExclamatory: "exclamatory",
}

func AllPunctuationHabits() []PunctuationHabit {
	return []PunctuationHabit{PunctMinimal, PunctStandard, PunctExclamatory}
}

func ParsePunctuationHabit(raw string) (PunctuationHabit, bool) {
	norm := asciiLower(strings.TrimSpace(raw))
	for i := punctMinimal; i <= punctExclamatory; i++ {
		if punctuationHabitNames[i] == norm {
			return PunctuationHabit{value: i}, true
		}
	}
	return PunctuationHabit{}, false
}

func (p PunctuationHabit) Valid() bool {
	return p.value >= punctMinimal && p.value <= punctExclamatory
}

func (p PunctuationHabit) String() string {
	if !p.Valid() {
		return ""
	}
	return punctuationHabitNames[p.value]
}

func (p PunctuationHabit) MarshalJSON() ([]byte, error) {
	return marshalClosedEnum("PunctuationHabit", p.Valid(), p.String())
}

func (p *PunctuationHabit) UnmarshalJSON(data []byte) error {
	return unmarshalClosedEnum("PunctuationHabit", data, ParsePunctuationHabit, p)
}

// VoiceCalibration is an immutable, domain-neutral statistical summary of the owner's
// pure hand-typed IM voice for one relationship bucket.
type VoiceCalibration struct {
	bucket        VoiceBucket
	sampleCount   int
	medianRunes   int
	p90Runes      int
	omitsGreeting bool
	omitsClosing  bool
	punctuation   PunctuationHabit
	exemplars     []string
}

func (c VoiceCalibration) Valid() bool {
	return c.bucket.Valid() &&
		c.sampleCount >= MinVoiceCalibrationSamples &&
		c.medianRunes > 0 &&
		c.p90Runes >= c.medianRunes &&
		c.punctuation.Valid()
}

func (c VoiceCalibration) Bucket() VoiceBucket           { return c.bucket }
func (c VoiceCalibration) SampleCount() int              { return c.sampleCount }
func (c VoiceCalibration) MedianRunes() int              { return c.medianRunes }
func (c VoiceCalibration) P90Runes() int                 { return c.p90Runes }
func (c VoiceCalibration) OmitsGreeting() bool           { return c.omitsGreeting }
func (c VoiceCalibration) OmitsClosing() bool            { return c.omitsClosing }
func (c VoiceCalibration) Punctuation() PunctuationHabit { return c.punctuation }
func (c VoiceCalibration) Exemplars() []string           { return slices.Clone(c.exemplars) }

type voiceSampleEntry struct {
	cleaned   string
	exemplar  string
	runes     int
	origIndex int
}

// BuildVoiceCalibration computes pure statistical voice features and 2-3 representative
// sanitized short exemplars from hand-typed owner samples. Returns the zero value when
// bucket is invalid or fewer than MinVoiceCalibrationSamples (3) valid prose samples exist.
func BuildVoiceCalibration(bucket VoiceBucket, pureOwnerSamples []string) VoiceCalibration {
	if !bucket.Valid() || len(pureOwnerSamples) < MinVoiceCalibrationSamples {
		return VoiceCalibration{}
	}
	entries := make([]voiceSampleEntry, 0, len(pureOwnerSamples))
	lengths := make([]int, 0, len(pureOwnerSamples))
	greetings, closings, exclamations, terminalPunct := 0, 0, 0, 0

	for idx, raw := range pureOwnerSamples {
		cleaned := cleanVoiceStatSample(raw)
		if cleaned == "" {
			continue
		}
		exemplar := sanitizeVoiceExemplar(cleaned, MaxVoiceExemplarRunes)
		if utf8.RuneCountInString(exemplar) < 2 || !containsUnicodeLetter(exemplar) {
			continue
		}
		rCount := utf8.RuneCountInString(cleaned)
		entries = append(entries, voiceSampleEntry{
			cleaned:   cleaned,
			exemplar:  exemplar,
			runes:     rCount,
			origIndex: idx,
		})
		lengths = append(lengths, rCount)
		if sampleHasGreeting(cleaned) {
			greetings++
		}
		if sampleHasClosing(cleaned) {
			closings++
		}
		exclam, term := samplePunctuationFlags(cleaned)
		if exclam {
			exclamations++
		}
		if term {
			terminalPunct++
		}
	}

	n := len(entries)
	if n < MinVoiceCalibrationSamples {
		return VoiceCalibration{}
	}
	slices.Sort(lengths)
	median := computeSortedMedian(lengths)
	p90 := computeSortedP90(lengths)

	punct := PunctStandard
	switch {
	case exclamations*5 >= n*2:
		punct = PunctExclamatory
	case terminalPunct*2 < n:
		punct = PunctMinimal
	}

	exemplars := selectRepresentativeExemplars(entries, median, MaxVoiceExemplars)

	return VoiceCalibration{
		bucket:        bucket,
		sampleCount:   n,
		medianRunes:   median,
		p90Runes:      p90,
		omitsGreeting: greetings*4 < n,
		omitsClosing:  closings*4 < n,
		punctuation:   punct,
		exemplars:     exemplars,
	}
}

func computeSortedMedian(sorted []int) int {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	if n%2 == 1 {
		return sorted[n/2]
	}
	return (sorted[n/2-1] + sorted[n/2]) / 2
}

func computeSortedP90(sorted []int) int {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	idx := (90*n+99)/100 - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= n {
		idx = n - 1
	}
	return sorted[idx]
}

func selectRepresentativeExemplars(entries []voiceSampleEntry, medianRunes, limit int) []string {
	type cand struct {
		text    string
		fitsRaw bool
		dist    int
		origIdx int
	}
	seen := make(map[string]struct{}, len(entries))
	cands := make([]cand, 0, len(entries))
	for _, e := range entries {
		key := strings.ToLower(e.exemplar)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		dist := e.runes - medianRunes
		if dist < 0 {
			dist = -dist
		}
		cands = append(cands, cand{
			text:    e.exemplar,
			fitsRaw: e.runes <= MaxVoiceExemplarRunes,
			dist:    dist,
			origIdx: e.origIndex,
		})
	}
	slices.SortFunc(cands, func(a, b cand) int {
		if a.fitsRaw != b.fitsRaw {
			if a.fitsRaw {
				return -1
			}
			return 1
		}
		if a.dist != b.dist {
			if a.dist < b.dist {
				return -1
			}
			return 1
		}
		if a.origIdx < b.origIdx {
			return -1
		}
		if a.origIdx > b.origIdx {
			return 1
		}
		return 0
	})
	if len(cands) > limit {
		cands = cands[:limit]
	}
	out := make([]string, len(cands))
	for i, c := range cands {
		out[i] = c.text
	}
	return out
}

func cleanVoiceStatSample(raw string) string {
	s := strings.Map(func(r rune) rune {
		if r == '\n' {
			return '\n'
		}
		if r == '\t' {
			return ' '
		}
		if unicode.Is(unicode.Cf, r) || unicode.IsControl(r) {
			return -1
		}
		return r
	}, normalizeLF(raw))
	rawLines := strings.Split(s, "\n")
	lines := make([]string, 0, len(rawLines))
	for _, l := range rawLines {
		if collapsed := strings.Join(strings.Fields(l), " "); collapsed != "" {
			lines = append(lines, collapsed)
		}
	}
	joined := strings.Join(lines, "\n")
	if utf8.RuneCountInString(joined) < 2 || !containsUnicodeLetter(joined) {
		return ""
	}
	return joined
}

func containsUnicodeLetter(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

var asciiGreetingPrefixes = [...]string{
	"good morning",
	"good afternoon",
	"good evening",
	"greetings",
	"morning",
	"hello",
	"howdy",
	"dear",
	"hola",
	"hey",
	"hi",
}

// cjkUnambiguousGreetingPrefixes are self-contained Chinese and Japanese opening greetings that
// never begin ordinary non-greeting clauses even without trailing punctuation.
var cjkUnambiguousGreetingPrefixes = [...]string{
	"お世話になっております", // i18n-ignore: matches CJK IM greeting openings
	"おつかれさまでした",   // i18n-ignore: matches CJK IM greeting openings
	"おはようございます",   // i18n-ignore: matches CJK IM greeting openings
	"お世話になります",    // i18n-ignore: matches CJK IM greeting openings
	"お疲れ様でした",     // i18n-ignore: matches CJK IM greeting openings
	"お疲れさまでした",    // i18n-ignore: matches CJK IM greeting openings
	"おつかれさまです",    // i18n-ignore: matches CJK IM greeting openings
	"お疲れ様です",      // i18n-ignore: matches CJK IM greeting openings
	"お疲れさまです",     // i18n-ignore: matches CJK IM greeting openings
	"おつかれさま",      // i18n-ignore: matches CJK IM greeting openings
	"はじめまして",      // i18n-ignore: matches CJK IM greeting openings
	"初めまして",       // i18n-ignore: matches CJK IM greeting openings
	"こんにちは",       // i18n-ignore: matches CJK IM greeting openings
	"こんばんは",       // i18n-ignore: matches CJK IM greeting openings
	"お疲れ様",        // i18n-ignore: matches CJK IM greeting openings
	"お疲れさま",       // i18n-ignore: matches CJK IM greeting openings
	"麻烦问一下",       // i18n-ignore: matches CJK IM greeting openings
	"麻煩問一下",       // i18n-ignore: matches CJK IM greeting openings
	"麻烦问下",        // i18n-ignore: matches CJK IM greeting openings
	"麻煩問下",        // i18n-ignore: matches CJK IM greeting openings
	"打扰一下",        // i18n-ignore: matches CJK IM greeting openings
	"打擾一下",        // i18n-ignore: matches CJK IM greeting openings
}

// cjkBoundedGreetingPrefixes are Chinese and Japanese greeting openings that require a trailing
// separator, space, emoji/symbol, or line end so compound body clauses (such as "你好像...",
// "早上好多人...", "大家好像...", "各位同事...") never false-positive.
var cjkBoundedGreetingPrefixes = [...]string{
	"失礼いたします", // i18n-ignore: matches CJK IM greeting openings
	"失礼します",   // i18n-ignore: matches CJK IM greeting openings
	"おはよう",    // i18n-ignore: matches CJK IM greeting openings
	"你好呀",     // i18n-ignore: matches CJK IM greeting openings
	"你好啊",     // i18n-ignore: matches CJK IM greeting openings
	"你好哈",     // i18n-ignore: matches CJK IM greeting openings
	"你好哦",     // i18n-ignore: matches CJK IM greeting openings
	"您好呀",     // i18n-ignore: matches CJK IM greeting openings
	"您好啊",     // i18n-ignore: matches CJK IM greeting openings
	"早上好",     // i18n-ignore: matches CJK IM greeting openings
	"上午好",     // i18n-ignore: matches CJK IM greeting openings
	"中午好",     // i18n-ignore: matches CJK IM greeting openings
	"下午好",     // i18n-ignore: matches CJK IM greeting openings
	"晚上好",     // i18n-ignore: matches CJK IM greeting openings
	"大家好",     // i18n-ignore: matches CJK IM greeting openings
	"各位好",     // i18n-ignore: matches CJK IM greeting openings
	"打扰了",     // i18n-ignore: matches CJK IM greeting openings
	"打擾了",     // i18n-ignore: matches CJK IM greeting openings
	"你好",      // i18n-ignore: matches CJK IM greeting openings
	"您好",      // i18n-ignore: matches CJK IM greeting openings
	"早安",      // i18n-ignore: matches CJK IM greeting openings
	"哈喽",      // i18n-ignore: matches CJK IM greeting openings
	"哈罗",      // i18n-ignore: matches CJK IM greeting openings
	"哈囉",      // i18n-ignore: matches CJK IM greeting openings
	"各位",      // i18n-ignore: matches CJK IM greeting openings
	"劳驾",      // i18n-ignore: matches CJK IM greeting openings
	"勞駕",      // i18n-ignore: matches CJK IM greeting openings
	"嗨呀",      // i18n-ignore: matches CJK IM greeting openings
	"嗨",       // i18n-ignore: matches CJK IM greeting openings
}

func sampleHasGreeting(cleaned string) bool {
	lines := strings.Split(cleaned, "\n")
	first := strings.TrimSpace(lines[0])
	if first == "" {
		return false
	}
	low := asciiLower(first)
	for _, pref := range asciiGreetingPrefixes {
		if hasASCIIPhrasePrefix(low, pref) {
			return true
		}
	}
	for _, pref := range cjkUnambiguousGreetingPrefixes {
		if strings.HasPrefix(first, pref) {
			return true
		}
	}
	for _, pref := range cjkBoundedGreetingPrefixes {
		if hasCJKGreetingPrefix(first, pref) {
			return true
		}
	}
	// Language-neutral multi-line salutation header: a short first line (<= 16 runes)
	// ending in a salutation separator (comma or colon) followed by body lines.
	if len(lines) >= 2 && utf8.RuneCountInString(first) <= 16 {
		last, _ := utf8.DecodeLastRuneInString(first)
		if isSalutationSeparator(last) && !containsSentenceStop(first) {
			return true
		}
	}
	return false
}

func hasCJKGreetingPrefix(text, phrase string) bool {
	if !strings.HasPrefix(text, phrase) {
		return false
	}
	if len(text) == len(phrase) {
		return true
	}
	next, _ := utf8.DecodeRuneInString(text[len(phrase):])
	return isCJKGreetingBoundaryRune(next)
}

func isCJKGreetingBoundaryRune(r rune) bool {
	if unicode.IsSpace(r) || unicode.Is(unicode.So, r) || unicode.Is(unicode.Sk, r) {
		return true
	}
	switch r {
	case ',', ':', '!', '.', ';', '~', '-',
		0xFF0C, 0x3001, 0xFF1A, 0xFF01, 0x3002, 0xFF1B, 0xFF5E, 0x301C, 0x2026:
		return true
	}
	return false
}

func hasASCIIPhrasePrefix(lowerText, phrase string) bool {
	if !strings.HasPrefix(lowerText, phrase) {
		return false
	}
	if len(lowerText) == len(phrase) {
		return true
	}
	next, _ := utf8.DecodeRuneInString(lowerText[len(phrase):])
	return !unicode.IsLetter(next) && !unicode.IsDigit(next)
}

func isSalutationSeparator(r rune) bool {
	switch r {
	case ',', ':', 0xFF0C, 0xFF1A, 0x3001:
		return true
	}
	return false
}

func containsSentenceStop(s string) bool {
	for _, r := range s {
		switch r {
		case '.', '?', '!', 0x3002, 0xFF1F, 0xFF01:
			return true
		}
	}
	return false
}

var asciiClosingPhrases = [...]string{
	"thanks in advance",
	"thank you so much",
	"warm regards",
	"kind regards",
	"best regards",
	"appreciate it",
	"many thanks",
	"thank you",
	"sincerely",
	"regards",
	"cheers",
	"thanks",
	"best",
	"thx",
	"tia",
	"ty",
}

// cjkUnambiguousClosingPhrases are Chinese and Japanese gratitude/sign-off phrases commonly written
// at the end of a single-line IM message with or without a preceding comma (e.g. "收到，谢谢",
// "收到谢谢", "ご確認ありがとうございます", "引き続きよろしくお願いします").
var cjkUnambiguousClosingPhrases = [...]string{
	"ありがとうございました",  // i18n-ignore: matches CJK IM closing sign-offs
	"ありがとうございます",   // i18n-ignore: matches CJK IM closing sign-offs
	"よろしくお願いいたします", // i18n-ignore: matches CJK IM closing sign-offs
	"よろしくおねがいします",  // i18n-ignore: matches CJK IM closing sign-offs
	"よろしくお願いします",   // i18n-ignore: matches CJK IM closing sign-offs
	"おつかれさまでした",    // i18n-ignore: matches CJK IM closing sign-offs
	"お疲れ様でした",      // i18n-ignore: matches CJK IM closing sign-offs
	"お疲れさまでした",     // i18n-ignore: matches CJK IM closing sign-offs
	"おつかれさまです",     // i18n-ignore: matches CJK IM closing sign-offs
	"お疲れ様です",       // i18n-ignore: matches CJK IM closing sign-offs
	"お疲れさまです",      // i18n-ignore: matches CJK IM closing sign-offs
	"失礼いたします",      // i18n-ignore: matches CJK IM closing sign-offs
	"失礼します",        // i18n-ignore: matches CJK IM closing sign-offs
	"ありがとうね",       // i18n-ignore: matches CJK IM closing sign-offs
	"ありがとう",        // i18n-ignore: matches CJK IM closing sign-offs
	"よろしく",         // i18n-ignore: matches CJK IM closing sign-offs
	"非常感谢",         // i18n-ignore: matches CJK IM closing sign-offs
	"十分感谢",         // i18n-ignore: matches CJK IM closing sign-offs
	"万分感谢",         // i18n-ignore: matches CJK IM closing sign-offs
	"太感谢了",         // i18n-ignore: matches CJK IM closing sign-offs
	"非常感謝",         // i18n-ignore: matches CJK IM closing sign-offs
	"十分感謝",         // i18n-ignore: matches CJK IM closing sign-offs
	"谢谢您",          // i18n-ignore: matches CJK IM closing sign-offs
	"谢谢你",          // i18n-ignore: matches CJK IM closing sign-offs
	"谢谢啦",          // i18n-ignore: matches CJK IM closing sign-offs
	"谢谢了",          // i18n-ignore: matches CJK IM closing sign-offs
	"谢谢哈",          // i18n-ignore: matches CJK IM closing sign-offs
	"谢谢呀",          // i18n-ignore: matches CJK IM closing sign-offs
	"多谢啦",          // i18n-ignore: matches CJK IM closing sign-offs
	"多谢了",          // i18n-ignore: matches CJK IM closing sign-offs
	"謝謝您",          // i18n-ignore: matches CJK IM closing sign-offs
	"謝謝你",          // i18n-ignore: matches CJK IM closing sign-offs
	"謝謝啦",          // i18n-ignore: matches CJK IM closing sign-offs
	"謝謝了",          // i18n-ignore: matches CJK IM closing sign-offs
	"谢谢",           // i18n-ignore: matches CJK IM closing sign-offs
	"多谢",           // i18n-ignore: matches CJK IM closing sign-offs
	"謝謝",           // i18n-ignore: matches CJK IM closing sign-offs
	"多謝",           // i18n-ignore: matches CJK IM closing sign-offs
}

// cjkBoundedClosingPhrases are Chinese closing phrases that must stand alone or follow a clause
// boundary (punctuation/space) so non-closing predicates like "如果挂了就麻烦了" or "我们打算先这样"
// do not false-positive.
var cjkBoundedClosingPhrases = [...]string{
	"顺祝商祺", // i18n-ignore: matches CJK IM closing sign-offs
	"此致敬礼", // i18n-ignore: matches CJK IM closing sign-offs
	"麻烦你了", // i18n-ignore: matches CJK IM closing sign-offs
	"麻烦您了", // i18n-ignore: matches CJK IM closing sign-offs
	"辛苦你了", // i18n-ignore: matches CJK IM closing sign-offs
	"辛苦您了", // i18n-ignore: matches CJK IM closing sign-offs
	"先这样吧", // i18n-ignore: matches CJK IM closing sign-offs
	"先这样啦", // i18n-ignore: matches CJK IM closing sign-offs
	"麻烦了",  // i18n-ignore: matches CJK IM closing sign-offs
	"麻烦啦",  // i18n-ignore: matches CJK IM closing sign-offs
	"麻煩了",  // i18n-ignore: matches CJK IM closing sign-offs
	"辛苦了",  // i18n-ignore: matches CJK IM closing sign-offs
	"辛苦啦",  // i18n-ignore: matches CJK IM closing sign-offs
	"拜托了",  // i18n-ignore: matches CJK IM closing sign-offs
	"拜托啦",  // i18n-ignore: matches CJK IM closing sign-offs
	"拜託了",  // i18n-ignore: matches CJK IM closing sign-offs
	"劳烦了",  // i18n-ignore: matches CJK IM closing sign-offs
	"有劳了",  // i18n-ignore: matches CJK IM closing sign-offs
	"感谢啦",  // i18n-ignore: matches CJK IM closing sign-offs
	"感谢了",  // i18n-ignore: matches CJK IM closing sign-offs
	"先这样",  // i18n-ignore: matches CJK IM closing sign-offs
	"先這樣",  // i18n-ignore: matches CJK IM closing sign-offs
	"回头见",  // i18n-ignore: matches CJK IM closing sign-offs
	"回頭見",  // i18n-ignore: matches CJK IM closing sign-offs
	"拜托",   // i18n-ignore: matches CJK IM closing sign-offs
	"劳烦",   // i18n-ignore: matches CJK IM closing sign-offs
	"勞煩",   // i18n-ignore: matches CJK IM closing sign-offs
	"有劳",   // i18n-ignore: matches CJK IM closing sign-offs
	"感谢",   // i18n-ignore: matches CJK IM closing sign-offs
	"感謝",   // i18n-ignore: matches CJK IM closing sign-offs
	"谢啦",   // i18n-ignore: matches CJK IM closing sign-offs
	"谢了",   // i18n-ignore: matches CJK IM closing sign-offs
	"祝好",   // i18n-ignore: matches CJK IM closing sign-offs
	"祝顺",   // i18n-ignore: matches CJK IM closing sign-offs
	"再见",   // i18n-ignore: matches CJK IM closing sign-offs
	"再見",   // i18n-ignore: matches CJK IM closing sign-offs
}

var cjkClosingNegationPrefixes = [...]string{
	"不用", // i18n-ignore: guards negated non-closing phrases
	"无需", // i18n-ignore: guards negated non-closing phrases
	"不必", // i18n-ignore: guards negated non-closing phrases
}

func sampleHasClosing(cleaned string) bool {
	lines := strings.Split(cleaned, "\n")
	lastLine := strings.TrimSpace(lines[len(lines)-1])
	if lineEndsWithClosing(lastLine) {
		return true
	}
	// Two-line sign-off such as "Best regards,\nAlex" or "祝好，\n小李".
	if len(lines) >= 2 && utf8.RuneCountInString(lastLine) <= 24 && !containsSentenceStop(lastLine) {
		prevLine := strings.TrimSpace(lines[len(lines)-2])
		if lineMatchesStandaloneClosing(prevLine) {
			return true
		}
	}
	return false
}

func stripTrailingClosingPunct(s string) string {
	return strings.TrimRightFunc(strings.TrimSpace(s), func(r rune) bool {
		if unicode.IsSpace(r) || unicode.Is(unicode.So, r) || unicode.Is(unicode.Sk, r) {
			return true
		}
		switch r {
		case '.', '!', ',', ':', ';', ')', ']', '"', '\'', '~',
			0x3001, 0x3002, 0xFF01, 0xFF0C, 0xFF1A, 0xFF1B, 0xFF5E, 0x301C, 0x2026,
			0xFE0E, 0xFE0F:
			return true
		}
		return false
	})
}

func isClosingBoundaryRune(r rune) bool {
	if unicode.IsSpace(r) {
		return true
	}
	switch r {
	case ',', '.', '!', '?', ';', ':', '-',
		0xFF0C, 0x3001, 0x3002, 0xFF01, 0xFF1F, 0xFF1B, 0xFF1A, 0x2026:
		return true
	}
	return false
}

func lineMatchesStandaloneClosing(line string) bool {
	stripped := stripTrailingClosingPunct(line)
	if stripped == "" {
		return false
	}
	norm := asciiLower(stripped)
	for _, phrase := range asciiClosingPhrases {
		if norm == phrase {
			return true
		}
	}
	for _, phrase := range cjkUnambiguousClosingPhrases {
		if stripped == phrase {
			return true
		}
	}
	for _, phrase := range cjkBoundedClosingPhrases {
		if stripped == phrase {
			return true
		}
	}
	return false
}

func lineEndsWithClosing(line string) bool {
	stripped := stripTrailingClosingPunct(line)
	if stripped == "" {
		return false
	}
	norm := asciiLower(stripped)
	for _, phrase := range asciiClosingPhrases {
		if !strings.HasSuffix(norm, phrase) {
			continue
		}
		if len(norm) == len(phrase) {
			return true
		}
		before, _ := utf8.DecodeLastRuneInString(norm[:len(norm)-len(phrase)])
		if isClosingBoundaryRune(before) {
			// Short ambiguous tokens ("best", "ty", "thx", "tia") must stand as a clause or after punctuation.
			if len(phrase) <= 4 && unicode.IsSpace(before) {
				continue
			}
			return true
		}
	}
	for _, phrase := range cjkUnambiguousClosingPhrases {
		if !strings.HasSuffix(stripped, phrase) {
			continue
		}
		prefix := stripped[:len(stripped)-len(phrase)]
		negated := false
		for _, neg := range cjkClosingNegationPrefixes {
			if strings.HasSuffix(prefix, neg) {
				negated = true
				break
			}
		}
		if !negated {
			return true
		}
	}
	for _, phrase := range cjkBoundedClosingPhrases {
		if !strings.HasSuffix(stripped, phrase) {
			continue
		}
		if len(stripped) == len(phrase) {
			return true
		}
		before, _ := utf8.DecodeLastRuneInString(stripped[:len(stripped)-len(phrase)])
		if isClosingBoundaryRune(before) {
			return true
		}
	}
	return false
}

func samplePunctuationFlags(cleaned string) (exclamatory bool, hasTerminal bool) {
	trimmed := strings.TrimRightFunc(cleaned, func(r rune) bool {
		if unicode.IsSpace(r) {
			return true
		}
		switch r {
		case '"', '\'', ')', ']', '}', 0xFF09, 0x300D, 0x300F, 0x3011, 0x201D, 0x2019:
			return true
		}
		return false
	})
	if trimmed == "" {
		return false, false
	}
	last, _ := utf8.DecodeLastRuneInString(trimmed)
	switch last {
	case '!', 0xFF01:
		return true, true
	case '.', '?', 0x3002, 0xFF0E, 0xFF1F, 0x2026:
		return false, true
	default:
		return false, false
	}
}

// sanitizeVoiceExemplar redacts URLs, emails, filesystem paths, internal/platform IDs,
// long numeric IDs (>= 6 digits), native <at> tags, @mentions, slot placeholders, and
// control characters, then caps the exemplar cleanly to <= maxRunes via SanitizeSnippetText.
func sanitizeVoiceExemplar(raw string, maxRunes int) string {
	s := strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		if unicode.Is(unicode.Cf, r) || unicode.IsControl(r) {
			return -1
		}
		return r
	}, normalizeLF(raw))
	s = stripExemplarSensitiveSpans(s)
	s = SanitizeSnippetText(s, maxRunes)
	s = trimDanglingExemplarEdges(s)
	if s == "" {
		return ""
	}
	if utf8.RuneCountInString(s) > maxRunes {
		s = SanitizeSnippetText(s, maxRunes)
	}
	return s
}

func stripExemplarSensitiveSpans(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	n := len(s)
	for i := 0; i < n; {
		if end, ok := matchExemplarSlotAt(s, i); ok {
			b.WriteByte(' ')
			i = end
			continue
		}
		if end, ok := matchAtTagAt(s, i); ok {
			b.WriteByte(' ')
			i = end
			continue
		}
		if end, ok := matchURLAt(s, i); ok {
			b.WriteByte(' ')
			i = end
			continue
		}
		if end, ok := matchEmailAt(s, i); ok {
			b.WriteByte(' ')
			i = end
			continue
		}
		if end, ok := matchAtMentionAt(s, i); ok {
			b.WriteByte(' ')
			i = end
			continue
		}
		if end, ok := matchExtraUnixPathAt(s, i); ok {
			b.WriteByte(' ')
			i = end
			continue
		}
		if end, ok := matchPlatformPrefixedIDAt(s, i); ok {
			b.WriteByte(' ')
			i = end
			continue
		}
		if end, ok := matchLongDigitsAt(s, i); ok {
			b.WriteByte(' ')
			i = end
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func matchExemplarSlotAt(s string, pos int) (int, bool) {
	const openSlot = "\u27e6"
	const closeSlot = "\u27e7"
	if !strings.HasPrefix(s[pos:], openSlot) {
		return pos, false
	}
	if idx := strings.Index(s[pos+len(openSlot):], closeSlot); idx >= 0 && idx <= 24 {
		return pos + len(openSlot) + idx + len(closeSlot), true
	}
	return pos, false
}

func matchAtTagAt(s string, pos int) (int, bool) {
	if s[pos] != '<' || len(s)-pos < 4 {
		return pos, false
	}
	rest := asciiLower(s[pos:])
	if !strings.HasPrefix(rest, "<at") {
		return pos, false
	}
	if len(rest) > 3 && rest[3] != ' ' && rest[3] != '>' && rest[3] != '/' {
		return pos, false
	}
	if closeIdx := strings.Index(rest, "</at>"); closeIdx >= 0 {
		return pos + closeIdx + len("</at>"), true
	}
	if gt := strings.IndexByte(rest, '>'); gt >= 0 {
		return pos + gt + 1, true
	}
	return pos, false
}

var exemplarURLPrefixes = [...]string{
	"https://",
	"http://",
	"ftp://",
	"ws://",
	"wss://",
	"ssh://",
	"file://",
	"mailto:",
	"www.",
}

func matchURLAt(s string, pos int) (int, bool) {
	if pos == 0 || !isASCIIAlphaNum(s[pos-1]) {
		for _, pref := range exemplarURLPrefixes {
			if len(s)-pos > len(pref) && strings.EqualFold(s[pos:pos+len(pref)], pref) {
				return consumeHostPath(s, pos+len(pref)), true
			}
		}
		if end, ok := matchGenericSchemeURLAt(s, pos); ok {
			return end, true
		}
	}
	if end, ok := matchProtocolRelativeURLAt(s, pos); ok {
		return end, true
	}
	return pos, false
}

func matchGenericSchemeURLAt(s string, pos int) (int, bool) {
	if !isASCIILetter(s[pos]) {
		return pos, false
	}
	j := pos + 1
	for j < len(s) && j-pos < 24 && (isASCIIAlphaNum(s[j]) || s[j] == '+' || s[j] == '-' || s[j] == '.') {
		j++
	}
	if j+3 >= len(s) || s[j] != ':' || s[j+1] != '/' || s[j+2] != '/' {
		return pos, false
	}
	r, _ := utf8.DecodeRuneInString(s[j+3:])
	if isPathTerminatorRune(r) {
		return pos, false
	}
	return consumeHostPath(s, j+3), true
}

func matchProtocolRelativeURLAt(s string, pos int) (int, bool) {
	start := pos
	if s[start] == ':' && start+3 < len(s) && s[start+1] == '/' && s[start+2] == '/' {
		start++
	}
	if start+2 >= len(s) || s[start] != '/' || s[start+1] != '/' {
		return pos, false
	}
	next := s[start+2]
	if next == '/' {
		if start+3 >= len(s) {
			return pos, false
		}
		r, _ := utf8.DecodeRuneInString(s[start+3:])
		if isPathTerminatorRune(r) {
			return pos, false
		}
		return consumeHostPath(s, start+2), true
	}
	if !isASCIIAlphaNum(next) {
		return pos, false
	}
	end := consumeHostPath(s, start+2)
	seg := s[start+2 : end]
	if strings.ContainsAny(seg, "./:") {
		return end, true
	}
	return pos, false
}

const fullwidthAtSign = "\uff20"

func matchAtSeparatorAt(s string, pos int) (int, bool) {
	if pos >= len(s) {
		return 0, false
	}
	if s[pos] == '@' {
		return 1, true
	}
	if strings.HasPrefix(s[pos:], fullwidthAtSign) {
		return len(fullwidthAtSign), true
	}
	return 0, false
}

func matchEmailAt(s string, pos int) (int, bool) {
	if pos > 0 && isASCIIAlphaNum(s[pos-1]) {
		return pos, false
	}
	if !isEmailLocalChar(s[pos]) {
		return pos, false
	}
	j := pos
	localHasAlnum := false
	for j < len(s) && isEmailLocalChar(s[j]) {
		if isASCIIAlphaNum(s[j]) {
			localHasAlnum = true
		}
		j++
	}
	if !localHasAlnum || j == pos || s[j-1] == '.' {
		return pos, false
	}
	sepLen, okSep := matchAtSeparatorAt(s, j)
	if !okSep {
		return pos, false
	}
	domStart := j + sepLen
	k := domStart
	dots := 0
	domHasAlnum := false
	for k < len(s) && isEmailDomainChar(s[k]) {
		if s[k] == '.' {
			dots++
		} else if isASCIIAlphaNum(s[k]) {
			domHasAlnum = true
		}
		k++
	}
	for k > domStart && s[k-1] == '.' {
		k--
		dots--
	}
	if k <= domStart || !domHasAlnum {
		return pos, false
	}
	// Single-label internal hosts (e.g. alice@localhost) require an alphanumeric local ending so
	// trailing-hyphen prose followed by a mention (e.g. "ok-@Bob") preserves prose and lets
	// matchAtMentionAt redact only "@Bob".
	if dots < 1 && !isASCIIAlphaNum(s[j-1]) {
		return pos, false
	}
	return k, true
}

func isASCIIAlphaNum(c byte) bool {
	return isASCIILetter(c) || (c >= '0' && c <= '9')
}

func isEmailLocalChar(c byte) bool {
	return isASCIIIdentChar(c) || c == '.' || c == '+' || c == '-'
}

func isEmailDomainChar(c byte) bool {
	return isASCIILetter(c) || (c >= '0' && c <= '9') || c == '.' || c == '-'
}

func matchAtMentionAt(s string, pos int) (int, bool) {
	sepLen, okSep := matchAtSeparatorAt(s, pos)
	if !okSep || pos+sepLen >= len(s) {
		return pos, false
	}
	j := pos + sepLen
	start := j
	for j < len(s) {
		r, size := utf8.DecodeRuneInString(s[j:])
		if !isMentionTokenRune(r) {
			break
		}
		j += size
	}
	if j == start {
		return pos, false
	}
	return j, true
}

func isMentionTokenRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.'
}

var extraUnixPathPrefixes = [...]string{"/etc/", "/opt/", "/usr/", "/mnt/", "/srv/"}

func matchExtraUnixPathAt(s string, pos int) (int, bool) {
	if s[pos] != '/' || (pos > 0 && isASCIIAlphaNum(s[pos-1])) {
		return pos, false
	}
	for _, pref := range extraUnixPathPrefixes {
		if len(s)-pos >= len(pref) && strings.EqualFold(s[pos:pos+len(pref)], pref) {
			return consumeHostPath(s, pos+len(pref)), true
		}
	}
	return pos, false
}

var platformIDPrefixes = [...]string{"oc_", "ou_", "om_", "on_", "cli_", "doc_", "msg_"}

func matchPlatformPrefixedIDAt(s string, pos int) (int, bool) {
	if pos > 0 && isASCIIIdentChar(s[pos-1]) {
		return pos, false
	}
	for _, pref := range platformIDPrefixes {
		if len(s)-pos <= len(pref) || !strings.EqualFold(s[pos:pos+len(pref)], pref) {
			continue
		}
		j := pos + len(pref)
		start := j
		for j < len(s) && (isASCIIIdentChar(s[j]) || s[j] == '-') {
			j++
		}
		if j > start {
			return j, true
		}
	}
	return pos, false
}

func matchLongDigitsAt(s string, pos int) (int, bool) {
	if s[pos] < '0' || s[pos] > '9' {
		return pos, false
	}
	if pos > 0 && s[pos-1] >= '0' && s[pos-1] <= '9' {
		return pos, false
	}
	j := pos
	for j < len(s) && s[j] >= '0' && s[j] <= '9' {
		j++
	}
	if j-pos >= 6 {
		return j, true
	}
	return pos, false
}

func trimDanglingExemplarEdges(s string) string {
	s = strings.TrimLeftFunc(s, func(r rune) bool {
		if unicode.IsSpace(r) {
			return true
		}
		switch r {
		case ',', ':', ';', '-', 0xFF0C, 0xFF1A, 0xFF1B:
			return true
		}
		return false
	})
	return strings.TrimSpace(s)
}
