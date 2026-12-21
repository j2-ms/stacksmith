package filter

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestAllowlist(t *testing.T) {
	id := strings.Repeat("a", 64)
	for _, v := range []struct {
		method, path string
		ok           bool
	}{
		{"GET", "/v1.45/containers/json", true}, {"GET", "/containers/" + id + "/json?size=1", true}, {"GET", "/events", true}, {"HEAD", "/_ping", true}, {"GET", "/version", true},
		{"POST", "/containers/json", false}, {"POST", "/containers/create", false}, {"GET", "/containers/" + id + "/archive", false}, {"GET", "/containers/json/../json", false}, {"GET", "/containers%2Fjson", false}, {"GET", "/images/json", false}, {"GET", "/containers/name/json", false}} {
		called := false
		h := Handler{transport(func(r *http.Request) (*http.Response, error) {
			called = true
			if len(r.Header) != 0 || r.URL.Query().Has("size") {
				t.Fatal("passed request options")
			}
			data := `{"Id":"abc","Config":{"Env":["PRIVATE"],"Labels":{"other":"PRIVATE","traefik.enable":"true"}},"Args":["PRIVATE"],"Mounts":["PRIVATE"]}`
			if strings.HasSuffix(r.URL.Path, "containers/json") {
				data = "[" + data + "]"
			}
			return &http.Response{Body: io.NopCloser(strings.NewReader(data)), StatusCode: 200}, nil
		})}
		req := httptest.NewRequest(v.method, v.path, nil)
		req.Header.Set("Authorization", "PRIVATE")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if called != v.ok || v.ok != (w.Code == 200) || strings.Contains(w.Body.String(), "PRIVATE") {
			t.Errorf("%v: %v %v", v, w.Code, w.Body)
		}
		if v.ok && strings.Contains(v.path, id) && !strings.Contains(w.Body.String(), "traefik.enable") {
			t.Fatal("missing routing label")
		}
	}
}
