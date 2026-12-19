package recordingwire

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/kbwire"
)

func TestTranscriptOfRecordDeduplicatesLaggedZeroLengthCaptions(t *testing.T) {
	hub := []kbwire.RecordingSegment{
		{Start: 1.76, End: 3.00, Text: "Hello everyone, let us begin."},
		{Start: 4.06, End: 6.94, Text: "Please walk through the launch schedule today."},
		{Start: 17.90, End: 20.26, Text: "Can you check next Monday's calendar for me?"},
		{Start: 173.42, End: 175.54, Text: "Okay, let us check the shared document next."},
	}
	device := []kbwire.RecordingSegment{
		// Lagged by ~37-42 s, zero-length (start == end), combining / paraphrasing the first hub lines.
		{Start: 44.0, End: 44.0, Text: "Hello everyone, let us begin. Please walk through the launch schedule today."},
		// Lagged zero-length duplicate of the calendar question (~39 s later).
		{Start: 59.0, End: 59.0, Text: "Can you check next Monday's calendar for me?"},
		// Genuinely un-transcribed utterance during a hub gap: must be preserved.
		{Start: 161.0, End: 161.0, Text: "Wait, can you summarize the slide on screen right now?"},
		// Lagged zero-length duplicate of the 173.42 s hub line (~30 s later).
		{Start: 203.0, End: 203.0, Text: "Okay, let us check the shared document next."},
		// Repeat of an earlier sentence well past the 60 s lag window: must be preserved.
		{Start: 120.0, End: 120.0, Text: "Hello everyone, let us begin."},
	}

	got := TranscriptOfRecord(true, device, hub)
	var texts []string
	var sources []string
	for _, sg := range got {
		texts = append(texts, sg.Text)
		sources = append(sources, sg.Source)
	}
	wantTexts := []string{
		"Hello everyone, let us begin.",
		"Please walk through the launch schedule today.",
		"Can you check next Monday's calendar for me?",
		"Hello everyone, let us begin.",
		"Wait, can you summarize the slide on screen right now?",
		"Okay, let us check the shared document next.",
	}
	wantSources := []string{
		SourceHub,
		SourceHub,
		SourceHub,
		SourceDevice,
		SourceDevice,
		SourceHub,
	}
	if !slices.Equal(texts, wantTexts) {
		t.Fatalf("texts = %#v\nwant  = %#v", texts, wantTexts)
	}
	if !slices.Equal(sources, wantSources) {
		t.Fatalf("sources = %#v\nwant    = %#v", sources, wantSources)
	}
}

func TestTranscriptOfRecordDeduplicatesCJKAndShortZeroLengthCaptions(t *testing.T) {
	hub := []kbwire.RecordingSegment{
		{Start: 2.0, End: 6.5, Text: "今天我们先过一下发布清单，确认下周的安排。"},
		{Start: 10.0, End: 11.0, Text: "好的"},
	}
	device := []kbwire.RecordingSegment{
		// CJK caption lagged by 38 s with slight punctuation difference.
		{Start: 44.0, End: 44.0, Text: "今天我们先过一下发布清单确认下周的安排"},
		// Exact short zero-length duplicate within 45 s.
		{Start: 40.0, End: 40.0, Text: "好的。"},
		// Different short utterance during a gap must stay.
		{Start: 50.0, End: 50.0, Text: "收到"},
		// Short timed segment (not zero-length) in an uncovered gap must stay.
		{Start: 25.0, End: 26.0, Text: "好的"},
	}

	got := TranscriptOfRecord(true, device, hub)
	var devTexts []string
	for _, sg := range got {
		if sg.Source == SourceDevice {
			devTexts = append(devTexts, sg.Text)
		}
	}
	wantDev := []string{"好的", "收到"}
	if !slices.Equal(devTexts, wantDev) {
		t.Fatalf("preserved device segments = %#v, want %#v", devTexts, wantDev)
	}
}

func TestTranscriptOfRecordDeviceModeUnchanged(t *testing.T) {
	device := []kbwire.RecordingSegment{
		{Start: 44.0, End: 44.0, Text: "Hello everyone, let us begin."},
	}
	hub := []kbwire.RecordingSegment{
		{Start: 2.0, End: 3.0, Text: "Hello everyone, let us begin."},
	}
	got := TranscriptOfRecord(false, device, hub)
	if len(got) != 1 || got[0].Text != device[0].Text {
		t.Fatalf("device mode returned %+v, want unchanged device slice", got)
	}
}

func TestTranscriptOfRecordPreservesNewLinesAfterDenseSpeech(t *testing.T) {
	t.Run("English", func(t *testing.T) {
		hub := []kbwire.RecordingSegment{
			{Start: 0, End: 6, Text: "So the main thing this week is getting the billing migration finished before the freeze."},
			{Start: 6, End: 12, Text: "Right, and I think the dashboard still shows the old numbers for some of the customers."},
			{Start: 12, End: 18, Text: "We should probably ask the data team whether the nightly job picked up the new schema."},
			{Start: 18, End: 24, Text: "I talked to them yesterday and they said it would be ready by Thursday at the latest."},
			{Start: 24, End: 30, Text: "Okay, then let's keep the rollout plan as it is and revisit it on Monday."},
			{Start: 30, End: 36, Text: "One more thing, the support team wants a short note about what changes for them."},
			{Start: 36, End: 42, Text: "I can write that up today and share it in the channel after this meeting."},
		}
		cases := []kbwire.RecordingSegment{
			{Start: 50, End: 50, Text: "Who owns the security review for the payment provider?"},
			{Start: 50, End: 53, Text: "Who owns the security review for the payment provider?"},
			{Start: 50, End: 50, Text: "Let's postpone the launch party until March."},
		}
		for _, dev := range cases {
			got := TranscriptOfRecord(true, []kbwire.RecordingSegment{dev}, hub)
			kept := false
			for _, sg := range got {
				if sg.Source == SourceDevice && sg.Text == dev.Text {
					kept = true
				}
			}
			if !kept {
				t.Errorf("new English device line [%v,%v] %q dropped as duplicate", dev.Start, dev.End, dev.Text)
			}
		}
	})

	t.Run("CJK", func(t *testing.T) {
		hub := []kbwire.RecordingSegment{
			{Start: 0, End: 6, Text: "我们这周主要是把计费迁移做完，然后下周就要封版了。"},
			{Start: 6, End: 12, Text: "对，我看后台的数据有一部分客户还是旧的，这个可能要再确认一下。"},
			{Start: 12, End: 18, Text: "那我们是不是可以先问一下数据组，看看他们那边的任务有没有跑完。"},
			{Start: 18, End: 24, Text: "我昨天问过了，他们说最晚周四就可以，没有问题的话我们就按原计划。"},
			{Start: 24, End: 30, Text: "好的，那这个就先这样，我们下周一再看一下上线的情况。"},
		}
		cases := []kbwire.RecordingSegment{
			{Start: 40, End: 40, Text: "那我们这个是不是可以先上线一下再看"},
			{Start: 40, End: 43, Text: "那我们这个是不是可以先上线一下再看"},
			{Start: 40, End: 40, Text: "安全评审是谁负责的"},
		}
		for _, dev := range cases {
			got := TranscriptOfRecord(true, []kbwire.RecordingSegment{dev}, hub)
			kept := false
			for _, sg := range got {
				if sg.Source == SourceDevice && sg.Text == dev.Text {
					kept = true
				}
			}
			if !kept {
				t.Errorf("new CJK device line [%v,%v] %q dropped as duplicate", dev.Start, dev.End, dev.Text)
			}
		}
	})

	t.Run("TimedSegmentInHubGapNeverDroppedByText", func(t *testing.T) {
		hub := []kbwire.RecordingSegment{
			{Start: 2, End: 5, Text: "Please check the release checklist today."},
		}
		// Identical text spoken again in an uncovered timed phone segment must stay (half-coverage rule only).
		dev := kbwire.RecordingSegment{Start: 20, End: 23, Text: "Please check the release checklist today."}
		got := TranscriptOfRecord(true, []kbwire.RecordingSegment{dev}, hub)
		kept := false
		for _, sg := range got {
			if sg.Source == SourceDevice && sg.Start == 20 {
				kept = true
			}
		}
		if !kept {
			t.Fatalf("timed device segment in hub gap was dropped: %+v", got)
		}
	})

	t.Run("CalibratedCaptionAheadOfHubLineDeduplicatesWithinWindowBounds", func(t *testing.T) {
		hub := []kbwire.RecordingSegment{
			{Start: 70, End: 74, Text: "Bob owns the customer announcement draft."},
			{Start: 100, End: 101, Text: "好的"},
		}
		device := []kbwire.RecordingSegment{
			// Exact long caption 61 s before its hub line is outside +60 s: must stay.
			{Start: 9, End: 9, Text: "Bob owns the customer announcement draft."},
			// Exact long caption 59 s before its hub line is inside +60 s: must deduplicate.
			{Start: 11, End: 11, Text: "Bob owns the customer announcement draft."},
			// Calibrated caption 25 s before its hub line (below-median lag): must deduplicate.
			{Start: 45, End: 45, Text: "Bob owns the customer announcement draft."},
			// Near-identical (1-word diff, >= 80%) caption 10 s before its hub line (within +15 s): must deduplicate.
			{Start: 60, End: 60, Text: "Bob owns the partner announcement draft."},
			// Short caption 46 s before its hub line is outside +45 s: must stay.
			{Start: 54, End: 54, Text: "好的。"},
			// Short caption 30 s before its hub line is inside +45 s: must deduplicate.
			{Start: 70, End: 70, Text: "好的。"},
			// Short caption 46 s after its hub line (hub end = 101) is outside -45 s: must stay.
			{Start: 147.1, End: 147.1, Text: "好的。"},
			// Long caption > 60 s after its hub line (hub end = 74) is outside -60 s: must stay.
			{Start: 140, End: 140, Text: "Bob owns the customer announcement draft."},
		}
		got := TranscriptOfRecord(true, device, hub)
		var devStarts []float64
		for _, sg := range got {
			if sg.Source == SourceDevice {
				devStarts = append(devStarts, sg.Start)
			}
		}
		want := []float64{9, 54, 140, 147.1}
		if !slices.Equal(devStarts, want) {
			t.Fatalf("preserved device starts = %v, want %v", devStarts, want)
		}
	})

	t.Run("ForwardLookaheadBeyondFifteenSecondsRequiresExactTokens", func(t *testing.T) {
		// Beyond +15 s on the forward side, only identical normalized token sequences deduplicate.
		cases := []struct {
			name     string
			dev      kbwire.RecordingSegment
			hub      kbwire.RecordingSegment
			wantKept bool
		}{
			{
				name:     "exact repeat 40 s later",
				dev:      kbwire.RecordingSegment{Start: 20, End: 20, Text: "Can everyone hear me now?"},
				hub:      kbwire.RecordingSegment{Start: 60, End: 63, Text: "Can everyone hear me now?"},
				wantKept: false,
			},
			{
				name:     "one word differs 40 s later",
				dev:      kbwire.RecordingSegment{Start: 20, End: 20, Text: "Alice will verify the production rollout tomorrow."},
				hub:      kbwire.RecordingSegment{Start: 60, End: 64, Text: "Alice will verify the staging rollout tomorrow."},
				wantKept: true,
			},
			{
				name:     "short ack 30 s later",
				dev:      kbwire.RecordingSegment{Start: 20, End: 20, Text: "好的。"},
				hub:      kbwire.RecordingSegment{Start: 50, End: 51, Text: "好的"},
				wantKept: false,
			},
			{
				name:     "exact repeat 59 s later",
				dev:      kbwire.RecordingSegment{Start: 1, End: 1, Text: "Let us take a five minute break now."},
				hub:      kbwire.RecordingSegment{Start: 60, End: 63, Text: "Let us take a five minute break now."},
				wantKept: false,
			},
			{
				name:     "exact repeat 61 s later outside window",
				dev:      kbwire.RecordingSegment{Start: 0, End: 0, Text: "Let us take a five minute break now."},
				hub:      kbwire.RecordingSegment{Start: 61, End: 64, Text: "Let us take a five minute break now."},
				wantKept: true,
			},
			{
				name:     "different line 30 s later",
				dev:      kbwire.RecordingSegment{Start: 20, End: 20, Text: "Should we ship it on Friday?"},
				hub:      kbwire.RecordingSegment{Start: 50, End: 54, Text: "Let's ship it on Friday then."},
				wantKept: true,
			},
			{
				name:     "embedded sub-phrase 30 s later",
				dev:      kbwire.RecordingSegment{Start: 20, End: 20, Text: "We should ship it now."},
				hub:      kbwire.RecordingSegment{Start: 50, End: 55, Text: "Actually I do not think we should ship it now today."},
				wantKept: true,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got := TranscriptOfRecord(true, []kbwire.RecordingSegment{tc.dev}, []kbwire.RecordingSegment{tc.hub})
				kept := false
				for _, sg := range got {
					if sg.Source == SourceDevice {
						kept = true
					}
				}
				if kept != tc.wantKept {
					t.Fatalf("device@%v %q vs hub@%v %q: kept=%v, want %v", tc.dev.Start, tc.dev.Text, tc.hub.Start, tc.hub.Text, kept, tc.wantKept)
				}
			})
		}
	})
}
