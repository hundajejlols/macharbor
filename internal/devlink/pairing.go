package devlink

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	codeLife  = 10 * time.Minute
	codeTries = 5

	codeFile  = "code.json"
	panelFile = "panel.json"
	lockFile  = "lock"
)

// ErrCode says that a code is mistyped, used, late or not open at all. The
// device does not tell which.
var ErrCode = errors.New("the code was not accepted")

// The letters and digits of a code, without the ones that look alike.
const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

const codeLen = 16 // 80 random bits

// NewCode returns a code such as K7QF-3MZD-9TWA-HP4X.
func NewCode() string {
	b := make([]byte, codeLen)
	_, _ = rand.Read(b) // never fails
	var s strings.Builder
	for i, v := range b {
		if i > 0 && i%4 == 0 {
			s.WriteByte('-')
		}
		s.WriteByte(alphabet[v%32])
	}
	return s.String()
}

// ParseCode reads a code as people type it.
func ParseCode(text string) ([]byte, error) {
	s := strings.NewReplacer("-", "", " ", "", "\t", "", "\n", "", "\r", "", "O", "0", "I", "1", "L", "1").Replace(strings.ToUpper(text))
	if len(s) != codeLen || strings.Trim(s, alphabet) != "" {
		return nil, ErrCode
	}
	return []byte(s), nil
}

// Side is who makes a proof.
type Side string

const (
	FromPanel  Side = "panel"
	FromDevice Side = "device"
)

// Proof shows that its maker knows the code and sees these two certificates.
// Somebody in the middle shows other certificates to both sides.
func Proof(code []byte, side Side, panel, device Print) []byte {
	m := hmac.New(sha256.New, code)
	fmt.Fprintf(m, "macharbor pairing 1\n%s\n%s\n%s\n", side, panel, device)
	return m.Sum(nil)
}

// State is what a device remembers about its panel. The service and the commands
// of its owner are different processes, so it lives in files.
type State struct {
	dir   string
	clock func() (boot string, up time.Duration, err error)
}

// OpenState uses the files in dir.
func OpenState(dir string) *State { return &State{dir: dir, clock: sinceStart} }

type openCode struct {
	Code  string        `json:"code"`
	Boot  string        `json:"boot"`
	Until time.Duration `json:"until"` // since the start of the device
	Wrong int           `json:"wrong"`
}

type panelRecord struct {
	Print string `json:"print"`
}

// OpenCode makes a new code. It replaces the one before.
func (s *State) OpenCode() (string, error) {
	text := NewCode()
	code, err := ParseCode(text)
	if err != nil {
		return "", err
	}
	return text, s.locked(func() error {
		boot, up, err := s.clock()
		if err != nil {
			return err
		}
		return s.save(codeFile, openCode{Code: string(code), Boot: boot, Until: up + codeLife})
	})
}

// Waiting reports whether a code is open.
func (s *State) Waiting() bool {
	_, ok := s.code()
	return ok
}

func (s *State) code() (openCode, bool) {
	var c openCode
	ok, err := s.load(codeFile, &c)
	boot, up, clockErr := s.clock()
	return c, ok && err == nil && clockErr == nil && len(c.Code) == codeLen && c.Wrong < codeTries && c.Boot == boot && up < c.Until
}

// Panel is the certificate of the paired panel.
func (s *State) Panel() (Print, bool, error) {
	var r panelRecord
	ok, err := s.load(panelFile, &r)
	if err != nil || !ok {
		return Print{}, false, err
	}
	p, err := parsePrint(r.Print)
	if err != nil {
		return Print{}, false, fmt.Errorf("%s: %w", panelFile, err)
	}
	return p, true, nil
}

// Accept pairs with the panel when its proof is right, and returns the proof of
// the device. The code is used up.
func (s *State) Accept(panel, device Print, proof []byte) (answer []byte, err error) {
	err = s.locked(func() error {
		c, ok := s.code()
		if !ok {
			return ErrCode
		}
		if !hmac.Equal(proof, Proof([]byte(c.Code), FromPanel, panel, device)) {
			c.Wrong++
			return errors.Join(ErrCode, s.save(codeFile, c))
		}
		// The code goes first: whatever fails after this, it cannot work twice.
		if err := s.remove(codeFile); err != nil {
			return err
		}
		if err := s.save(panelFile, panelRecord{Print: panel.String()}); err != nil {
			return err
		}
		answer = Proof([]byte(c.Code), FromDevice, panel, device)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return answer, nil
}

// Forget ends the pairing and closes an open code.
func (s *State) Forget() error {
	return s.locked(func() error { return errors.Join(s.remove(panelFile), s.remove(codeFile)) })
}

// ForgetPanel is Forget for a panel that leaves. Another one may have taken its
// place by now, and stays.
func (s *State) ForgetPanel(caller string) error {
	return s.locked(func() error {
		if p, ok, err := s.Panel(); err != nil || !ok || p.String() != caller {
			return err
		}
		return s.remove(panelFile)
	})
}

// Prepare makes the lock while the service starts, so that it is the one that
// owns the file.
func (s *State) Prepare() error { return s.locked(func() error { return nil }) }

func (s *State) remove(name string) error {
	if err := os.Remove(filepath.Join(s.dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return syncDir(s.dir)
}

func (s *State) save(name string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return write(filepath.Join(s.dir, name), b)
}

func (s *State) load(name string, v any) (bool, error) {
	b, err := os.ReadFile(filepath.Join(s.dir, name))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return false, fmt.Errorf("%s: %w", name, err)
	}
	return true, nil
}

// locked runs fn while no other process or connection changes the files.
func (s *State) locked(fn func() error) error {
	path := filepath.Join(s.dir, lockFile)
	// Root must not follow or give away what the service account has put there.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err == nil {
		err = giveToOwner(f, s.dir)
	} else if errors.Is(err, os.ErrExist) {
		f, err = os.OpenFile(path, os.O_RDWR|syscall.O_NOFOLLOW, 0)
	}
	if f != nil {
		defer f.Close() // releases the lock
	}
	if err != nil {
		return err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	return fn()
}
