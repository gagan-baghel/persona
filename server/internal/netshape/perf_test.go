package netshape

import (
	"io"
	"strconv"
	"testing"
	"time"
)

func BenchmarkPipeTransfer(b *testing.B) {
	for _, size := range []int{64, DefaultQueue} {
		b.Run(strconv.Itoa(size), func(b *testing.B) { benchmarkTransfer(b, size, Config{}) })
	}
}

func BenchmarkPacedPipeTransfer(b *testing.B) {
	benchmarkTransfer(b, 16<<10, Config{Rate: 4 << 20, Delay: time.Millisecond})
}

func benchmarkTransfer(b *testing.B, size int, cfg Config) {
	writer, reader := Pipe(cfg, Config{})
	defer writer.Close()
	defer reader.Close()
	src, dst := make([]byte, size), make([]byte, size)
	b.SetBytes(int64(size))
	for b.Loop() {
		if _, err := writer.Write(src); err != nil {
			b.Fatal(err)
		}
		if _, err := io.ReadFull(reader, dst); err != nil {
			b.Fatal(err)
		}
	}
}
