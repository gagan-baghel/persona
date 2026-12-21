package voicelint

import (
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestEntitySelfTest(t *testing.T) {
	if got := SelfTestCount(); got < 45 {
		t.Fatalf("SelfTestCount() = %d, want >= 45", got)
	}
	if err := SelfTest(); err != nil {
		t.Fatal(err)
	}
}

func TestScanEntityIDsAnonymousAndDeterministic(t *testing.T) {
	// i18n-ignore: Chinese entity presentation test input
	input := "见 https://ops.example.com/deploy/15528421，单号 15528421、任务 305132802、!258、build 1.0.0.369、587726088708、ch_9f8e7d6c5b"
	first := ScanEntityIDs(input, WithHandlePrefixes([]string{"ch_"}))
	if len(first) != 6 {
		t.Fatalf("got %d observation codes, want 6: %+v", len(first), first)
	}
	for i := 1; i < len(first); i++ {
		if string(first[i-1].Code) >= string(first[i].Code) {
			t.Fatalf("observations not strictly code-sorted: %+v", first)
		}
	}
	// Repeat calls must produce identical deterministic output.
	for range 5 {
		got := ScanEntityIDs(input, WithHandlePrefixes([]string{"ch_"}))
		if !slices.Equal(got, first) {
			t.Fatalf("non-deterministic output: got %+v, want %+v", got, first)
		}
	}
}

func TestScanEntityIDsCRLFAndCodeBlocks(t *testing.T) {
	// i18n-ignore: Chinese test input with CRLF fenced code block
	text := "请看下日志：\r\n```sql\r\nSELECT * FROM jobs WHERE id = 305132802;\r\n```\r\n任务 305132802 还没恢复\r\n"
	got := ScanEntityIDs(text)
	want := []proto.VoiceLintObservation{
		{Code: proto.VoiceLintObservationCodeBARELABELEDENTITYID, Count: 1},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("CRLF scan = %+v, want %+v", got, want)
	}
}

func TestScanEntityIDsRedundantUUIDAndHexInURL(t *testing.T) {
	text := "See https://ops.example.com/items/550e8400-e29b-41d4-a716-446655440000 and https://ops.example.com/builds/a1b2c3d4e5f6: item 550e8400-e29b-41d4-a716-446655440000 and `a1b2c3d4e5f6`"
	got := ScanEntityIDs(text)
	want := []proto.VoiceLintObservation{
		{Code: proto.VoiceLintObservationCodeREDUNDANTURLID, Count: 2},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestScanEntityIDsEmptyAndWhitespace(t *testing.T) {
	for _, s := range []string{"", "   ", "\n\t\r\n"} {
		if got := ScanEntityIDs(s); got != nil {
			t.Fatalf("ScanEntityIDs(%q) = %+v, want nil", s, got)
		}
	}
}

func TestLintMessageDoesNotEmitEntityObservations(t *testing.T) {
	// LintMessage existing behavior must remain 100% unchanged and decoupled from entity observations.
	// i18n-ignore: Chinese test fixture
	rep := LintMessage("任务 305132802 已完成")
	if len(rep.Observations) != 0 {
		t.Fatalf("LintMessage unexpectedly emitted Observations: %+v", rep.Observations)
	}
	if len(rep.HardBlocks) != 0 {
		t.Fatalf("LintMessage unexpectedly emitted HardBlocks: %+v", rep.HardBlocks)
	}
}

func TestMaskAtTagsLinearTimeOnRepeatedUnclosed(t *testing.T) {
	// 5000 repeated unclosed <at > tags must complete in linear time (O(N), not O(N^2))
	// and still detect trailing bare entity IDs accurately.
	var sb strings.Builder
	for range 5000 {
		sb.WriteString("<at user_id=\"1\">hello ")
	}
	// i18n-ignore: Chinese trailing test fixture
	sb.WriteString("任务 305132802")
	got := ScanEntityIDs(sb.String())
	want := []proto.VoiceLintObservation{
		{Code: proto.VoiceLintObservationCodeBARELABELEDENTITYID, Count: 1},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
