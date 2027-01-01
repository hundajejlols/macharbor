package devlink

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"
)

// PairPath is where a panel sends its proof, and ends the pairing.
const PairPath = "/v1/pair"

type proofBody struct {
	Proof []byte `json:"proof"`
}

var errStranger = errors.New("not the paired panel")

// ServerTLS lets in the paired panel, and everybody with a certificate while a
// code is open. Guard decides what they may do.
func ServerTLS(cert tls.Certificate, st *State) *tls.Config {
	return &tls.Config{
		MinVersion:             tls.VersionTLS13,
		Certificates:           []tls.Certificate{cert},
		ClientAuth:             tls.RequireAnyClientCert, // compared below; there is no authority to ask
		SessionTicketsDisabled: true,
		NextProtos:             []string{"http/1.1"},
		VerifyConnection: func(cs tls.ConnectionState) error {
			if st.Trusts(peerOf(&cs).String()) || st.Waiting() {
				return nil
			}
			return errStranger
		},
	}
}

func peerOf(cs *tls.ConnectionState) Print {
	if cs == nil || len(cs.PeerCertificates) == 0 {
		return Print{}
	}
	return PrintOf(cs.PeerCertificates[0].Raw)
}

// Caller is the fingerprint of the certificate that the caller of r has shown.
func Caller(r *http.Request) string { return peerOf(r.TLS).String() }

// Trusts reports whether caller is the paired panel.
func (s *State) Trusts(caller string) bool {
	p, ok, err := s.Panel()
	if err != nil {
		slog.Error("read the pairing", "err", err)
	}
	return ok && caller == p.String()
}

// Guard passes requests of the paired panel on to next. It asks for every
// request, because a connection can outlive the pairing.
func Guard(st *State, device Print, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == PairPath && r.Method == http.MethodPost {
			accept(st, device, w, r)
			return
		}
		if !st.Trusts(Caller(r)) {
			refuse(w)
			return
		}
		if r.URL.Path == PairPath && r.Method == http.MethodDelete {
			if err := st.ForgetPanel(Caller(r)); err != nil {
				slog.Error("end the pairing", "err", err)
				http.Error(w, "the pairing could not be ended", http.StatusInternalServerError)
				return
			}
			slog.Info("The panel ended the pairing")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func refuse(w http.ResponseWriter) {
	w.Header().Set("Connection", "close")
	http.Error(w, "not allowed", http.StatusForbidden)
}

// bodyTimeout is for the few bytes of a proof from somebody still unknown.
var bodyTimeout = 10 * time.Second

func accept(st *State, device Print, w http.ResponseWriter, r *http.Request) {
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(bodyTimeout))
	w.Header().Set("Connection", "close")
	var body proofBody
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil {
		http.Error(w, "invalid data", http.StatusBadRequest)
		return
	}
	answer, err := st.Accept(peerOf(r.TLS), device, body.Proof)
	if err != nil {
		slog.Warn("A panel tried to pair", "from", r.RemoteAddr, "err", err)
		refuse(w)
		return
	}
	slog.Info("Paired with a panel", "from", r.RemoteAddr)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(proofBody{Proof: answer})
}
