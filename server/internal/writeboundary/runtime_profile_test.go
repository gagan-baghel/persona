package writeboundary

import (
	"reflect"
	"testing"
)

func TestRuntimeProfileApply(t *testing.T) {
	t.Run("verified off sends false and generation when supported", func(t *testing.T) {
		params := map[string]any{}
		ApplyRuntimeProfile(params, NewRuntimeProfile(false, true, 42, nil), true)
		if params["assistant_write_boundary"] != false {
			t.Fatalf("boundary = %v, want false", params["assistant_write_boundary"])
		}
		if params["assistant_write_generation"] != int64(42) {
			t.Fatalf("generation = %v, want 42", params["assistant_write_generation"])
		}
	})

	t.Run("unverified policy drops generation", func(t *testing.T) {
		params := map[string]any{}
		ApplyRuntimeProfile(params, NewRuntimeProfile(false, false, 42, nil), true)
		if _, ok := params["assistant_write_generation"]; ok {
			t.Fatalf("seed/unverified profile leaked a generation: %v", params)
		}
	})

	t.Run("zero generation never sends authority", func(t *testing.T) {
		params := map[string]any{}
		ApplyRuntimeProfile(params, NewRuntimeProfile(true, true, 0, nil), true)
		if _, ok := params["assistant_write_generation"]; ok {
			t.Fatalf("zero generation sent: %v", params)
		}
	})

	t.Run("runtime without profiles cap omits generation but keeps sandbox", func(t *testing.T) {
		roots := []string{"/tmp/root"}
		params := map[string]any{}
		ApplyRuntimeProfile(params, NewRuntimeProfile(true, true, 7, roots), false)
		if params["assistant_write_boundary"] != true {
			t.Fatalf("boundary = %v, want true", params["assistant_write_boundary"])
		}
		if _, ok := params["assistant_write_generation"]; ok {
			t.Fatal("generation sent without the profiles capability")
		}
		if got := params["assistant_sandbox"]; !reflect.DeepEqual(got, roots) {
			t.Fatalf("sandbox = %#v, want %#v", got, roots)
		}
	})

	t.Run("active profile carries sandbox", func(t *testing.T) {
		roots := []string{"/a", "/b"}
		params := map[string]any{}
		ApplyRuntimeProfile(params, NewRuntimeProfile(true, true, 9, roots), true)
		if got := params["assistant_sandbox"]; !reflect.DeepEqual(got, roots) {
			t.Fatalf("sandbox = %#v, want %#v", got, roots)
		}
	})
}
