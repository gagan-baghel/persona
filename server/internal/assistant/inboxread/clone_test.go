package inboxread

import (
	"reflect"
	"testing"
)

type inner struct {
	N   int
	Ptr *int
	Sl  []string
	M   map[string]int
}

type outer struct {
	In        *inner
	InMap     map[string]*inner
	InSl      []inner
	Interface any
}

func TestCloneDeep(t *testing.T) {
	n := 42
	src := outer{
		In:        &inner{N: 1, Ptr: &n, Sl: []string{"a"}, M: map[string]int{"k": 1}},
		InMap:     map[string]*inner{"x": {N: 2}},
		InSl:      []inner{{N: 3}},
		Interface: &inner{N: 4, Sl: []string{"i"}},
	}
	got := Clone(src)
	if !reflect.DeepEqual(got, src) {
		t.Fatalf("clone not equal: %+v vs %+v", got, src)
	}
	got.In.N = 99
	*got.In.Ptr = 100
	got.In.Sl[0] = "b"
	got.In.M["k"] = 9
	got.InMap["x"].N = 50
	got.InSl[0].N = 7
	got.Interface.(*inner).Sl[0] = "changed"
	if src.In.N != 1 || *src.In.Ptr != 42 || src.In.Sl[0] != "a" || src.In.M["k"] != 1 {
		t.Fatal("pointer/slice/map leaked through In")
	}
	if src.InMap["x"].N != 2 || src.InSl[0].N != 3 {
		t.Fatal("nested map/slice leaked")
	}
	if src.Interface.(*inner).Sl[0] != "i" {
		t.Fatal("interface value leaked")
	}
}

func TestCloneNilAndZero(t *testing.T) {
	if got := Clone((*inner)(nil)); got != nil {
		t.Fatalf("nil ptr = %v", got)
	}
	var m map[string]int
	if got := Clone(m); got != nil {
		t.Fatalf("nil map = %v", got)
	}
	var s []string
	if got := Clone(s); got != nil {
		t.Fatalf("nil slice = %v", got)
	}
	if got := Clone(inner{}); !reflect.DeepEqual(got, inner{}) {
		t.Fatalf("zero struct = %+v", got)
	}
}

type hiddenCard struct {
	Sum  string
	Card hiddenTone
}

type hiddenTone struct{ ID string }

type hiddenCards []hiddenCard

type withHiddenSlice struct {
	Cards hiddenCards
}

func TestCloneUnexportedElementType(t *testing.T) {
	src := withHiddenSlice{Cards: hiddenCards{{Sum: "a", Card: hiddenTone{ID: "t"}}}}
	got := Clone(src)
	got.Cards[0].Sum = "b"
	got.Cards[0].Card.ID = "x"
	if src.Cards[0].Sum != "a" || src.Cards[0].Card.ID != "t" {
		t.Fatal("slice of unexported element type leaked its backing array")
	}
}

func TestClonePreservesTypedNilPointers(t *testing.T) {
	var p *inner
	if got := Clone(p); got != nil {
		t.Fatalf("typed nil pointer = %#v, want nil", got)
	}
	var m map[string]*inner
	if got := Clone(m); got != nil {
		t.Fatalf("nil typed map = %#v, want nil", got)
	}
}
