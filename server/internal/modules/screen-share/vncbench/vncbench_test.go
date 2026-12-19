package main

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"math"
	"net"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// testClient is a client over one end of a pipe, already past ServerInit at w×h in pf32, and the other end.
func testClient(t *testing.T, w, h int) (*client, net.Conn) {
	t.Helper()
	a, b := net.Pipe()
	c := &client{conn: a, in: &countingReader{r: a}, pf: pf32, Width: w, Height: h}
	c.r = bufio.NewReader(c.in)
	c.fb = image.NewRGBA(image.Rect(0, 0, w, h))
	c.tightKinds = make([]int64, tightKinds)
	t.Cleanup(func() { _ = a.Close(); _ = b.Close() })
	return c, b
}

func rectHeader(x, y, w, h int, enc int32) []byte {
	b := []byte{}
	for _, v := range []int{x, y, w, h} {
		b = binary.BigEndian.AppendUint16(b, uint16(v))
	}
	return binary.BigEndian.AppendUint32(b, uint32(enc))
}

// syncFlushed is data through one zlib stream w, flushed as a server ends each rectangle.
func syncFlushed(t *testing.T, z *zlib.Writer, out *bytes.Buffer, data []byte) []byte {
	t.Helper()
	out.Reset()
	if _, err := z.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := z.Flush(); err != nil {
		t.Fatal(err)
	}
	return append([]byte(nil), out.Bytes()...)
}

func compact(n int) []byte {
	b := []byte{byte(n & 0x7f)}
	if n > 0x7f {
		b[0] |= 0x80
		b = append(b, byte(n>>7&0x7f))
		if n > 0x3fff {
			b[1] |= 0x80
			b = append(b, byte(n>>14))
		}
	}
	return b
}

func at(fb *image.RGBA, x, y int) [3]uint8 { return colourAt(fb, image.Pt(x, y)) }

// One update of ZRLE (solid and raw tiles over one stream, two rectangles) and Tight (fill, a two-colour palette,
// copy, gradient and JPEG, the streams kept across rectangles) decodes to what was encoded.
func TestDecodersDrawWhatWasEncoded(t *testing.T) {
	c, srv := testClient(t, 80, 70)
	var zb, tb bytes.Buffer
	zw, _ := zlib.NewWriterLevel(&zb, 6)
	tw, _ := zlib.NewWriterLevel(&tb, 6)
	var msg []byte
	msg = append(msg, 0, 0, 0, 7) // FramebufferUpdate, 7 rectangles

	// ZRLE: a 70×10 rectangle: a solid tile (64 wide) and a raw 6×10 tile; then a second rectangle on the same stream.
	tiles := []byte{1, 0x30, 0x20, 0x10} // solid, CPIXEL B G R
	tiles = append(tiles, 0)             // raw
	for i := 0; i < 6*10; i++ {
		tiles = append(tiles, byte(i), 0x80, 0xff)
	}
	z1 := syncFlushed(t, zw, &zb, tiles)
	msg = append(msg, rectHeader(0, 0, 70, 10, encZRLE)...)
	msg = binary.BigEndian.AppendUint32(msg, uint32(len(z1)))
	msg = append(msg, z1...)
	z2 := syncFlushed(t, zw, &zb, []byte{1, 9, 8, 7})
	msg = append(msg, rectHeader(70, 0, 10, 10, encZRLE)...)
	msg = binary.BigEndian.AppendUint32(msg, uint32(len(z2)))
	msg = append(msg, z2...)

	// Tight fill: TPIXEL is R G B.
	msg = append(msg, rectHeader(0, 10, 20, 20, encTight)...)
	msg = append(msg, 0x80, 200, 100, 50)
	// Tight palette of two colours, 1 bit a pixel, rows padded to bytes: 16×16 is 32 bytes, compressed on stream 1.
	pal := make([]byte, 0, 32)
	for y := 0; y < 16; y++ {
		if y%2 == 0 {
			pal = append(pal, 0xff, 0x00)
		} else {
			pal = append(pal, 0x00, 0xff)
		}
	}
	tpal := syncFlushed(t, tw, &tb, pal)
	msg = append(msg, rectHeader(20, 10, 16, 16, encTight)...)
	msg = append(msg, 0x40|0x10, 1, 1, 0, 0, 0, 255, 255, 255) // stream 1, explicit filter: palette of 2
	msg = append(msg, compact(len(tpal))...)
	msg = append(msg, tpal...)
	// Tight copy filter under 12 bytes: sent as it is (3×1×3).
	msg = append(msg, rectHeader(40, 10, 3, 1, encTight)...)
	msg = append(msg, 0x00, 1, 2, 3, 4, 5, 6, 7, 8, 9)
	// Tight gradient filter: a horizontal ramp, each pixel 4 more than the one left of it.
	grad := []byte{}
	for y := 0; y < 4; y++ {
		for x := 0; x < 8; x++ {
			if y == 0 && x == 0 {
				grad = append(grad, 10, 10, 10)
			} else if y == 0 {
				grad = append(grad, 4, 4, 4)
			} else {
				grad = append(grad, 0, 0, 0) // the prediction is right
			}
		}
	}
	// A fresh stream 2 (the reset bit set) needs its own zlib header.
	var gb bytes.Buffer
	gw, _ := zlib.NewWriterLevel(&gb, 6)
	tg := syncFlushed(t, gw, &gb, grad)
	msg = append(msg, rectHeader(50, 10, 8, 4, encTight)...)
	msg = append(msg, 0x40|0x20|0x04, 2) // stream 2, reset stream 2, explicit filter: gradient
	msg = append(msg, compact(len(tg))...)
	msg = append(msg, tg...)
	// Tight JPEG of a flat colour.
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for i := range img.Pix {
		img.Pix[i] = []byte{40, 160, 220, 255}[i%4]
	}
	var jb bytes.Buffer
	_ = jpeg.Encode(&jb, img, &jpeg.Options{Quality: 95})
	msg = append(msg, rectHeader(60, 40, 16, 16, encTight)...)
	msg = append(msg, 0x90)
	msg = append(msg, compact(jb.Len())...)
	msg = append(msg, jb.Bytes()...)

	done := make(chan updateInfo, 1)
	c.OnUpdate = func(u updateInfo) { done <- u }
	go func() { _, _ = srv.Write(msg) }()
	runErr := make(chan error, 1)
	go func() { runErr <- c.Run() }()
	var u updateInfo
	select {
	case u = <-done:
	case <-time.After(5 * time.Second):
		select {
		case err := <-runErr:
			t.Fatalf("no update decoded: %v", err)
		default:
			t.Fatal("no update decoded")
		}
	}
	if u.Rects != 7 || u.Bytes != int64(len(msg)) {
		t.Errorf("rects %d bytes %d, want 7 and %d", u.Rects, u.Bytes, len(msg))
	}
	for _, tc := range []struct {
		x, y int
		want [3]uint8
		what string
	}{
		{5, 5, [3]uint8{0x10, 0x20, 0x30}, "ZRLE solid (B G R on the wire)"},
		{64, 0, [3]uint8{0xff, 0x80, 0}, "ZRLE raw, first pixel"},
		{69, 9, [3]uint8{0xff, 0x80, 59}, "ZRLE raw, last pixel"},
		{75, 5, [3]uint8{7, 8, 9}, "ZRLE on the same stream, second rectangle"},
		{3, 20, [3]uint8{200, 100, 50}, "Tight fill"},
		{20, 10, [3]uint8{255, 255, 255}, "Tight palette, bit set"},
		{28, 10, [3]uint8{0, 0, 0}, "Tight palette, bit clear"},
		{28, 11, [3]uint8{255, 255, 255}, "Tight palette, next row"},
		{42, 10, [3]uint8{7, 8, 9}, "Tight copy, uncompressed"},
		{50, 10, [3]uint8{10, 10, 10}, "Tight gradient, first"},
		{57, 13, [3]uint8{38, 38, 38}, "Tight gradient, last"},
	} {
		if got := at(c.fb, tc.x, tc.y); got != tc.want {
			t.Errorf("%s at %d,%d: %v, want %v", tc.what, tc.x, tc.y, got, tc.want)
		}
	}
	if got := at(c.fb, 68, 48); !near(got, [3]uint8{40, 160, 220}, 6) {
		t.Errorf("Tight JPEG: %v", got)
	}
	if k := c.tightKinds; k[tightFill] != 1 || k[tightPalette] != 1 || k[tightCopy] != 1 || k[tightGradient] != 1 || k[tightJPEG] != 1 {
		t.Errorf("tight kinds %v", k)
	}
}

func TestCompareIsOneForTheSamePictureAndFallsWithNoise(t *testing.T) {
	a := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			a.Set(x, y, color.RGBA{uint8(x * 4), uint8(y * 4), uint8((x + y) * 2), 255})
		}
	}
	if q := compare(a, a, a.Rect); q.SSIM != 1 || !math.IsInf(q.PSNR, 1) {
		t.Fatalf("same picture: %+v", q)
	}
	b := image.NewRGBA(a.Rect)
	copy(b.Pix, a.Pix)
	for i := 0; i < len(b.Pix); i += 4 {
		if (i/4)%3 == 0 {
			b.Pix[i] ^= 0x10
		}
	}
	q := compare(a, b, a.Rect)
	if q.SSIM >= 0.99 || q.SSIM < 0.5 || q.PSNR < 20 || q.PSNR > 40 {
		t.Fatalf("noisy picture: %+v", q)
	}
}

// The shaping adds its delay each way and holds the way down to its rate.
func TestShapedDelaysAndLimits(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	s := shape(a, 30*time.Millisecond, 1e6) // 1 MB/s down
	go func() {
		buf := make([]byte, 16)
		_, _ = b.Read(buf)
		_, _ = b.Write(make([]byte, 200<<10))
	}()
	t0 := time.Now()
	_, _ = s.Write([]byte("go"))
	got := 0
	buf := make([]byte, 64<<10)
	for got < 200<<10 {
		n, err := s.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		got += n
	}
	// 30 ms up, 200 KB at 1 MB/s, 30 ms down: about 0.26 s.
	if d := time.Since(t0); d < 230*time.Millisecond || d > 600*time.Millisecond {
		t.Fatalf("took %s", d)
	}
}

// A picture of varied rows (as a Finder list or a terminal's lines), scrolled by s pixels.
func scrolledRows(w, h, s int) []uint8 {
	out := make([]uint8, w*h)
	for y := range h {
		line := (y + s) / 17
		for x := range w {
			// Text-like: dark runs whose lengths differ from line to line, on a light background.
			if (y+s)%17 < 12 && x < 40+(line*37)%(w-60) && (x/6+line)%5 != 0 {
				out[y*w+x] = 30
			} else {
				out[y*w+x] = 235
			}
		}
	}
	return out
}

func TestRowShiftFindsHowFarTheRowsWentUp(t *testing.T) {
	const w, h = 300, 400
	region := image.Rect(40, 80, 260, 340)
	base := scrolledRows(w, h, 1000)
	for _, s := range []int{0, 1, 7, 17, 40, -23, 150, -160} {
		got, cost := rowShift(base, scrolledRows(w, h, 1000+s), w, region, 170)
		if got != s || cost != 0 {
			t.Errorf("scrolled %d: found %d (difference %.1f)", s, got, cost)
		}
	}
	// Something else drawn over the rows: no shift matches well.
	other := scrolledRows(w, h, 1000+20)
	for i := range other {
		if (i/w)%3 == 0 {
			other[i] = 255 - other[i]
		}
	}
	if _, cost := rowShift(base, other, w, region, 170); cost <= wheelMatch {
		t.Errorf("a different picture matched (difference %.1f)", cost)
	}
}

func TestParseSchedulesSortsAndRefusesNonsense(t *testing.T) {
	got, err := parseSchedules([]byte(`{"slow": "16.7:1, 8.3:2,33:-1", "none": ""}`))
	if err != nil {
		t.Fatal(err)
	}
	want := []notchStep{{8.3, 2}, {16.7, 1}, {33, -1}}
	if len(got["slow"]) != 3 || got["slow"][0] != want[0] || got["slow"][1] != want[1] || got["slow"][2] != want[2] {
		t.Errorf("slow: %v", got["slow"])
	}
	if len(got["none"]) != 0 || scheduleNames(got)[0] != "none" {
		t.Errorf("names %v, none %v", scheduleNames(got), got["none"])
	}
	if _, err := parseSchedules([]byte(`{"x": "12-3"}`)); err == nil {
		t.Error("12-3 is not ms:n")
	}
}

func TestDisplaysMapPointsToTheFramebuffer(t *testing.T) {
	// A second display left of the main one: the framebuffer starts at its left edge.
	d := displays{Origin: image.Pt(-1280, -200), Scale: 2}
	if r := d.toFramebuffer(image.Rect(0, 0, 100, 50)); r != image.Rect(2560, 400, 2760, 500) {
		t.Errorf("toFramebuffer: %v", r)
	}
	if x, y := d.toPoints(image.Pt(2560, 400)); x != 0 || y != 0 {
		t.Errorf("toPoints: %v, %v", x, y)
	}
}

func TestRFBProtocolBoundsDecodeAndSmallRegionMetrics(t *testing.T) {
	// 1. Sub-8x8 compare must not report SSIM=1.0 when pixels differ completely, and itoa(math.MinInt) must not overflow.
	black := image.NewRGBA(image.Rect(0, 0, 4, 4))
	white := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for i := 0; i < len(black.Pix); i += 4 {
		black.Pix[i+3] = 255
		white.Pix[i], white.Pix[i+1], white.Pix[i+2], white.Pix[i+3] = 255, 255, 255, 255
	}
	if q := compare(black, white, black.Rect); q.SSIM > 0.05 || q.PSNR > 1 {
		t.Fatalf("sub-8x8 black vs white = %+v, want low SSIM and PSNR", q)
	}
	if q := compare(black, black, black.Rect); q.SSIM != 1 || !math.IsInf(q.PSNR, 1) {
		t.Fatalf("sub-8x8 identical = %+v, want SSIM=1 and +Inf PSNR", q)
	}
	if got := itoa(math.MinInt); got == "-" || len(got) < 5 {
		t.Fatalf("itoa(math.MinInt) = %q, want full negative integer", got)
	}

	// 2. rowShift guards w <= 0 and out-of-bounds regions without panicking.
	if s, cost := rowShift(nil, nil, 0, image.Rect(0, 0, 10, 10), 4); s != 0 || !math.IsInf(cost, 1) {
		t.Fatalf("rowShift zero width = (%d, %v), want (0, +Inf)", s, cost)
	}
	smallPlane := make([]uint8, 10*10)
	if _, _ = rowShift(smallPlane, smallPlane, 10, image.Rect(-5, -5, 50, 50), 4); false {
		t.Fatal("unreachable")
	}

	// 3. tpixel requires TrueColour.
	nonTrue := pixelFormat{BPP: 32, Depth: 24, TrueColour: false, RMax: 255, GMax: 255, BMax: 255}
	if nonTrue.tpixel() {
		t.Fatal("expected non-TrueColour pixelFormat.tpixel() to be false")
	}

	// 4. dial discards excess ServerInit desktop name bytes beyond 64 KiB so subsequent messages stay aligned.
	ca, cb := net.Pipe()
	defer ca.Close()
	defer cb.Close()
	go func() {
		_, _ = cb.Write([]byte("RFB 003.008\n"))
		var ver [12]byte
		_, _ = cb.Read(ver[:])
		_, _ = cb.Write([]byte{1, 1}) // 1 security type: None (1)
		var sec [1]byte
		_, _ = cb.Read(sec[:])
		_, _ = cb.Write([]byte{0, 0, 0, 0}) // SecurityResult OK
		var initMsg [1]byte
		_, _ = cb.Read(initMsg[:])
		var srvInit []byte
		srvInit = binary.BigEndian.AppendUint16(srvInit, 8)
		srvInit = binary.BigEndian.AppendUint16(srvInit, 8)
		srvInit = append(srvInit, pf32.wire()...)
		longName := bytes.Repeat([]byte{'A'}, (1<<16)+32)
		srvInit = binary.BigEndian.AppendUint32(srvInit, uint32(len(longName)))
		srvInit = append(srvInit, longName...)
		// Immediately send a 1-rect Raw 1x1 update (if 32 'A' bytes remained unread, Run would fail with unknown msg 65).
		srvInit = append(srvInit, 0, 0, 0, 1)
		srvInit = append(srvInit, rectHeader(0, 0, 1, 1, encRaw)...)
		srvInit = append(srvInit, 10, 20, 30, 0)
		_, _ = cb.Write(srvInit)
		_ = cb.Close()
	}()
	cli, err := dial(ca, credentials{}, nil)
	if err != nil {
		t.Fatalf("dial long name err = %v", err)
	}
	updated := make(chan updateInfo, 1)
	cli.OnUpdate = func(u updateInfo) { updated <- u }
	_ = cli.Run()
	select {
	case u := <-updated:
		if u.Rects != 1 || at(cli.fb, 0, 0) != [3]uint8{30, 20, 10} {
			t.Fatalf("post-ServerInit update = %+v pixel=%v", u, at(cli.fb, 0, 0))
		}
	default:
		t.Fatal("expected post-ServerInit update after long desktop name")
	}

	// 5. ard rejects zero DH modulus without panicking.
	aa, ab := net.Pipe()
	defer aa.Close()
	defer ab.Close()
	go func() {
		_, _ = ab.Write([]byte{0, 2, 0, 4, 0, 0, 0, 0, 0, 0, 0, 1})
		_ = ab.Close()
	}()
	ardCli := &client{conn: aa, in: &countingReader{r: aa}}
	ardCli.r = bufio.NewReader(ardCli.in)
	if err := ardCli.ard(credentials{Account: "u", Password: "p"}); err == nil {
		t.Fatal("expected ard with zero modulus to return an error")
	}

	// 6. CopyRect out-of-bounds, oversize ZRLE length, and ZRLE RLE tile overrun all return errors cleanly.
	c1, s1 := testClient(t, 8, 8)
	go func() {
		var msg []byte
		msg = append(msg, 0, 0, 0, 1)
		msg = append(msg, rectHeader(0, 0, 4, 4, encCopyRect)...)
		msg = binary.BigEndian.AppendUint16(msg, 6) // sx=6, w=4 > Width=8
		msg = binary.BigEndian.AppendUint16(msg, 0)
		_, _ = s1.Write(msg)
		_ = s1.Close()
	}()
	if err := c1.Run(); err == nil {
		t.Fatal("expected out-of-bounds CopyRect source to fail")
	}

	c2, s2 := testClient(t, 8, 8)
	go func() {
		var msg []byte
		msg = append(msg, 0, 0, 0, 1)
		msg = append(msg, rectHeader(0, 0, 2, 2, encZRLE)...)
		msg = binary.BigEndian.AppendUint32(msg, (64<<20)+1)
		_, _ = s2.Write(msg)
		_ = s2.Close()
	}()
	if err := c2.Run(); err == nil {
		t.Fatal("expected oversize ZRLE payload length to fail")
	}

	c3, s3 := testClient(t, 8, 8)
	go func() {
		var zb bytes.Buffer
		zw, _ := zlib.NewWriterLevel(&zb, 6)
		// 2x2 tile (4 pixels), plain RLE subencoding 128, 1 pixel CPIXEL (1,2,3) with run length 1+5 = 6 > 4!
		badTile := syncFlushed(t, zw, &zb, []byte{128, 1, 2, 3, 5})
		var msg []byte
		msg = append(msg, 0, 0, 0, 1)
		msg = append(msg, rectHeader(0, 0, 2, 2, encZRLE)...)
		msg = binary.BigEndian.AppendUint32(msg, uint32(len(badTile)))
		msg = append(msg, badTile...)
		_, _ = s3.Write(msg)
		_ = s3.Close()
	}()
	if err := c3.Run(); err == nil {
		t.Fatal("expected ZRLE RLE tile overrun to fail")
	}
}

type shapedFakeConn struct {
	readCh    chan []byte
	closeCh   chan struct{}
	closeOnce sync.Once
	writeErr  error
}

func newShapedFakeConn() *shapedFakeConn {
	return &shapedFakeConn{
		readCh:  make(chan []byte, 4),
		closeCh: make(chan struct{}),
	}
}

func (c *shapedFakeConn) Read(p []byte) (int, error) {
	select {
	case <-c.closeCh:
		return 0, net.ErrClosed
	case b, ok := <-c.readCh:
		if !ok {
			return 0, io.EOF
		}
		return copy(p, b), nil
	}
}

func (c *shapedFakeConn) Write(p []byte) (int, error) {
	select {
	case <-c.closeCh:
		return 0, net.ErrClosed
	default:
	}
	if c.writeErr != nil {
		return 0, c.writeErr
	}
	return len(p), nil
}

func (c *shapedFakeConn) Close() error {
	c.closeOnce.Do(func() { close(c.closeCh) })
	return nil
}

func (c *shapedFakeConn) LocalAddr() net.Addr              { return nil }
func (c *shapedFakeConn) RemoteAddr() net.Addr             { return nil }
func (c *shapedFakeConn) SetDeadline(time.Time) error      { return nil }
func (c *shapedFakeConn) SetReadDeadline(time.Time) error  { return nil }
func (c *shapedFakeConn) SetWriteDeadline(time.Time) error { return nil }

func TestShapedLifecycle(t *testing.T) {
	t.Run("close stops pumpUp without goroutine leak", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			conn := newShapedFakeConn()
			s := shape(conn, 50*time.Millisecond, 0)
			synctest.Wait()
			if err := s.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
		})
	})

	t.Run("write fails after close", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			conn := newShapedFakeConn()
			s := shape(conn, 0, 0)
			if err := s.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
			if _, err := s.Write([]byte("after-close")); !errors.Is(err, net.ErrClosed) {
				t.Fatalf("Write after Close err = %v, want net.ErrClosed", err)
			}
		})
	})

	t.Run("write propagates underlying write error", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			writeBoom := errors.New("write boom")
			conn := newShapedFakeConn()
			conn.writeErr = writeBoom
			s := shape(conn, 0, 0)
			defer s.Close()

			if _, err := s.Write([]byte("first")); err != nil {
				t.Fatalf("first Write: %v", err)
			}
			synctest.Wait()
			if _, err := s.Write([]byte("second")); !errors.Is(err, writeBoom) {
				t.Fatalf("Write after underlying failure err = %v, want %v", err, writeBoom)
			}
		})
	})

	t.Run("close interrupts delayed read immediately", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			conn := newShapedFakeConn()
			s := shape(conn, 10*time.Second, 0)
			conn.readCh <- []byte("hello")
			synctest.Wait()

			readErr := make(chan error, 1)
			go func() {
				buf := make([]byte, 16)
				_, err := s.Read(buf)
				readErr <- err
			}()
			synctest.Wait()

			t0 := time.Now()
			if err := s.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
			if err := <-readErr; !errors.Is(err, net.ErrClosed) {
				t.Fatalf("Read after Close err = %v, want net.ErrClosed", err)
			}
			if elapsed := time.Since(t0); elapsed >= time.Second {
				t.Fatalf("Read waited %v after Close, want immediate return", elapsed)
			}
		})
	})

	t.Run("close interrupts delayed pumpUp and unblocks full write queue", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			conn := newShapedFakeConn()
			s := shape(conn, 10*time.Second, 0)
			if _, err := s.Write([]byte("in-flight")); err != nil {
				t.Fatalf("initial Write: %v", err)
			}
			synctest.Wait()

			sh := s.(*shaped)
			for range cap(sh.up) {
				if _, err := s.Write([]byte("q")); err != nil {
					t.Fatalf("fill Write: %v", err)
				}
			}

			writeErr := make(chan error, 1)
			go func() {
				_, err := s.Write([]byte("blocked"))
				writeErr <- err
			}()
			synctest.Wait()

			t0 := time.Now()
			if err := s.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
			if err := <-writeErr; !errors.Is(err, net.ErrClosed) {
				t.Fatalf("blocked Write after Close err = %v, want net.ErrClosed", err)
			}
			if elapsed := time.Since(t0); elapsed >= time.Second {
				t.Fatalf("blocked Write waited %v after Close, want immediate return", elapsed)
			}
		})
	})

	t.Run("peer EOF still delivers queued delayed bytes", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			conn := newShapedFakeConn()
			s := shape(conn, 50*time.Millisecond, 0)
			defer s.Close()

			conn.readCh <- []byte("tail")
			close(conn.readCh)
			synctest.Wait()

			buf := make([]byte, 16)
			n, err := s.Read(buf)
			if err != nil || string(buf[:n]) != "tail" {
				t.Fatalf("Read before EOF = (%q, %v), want (%q, nil)", string(buf[:n]), err, "tail")
			}
			if _, err := s.Read(buf); !errors.Is(err, io.EOF) {
				t.Fatalf("Read at EOF err = %v, want io.EOF", err)
			}
		})
	})
}
