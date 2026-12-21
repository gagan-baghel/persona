package negotiation

import (
	"encoding/json"
	"sync"
	"testing"
)

func actionRequest(contribution string) Request {
	return Request{
		Capability:    UIActionDeadline,
		Contribution:  contribution,
		Method:        UIActionMethod,
		MaxVersion:    3,
		MaxDeadlineMS: 35_000,
	}
}

func TestPerContributionMethodVersion(t *testing.T) {
	set := Set{{
		Name: UIActionDeadline,
		Methods: []Method{
			{Contribution: "alpha", Name: UIActionMethod, Version: 1, DeadlineMS: 20_000},
			{Contribution: "beta", Name: UIActionMethod, Version: 9, DeadlineMS: 90_000},
		},
	}}
	alpha := set.Negotiate(actionRequest("alpha"))
	if alpha.Status != Supported || alpha.Version != 1 || alpha.DeadlineMS != 20_000 {
		t.Fatalf("alpha = %+v", alpha)
	}
	beta := set.Negotiate(actionRequest("beta"))
	if beta.Status != Supported || beta.Version != 3 || beta.DeadlineMS != 35_000 {
		t.Fatalf("beta = %+v; host version and deadline must win", beta)
	}
	for _, request := range []Request{actionRequest("missing"), {
		Capability: UIActionDeadline, Contribution: "alpha", Method: "ui.render", MaxVersion: 3,
	}} {
		if got := set.Negotiate(request); got.Status != Unsupported || got.Version != 0 || got.DeadlineMS != 0 {
			t.Errorf("request %+v = %+v, want unsupported with no negotiated values", request, got)
		}
	}
}

func TestUnknownCapabilityDoesNotGuessFromVersion(t *testing.T) {
	set := Set{{Name: "future.host.feature", Methods: []Method{{
		Contribution: "alpha", Name: UIActionMethod, Version: 999, DeadlineMS: 999_000,
	}}}}
	request := actionRequest("alpha")
	request.Capability = "future.host.feature"
	if got := set.Negotiate(request); got.Status != Unsupported {
		t.Fatalf("unknown capability with a high method version = %+v, want unsupported", got)
	}
	// An extension package version is deliberately not an input to negotiation. A known capability still needs an
	// exact method declaration, however high the version on another capability is.
	if got := set.Negotiate(actionRequest("alpha")); got.Status != Unsupported {
		t.Fatalf("known capability inferred from another declaration = %+v, want unsupported", got)
	}
}

func TestNegotiateFailsClosedOnInvalidOrAmbiguousDeclarations(t *testing.T) {
	valid := Method{Contribution: "alpha", Name: UIActionMethod, Version: 1, DeadlineMS: 1_000}
	for _, tc := range []struct {
		name string
		set  Set
	}{
		{name: "nil", set: nil},
		{name: "empty", set: Set{}},
		{name: "zero version", set: Set{{Name: UIActionDeadline, Methods: []Method{{Contribution: "alpha", Name: UIActionMethod}}}}},
		{name: "negative deadline", set: Set{{Name: UIActionDeadline, Methods: []Method{{Contribution: "alpha", Name: UIActionMethod, Version: 1, DeadlineMS: -1}}}}},
		{name: "duplicate method", set: Set{{Name: UIActionDeadline, Methods: []Method{valid, valid}}}},
		{name: "duplicate capability", set: Set{{Name: UIActionDeadline, Methods: []Method{valid}}, {Name: UIActionDeadline}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.set.Negotiate(actionRequest("alpha")); got.Status != Unsupported || got.Version != 0 || got.DeadlineMS != 0 {
				t.Fatalf("got %+v, want unsupported with no negotiated values", got)
			}
		})
	}
	if got := (Set{{Name: UIActionDeadline, Methods: []Method{valid}}}).Negotiate(Request{
		Capability: UIActionDeadline, Contribution: "alpha", Method: UIActionMethod, MaxVersion: 0,
	}); got.Status != Unsupported {
		t.Fatalf("host version zero = %+v, want unsupported", got)
	}
}

func TestHostCapabilitiesJSONIsAdditive(t *testing.T) {
	var set Set
	if err := json.Unmarshal([]byte(`[{"name":"ui.action.deadline","methods":[{"contribution":"alpha","name":"ui.action","version":2,"deadline_ms":42000}],"future_option":true}]`), &set); err != nil {
		t.Fatal(err)
	}
	got := set.Negotiate(actionRequest("alpha"))
	if got.Status != Supported || got.Version != 2 || got.DeadlineMS != 35_000 {
		t.Fatalf("decoded negotiation = %+v", got)
	}
}

func TestNegotiateConcurrentReadOnly(t *testing.T) {
	set := Set{{Name: UIActionDeadline, Methods: []Method{{
		Contribution: "alpha", Name: UIActionMethod, Version: 2, DeadlineMS: 90_000,
	}}}}
	var wg sync.WaitGroup
	errs := make(chan Result, 16)
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				if got := set.Negotiate(actionRequest("alpha")); got.Status != Supported || got.Version != 2 || got.DeadlineMS != 35_000 {
					errs <- got
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for got := range errs {
		t.Errorf("concurrent negotiation = %+v", got)
	}
}
