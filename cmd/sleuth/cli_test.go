package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseAcceptsFlagsAfterArguments(t *testing.T) {
	cases := []struct {
		args    []string
		wantPos []string
		wantEnv string
	}{
		{[]string{"-env", "e.yaml", "f.yaml"}, []string{"f.yaml"}, "e.yaml"},
		{[]string{"f.yaml", "-env", "e.yaml"}, []string{"f.yaml"}, "e.yaml"},
		{[]string{"a", "-env", "e.yaml", "b"}, []string{"a", "b"}, "e.yaml"},
		{[]string{"-env", "e.yaml", "--", "-odd-name.yaml"}, []string{"-odd-name.yaml"}, "e.yaml"},
	}
	for _, c := range cases {
		cl := newCLI("run", "sleuth run [flags] <flow.yaml>")
		env := cl.fs.String("env", "", "")
		pos, _, ok := cl.parse(c.args)
		if !ok || !reflect.DeepEqual(pos, c.wantPos) || *env != c.wantEnv {
			t.Errorf("%q: got pos %q env %q ok %v; want %q %q", c.args, pos, *env, ok, c.wantPos, c.wantEnv)
		}
	}
}

func TestParseHelpAndBadFlag(t *testing.T) {
	cl := newCLI("run", "sleuth run [flags] <flow.yaml>")
	if _, code, ok := cl.parse([]string{"-h"}); ok || code != 0 {
		t.Errorf("-h: code %d ok %v; want 0, false", code, ok)
	}
	cl = newCLI("run", "sleuth run [flags] <flow.yaml>")
	if _, code, ok := cl.parse([]string{"-nope", "f.yaml"}); ok || code != 2 {
		t.Errorf("unknown flag: code %d ok %v; want 2, false", code, ok)
	}
}

func TestCommandsAndHelpExitCodes(t *testing.T) {
	for args, want := range map[string]int{
		"--help":                   0,
		"help":                     0,
		"help run":                 0,
		"run -h":                   0,
		"bogus":                    2,
		"run":                      2,
		"run -parallel 0":          2,
		"coverage -min 101 x.json": 2,
	} {
		if got := run(strings.Fields(args)); got != want {
			t.Errorf("sleuth %s: exit %d, want %d", args, got, want)
		}
	}
}

func TestClosestCommand(t *testing.T) {
	for typed, want := range map[string]string{"rn": "run", "valdate": "validate", "cov": "coverage", "bogus": "", "x": ""} {
		if got := closestCommand(typed); got != want {
			t.Errorf("%q: got %q, want %q", typed, got, want)
		}
	}
}
