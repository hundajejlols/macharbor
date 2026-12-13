package consolelogin

import "testing"

// feedAll feeds each chunk and returns the final line, concatenated echo, and flags.
func feedAll(e *LineEditor, chunks ...string) (echo, line string, done, abort bool, rest string) {
	for _, c := range chunks {
		var ec []byte
		var r []byte
		var l string
		ec, l, done, abort, r = e.Feed([]byte(c))
		echo += string(ec)
		if done || abort {
			return echo, l, done, abort, string(r)
		}
	}
	return echo, "", false, false, ""
}

func TestLineEditorBasic(t *testing.T) {
	echo, line, done, abort, rest := feedAll(NewLineEditor(true, 64), "root\r")
	if !done || abort || line != "root" || echo != "root\r\n" || rest != "" {
		t.Fatalf("echo=%q line=%q done=%v abort=%v rest=%q", echo, line, done, abort, rest)
	}
	_, line, done, _, _ = feedAll(NewLineEditor(true, 64), "bob\n")
	if !done || line != "bob" {
		t.Fatalf("LF: line=%q done=%v", line, done)
	}
}

func TestLineEditorNoEcho(t *testing.T) {
	echo, line, done, _, _ := feedAll(NewLineEditor(false, 64), "s3cret\r")
	if !done || line != "s3cret" || echo != "\r\n" {
		t.Fatalf("echo=%q line=%q done=%v", echo, line, done)
	}
	// Backspace and Ctrl-U must not echo either.
	echo, line, _, _, _ = feedAll(NewLineEditor(false, 64), "abc\x7f\x15xy\r")
	if line != "xy" || echo != "\r\n" {
		t.Fatalf("echo=%q line=%q", echo, line)
	}
}

func TestLineEditorBackspace(t *testing.T) {
	echo, line, _, _, _ := feedAll(NewLineEditor(true, 64), "abc\x7f\x08d\r")
	if line != "ad" || echo != "abc\b \b\b \bd\r\n" {
		t.Fatalf("echo=%q line=%q", echo, line)
	}
	// Backspace on an empty line does nothing and echoes nothing.
	echo, line, _, _, _ = feedAll(NewLineEditor(true, 64), "\x7f\r")
	if line != "" || echo != "\r\n" {
		t.Fatalf("echo=%q line=%q", echo, line)
	}
}

func TestLineEditorUTF8Backspace(t *testing.T) {
	echo, line, _, _, _ := feedAll(NewLineEditor(true, 64), "naïveté\x7f\x7f\r")
	if line != "naïve" {
		t.Fatalf("line=%q", line)
	}
	if echo != "naïveté\b \b\b \b\r\n" {
		t.Fatalf("echo=%q", echo)
	}
}

func TestLineEditorCtrlU(t *testing.T) {
	echo, line, _, _, _ := feedAll(NewLineEditor(true, 64), "crè\x15ok\r")
	if line != "ok" || echo != "crè\b \b\b \b\b \bok\r\n" {
		t.Fatalf("echo=%q line=%q", echo, line)
	}
}

func TestLineEditorCtrlC(t *testing.T) {
	echo, line, done, abort, _ := feedAll(NewLineEditor(true, 64), "abc\x03")
	if !abort || done || line != "" || echo != "abc^C\r\n" {
		t.Fatalf("echo=%q line=%q done=%v abort=%v", echo, line, done, abort)
	}
	echo, _, _, abort, _ = feedAll(NewLineEditor(false, 64), "abc\x03")
	if !abort || echo != "^C\r\n" {
		t.Fatalf("no-echo: echo=%q abort=%v", echo, abort)
	}
}

func TestLineEditorIgnoresEscapes(t *testing.T) {
	echo, line, done, _, _ := feedAll(NewLineEditor(true, 64), "ab\x1b[Dc\r")
	if !done || line != "abc" || echo != "abc\r\n" {
		t.Fatalf("echo=%q line=%q", echo, line)
	}
	// Parameterised CSI (Delete key, modified arrows) and SS3 sequences.
	_, line, _, _, _ = feedAll(NewLineEditor(true, 64), "a\x1b[3~b\x1b[1;5Cc\x1bOPd\r")
	if line != "abcd" {
		t.Fatalf("line=%q", line)
	}
	// A lone ESC followed by a printable byte: the sequence swallows nothing else.
	_, line, _, _, _ = feedAll(NewLineEditor(true, 64), "a\x1bOAb\r")
	if line != "ab" {
		t.Fatalf("line=%q", line)
	}
	// Other control bytes are ignored.
	_, line, _, _, _ = feedAll(NewLineEditor(true, 64), "a\x00\x01\x02\x04\tb\r")
	if line != "ab" {
		t.Fatalf("line=%q", line)
	}
}

func TestLineEditorMax(t *testing.T) {
	echo, line, _, _, _ := feedAll(NewLineEditor(true, 4), "abcdefg\r")
	if line != "abcd" || echo != "abcd\r\n" {
		t.Fatalf("echo=%q line=%q", echo, line)
	}
	// A multi-byte rune that would cross the limit is dropped whole.
	_, line, _, _, _ = feedAll(NewLineEditor(true, 4), "abé\r") // a b é(2) = 4 bytes: fits
	if line != "abé" {
		t.Fatalf("line=%q", line)
	}
	_, line, _, _, _ = feedAll(NewLineEditor(true, 4), "abcé\r")
	if line != "abc" {
		t.Fatalf("line=%q", line)
	}
}

func TestLineEditorRest(t *testing.T) {
	_, line, done, _, rest := feedAll(NewLineEditor(true, 64), "user\rpass")
	if !done || line != "user" || rest != "pass" {
		t.Fatalf("line=%q done=%v rest=%q", line, done, rest)
	}
	// CRLF counts as one Enter: the LF is dropped from rest.
	_, line, _, _, rest = feedAll(NewLineEditor(true, 64), "user\r\npass")
	if line != "user" || rest != "pass" {
		t.Fatalf("line=%q rest=%q", line, rest)
	}
}

func TestLineEditorSplitInput(t *testing.T) {
	// Split ESC sequence.
	_, line, done, _, _ := feedAll(NewLineEditor(true, 64), "a\x1b", "[", "D", "b\r")
	if !done || line != "ab" {
		t.Fatalf("esc split: line=%q done=%v", line, done)
	}
	// Split SS3.
	_, line, _, _, _ = feedAll(NewLineEditor(true, 64), "a\x1b", "O", "Pb\r")
	if line != "ab" {
		t.Fatalf("ss3 split: line=%q", line)
	}
	// Split UTF-8 rune: é = C3 A9.
	echo, line, _, _, _ := feedAll(NewLineEditor(true, 64), "a\xc3", "\xa9\r")
	if line != "aé" || echo != "aé\r\n" {
		t.Fatalf("utf8 split: echo=%q line=%q", echo, line)
	}
	// Backspace after a split rune removes the whole rune.
	_, line, _, _, _ = feedAll(NewLineEditor(true, 64), "a\xc3", "\xa9", "\x7f\r")
	if line != "a" {
		t.Fatalf("utf8 split backspace: line=%q", line)
	}
}

func TestLineEditorInvalidUTF8(t *testing.T) {
	// Stray continuation or invalid bytes must not corrupt the line or panic.
	_, line, done, _, _ := feedAll(NewLineEditor(true, 64), "a\xffb\x80\xc5x\r")
	if !done || line != "abx" {
		t.Fatalf("line=%q done=%v", line, done)
	}
}

func TestLineEditorCRLFChain(t *testing.T) {
	// Same chunk: LF stripped from rest, password editor gets "p\r\n".
	u := NewLineEditor(true, 64)
	_, user, done, _, rest := feedAll(u, "u\r\np\r\n")
	if !done || user != "u" || string(rest) != "p\r\n" {
		t.Fatalf("user=%q rest=%q", user, rest)
	}
	_, pw, done, _, rest := feedAll(u.Next(false, 64), string(rest))
	if !done || pw != "p" || len(rest) != 0 {
		t.Fatalf("pw=%q rest=%q", pw, rest)
	}
	// Split: "u\r" then "\np\r\n".
	u = NewLineEditor(true, 64)
	_, user, done, _, rest = feedAll(u, "u\r")
	if !done || user != "u" || len(rest) != 0 {
		t.Fatalf("user=%q rest=%q", user, rest)
	}
	_, pw, done, _, _ = feedAll(u.Next(false, 64), "\np\r\n")
	if !done || pw != "p" {
		t.Fatalf("split pw=%q done=%v", pw, done)
	}
	// Same editor reused across fields.
	e := NewLineEditor(true, 64)
	_, _, _, _, _ = feedAll(e, "u\r")
	_, pw, done, _, _ = feedAll(e, "\np\r")
	if !done || pw != "p" {
		t.Fatalf("reuse pw=%q", pw)
	}
	// A lone LF as Enter still submits and does not swallow the next LF.
	u = NewLineEditor(true, 64)
	_, user, done, _, rest = feedAll(u, "u\n")
	if !done || user != "u" {
		t.Fatal("lone LF must submit")
	}
	_, pw, done, _, _ = feedAll(u.Next(false, 64), "\n")
	if !done || pw != "" {
		t.Fatalf("empty line after LF: pw=%q done=%v", pw, done)
	}
}
