package update

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLatestWhenTheAPIHasHadEnough(t *testing.T) {
	to := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		http.Redirect(w, r, to, http.StatusFound)
	}))
	defer srv.Close()
	for _, tt := range []struct{ to, tag string }{
		{ReleasePagePrefix + "tag/v1.2.3", "v1.2.3"},
		{ReleasePagePrefix + "tag/v1.2.3-rc.1", ""},
		{"https://example.com/tag/v1.2.3", ""},
		{ReleasePagePrefix, ""},
	} {
		to = tt.to
		rel, err := fetchLatest(t.Context(), srv.Client(), srv.URL+"/api", srv.URL+"/page", "v1.0.0")
		if rel.Tag != tt.tag || (err == nil) != (tt.tag != "") || err == nil && rel.URL != tt.to {
			t.Errorf("%s: %+v %v", tt.to, rel, err)
		}
	}
}
