package screenlink

import (
	"bytes"
	"math/rand"
	"net"
	"testing"
)

func TestGaloisFieldArithmetic(t *testing.T) {
	for a := 1; a < 256; a++ {
		if got := gfMul[a][gfInv(byte(a))]; got != 1 {
			t.Fatalf("%d × its inverse = %d", a, got)
		}
		if gfMul[a][1] != byte(a) || gfMul[a][0] != 0 || gfMul[0][a] != 0 {
			t.Fatalf("%d × 1 or × 0 is wrong", a)
		}
	}
	// Multiplication distributes over addition (XOR).
	r := rand.New(rand.NewSource(1))
	for range 10000 {
		a, b, c := byte(r.Intn(256)), byte(r.Intn(256)), byte(r.Intn(256))
		if gfMul[a][b^c] != gfMul[a][b]^gfMul[a][c] {
			t.Fatalf("%d × (%d + %d) doesn't distribute", a, b, c)
		}
	}
}

func shardsOf(r *rand.Rand, k, n int) [][]byte {
	data := make([][]byte, k)
	for j := range data {
		data[j] = make([]byte, n)
		r.Read(data[j])
	}
	return data
}

// Any k of a block's k+m shards rebuild every data shard, for every way of losing m of them in small blocks and many
// random ways in large ones.
func TestReedSolomonRebuildsFromAnyKShards(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	check := func(k, m int, lost []int) {
		t.Helper()
		data := shardsOf(r, k, 37)
		parity, err := rsEncode(data, m)
		if err != nil {
			t.Fatal(err)
		}
		shards := append(append([][]byte{}, data...), parity...)
		for _, i := range lost {
			shards[i] = nil
		}
		if err := rsReconstruct(shards, k); err != nil {
			t.Fatalf("k=%d m=%d lost %v: %v", k, m, lost, err)
		}
		for j := 0; j < k; j++ {
			if !bytes.Equal(shards[j], data[j]) {
				t.Fatalf("k=%d m=%d lost %v: data shard %d rebuilt wrong", k, m, lost, j)
			}
		}
	}
	// Every pattern of up to m losses for small blocks.
	for k := 1; k <= 6; k++ {
		for m := 1; m <= 4; m++ {
			n := k + m
			for mask := 0; mask < 1<<n; mask++ {
				var lost []int
				for i := 0; i < n; i++ {
					if mask&(1<<i) != 0 {
						lost = append(lost, i)
					}
				}
				if len(lost) <= m {
					check(k, m, lost)
				}
			}
		}
	}
	// Random patterns for the largest blocks the protocol sends.
	for _, km := range [][2]int{{128, 1}, {128, 20}, {128, 53}, {64, 26}, {200, 56}} {
		k, m := km[0], km[1]
		for range 20 {
			check(k, m, r.Perm(k + m)[:r.Intn(m+1)])
		}
	}
}

func TestReedSolomonRefusesWhatItCannotDo(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	data := shardsOf(r, 4, 10)
	parity, _ := rsEncode(data, 2)
	shards := append(append([][]byte{}, data...), parity...)
	shards[0], shards[1], shards[5] = nil, nil, nil // three lost, two parity
	if err := rsReconstruct(shards, 4); err == nil {
		t.Fatal("rebuilt with fewer than k shards")
	}
	if _, err := rsEncode(shardsOf(r, 200, 4), 57); err == nil {
		t.Fatal("encoded more than 256 shards")
	}
	if _, err := rsEncode([][]byte{make([]byte, 3), make([]byte, 4)}, 1); err == nil {
		t.Fatal("encoded shards of different lengths")
	}
	if _, err := rsEncode(nil, 1); err == nil {
		t.Fatal("encoded an empty block")
	}
}

func TestCandidatesWireOffsetsAndRSBounds(t *testing.T) {
	// 1. Candidates: nil *net.IPNet safety, duplicate IP deduplication, and 128-bit IPv4-mapped mask prefix normalization.
	up := net.FlagUp | net.FlagBroadcast | net.FlagMulticast
	lan := net.IPv4(192, 168, 1, 20) // 16-byte IPv4-in-IPv6 slice in Go stdlib
	mapped := &net.IPNet{IP: lan, Mask: net.CIDRMask(96+24, 128)}
	dup := &net.IPNet{IP: lan.To4(), Mask: net.CIDRMask(24, 32)}
	got := Candidates([]Iface{
		{Name: "en0", Flags: up, Addrs: []*net.IPNet{nil, mapped, dup}},
		{Name: "en1", Flags: up, Addrs: []*net.IPNet{dup}},
	})
	if len(got) != 1 || got[0].Prefix != 24 || got[0].Addr != lan.String() {
		t.Fatalf("Candidates = %+v, want single candidate with Prefix=24", got)
	}

	// 2. offsets: reject channel 0 and duplicate channel entries.
	if _, err := offsets(chanOffset(0, 10)); err == nil {
		t.Fatal("offsets accepted channel 0")
	}
	dupUse := append(chanOffset(RFB, 10), chanOffset(RFB, 20)...)
	if _, err := offsets(dupUse); err == nil {
		t.Fatal("offsets accepted duplicate channel entries")
	}

	// 3. rsReconstruct: reject negative k, mismatched shard lengths with no missing data shards,
	// and mismatched trailing parity shard lengths after k rows are collected.
	if err := rsReconstruct([][]byte{{1, 2}, {3, 4}}, -1); err == nil {
		t.Fatal("rsReconstruct accepted negative k")
	}
	if err := rsReconstruct([][]byte{{1, 2}, {3}}, 2); err == nil {
		t.Fatal("rsReconstruct accepted mismatched lengths when no data shards are missing")
	}
	r := rand.New(rand.NewSource(9))
	data := shardsOf(r, 2, 8)
	parity, err := rsEncode(data, 2)
	if err != nil {
		t.Fatal(err)
	}
	shards := [][]byte{nil, data[1], parity[0], {1, 2, 3}} // 4th shard has mismatched length
	if err := rsReconstruct(shards, 2); err == nil {
		t.Fatal("rsReconstruct accepted mismatched trailing parity shard length")
	}
}

func BenchmarkReedSolomonEncode(b *testing.B) {
	r := rand.New(rand.NewSource(1))
	data := shardsOf(r, 128, udpFragment)
	b.SetBytes(int64(128 * udpFragment))
	for b.Loop() {
		_, _ = rsEncode(data, 20)
	}
}
