package reworkescalation

import "testing"

func enabledCfg() Config {
	c := DefaultConfig()
	c.enabled = true
	return c
}

func TestPlanDefaultLadderTwoReworksMovesNext(t *testing.T) {
	cfg := enabledCfg()
	// Two counted rework rounds in the ledger: the second one decides round 2 -> next.
	verdicts := []string{"rework", "rework"}
	kinds := []string{"repeated_error", "low_roi_edge"}
	in := PlanInput("dev", "low_roi_edge", false, verdicts, kinds, "max", nil, 0, 2)
	p := PlanForRound(cfg, in)
	if p.Count != 2 || p.Action != ActionNext {
		t.Fatalf("plan=%+v want count2 next", p)
	}
}

func TestPlanFirstReworkRetries(t *testing.T) {
	cfg := enabledCfg()
	in := PlanInput("dev", "repeated_error", false, []string{"rework"}, []string{"repeated_error"}, "max", nil, 0, 2)
	p := PlanForRound(cfg, in)
	if p.Action != ActionRetry || p.Count != 1 {
		t.Fatalf("plan=%+v want retry/1", p)
	}
}

func TestPlanExcludedKindKeepsRetryWithoutCount(t *testing.T) {
	cfg := enabledCfg()
	in := PlanInput("dev", "external_input", false, []string{"rework"}, []string{"external_input"}, "max", nil, 0, 2)
	p := PlanForRound(cfg, in)
	if p.Action != ActionRetry || p.Count != 0 {
		t.Fatalf("excluded round plan=%+v want retry/0", p)
	}
}

func TestPlanNextAtTopRetriesTopOrOwners(t *testing.T) {
	cfg := enabledCfg()
	verdicts := []string{"rework", "rework"}
	kinds := []string{"repeated_error", "repeated_error"}
	in := PlanInput("dev", "repeated_error", false, verdicts, kinds, "max", nil, 1, 1) // only candidate
	p := PlanForRound(cfg, in)
	if p.Action != ActionRetry || !p.AtTop {
		t.Fatalf("top retry plan=%+v", p)
	}
	cfg.topAction = TopOwner
	p = PlanForRound(cfg, in)
	if p.Action != TopOwner {
		t.Fatalf("top owner plan=%+v", p)
	}
}

func TestPlanSwitchOffIsStay(t *testing.T) {
	p := PlanForRound(DefaultConfig(), PlanInput("dev", "repeated_error", false, nil, nil, "", nil, 0, 2))
	if p.Action != ActionStay {
		t.Fatalf("off config must not escalate: %+v", p)
	}
}
