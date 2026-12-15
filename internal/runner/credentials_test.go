package runner

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/ruth-tirusew/sleuth/internal/flow"
	"github.com/ruth-tirusew/sleuth/internal/report"
)

func TestCredentialValues(t *testing.T) {
	cases := []struct {
		name, value string
		want        []string
	}{
		{"Authorization", "Bearer abcdefgh123", []string{"abcdefgh123"}},
		{"authorization", "Basic dXNlcjpwYXNzd29yZA==", []string{"dXNlcjpwYXNzd29yZA=="}},
		{"Authorization", "0123456789abcdef", []string{"0123456789abcdef"}}, // no scheme: all credential
		{"Authorization", "Bearer short", nil},                              // too short to mask safely
		{"Cookie", "sid=0123456789abcdef; lang=en", []string{"0123456789abcdef"}},
		{"Set-Cookie", "mq_access_token=eyJhbGciOiJI.payload.sig; Path=/; HttpOnly", []string{"eyJhbGciOiJI.payload.sig"}},
		{"X-Api-Key", "k-0123456789", []string{"k-0123456789"}},
		{"Content-Type", "application/json; charset=utf-8", nil},
	}
	for _, c := range cases {
		if got := credentialValues(c.name, c.value); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %q: got %q, want %q", c.name, c.value, got, c.want)
		}
	}
}

// A token obtained during the run (a session cookie, a bearer token from a login) is not a
// declared secret, but must not reach the evidence in clear, wherever it appears.
func TestRuntimeCredentialsAreMaskedInEvidence(t *testing.T) {
	const bearer = "tok-0123456789abcdef"
	const session = "sess-fedcba9876543210"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: session, HttpOnly: true})
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"token":"` + bearer + `"}`))
		case "/me":
			if r.Header.Get("Authorization") != "Bearer "+bearer || !strings.Contains(r.Header.Get("Cookie"), session) {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	p := dir + "/f.yaml"
	os.WriteFile(p, []byte(`
version: 1
name: creds
nodes:
  - id: login
    request:
      method: POST
      url: "{{ .env.base }}/login"
      extract: {token: body.token, cookie: headers.set-cookie}
  - id: me
    request:
      url: "{{ .env.base }}/me"
      headers:
        Authorization: "Bearer {{ .nodes.login.out.token }}"
        Cookie: "{{ .nodes.login.out.cookie }}"
  - id: me_ok
    assert:
      - {path: nodes.me.response.status, equals: 200}
`), 0o644)
	f, err := flow.Load(p)
	if err != nil {
		t.Fatal(err)
	}
	r, masked, err := Run(f, &EnvConfig{Vars: map[string]string{"base": srv.URL}}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != report.Passed {
		t.Fatalf("the flow should pass (masking must not change what is sent): %+v", r.Steps)
	}
	out := dir + "/evidence.json"
	if err := report.WriteJSON(out, r, masked); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(out)
	for _, v := range []string{bearer, session} {
		if strings.Contains(string(b), v) {
			t.Errorf("%q is in the evidence in clear", v)
		}
	}
	var ev report.Run
	json.Unmarshal(b, &ev)
	if got := step(&ev, "me").Request.Headers["Authorization"]; got != "Bearer ***" {
		t.Errorf("Authorization should read Bearer ***, got %q", got)
	}
}
