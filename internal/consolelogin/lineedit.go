package consolelogin

import "unicode/utf8"

// escape-sequence parser states.
const (
	escNone = iota
	escSeen // after ESC
	escCSI  // inside ESC [ ...
	escSS3  // after ESC O, one more byte to swallow
)

// LineEditor turns raw terminal input into lines, producing the echo a
// terminal needs to look like a cooked-mode line discipline. It is not safe
// for concurrent use.
//
// A CR LF pair (as sent by pasted text or some terminals) counts as one Enter:
// an LF directly after a CR Enter is dropped, whether it arrives in the same
// Feed (it is stripped from rest) or in a later one. To chain fields, either
// keep feeding one editor or create the next with Next, which carries that
// pending LF over; a lone LF as Enter still submits.
type LineEditor struct {
	skipLF bool // previous Enter was CR; drop one directly following LF
	echo   bool
	max    int
	buf    []rune
	size   int    // bytes in buf
	pend   []byte // incomplete UTF-8 rune
	esc    int
}

// NewLineEditor returns an editor that echoes typed characters when echo is
// true (the terminal always gets "\r\n" on Enter) and ignores input beyond max
// bytes.
func NewLineEditor(echo bool, max int) *LineEditor {
	return &LineEditor{echo: echo, max: max}
}

// Feed consumes input bytes; it returns any echo bytes to write, and done=true
// with the line when Enter (\r or \n) arrives; abort=true on Ctrl-C (line
// discarded). rest holds the bytes after the Enter or Ctrl-C so the caller can
// feed them to the next field. After done or abort the editor is reset.
func (e *LineEditor) Feed(p []byte) (echo []byte, line string, done, abort bool, rest []byte) {
	if e.skipLF && len(p) > 0 {
		if p[0] == '\n' {
			p = p[1:]
		}
		e.skipLF = false
	}
	for i := 0; i < len(p); i++ {
		b := p[i]

		switch e.esc {
		case escSS3:
			e.esc = escNone
			continue
		case escSeen:
			switch {
			case b == '[':
				e.esc = escCSI
				continue
			case b == 'O':
				e.esc = escSS3
				continue
			}
			e.esc = escNone // lone ESC: handle b normally
		case escCSI:
			switch {
			case b >= 0x20 && b <= 0x3f: // parameter / intermediate bytes
				continue
			case b >= 0x40 && b <= 0x7e: // final byte
				e.esc = escNone
				continue
			}
			e.esc = escNone // malformed: handle b normally
		}

		if len(e.pend) > 0 {
			if b&0xC0 == 0x80 {
				e.pend = append(e.pend, b)
				if utf8.FullRune(e.pend) {
					r, _ := utf8.DecodeRune(e.pend)
					e.pend = e.pend[:0]
					if r != utf8.RuneError {
						echo = e.add(echo, r)
					}
				}
				continue
			}
			e.pend = e.pend[:0] // truncated rune: drop it, handle b normally
		}

		switch {
		case b == 0x1b:
			e.esc = escSeen
		case b == '\r' || b == '\n':
			line = string(e.buf)
			e.reset()
			echo = append(echo, '\r', '\n')
			tail := p[i+1:]
			if b == '\r' {
				if len(tail) > 0 && tail[0] == '\n' {
					tail = tail[1:]
				} else if len(tail) == 0 {
					e.skipLF = true
				}
			}
			return echo, line, true, false, append([]byte(nil), tail...)
		case b == 0x03:
			e.reset()
			echo = append(echo, '^', 'C', '\r', '\n')
			return echo, "", false, true, append([]byte(nil), p[i+1:]...)
		case b == 0x7f || b == 0x08:
			if n := len(e.buf); n > 0 {
				e.size -= utf8.RuneLen(e.buf[n-1])
				e.buf = e.buf[:n-1]
				if e.echo {
					echo = append(echo, '\b', ' ', '\b')
				}
			}
		case b == 0x15:
			for range e.buf {
				if e.echo {
					echo = append(echo, '\b', ' ', '\b')
				}
			}
			e.buf, e.size = e.buf[:0], 0
		case b < 0x20:
			// other control bytes are ignored
		case b < 0x80:
			echo = e.add(echo, rune(b))
		case b >= 0xC2 && b <= 0xF4:
			e.pend = append(e.pend[:0], b)
		}
	}
	return echo, "", false, false, nil
}

// Next returns an editor for the following field. It inherits a pending LF
// skip, so "user\r" followed by "\npass\r\n" works across Feed calls.
func (e *LineEditor) Next(echo bool, max int) *LineEditor {
	n := NewLineEditor(echo, max)
	n.skipLF = e.skipLF
	return n
}

// add appends r to the line if it fits, echoing it when enabled.
func (e *LineEditor) add(echo []byte, r rune) []byte {
	n := utf8.RuneLen(r)
	if n < 0 || e.size+n > e.max {
		return echo
	}
	e.buf = append(e.buf, r)
	e.size += n
	if e.echo {
		echo = utf8.AppendRune(echo, r)
	}
	return echo
}

func (e *LineEditor) reset() {
	e.buf, e.size, e.pend, e.esc = e.buf[:0], 0, e.pend[:0], escNone
}
