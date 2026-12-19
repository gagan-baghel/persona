package health

import (
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

type strengthCatalogExercise struct {
	key, equipment              string
	aliases, primary, secondary []string
}

// Aliases describe the movement, including its direction. Shared aliases are
// intentional: a short name can describe different movements or machines.
var strengthCatalog = []strengthCatalogExercise{
	{"machine_incline_chest_press", "machine",
		[]string{"machine incline chest press", "incline machine chest press", "incline press", "固定器械上斜推胸", "器械上斜推胸", "上斜推胸"}, // i18n-ignore
		[]string{"chest"}, []string{"shoulders", "triceps"}},
	{"dumbbell_incline_bench_press", "dumbbell",
		[]string{"incline dumbbell bench press", "incline dumbbell press", "dumbbell incline bench press", "incline press", "上斜哑铃卧推", "哑铃上斜卧推", "上斜推胸"}, // i18n-ignore
		[]string{"chest"}, []string{"shoulders", "triceps"}},
	{"barbell_incline_bench_press", "barbell",
		[]string{"incline barbell bench press", "barbell incline bench press", "incline press", "上斜杠铃卧推", "杠铃上斜卧推", "上斜推胸"}, // i18n-ignore
		[]string{"chest"}, []string{"shoulders", "triceps"}},
	{"barbell_bench_press", "barbell",
		[]string{
			"barbell bench press", "flat barbell bench press", "bench press",
			"flat bench press", "medium grip barbell bench press", "medium-grip barbell bench press",
			"杠铃卧推", "平板杠铃卧推", "平板卧推", "卧推", "中握距杠铃卧推", // i18n-ignore: exercise aliases
			"バーベルベンチプレス", "フラットベンチプレス", "ミディアムグリップベンチプレス", "ベンチプレス", // i18n-ignore: exercise aliases
		},
		[]string{"chest"}, []string{"shoulders", "triceps"}},
	{"dumbbell_bench_press", "dumbbell",
		[]string{
			"dumbbell bench press", "flat dumbbell bench press", "bench press", "flat bench press",
			"哑铃卧推", "平板哑铃卧推", "平板卧推", "卧推", // i18n-ignore: exercise aliases
			"ダンベルベンチプレス", "フラットダンベルプレス", "フラットベンチプレス", "ベンチプレス", // i18n-ignore: exercise aliases
		},
		[]string{"chest"}, []string{"shoulders", "triceps"}},
	{"barbell_close_grip_bench_press", "barbell",
		[]string{
			"close-grip barbell bench press", "close grip barbell bench press", "close-grip bench press", "close grip bench press",
			"窄握杠铃卧推", "窄握卧推", // i18n-ignore: exercise aliases
			"ナローグリップベンチプレス", "クローズグリップベンチプレス", // i18n-ignore: exercise aliases
		},
		[]string{"triceps"}, []string{"chest", "shoulders"}},
	{"dumbbell_neutral_grip_bench_press", "dumbbell",
		[]string{
			"neutral-grip dumbbell bench press", "neutral grip dumbbell bench press", "dumbbell bench press with neutral grip",
			"对握哑铃卧推", "中立握哑铃卧推", // i18n-ignore: exercise aliases
			"ニュートラルグリップダンベルベンチプレス", "ニュートラルグリップダンベルプレス", // i18n-ignore: exercise aliases
		},
		[]string{"chest"}, []string{"shoulders", "triceps"}},
	{"machine_seated_triceps_dip", "machine",
		[]string{"seated triceps dip machine", "machine seated triceps dip", "seated machine pressdown", "坐姿臂屈伸器械", "器械坐姿臂屈伸", "坐姿器械下压"}, // i18n-ignore
		[]string{"triceps"}, []string{"chest", "shoulders"}},
	{"machine_pullover", "machine",
		[]string{"machine pullover", "seated pullover machine", "seated machine pressdown", "坐姿器械直臂下拉", "器械上拉", "坐姿器械下压"}, // i18n-ignore
		[]string{"upper_back"}, []string{"triceps", "chest"}},
	{"cable_triceps_pushdown", "cable",
		[]string{"cable triceps pushdown", "rope pushdown", "绳索下压", "绳索肱三头肌下压"}, // i18n-ignore
		[]string{"triceps"}, nil},
	{"cable_lat_pulldown", "cable",
		[]string{
			"lat pulldown", "cable lat pulldown", "lat pulldown machine",
			"wide grip lat pulldown", "wide-grip lat pulldown", "wide overhand lat pulldown",
			"高位下拉", "绳索高位下拉", "高位下拉机", "宽握高位下拉", "宽握正手下拉", // i18n-ignore: exercise aliases
			"ラットプルダウン", "ワイドグリップラットプルダウン", // i18n-ignore: exercise aliases
		},
		[]string{"upper_back"}, []string{"biceps", "forearms"}},
	{"cable_close_grip_lat_pulldown", "cable",
		[]string{
			"close-grip overhand lat pulldown", "close grip overhand lat pulldown", "close-grip front lat pulldown",
			"close-grip lat pulldown", "close grip lat pulldown",
			"窄握正手高位下拉", "窄握高位下拉", // i18n-ignore: exercise aliases
			"ナローグリップラットプルダウン", "ナローオーバーグリップラットプルダウン", // i18n-ignore: exercise aliases
		},
		[]string{"upper_back"}, []string{"biceps", "shoulders"}},
	{"cable_underhand_lat_pulldown", "cable",
		[]string{
			"underhand lat pulldown", "reverse grip lat pulldown", "reverse-grip lat pulldown", "underhand cable pulldown",
			"反手高位下拉", "反握高位下拉", // i18n-ignore: exercise aliases
			"リバースグリップラットプルダウン", "アンダーグリップラットプルダウン", // i18n-ignore: exercise aliases
		},
		[]string{"upper_back"}, []string{"biceps", "shoulders"}},
	{"cable_v_bar_lat_pulldown", "cable",
		[]string{
			"v-bar lat pulldown", "v-bar pulldown", "v bar lat pulldown",
			"close neutral-grip lat pulldown", "close-grip lat pulldown", "close grip lat pulldown",
			"v把高位下拉", "窄握对握高位下拉", "窄握高位下拉", "v 把高位下拉", // i18n-ignore: exercise aliases
			"vバーラットプルダウン", "ナローグリップラットプルダウン", "vバープルダウン", // i18n-ignore: exercise aliases
		},
		[]string{"upper_back"}, []string{"biceps", "shoulders"}},
	{"cable_seated_row", "cable",
		[]string{"cable seated row", "seated cable row", "坐姿绳索划船", "绳索坐姿划船"}, // i18n-ignore
		[]string{"upper_back"}, []string{"biceps", "shoulders"}},
	{"machine_leg_press", "machine",
		[]string{
			"leg press", "machine leg press", "seated leg press", "45-degree leg press", "sled leg press",
			"腿举", "器械腿举", "腿部推蹬", "坐姿腿举", "倒蹬机", "45度腿举", "斜轨腿举", // i18n-ignore: exercise aliases
			"レッグプレス", "シーテッドレッグプレス", "45度レッグプレス", "マシン・レッグプレス", // i18n-ignore: exercise aliases
		},
		[]string{"quads", "glutes"}, []string{"adductors", "hamstrings"}},
	{"machine_horizontal_leg_press", "machine",
		[]string{
			"horizontal leg press", "seated horizontal leg press", "seated leg press", "leg press", "machine leg press",
			"水平腿举", "水平坐姿腿举", "坐姿水平腿举", "坐姿腿举", "腿举", "器械腿举", "腿部推蹬", // i18n-ignore: exercise aliases
			"水平レッグプレス", "ホリゾンタルレッグプレス", "シーテッドレッグプレス", "レッグプレス", "マシン・レッグプレス", // i18n-ignore: exercise aliases
		},
		[]string{"quads"}, []string{"glutes", "hamstrings"}},
	{"machine_seated_leg_curl", "machine",
		[]string{
			"seated leg curl", "seated leg curl machine", "seated hamstring curl",
			"坐姿腿弯举", "坐姿屈腿", "坐姿腿弯举机", // i18n-ignore: exercise aliases
			"シーテッドレッグカール", "シーテッドレッグカールマシン", "座位レッグカール", // i18n-ignore: exercise aliases
		},
		[]string{"hamstrings"}, nil},
	{"machine_hip_adduction", "machine",
		[]string{
			"hip adduction", "hip adduction machine", "seated hip adduction", "seated adductor machine", "thigh adductor",
			"髋内收", "坐姿髋内收", "坐姿夹腿机", "夹腿机", "髋内收机", "大腿内收机", // i18n-ignore: exercise aliases
			"ヒップアダクション", "ヒップアダクションマシン", "アダクターマシン", // i18n-ignore: exercise aliases
		},
		[]string{"adductors"}, []string{"glutes", "hamstrings"}},
	{"cable_single_arm_lateral_raise", "cable",
		[]string{
			"single-arm cable lateral raise", "single arm cable lateral raise", "one-arm cable lateral raise",
			"one arm cable lateral raise", "standing low-pulley deltoid raise", "lateral raise",
			"绳索单臂侧平举", "单臂绳索侧平举", "单手滑轮侧平举", "侧平举", // i18n-ignore: exercise aliases
			"片手ケーブルサイドレイズ", "ワンハンドケーブルサイドレイズ", "サイドレイズ", // i18n-ignore: exercise aliases
		},
		[]string{"shoulders"}, []string{"forearms"}},
	{"dumbbell_lateral_raise", "dumbbell",
		[]string{
			"dumbbell lateral raise", "standing dumbbell lateral raise", "dumbbell side raise", "lateral raise",
			"哑铃侧平举", "站姿哑铃侧平举", "侧平举", // i18n-ignore: exercise aliases
			"ダンベルサイドレイズ", "スタンディングダンベルサイドレイズ", "サイドレイズ", // i18n-ignore: exercise aliases
		},
		[]string{"shoulders"}, nil},
	{"machine_chest_fly", "machine",
		[]string{
			"pec deck", "pec-deck fly", "machine chest fly", "butterfly machine",
			"蝴蝶机夹胸", "蝴蝶机飞鸟", "蝴蝶机", "器械夹胸", "坐姿夹胸", // i18n-ignore: exercise aliases
			"ペックデック", "ペックデックフライ", "マシンチェストフライ", "バタフライマシン", // i18n-ignore: exercise aliases
		},
		[]string{"chest"}, nil},
	{"barbell_back_squat", "barbell",
		[]string{"barbell back squat", "back squat", "杠铃深蹲", "杠铃后蹲"}, // i18n-ignore
		[]string{"quads", "glutes"}, []string{"adductors", "lower_back"}},
}

func strengthCatalogByKey(key string) (strengthCatalogExercise, bool) {
	for _, entry := range strengthCatalog {
		if entry.key == key {
			return entry, true
		}
	}
	return strengthCatalogExercise{}, false
}

func strengthCatalogCandidates(e assistantwire.StrengthExercise) []strengthCatalogExercise {
	names := make([]string, 0, len(e.Aliases)+1)
	names = append(names, strengthMatch(e.Name))
	for _, alias := range e.Aliases {
		names = append(names, strengthMatch(alias))
	}
	var candidates []strengthCatalogExercise
	for _, entry := range strengthCatalog {
		if e.Equipment != "" && e.Equipment != entry.equipment {
			continue
		}
		if slices.ContainsFunc(names, func(name string) bool { return slices.Contains(entry.aliases, name) }) {
			candidates = append(candidates, entry)
		}
	}
	return candidates
}

func strengthMuscleGroups(e assistantwire.StrengthExercise) (primary, secondary []string) {
	if entry, ok := strengthCatalogByKey(e.CatalogKey); ok {
		primary, secondary = entry.primary, slices.Clone(entry.secondary)
	} else {
		primary, secondary = strengthMuscleKeys(e.Primary), strengthMuscleKeys(e.Secondary)
	}
	secondary = slices.DeleteFunc(secondary, func(key string) bool {
		return slices.Contains(primary, key)
	})
	return primary, secondary
}

func strengthMuscleKeys(names []string) []string {
	var keys []string
	for _, name := range names {
		key := strings.TrimSpace(name)
		switch strengthMatch(name) {
		case "chest", "pecs", "pectorals", "胸", "胸部", "胸肌": // i18n-ignore
			key = "chest"
		case "abs", "abdominals", "obliques", "腹部", "腹肌", "腹斜肌": // i18n-ignore
			key = "abs"
		case "shoulders", "deltoids", "肩", "肩部", "三角肌": // i18n-ignore
			key = "shoulders"
		case "upper back", "lats", "latissimus dorsi", "back", "背", "背部", "上背", "背阔肌": // i18n-ignore
			key = "upper_back"
		case "lower back", "erectors", "下背", "下背部", "竖脊肌": // i18n-ignore
			key = "lower_back"
		case "traps", "trapezius", "斜方肌": // i18n-ignore
			key = "traps"
		case "biceps", "二头", "肱二头肌": // i18n-ignore
			key = "biceps"
		case "triceps", "三头", "肱三头肌": // i18n-ignore
			key = "triceps"
		case "forearm", "forearms", "前臂": // i18n-ignore
			key = "forearms"
		case "glutes", "gluteal", "臀", "臀部", "臀肌": // i18n-ignore
			key = "glutes"
		case "quads", "quadriceps", "股四头肌": // i18n-ignore
			key = "quads"
		case "hamstrings", "hamstring", "腘绳肌", "股后肌群": // i18n-ignore
			key = "hamstrings"
		case "calves", "小腿", "小腿肌群": // i18n-ignore
			key = "calves"
		case "adductors", "内收肌", "大腿内侧": // i18n-ignore
			key = "adductors"
		}
		if key != "" && !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	return keys
}

func strengthMuscleName(l i18n.Lang, key string) string {
	switch key {
	case "chest", "abs", "shoulders", "upper_back", "lower_back", "traps", "biceps", "triceps",
		"forearms", "glutes", "quads", "hamstrings", "calves", "adductors":
		return strengthText(l, "muscle_"+key)
	default:
		return key
	}
}

func strengthMuscleList(l i18n.Lang, keys []string) string {
	names := make([]string, len(keys))
	for i, key := range keys {
		names[i] = strengthMuscleName(l, key)
	}
	return strings.Join(names, " · ")
}
