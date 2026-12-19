package herdrcore

import (
	"fmt"
	"io"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
)

// observedScreen emulates arbitrary PTY output once on the node. Mobile clients
// receive only SGR/text, clear and cursor positioning, as on classic herdr.
type observedScreen struct {
	vt      *vt.Emulator
	ready   bool
	drained chan struct{}
	titles  windowTitleFilter
}

func validGrid(w, h int) bool { return w > 0 && h > 0 && w <= 4096 && h <= 4096 && w*h <= 1<<20 }

func newObservedScreen(w, h int) *observedScreen {
	s := &observedScreen{vt: vt.NewEmulator(w, h), drained: make(chan struct{})}
	// Queries can synchronously produce terminal replies. Drain them locally:
	// observers must never answer a query or count as typing at the computer.
	go func() { defer close(s.drained); _, _ = io.Copy(io.Discard, s.vt) }()
	for _, final := range []byte{'h', 'l'} {
		s.vt.RegisterCsiHandler(ansi.Command('?', 0, final), func(params ansi.Params) bool {
			mode, _, _ := params.Param(0, 0)
			if mode != 9001 {
				return false
			}
			// herdr-core's first_paint appends the Win32 input-mode state AFTER
			// the complete grid. This also works when the paint spans DATA chunks.
			s.ready = true
			return true
		})
	}
	return s
}

func (s *observedScreen) close()         { _ = s.vt.Close(); <-s.drained }
func (s *observedScreen) write(b []byte) { _, _ = s.vt.Write(s.titles.strip(b)) }
func (s *observedScreen) resize(w, h int) {
	s.ready = false
	s.titles = windowTitleFilter{}
	s.vt.Resize(w, h)
}
func (s *observedScreen) ansi() string {
	return strings.ReplaceAll(strings.TrimRight(s.vt.Render(), "\n"), "\n", "\r\n") + "\x1b[0m"
}

func (s *observedScreen) redraw() string {
	p := s.vt.CursorPosition()
	visibility := "\x1b[?25h"
	if s.vt.CursorHidden() {
		visibility = "\x1b[?25l"
	}
	return "\x1b[0m\x1b[2J\x1b[H" + s.ansi() + fmt.Sprintf("\x1b[%d;%dH", p.Y+1, p.X+1) + visibility
}

// Window titles have no cells in the observer's grid. Drop OSC 0, 1 and 2
// payloads before the emulator can mistake a UTF-8 continuation byte for a
// C1 control and render the rest of the title at the cursor. DATA frames can
// split a sequence at any byte, so retain the incomplete prefix and parse state.
type windowTitleFilter struct {
	prefix    [3]byte
	prefixLen int
	inTitle   bool
	utf8Tail  int
}

func (f *windowTitleFilter) strip(data []byte) []byte {
	visible := make([]byte, 0, len(data)+f.prefixLen)
	for _, b := range data {
		continuation := f.continuesRune(b)
		if f.inTitle {
			switch {
			case b == ansi.ESC:
				f.inTitle = false // Pass the terminator or the next escape sequence through.
			case b == ansi.BEL || b == ansi.CAN || b == ansi.SUB || b == ansi.ST && !continuation:
				f.inTitle = false
				visible = append(visible, b)
				continue
			default:
				continue
			}
		}
		if f.prefixLen > 0 {
			last := f.prefix[f.prefixLen-1]
			switch {
			case last == ansi.ESC && b == ']', (last == ']' || last == ansi.OSC) && b >= '0' && b <= '2':
				f.prefix[f.prefixLen] = b
				f.prefixLen++
				continue
			case last >= '0' && last <= '2' && b == ';':
				visible = append(visible, f.prefix[:f.prefixLen]...)
				visible = append(visible, b)
				f.prefixLen = 0
				f.inTitle = true
				continue
			}
			visible = append(visible, f.prefix[:f.prefixLen]...)
			f.prefixLen = 0
		}
		if b == ansi.ESC || b == ansi.OSC && !continuation {
			f.prefix[0] = b
			f.prefixLen = 1
			continue
		}
		visible = append(visible, b)
	}
	return visible
}

func (f *windowTitleFilter) continuesRune(b byte) bool {
	if f.utf8Tail > 0 && b >= 0x80 && b <= 0xbf {
		f.utf8Tail--
		return true
	}
	switch {
	case b >= 0xc2 && b <= 0xdf:
		f.utf8Tail = 1
	case b >= 0xe0 && b <= 0xef:
		f.utf8Tail = 2
	case b >= 0xf0 && b <= 0xf4:
		f.utf8Tail = 3
	default:
		f.utf8Tail = 0
	}
	return false
}
