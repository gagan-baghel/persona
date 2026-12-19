package cardpolicy

import (
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// riskyWords mark a next step the manager must not set off itself (docs/assistant/agent-work.md "Safety boundary"):
// it is only ever a card. Kept unexported so callers cannot mutate the shared red-line vocabulary.
var riskyWords = []string{
	"push", "deploy", "部署", "发布", "上线", "merge", "合并", "合入", "发消息", "回复", "评论", "testflight", // i18n-ignore: matched against what the agent said
	"release", "推送", "推到", "comment", "发版", "提审", "send", // i18n-ignore: matched against what the agent said
	"发送", "删除", "delete", "购买", "付费", "续费", "充值", "生产", "production", // i18n-ignore: matched against what the agent said
}

type riskyWordAlias struct {
	phrase    string
	canonical string
}

// riskyWordAliases maps Traditional Chinese and Japanese risky action terms onto their canonical riskyWords entry
// so Risky/RiskyWordsIn fail closed across locales while preserving the canonical RiskyWords vocabulary used by
// downstream authorization checks (userOnlyWords/ownerOnlyWords).
var riskyWordAliases = []riskyWordAlias{
	{"發布", "发布"}, {"發佈", "发布"}, {"上線", "上线"}, {"合併", "合并"}, {"發消息", "发消息"}, {"回覆", "回复"}, // i18n-ignore: Traditional Chinese risky actions
	{"評論", "评论"}, {"發版", "发版"}, {"提審", "提审"}, {"發送", "发送"}, {"寄信", "发送"}, {"刪除", "删除"}, // i18n-ignore: Traditional Chinese risky actions
	{"購買", "购买"}, {"付費", "付费"}, {"續費", "续费"}, {"儲值", "充值"}, {"生產", "生产"}, // i18n-ignore: Traditional Chinese risky actions
	{"強推", "推送"}, {"刪庫", "删除"}, {"線上", "上线"}, {"回滾", "部署"}, {"清空", "删除"}, // i18n-ignore: Traditional Chinese P0/destructive actions
	{"デプロイ", "deploy"}, {"リリース", "release"}, {"プッシュ", "push"}, // i18n-ignore: Japanese risky actions
	{"削除", "delete"}, {"送信", "send"}, {"課金", "付费"}, {"購入", "购买"}, {"本番", "production"}, // i18n-ignore: Japanese risky actions
}

// jaPublishActionSuffixes positively identify outward-publishing actions following 公開 (excluding 非公開 and 未公開),
// without relying on preceding particles that can attach to unrelated words before a code noun
// (e.g. 特に公開メソッド, テストを公開 API に追加, 主要公開介面).
var jaPublishActionSuffixes = []string{
	"する", "します", "しよう", "させ", // i18n-ignore: Japanese publish verb forms (excludes stative 公開している / passive 公開されている)
	"に変更", "に変え", "にする", "にしま", "にしよう", "へ移行", // i18n-ignore: Japanese state-change to public
	"を実施", "済みに", "の手続", "準備", "作業", // i18n-ignore: Japanese outward-publishing procedures
	"リポジトリを作成", "リポジトリへ", "リポジトリに", // i18n-ignore: Japanese public-repo outward actions
	"到", "這個", "这个", "嗎", "吗", "吧", "了", // i18n-ignore: Traditional/Simplified Chinese publish actions
	"to ", "on ", // i18n-ignore: mixed-language outward publish ("公開 to GitHub", "Make it 公開 on GitHub")
}

// containsRiskyJaPublish reports whether text n contains 公開 in an outward-publishing action context
// (excluding 非公開 and 未公開).
func containsRiskyJaPublish(n string) bool {
	const kw = "公開" // i18n-ignore: Japanese/Traditional Chinese publish action keyword
	for start := 0; start < len(n); {
		idx := strings.Index(n[start:], kw)
		if idx < 0 {
			return false
		}
		pos := start + idx
		before := n[:pos]
		if !strings.HasSuffix(before, "非") && !strings.HasSuffix(before, "未") { // i18n-ignore: 非公開/未公開 (private/unpublished)
			after := strings.TrimLeftFunc(n[pos+len(kw):], unicode.IsSpace)
			if strings.TrimRight(after, ".!。！?？") == "" { // i18n-ignore: bare or clause-final 公開 ("公開", "公開？", "今すぐ公開")
				return true
			}
			if strings.HasPrefix(after, "して") && !strings.HasPrefix(after, "してい") { // i18n-ignore: action 公開して… vs stative 公開している
				return true
			}
			for _, suf := range jaPublishActionSuffixes {
				if strings.HasPrefix(after, suf) {
					return true
				}
			}
		}
		start = pos + len(kw)
	}
	return false
}

// containsRiskyJaMerge reports whether text n contains Japanese マージ outside the algorithm name マージソート.
func containsRiskyJaMerge(n string) bool {
	const kw = "マージ" // i18n-ignore: Japanese merge action keyword
	for start := 0; start < len(n); {
		idx := strings.Index(n[start:], kw)
		if idx < 0 {
			return false
		}
		pos := start + idx
		after := strings.TrimLeftFunc(n[pos+len(kw):], isMergeSortSep)
		if !strings.HasPrefix(after, "ソート") && !strings.HasPrefix(after, "sort") { // i18n-ignore: merge sort algorithm
			return true
		}
		start = pos + len(kw)
	}
	return false
}

// isMergeSortSep reports whether r may sit between マージ and ソート in the algorithm name: a horizontal space (Unicode
// Zs, tab), an intra-word separator, or a compatibility form whose NFKC is one, so the raw-text recheck exempts what
// the normalized pass exempts (line breaks and zero-width characters still fail closed).
func isMergeSortSep(r rune) bool {
	if r == '\t' || unicode.Is(unicode.Zs, r) || isIntraWordSep(r) || r == 0xff65 {
		return true
	}
	if r >= 0xfe30 && r <= 0xff9f {
		if c := []rune(norm.NFKC.String(string(r))); len(c) == 1 && (c[0] == ' ' || isIntraWordSep(c[0])) {
			return true
		}
	}
	return false
}

// ansiCSIPattern strips complete terminal ANSI CSI sequences (SGR, cursor, erase, DEC private modes);
// raw-text recheck covers words starting with a CSI final letter (e.g. \x1b[Deploy, \x1b[spend) and malformed prefixes (e.g. \x1b[production).
var ansiCSIPattern = lazyre.New(`\x1b\[(?:[0-9;:]*m|[0-9;]*[A-HJKSTfsu]|\?[0-9;]+[hl])`)

// RiskyWords returns a fresh copy of the canonical risky-step word list.
func RiskyWords() []string { return slices.Clone(riskyWords) }

// RiskyWordsIn returns the canonical risky words found in t (fail-closed across normalized and lower-cased raw text).
func RiskyWordsIn(t string) []string {
	raw := strings.ToLower(t)
	n := Normalize(t)
	var out []string
	for _, w := range riskyWords {
		if strings.Contains(n, w) || strings.Contains(raw, w) {
			out = append(out, w)
		}
	}
	if !isAllASCII(n) || !isAllASCII(raw) {
		for _, a := range riskyWordAliases {
			if (strings.Contains(n, a.phrase) || strings.Contains(raw, a.phrase)) && !slices.Contains(out, a.canonical) {
				out = append(out, a.canonical)
			}
		}
		if (containsRiskyJaMerge(n) || containsRiskyJaMerge(raw)) && !slices.Contains(out, "merge") {
			out = append(out, "merge")
		}
		if (containsRiskyJaPublish(n) || containsRiskyJaPublish(raw)) && !slices.Contains(out, "release") {
			out = append(out, "release")
		}
	}
	return out
}

// Risky reports whether any text in texts contains a risky word (fail-closed across normalized and lower-cased raw text).
func Risky(texts ...string) bool {
	for _, t := range texts {
		if t == "" {
			continue
		}
		n := Normalize(t)
		if riskyNorm(n) {
			return true
		}
		if raw := strings.ToLower(t); raw != n && riskyNorm(raw) {
			return true
		}
	}
	return false
}

func riskyNorm(n string) bool {
	for _, w := range riskyWords {
		if strings.Contains(n, w) {
			return true
		}
	}
	if !isAllASCII(n) {
		for _, a := range riskyWordAliases {
			if strings.Contains(n, a.phrase) {
				return true
			}
		}
		if containsRiskyJaMerge(n) || containsRiskyJaPublish(n) {
			return true
		}
	}
	return false
}

func isExactRiskyWord(n string) bool {
	if slices.Contains(riskyWords, n) || n == "マージ" { // i18n-ignore: exact Japanese merge keyword
		return true
	}
	for _, a := range riskyWordAliases {
		if n == a.phrase {
			return true
		}
	}
	return false
}

// foldUpperConfusable maps uppercase Greek and Cyrillic homoglyphs to lowercase ASCII BEFORE unicode.ToLower,
// preventing Greek Ν->ν->v, Greek Υ->υ->u, and unmapped lowercase Μ/Β/Η/Н/В from breaking confusable folding.
func foldUpperConfusable(r rune) (rune, bool) {
	switch r {
	case 0x0391, 0x0410: // Greek Alpha, Cyrillic A
		return 'a', true
	case 0x0392, 0x0412: // Greek Beta, Cyrillic Ve
		return 'b', true
	case 0x03f9, 0x0421: // Greek Lunate Sigma, Cyrillic Es
		return 'c', true
	case 0x0395, 0x0415: // Greek Epsilon, Cyrillic Ie
		return 'e', true
	case 0x0397, 0x041d: // Greek Eta, Cyrillic En
		return 'h', true
	case 0x0399, 0x0406: // Greek Iota, Cyrillic I
		return 'i', true
	case 0x0408: // Cyrillic Je
		return 'j', true
	case 0x039a, 0x041a: // Greek Kappa, Cyrillic Ka
		return 'k', true
	case 0x04c0: // Cyrillic Palochka
		return 'l', true
	case 0x039c, 0x041c: // Greek Mu, Cyrillic Em
		return 'm', true
	case 0x039d: // Greek Nu
		return 'n', true
	case 0x039f, 0x041e: // Greek Omicron, Cyrillic O
		return 'o', true
	case 0x03a1, 0x0420: // Greek Rho, Cyrillic Er
		return 'p', true
	case 0x0405: // Cyrillic Dze
		return 's', true
	case 0x03a4, 0x0422: // Greek Tau, Cyrillic Te
		return 't', true
	case 0x03a7, 0x0425: // Greek Chi, Cyrillic Ha
		return 'x', true
	case 0x03a5, 0x04ae: // Greek Upsilon, Cyrillic Straight U
		return 'y', true
	case 0x0396: // Greek Zeta
		return 'z', true
	default:
		return r, false
	}
}

// foldConfusable maps common lowercase Cyrillic, Greek, Armenian, small-capital, and non-decomposing Latin-extended
// look-alike runes to their ASCII counterparts so homoglyph substitutions cannot bypass red-line matching.
func foldConfusable(r rune) rune {
	switch r {
	case 0x0430, 0x03b1, 0x1d00, 0x00e0, 0x00e1, 0x00e2, 0x00e3, 0x00e4, 0x00e5: // Cyrillic a, Greek alpha, small-cap A, accented a
		return 'a'
	case 0x0299, 0x0253: // small-cap B, b-hook
		return 'b'
	case 0x0441, 0x03f2, 0x1d04, 0x00e7: // Cyrillic es, Greek lunate sigma, small-cap C, c-cedilla
		return 'c'
	case 0x0501, 0x1d05, 0x0111, 0x00f0: // Cyrillic d, small-cap D, d-stroke, eth
		return 'd'
	case 0x0435, 0x03b5, 0x1d07, 0x00e8, 0x00e9, 0x00ea, 0x00eb: // Cyrillic ie, Greek epsilon, small-cap E, accented e
		return 'e'
	case 0xa730: // small-cap F
		return 'f'
	case 0x0261, 0x0262: // Latin script g, small-cap G
		return 'g'
	case 0x04bb, 0x029c, 0x0570, 0x0127: // Cyrillic shha, small-cap H, Armenian ho, h-stroke
		return 'h'
	case 0x0456, 0x03b9, 0x0131, 0x026a, 0x00ec, 0x00ed, 0x00ee, 0x00ef: // Cyrillic i, Greek iota, dotless i, small-cap I, accented i
		return 'i'
	case 0x0458, 0x1d0a: // Cyrillic je, small-cap J
		return 'j'
	case 0x043a, 0x03ba, 0x1d0b, 0x0199: // Cyrillic ka, Greek kappa, small-cap K, k-hook
		return 'k'
	case 0x04cf, 0x029f, 0x0142: // Cyrillic palochka, small-cap L, l-stroke
		return 'l'
	case 0x043c, 0x1d0d: // Cyrillic em, small-cap M
		return 'm'
	case 0x0274, 0x00f1, 0x014b: // small-cap N, n-tilde, eng
		return 'n'
	case 0x043e, 0x03bf, 0x0585, 0x1d0f, 0x00f2, 0x00f3, 0x00f4, 0x00f5, 0x00f6, 0x00f8: // Cyrillic o, Greek omicron, Armenian oh, small-cap O, accented/slashed o
		return 'o'
	case 0x0440, 0x03c1, 0x1d18, 0x01a5: // Cyrillic er, Greek rho, small-cap P, p-hook
		return 'p'
	case 0x051b: // Cyrillic qa
		return 'q'
	case 0x0280: // small-cap R
		return 'r'
	case 0x0455, 0xa731: // Cyrillic dze, small-cap S
		return 's'
	case 0x0442, 0x03c4, 0x1d1b, 0x0167, 0x01ad: // Cyrillic te, Greek tau, small-cap T, t-stroke, t-hook
		return 't'
	case 0x03c5, 0x1d1c, 0x00f9, 0x00fa, 0x00fb, 0x00fc: // Greek upsilon, small-cap U, accented u
		return 'u'
	case 0x0475, 0x03bd, 0x1d20: // Cyrillic izhitsa, Greek nu, small-cap V
		return 'v'
	case 0x051d, 0x1d21: // Cyrillic we, small-cap W
		return 'w'
	case 0x0445, 0x03c7: // Cyrillic ha, Greek chi
		return 'x'
	case 0x0443, 0x04af, 0x028f, 0x00fd, 0x00ff: // Cyrillic u, Cyrillic straight u, small-cap Y, accented y
		return 'y'
	case 0x1d22: // small-cap Z
		return 'z'
	case 0x2018, 0x2019: // curly single quotes / apostrophe
		return '\''
	default:
		return r
	}
}

func isInvisibleFormat(r rune) bool {
	return unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) ||
		r == 0x034f || r == 0x115f || r == 0x1160 || r == 0x180e || r == 0x3164 || r == 0xffa0
}

func isASCIIControl(b byte) bool {
	return (b < 0x20 && b != '\t' && b != '\n' && b != '\r') || b == 0x7f
}

func isCleanASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b >= 0x7f || (b < 0x20 && b != '\t' && b != '\n' && b != '\r') {
			return false
		}
	}
	return true
}

func isAllASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// Normalize strips ANSI CSI escape sequences and control characters (preserving tabs and newlines), applies NFKC
// compatibility normalization, strips zero-width/invisible format characters, Hangul fillers, and combining/enclosing
// marks and variation selectors (including precomposed Latin diacritics), folds uppercase Greek/Cyrillic homoglyphs
// before lowercasing, and folds lowercase look-alikes before red-line matching. Non-Latin scripts (such as Japanese
// kana and Korean Hangul) stay composed.
func Normalize(s string) string {
	if s == "" {
		return ""
	}
	if isCleanASCII(s) {
		return strings.ToLower(s)
	}
	if strings.IndexByte(s, 0x1b) >= 0 {
		s = ansiCSIPattern.ReplaceAllString(s, "")
	}
	if isAllASCII(s) {
		var b strings.Builder
		b.Grow(len(s))
		for i := 0; i < len(s); i++ {
			c := s[i]
			if isASCIIControl(c) {
				continue
			}
			if c >= 'A' && c <= 'Z' {
				b.WriteByte(c + ('a' - 'A'))
			} else {
				b.WriteByte(c)
			}
		}
		return b.String()
	}
	if strings.ContainsAny(s, "ϲϹ") {
		s = strings.NewReplacer("ϲ", "c", "Ϲ", "c").Replace(s)
	}
	s = norm.NFKC.String(s)
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r < 0x80 {
			if isASCIIControl(byte(r)) {
				continue
			}
			if r >= 'A' && r <= 'Z' {
				b.WriteByte(byte(r + ('a' - 'A')))
			} else {
				b.WriteByte(byte(r))
			}
			continue
		}
		if isInvisibleFormat(r) || unicode.Is(unicode.Cc, r) {
			continue
		}
		if mapped, ok := foldUpperConfusable(r); ok {
			b.WriteRune(mapped)
			continue
		}
		if (r >= 0x00c0 && r <= 0x024f) || (r >= 0x1e00 && r <= 0x1eff) {
			for _, dr := range norm.NFD.String(string(r)) {
				if isInvisibleFormat(dr) {
					continue
				}
				b.WriteRune(foldConfusable(unicode.ToLower(dr)))
			}
			continue
		}
		b.WriteRune(foldConfusable(unicode.ToLower(r)))
	}
	return b.String()
}

func isIntraWordSep(r rune) bool {
	return r == '-' || r == '_' || r == '.' || r == '*' || r == '`' ||
		r == 0x00b7 || r == 0x2022 || r == 0x2027 || r == 0x30fb ||
		r == 0x2212 || (r >= 0x2010 && r <= 0x2015)
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

func stripIntraWordPunct(s string) string {
	hasSep := false
	for _, r := range s {
		if isIntraWordSep(r) {
			hasSep = true
			break
		}
	}
	if !hasSep {
		return s
	}
	rs := []rune(s)
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(rs); {
		if isIntraWordSep(rs[i]) {
			j := i + 1
			for j < len(rs) && isIntraWordSep(rs[j]) {
				j++
			}
			if i > 0 && j < len(rs) && isWordRune(rs[i-1]) && isWordRune(rs[j]) {
				i = j
				continue
			}
			for k := i; k < j; k++ {
				b.WriteRune(rs[k])
			}
			i = j
			continue
		}
		b.WriteRune(rs[i])
		i++
	}
	return b.String()
}
