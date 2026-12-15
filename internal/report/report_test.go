package report

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDefaultEvidencePathNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 12, 14, 19, 59, 5, 0, time.UTC)
	a := &Run{Flow: "login", RunID: "12345678", StartedAt: at}
	b := &Run{Flow: "login", RunID: "87654321", StartedAt: at} // same flow, same second

	pa := DefaultEvidencePath(dir, a)
	if want := filepath.Join(dir, "login-20261214T195905Z-12345678.json"); pa != want {
		t.Fatalf("got %s, want %s", pa, want)
	}
	os.WriteFile(pa, []byte("{}"), 0o644)
	if pb := DefaultEvidencePath(dir, b); pb == pa {
		t.Fatalf("a run with another id must not reuse %s", pa)
	}
	// a pinned run id repeated within the same second still gets its own file
	if again := DefaultEvidencePath(dir, a); again != filepath.Join(dir, "login-20261214T195905Z-12345678-2.json") {
		t.Fatalf("got %s", again)
	}
}

// A call that got no answer was never validated, so its contract line must not say "ok".
func TestContractWithoutResponseIsNotCheckedNotOK(t *testing.T) {
	req := &HTTPRequest{Method: "GET", URL: "http://localhost:1/health"}
	contract := func() *ContractResult { return &ContractResult{Source: "api", Operation: "GET /health", Mode: "fail"} }
	var b bytes.Buffer
	Print(&b, &Run{Flow: "t", Status: Failed, Steps: []Step{
		{ID: "down", Kind: "request", Status: Failed, ErrorKind: "infrastructure", Request: req, Contract: contract()},
		{ID: "up", Kind: "request", Status: Passed, Request: req, Response: &HTTPResponse{Status: 200}, Contract: contract()},
	}})
	out := b.String()
	if !strings.Contains(out, "contract api GET /health: not checked (no response)") {
		t.Errorf("the failed call should say not checked:\n%s", out)
	}
	if strings.Count(out, "contract api GET /health: ok") != 1 {
		t.Errorf("only the answered call should say ok:\n%s", out)
	}
}

// The summary and coverage must agree with the step line: an unanswered call checked nothing.
func TestUnansweredContractCallIsNotCountedOrCovered(t *testing.T) {
	r := &Run{Flow: "t", Status: Failed, Steps: []Step{{
		ID: "down", Kind: "request", Status: Failed, ErrorKind: "infrastructure",
		Request:  &HTTPRequest{Method: "GET", URL: "http://localhost:1/health"},
		Contract: &ContractResult{Source: "api", Operation: "GET /health", Mode: "fail"},
	}}}
	SummarizeDrift(r)
	AddCoverage(r, map[string][]string{"api": {"GET /health"}})
	if r.Drift.CallsChecked != 0 {
		t.Errorf("calls_checked = %d, want 0", r.Drift.CallsChecked)
	}
	if sc := r.Drift.Sources[0]; sc.Exercised != 0 {
		t.Errorf("GET /health should not count as exercised: %+v", sc)
	}
	var b bytes.Buffer
	Print(&b, r)
	if !strings.Contains(b.String(), "nothing was checked") {
		t.Errorf("the summary should say nothing was checked:\n%s", b.String())
	}
}

func TestCheckEvidenceFormat(t *testing.T) {
	for format, ok := range map[string]bool{"": true, EvidenceFormat: true, "sleuth-evidence/2": false, "other": false} {
		if err := CheckEvidenceFormat(format); (err == nil) != ok {
			t.Errorf("%q: err %v, want ok=%v", format, err, ok)
		}
	}
}
