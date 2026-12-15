package runner

import (
	"net/http"
	"strings"
)

// minCredential is the shortest header credential that is masked. Real tokens are far longer;
// masking a short cookie value ("en", "true") would mangle unrelated text everywhere it appears.
const minCredential = 8

// tokenHeaders carry a credential as their whole value.
var tokenHeaders = map[string]bool{
	"X-Api-Key":      true,
	"Api-Key":        true,
	"X-Auth-Token":   true,
	"X-Access-Token": true,
}

// credentialValues returns the credentials a header carries: the token after the scheme of an
// Authorization header, each cookie value, or a token header's whole value. Values obtained at
// run time (a session cookie, a bearer token from a login) are not declared under secrets:,
// so without this they would be written in clear to the evidence.
func credentialValues(name, value string) []string {
	var out []string
	add := func(v string) {
		if v = strings.TrimSpace(v); len(v) >= minCredential {
			out = append(out, v)
		}
	}
	switch name = http.CanonicalHeaderKey(name); {
	case name == "Authorization" || name == "Proxy-Authorization":
		// keep the scheme readable ("Bearer ***"); a value with no scheme is all credential
		if _, cred, ok := strings.Cut(strings.TrimSpace(value), " "); ok {
			add(cred)
		} else {
			add(value)
		}
	case name == "Cookie":
		for _, c := range strings.Split(value, ";") {
			if _, v, ok := strings.Cut(c, "="); ok {
				add(v)
			}
		}
	case name == "Set-Cookie":
		pair, _, _ := strings.Cut(value, ";")
		if _, v, ok := strings.Cut(pair, "="); ok {
			add(v)
		}
	case tokenHeaders[name]:
		add(value)
	}
	return out
}

// maskCredentials adds the credentials in headers to the run's masked values.
func (c *Context) maskCredentials(h http.Header) {
	for name, vals := range h {
		for _, v := range vals {
			c.sec.Add(credentialValues(name, v)...)
		}
	}
}
