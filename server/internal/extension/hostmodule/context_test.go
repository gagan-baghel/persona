package hostmodule_test

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/extension/hostmodule"
)

func validContext() hostmodule.Context {
	return hostmodule.Context{
		Extension:  "fixture",
		Invocation: "call-1",
		Method:     "storage.get",
		Generation: 1,
		Permission: "storage.read",
	}
}

func TestNewContext(t *testing.T) {
	want := validContext()
	got, err := hostmodule.NewContext(want.Extension, want.Invocation, want.Method, want.Generation, want.Permission)
	if err != nil || got != want {
		t.Fatalf("NewContext() = (%+v, %v), want (%+v, nil)", got, err, want)
	}
}

func TestContextValidationBounds(t *testing.T) {
	tests := map[string]func(*hostmodule.Context){
		"extension empty": func(c *hostmodule.Context) { c.Extension = "" },
		"extension shape": func(c *hostmodule.Context) { c.Extension = "-fixture" },
		"extension too long": func(c *hostmodule.Context) {
			c.Extension = hostmodule.ModuleExtensionID(strings.Repeat("a", hostmodule.ExtensionIDMost+1))
		},
		"invocation empty":      func(c *hostmodule.Context) { c.Invocation = "" },
		"invocation whitespace": func(c *hostmodule.Context) { c.Invocation = "call 1" },
		"invocation too long": func(c *hostmodule.Context) {
			c.Invocation = hostmodule.InvocationID(strings.Repeat("c", hostmodule.InvocationIDMost+1))
		},
		"method empty":   func(c *hostmodule.Context) { c.Method = "" },
		"method newline": func(c *hostmodule.Context) { c.Method = "storage\nget" },
		"method too long": func(c *hostmodule.Context) {
			c.Method = hostmodule.Method(strings.Repeat("m", hostmodule.MethodMost+1))
		},
		"generation zero":  func(c *hostmodule.Context) { c.Generation = 0 },
		"permission empty": func(c *hostmodule.Context) { c.Permission = "" },
		"permission shape": func(c *hostmodule.Context) { c.Permission = "storage read" },
		"permission too long": func(c *hostmodule.Context) {
			c.Permission = hostmodule.Permission(strings.Repeat("p", hostmodule.PermissionMost+1))
		},
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			ctx := validContext()
			change(&ctx)
			if err := ctx.Validate(); err == nil {
				t.Fatal("Validate() = nil, want an error")
			}
		})
	}
}

func TestContextAcceptsBoundedNames(t *testing.T) {
	ctx := validContext()
	ctx.Extension = "fixture_2"
	ctx.Invocation = "Call:2026-12-15.1"
	ctx.Method = "host/storage.read:v2"
	ctx.Permission = "device.relay:fixture_channel"
	if err := ctx.Validate(); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
}

func TestDecisionClosedSet(t *testing.T) {
	for _, decision := range []hostmodule.Decision{
		hostmodule.DecisionAllowed,
		hostmodule.DecisionDisabled,
		hostmodule.DecisionStaleGeneration,
		hostmodule.DecisionPermissionDenied,
	} {
		if !decision.Valid() {
			t.Errorf("%q.Valid() = false, want true", decision)
		}
	}
	if hostmodule.Decision("unknown").Valid() {
		t.Fatal("unknown decision is valid")
	}
}
