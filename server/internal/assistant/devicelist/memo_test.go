package devicelist

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRequestMemoRechecksOnlyStoredInventory(t *testing.T) {
	for _, warm := range []bool{false, true} {
		name := "cold"
		if warm {
			name = "warm"
		}
		t.Run(name, func(t *testing.T) {
			c := New[int](time.Now)
			ctx := WithCachedDevices(t.Context())
			live, _ := LiveContext(ctx)
			reads := 0
			fetch := func(context.Context) (int, error) {
				reads++
				return reads, nil
			}
			if warm {
				_, _ = c.Read(ctx, fetch)
			}
			memo := new(Memo[int])
			for _, pass := range []context.Context{ctx, live, live, ctx} {
				want := 1
				if warm && pass == live {
					want = 2
				}
				if v, err := memo.Read(pass, c, fetch); err != nil || v != want {
					t.Fatalf("memo reply = %d, %v; want inventory %d", v, err, want)
				}
			}
			want := 1
			if warm {
				want = 2
			}
			if reads != want {
				t.Fatalf("read inventory %d times; want %d", reads, want)
			}
		})
	}
}

func TestRequestMemoSharesFailedRecheck(t *testing.T) {
	c := New[string](time.Now)
	ctx := WithCachedDevices(t.Context())
	live, _ := LiveContext(ctx)
	fail := errors.New("source unavailable")
	calls := 0
	fetch := func(context.Context) (string, error) {
		calls++
		if calls == 1 {
			return "cached", nil
		}
		return "", fail
	}
	_, _ = c.Read(ctx, fetch)
	memo := new(Memo[string])
	_, _ = memo.Read(ctx, c, fetch)
	for range 2 {
		if reply, err := memo.Read(live, c, fetch); reply != "" || !errors.Is(err, fail) {
			t.Fatalf("live reply = %q, %v; want the source error", reply, err)
		}
	}
	if calls != 2 {
		t.Fatalf("read inventory %d times; want one warm-up and one failed recheck", calls)
	}
}
