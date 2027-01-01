package devlink

import (
	"bytes"
	"crypto/x509"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var (
	panelA = PrintOf([]byte("panel a"))
	panelB = PrintOf([]byte("panel b"))
	device = PrintOf([]byte("device"))
)

// testClock is how long the device has been on, and since which start.
type testClock struct {
	boot string
	up   time.Duration
}

func newState(t *testing.T) (*State, *testClock) {
	c := &testClock{boot: "first", up: time.Minute}
	st := OpenState(t.TempDir())
	st.clock = func() (string, time.Duration, error) { return c.boot, c.up, nil }
	return st, c
}

func mustCode(t *testing.T, st *State) []byte {
	t.Helper()
	text, err := st.OpenCode()
	if err != nil {
		t.Fatal(err)
	}
	code, err := ParseCode(text)
	if err != nil {
		t.Fatal(err)
	}
	return code
}

func paired(t *testing.T, st *State) (Print, bool) {
	t.Helper()
	p, ok, err := st.Panel()
	if err != nil {
		t.Fatal(err)
	}
	return p, ok
}

func TestIdentityStaysAndDoesNotExpire(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	a, err := Identity(dir)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Identity(dir)
	if err != nil || PrintOf(a.Certificate[0]) != PrintOf(b.Certificate[0]) {
		t.Errorf("another certificate on the second start: %v", err)
	}
	// A Raspberry Pi has no clock of its own and may start in the past.
	x, err := x509.ParseCertificate(a.Certificate[0])
	if err != nil || x.NotBefore.Year() > 1970 || x.NotAfter.Year() < 2100 {
		t.Errorf("valid from %v to %v, %v", x.NotBefore, x.NotAfter, err)
	}
	for name, want := range map[string]os.FileMode{"": 0o700, "identity.pem": 0o600} {
		if fi, err := os.Stat(filepath.Join(dir, name)); err != nil || fi.Mode().Perm() != want {
			t.Errorf("%q: %v %v", name, fi.Mode(), err)
		}
	}
}

func TestDamagedIdentityIsNotReplaced(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "identity.pem"), []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Identity(dir); err == nil {
		t.Error("a new identity would break the pairing without a word")
	}
}

func TestCodeIsReadAsPeopleTypeIt(t *testing.T) {
	text := NewCode()
	if len(text) != 19 || strings.Count(text, "-") != 3 || text == NewCode() {
		t.Fatal(text)
	}
	want, err := ParseCode(text)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseCode(" " + strings.ToLower(strings.ReplaceAll(text, "-", " ")) + "\n")
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("%q %q %v", got, want, err)
	}
	a, _ := ParseCode("0110-AAAA-AAAA-AAAA")
	b, err := ParseCode("OIlo-aaaa-aaaa-aaaa")
	if err != nil || !bytes.Equal(a, b) {
		t.Errorf("O, I and L: %q %q %v", a, b, err)
	}
	for _, bad := range []string{"", "ABCD", "ABCD-ABCD-ABCD-ABC!", "ABCD-ABCD-ABCD-ABCDE", "ABCD-ABCD-ABCD-ABCé"} {
		if _, err := ParseCode(bad); !errors.Is(err, ErrCode) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestProofNamesSideAndBothCertificates(t *testing.T) {
	code := []byte("0123456789ABCDEF")
	seen := map[string]bool{}
	for _, p := range [][]byte{
		Proof(code, FromPanel, panelA, device), Proof(code, FromDevice, panelA, device),
		Proof(code, FromPanel, panelB, device), Proof(code, FromPanel, panelA, panelB),
		Proof([]byte("0123456789ABCDEG"), FromPanel, panelA, device),
	} {
		if seen[string(p)] {
			t.Error("two different cases have the same proof")
		}
		seen[string(p)] = true
	}
}

func TestAcceptWorksOnceAndIsRemembered(t *testing.T) {
	st, _ := newState(t)
	if _, ok := paired(t, st); ok || st.Waiting() {
		t.Error("new, but paired or waiting")
	}
	code := mustCode(t, st)
	if !st.Waiting() {
		t.Error("not waiting")
	}
	proof := Proof(code, FromPanel, panelA, device)
	answer, err := st.Accept(panelA, device, proof)
	if err != nil || !bytes.Equal(answer, Proof(code, FromDevice, panelA, device)) {
		t.Fatal(err)
	}
	if p, ok := paired(t, OpenState(st.dir)); !ok || p != panelA {
		t.Error("not remembered")
	}
	if _, err := st.Accept(panelA, device, proof); !errors.Is(err, ErrCode) || st.Waiting() {
		t.Errorf("the code worked twice: %v", err)
	}
	if err := st.Forget(); err != nil {
		t.Fatal(err)
	}
	if _, ok := paired(t, st); ok {
		t.Error("still paired")
	}
	if err := st.Forget(); err != nil {
		t.Error("forget twice:", err)
	}
}

func TestProofOfTheOtherSideIsRefused(t *testing.T) {
	st, _ := newState(t)
	code := mustCode(t, st)
	if _, err := st.Accept(panelA, device, Proof(code, FromDevice, panelA, device)); !errors.Is(err, ErrCode) {
		t.Error(err)
	}
}

func TestFiveWrongTriesCloseTheCode(t *testing.T) {
	st, _ := newState(t)
	code := mustCode(t, st)
	good := Proof(code, FromPanel, panelA, device)
	for i := range 5 {
		if !st.Waiting() {
			t.Fatalf("closed after %d", i)
		}
		// The same proof with another certificate, as somebody in the middle has.
		if _, err := st.Accept(panelB, device, good); !errors.Is(err, ErrCode) {
			t.Fatal(err)
		}
	}
	if _, err := st.Accept(panelA, device, good); !errors.Is(err, ErrCode) || st.Waiting() {
		t.Error("still open", err)
	}
}

func TestLateCodeAndCodeFromBeforeARestart(t *testing.T) {
	for name, now := range map[string]testClock{"late": {"first", 11*time.Minute + time.Second}, "restart": {"second", time.Minute}} {
		st, clock := newState(t)
		code := mustCode(t, st)
		*clock = now
		if _, err := st.Accept(panelA, device, Proof(code, FromPanel, panelA, device)); !errors.Is(err, ErrCode) || st.Waiting() {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestOnlyTheNewestCodeWorks(t *testing.T) {
	st, _ := newState(t)
	old := mustCode(t, st)
	code := mustCode(t, st)
	if _, err := st.Accept(panelA, device, Proof(old, FromPanel, panelA, device)); !errors.Is(err, ErrCode) {
		t.Error(err)
	}
	if _, err := st.Accept(panelA, device, Proof(code, FromPanel, panelA, device)); err != nil {
		t.Error(err)
	}
	// The first panel stays until another one is really paired.
	code = mustCode(t, st)
	if p, _ := paired(t, st); p != panelA {
		t.Error("an open code must not unpair")
	}
	if _, err := st.Accept(panelB, device, Proof(code, FromPanel, panelB, device)); err != nil {
		t.Error(err)
	}
	if p, _ := paired(t, st); p != panelB {
		t.Error("not replaced")
	}
}

// The right time arrives from the network after the start of a Raspberry Pi.
func TestTheRealClockCountsTimeSinceTheStart(t *testing.T) {
	boot, a, err := sinceStart()
	if err != nil || boot == "" {
		t.Fatal(boot, err)
	}
	time.Sleep(20 * time.Millisecond)
	again, b, err := sinceStart()
	if err != nil || again != boot || b <= a || b-a > time.Minute {
		t.Error(again, a, b, err)
	}
}

func TestLockIsNotALinkToAnotherFile(t *testing.T) {
	st, _ := newState(t)
	target := filepath.Join(t.TempDir(), "other")
	if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(st.dir, lockFile)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.OpenCode(); err == nil {
		t.Error("root would follow a link that the service account has made")
	}
}

func TestOnlyThePairedPanelCanEndThePairing(t *testing.T) {
	st, _ := newState(t)
	code := mustCode(t, st)
	if _, err := st.Accept(panelB, device, Proof(code, FromPanel, panelB, device)); err != nil {
		t.Fatal(err)
	}
	// Panel A was let in before B took its place.
	if err := st.ForgetPanel(panelA.String()); err != nil {
		t.Fatal(err)
	}
	if p, ok := paired(t, st); !ok || p != panelB {
		t.Error("the old panel has ended the pairing of the new one")
	}
	if err := st.ForgetPanel(panelB.String()); err != nil {
		t.Fatal(err)
	}
	if _, ok := paired(t, st); ok {
		t.Error("still paired")
	}
}

func TestManyPanelsAtOnceGetOnePairing(t *testing.T) {
	st, _ := newState(t)
	code := mustCode(t, st)
	done := make(chan error)
	for range 20 {
		go func() {
			_, err := st.Accept(panelA, device, Proof(code, FromPanel, panelA, device))
			done <- err
		}()
	}
	good := 0
	for range 20 {
		if err := <-done; err == nil {
			good++
		} else if !errors.Is(err, ErrCode) {
			t.Error(err)
		}
	}
	if good != 1 {
		t.Error(good, "pairings with one code")
	}
}

func TestDamagedPanelFileIsAnError(t *testing.T) {
	st, _ := newState(t)
	if err := os.WriteFile(filepath.Join(st.dir, panelFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.Panel(); ok || err == nil {
		t.Error("damaged, but", ok, err)
	}
}

func TestFilesArePrivateAndErrorsDoNotTellTheCode(t *testing.T) {
	st, _ := newState(t)
	code := mustCode(t, st)
	fi, err := os.Stat(filepath.Join(st.dir, codeFile))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Error(fi, err)
	}
	_, err = st.Accept(panelA, device, nil)
	if err == nil || strings.Contains(err.Error(), string(code)) {
		t.Error(err)
	}
	_, err = ParseCode(string(code) + "X")
	if err == nil || strings.Contains(err.Error(), string(code)) {
		t.Error(err)
	}
}
