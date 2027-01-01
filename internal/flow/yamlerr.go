package flow

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/ruth-tirusew/sleuth/internal/suggest"
)

// sections are the flow-file types yaml decodes itself (with unknown fields rejected), by Go
// type name, with the name a flow author knows them by. Types with their own UnmarshalYAML
// (Param, Contract, Check) report unknown keys through unknownKeys instead.
var sections = map[string]struct {
	name string
	typ  reflect.Type
}{
	"Flow":      {"the flow", reflect.TypeOf(Flow{})},
	"Node":      {"a node", reflect.TypeOf(Node{})},
	"Request":   {"request", reflect.TypeOf(Request{})},
	"Poll":      {"poll", reflect.TypeOf(Poll{})},
	"Backoff":   {"poll.backoff", reflect.TypeOf(Backoff{})},
	"DB":        {"db", reflect.TypeOf(DB{})},
	"Event":     {"event", reflect.TypeOf(Event{})},
	"Transform": {"transform", reflect.TypeOf(Transform{})},
}

var unknownFieldRe = regexp.MustCompile(`^line (\d+): field (.+) not found in type flow\.(\w+)$`)

// readableYAMLError rewrites yaml's "field urll not found in type flow.Request" as
// `unknown field "urll" in request (did you mean "url"?)`. Other errors pass through unchanged.
func readableYAMLError(err error) error {
	var te *yaml.TypeError
	if !errors.As(err, &te) {
		return err
	}
	lines := make([]string, len(te.Errors))
	for i, e := range te.Errors {
		m := unknownFieldRe.FindStringSubmatch(e)
		sec, known := sections[safeIndex(m, 3)]
		if !known {
			lines[i] = e
			continue
		}
		lines[i] = fmt.Sprintf("line %s: unknown field %q in %s", m[1], m[2], sec.name)
		if s := suggest.Closest(m[2], yamlFields(sec.typ)); s != "" {
			lines[i] += fmt.Sprintf(" (did you mean %q?)", s)
		}
	}
	if len(lines) == 1 {
		return errors.New(lines[0])
	}
	return errors.New("\n  " + strings.Join(lines, "\n  "))
}

func safeIndex(m []string, i int) string {
	if i < len(m) {
		return m[i]
	}
	return ""
}

// yamlFields lists the keys a struct accepts in a flow file, by its yaml tags.
func yamlFields(t reflect.Type) []string {
	var out []string
	for i := 0; i < t.NumField(); i++ {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("yaml"), ",")
		if name != "" && name != "-" && name != "kind" { // kind: is only parsed to reject it
			out = append(out, name)
		}
	}
	return out
}

// unknownKeys rejects every key of mapping n that struct type t does not accept, naming the
// section as a flow author knows it and suggesting the closest key. It returns a
// *yaml.TypeError, which yaml collects with the file's other errors instead of stopping the
// decode there, so one run reports every typo. Merge keys (<<) are expanded first.
func unknownKeys(n *yaml.Node, t reflect.Type, section string) error {
	fields := yamlFields(t)
	var lines []string
	for _, e := range mappingEntries(n, 0) {
		if contains(fields, e.key.Value) {
			continue
		}
		msg := fmt.Sprintf("line %d: unknown field %q in %s", e.key.Line, e.key.Value, section)
		if s := suggest.Closest(e.key.Value, fields); s != "" {
			msg += fmt.Sprintf(" (did you mean %q?)", s)
		}
		lines = append(lines, msg)
	}
	if len(lines) == 0 {
		return nil
	}
	return &yaml.TypeError{Errors: lines}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
