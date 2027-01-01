// Package flow defines the flow spec and turns it into an ordered DAG.
package flow

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"text/template"
	"text/template/parse"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	KindRequest   = "request"
	KindAssertion = "assertion"
	KindTransform = "transform"
	KindPoll      = "poll"
	KindDB        = "db"
	KindEvent     = "event"
	// KindFlow runs another flow file as one node: params in, outputs out, internals hidden.
	KindFlow = "flow"

	// MaxSubflowDepth bounds how deeply flows may include flows.
	MaxSubflowDepth = 8
)

type Flow struct {
	Version     int    `yaml:"version" json:"version"`
	Name        string `yaml:"name" json:"name"`
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
	Nodes       []Node `yaml:"nodes" json:"nodes"`
	// Finally are cleanup nodes. They run after every main node has finished, in dependency order
	// and one at a time, whether the main nodes passed or not, and are reported as cleanup steps.
	// A cleanup node may read main nodes (nodes.<id>) and earlier cleanup nodes; a main node
	// cannot read a cleanup node. One whose dependencies did not pass is skipped: there is
	// nothing to clean up. Cleanup is API-only (request, poll on a request, transform).
	Finally []Node `yaml:"finally,omitempty" json:"finally,omitempty"`
	// Params are the inputs a flow takes when another flow runs it as a subflow. A param with a
	// default is optional; the others are required.
	Params []Param `yaml:"params,omitempty" json:"params,omitempty"`
	// Outputs are what a subflow hands back to its caller, as nodes.<id>.out.<name>. Values are
	// templates, evaluated once every node has finished.
	Outputs map[string]any `yaml:"outputs,omitempty" json:"outputs,omitempty"`

	// Files lists every file this flow was loaded from: itself first, then its subflows. Set by Load.
	Files []string `yaml:"-" json:"-"`
}

// Param declares one input of a flow. In YAML it is either a bare name or
// {name: x, default: y}.
type Param struct {
	Name       string `yaml:"name" json:"name"`
	Default    any    `yaml:"default,omitempty" json:"default,omitempty"`
	HasDefault bool   `yaml:"-" json:"-"`
}

func (p *Param) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		p.Name = n.Value
		return nil
	}
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: a param is a name or a {name, default} mapping", n.Line)
	}
	if err := unknownKeys(n, reflect.TypeOf(Param{}), "a param"); err != nil {
		return err
	}
	for _, e := range mappingEntries(n, 0) {
		switch e.key.Value {
		case "name":
			p.Name = e.val.Value
		case "default":
			p.HasDefault = true
			if err := e.val.Decode(&p.Default); err != nil {
				return err
			}
		}
	}
	return nil
}

type Node struct {
	ID string `yaml:"id" json:"id"`
	// Kind is not written in a flow file: Validate sets it from the node's body key
	// (request, poll, db, event, transform or flow; assert alone makes an assertion).
	Kind string `yaml:"-" json:"kind"`
	// LegacyKind catches a `kind:` key so the error can say what to write instead.
	LegacyKind string     `yaml:"kind,omitempty" json:"-"`
	Needs      []string   `yaml:"needs,omitempty" json:"needs,omitempty"`
	Request    *Request   `yaml:"request,omitempty" json:"request,omitempty"`
	Assert     []Check    `yaml:"assert,omitempty" json:"assert,omitempty"`
	Transform  *Transform `yaml:"transform,omitempty" json:"transform,omitempty"`
	Poll       *Poll      `yaml:"poll,omitempty" json:"poll,omitempty"`
	DB         *DB        `yaml:"db,omitempty" json:"db,omitempty"`
	Event      *Event     `yaml:"event,omitempty" json:"event,omitempty"`
	// Contract (request nodes only) validates the call against a published OpenAPI document.
	Contract *Contract `yaml:"contract,omitempty" json:"contract,omitempty"`
	// Flow (flow nodes only) is the path of another flow file, relative to this one. Params are
	// the values it is called with; strings may contain templates.
	Flow   string         `yaml:"flow,omitempty" json:"flow,omitempty"`
	Params map[string]any `yaml:"params,omitempty" json:"params,omitempty"`
	// Sub is the loaded subflow, set by Load.
	Sub *Flow `yaml:"-" json:"-"`
}

// Contract binds a request node to a named source from the env file's `contracts:` map.
// Shorthand: `contract: api`.
type Contract struct {
	Source string `yaml:"source" json:"source"`
	// OnViolation is "fail" (default) or "warn" (record evidence, don't fail the step).
	OnViolation string `yaml:"on_violation,omitempty" json:"on_violation,omitempty"`
	// DeferResponse is set by the runner, never by a flow: response violations are recorded
	// but left for the caller to judge (a poll judges only the attempt that satisfied it).
	// Request-side violations still stop the request before it is sent.
	DeferResponse bool `yaml:"-" json:"-"`
}

func (c *Contract) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		c.Source = n.Value
		return nil
	}
	if err := unknownKeys(n, reflect.TypeOf(Contract{}), "contract"); err != nil {
		return err // n.Decode below would ignore unknown keys: a misspelled on_violation must not
	}
	type plain Contract
	return n.Decode((*plain)(c))
}

type Request struct {
	Method  string            `yaml:"method" json:"method"`
	URL     string            `yaml:"url" json:"url"`
	Headers map[string]string `yaml:"headers,omitempty" json:"headers,omitempty"`
	Query   map[string]string `yaml:"query,omitempty" json:"query,omitempty"`
	Body    any               `yaml:"body,omitempty" json:"body,omitempty"`
	Timeout string            `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	// Extract maps output names to paths inside the response
	// (e.g. token: body.token). Available later as nodes.<id>.out.<name>.
	Extract map[string]string `yaml:"extract,omitempty" json:"extract,omitempty"`
}

// Check is one assertion: a path into the run context plus one or more operators.
type Check struct {
	Path     string   `yaml:"path" json:"path"`
	Equals   any      `yaml:"equals,omitempty" json:"equals,omitempty"`
	Exists   *bool    `yaml:"exists,omitempty" json:"exists,omitempty"`
	Contains any      `yaml:"contains,omitempty" json:"contains,omitempty"`
	Matches  string   `yaml:"matches,omitempty" json:"matches,omitempty"`
	Gt       *float64 `yaml:"gt,omitempty" json:"gt,omitempty"`
	Lt       *float64 `yaml:"lt,omitempty" json:"lt,omitempty"`
	Message  string   `yaml:"message,omitempty" json:"message,omitempty"`
}

// UnmarshalYAML reads a check, keeping the exact text of any number in its expected values
// (`equals`, `contains`): YAML would otherwise parse 12345678901234567890.123456789 as a
// float64 and round it before it is ever compared. Unknown fields stay an error. YAML anchors
// and merge keys (`<<: *base`) work as they do everywhere else.
func (c *Check) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.AliasNode && n.Alias != nil {
		n = n.Alias
	}
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: a check must be a mapping", n.Line)
	}
	if err := unknownKeys(n, reflect.TypeOf(Check{}), "a check"); err != nil {
		return err
	}
	entries := mappingEntries(n, 0)
	type plain Check
	if err := n.Decode((*plain)(c)); err != nil { // the YAML decoder resolves merges itself
		return err
	}
	for _, e := range entries {
		switch e.key.Value {
		case "equals":
			c.Equals = exactValue(e.val)
		case "contains":
			c.Contains = exactValue(e.val)
		}
	}
	return nil
}

type yamlEntry struct{ key, val *yaml.Node }

// mappingEntries lists a mapping's key/value pairs with merge keys (`<<`) expanded and
// aliases followed. An explicit key beats a merged one, and an earlier merge beats a later one.
func mappingEntries(n *yaml.Node, depth int) []yamlEntry {
	if depth > maxYAMLDepth { // a self-referential anchor must be an error, not a stack overflow
		return nil
	}
	if n.Kind == yaml.AliasNode && n.Alias != nil {
		n = n.Alias
	}
	var out []yamlEntry
	seen := map[string]bool{}
	var merges []*yaml.Node
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if k.Tag == "!!merge" { // only the real merge key; a quoted "<<" is ordinary data
			merges = append(merges, v)
			continue
		}
		out = append(out, yamlEntry{k, v})
		seen[k.Value] = true
	}
	for _, m := range merges {
		if m.Kind == yaml.AliasNode && m.Alias != nil {
			m = m.Alias
		}
		var sources []*yaml.Node
		if m.Kind == yaml.SequenceNode {
			sources = m.Content
		} else {
			sources = []*yaml.Node{m}
		}
		for _, src := range sources {
			for _, e := range mappingEntries(src, depth+1) {
				if !seen[e.key.Value] {
					out = append(out, e)
					seen[e.key.Value] = true
				}
			}
		}
	}
	return out
}

var numberLiteral = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)

// IsNumberLiteral reports whether s is a valid JSON number ("NaN" and "Infinity" are not).
// It is the one definition used when reading flows and when reading results.
func IsNumberLiteral(s string) bool { return numberLiteral.MatchString(s) }

// exactValue decodes a YAML node like any, except decimal number scalars become json.Number
// (their exact text). Other number forms (hex, octal, 1_000) keep YAML's normal decoding.
func exactValue(n *yaml.Node) any { return exactValueAt(n, 0) }

// maxYAMLDepth bounds how far aliases and merges are followed.
const maxYAMLDepth = 64

func exactValueAt(n *yaml.Node, depth int) any {
	if depth > maxYAMLDepth {
		return nil
	}
	if n.Kind == yaml.AliasNode && n.Alias != nil {
		return exactValueAt(n.Alias, depth+1)
	}
	switch n.Kind {
	case yaml.ScalarNode:
		if (n.Tag == "!!int" || n.Tag == "!!float") && IsNumberLiteral(n.Value) {
			return json.Number(n.Value)
		}
	case yaml.MappingNode:
		m := make(map[string]any, len(n.Content)/2)
		for _, e := range mappingEntries(n, depth) {
			m[e.key.Value] = exactValueAt(e.val, depth+1)
		}
		return m
	case yaml.SequenceNode:
		out := make([]any, len(n.Content))
		for i, e := range n.Content {
			out[i] = exactValueAt(e, depth+1)
		}
		return out
	}
	var v any
	_ = n.Decode(&v)
	return v
}

// Poll repeats a request until every `until` check passes or the timeout elapses.
// `until` paths read the latest response, e.g. nodes.<id>.response.body.status.
type Poll struct {
	// Exactly one of Request or DB is polled.
	Request *Request `yaml:"request,omitempty" json:"request,omitempty"`
	DB      *DB      `yaml:"db,omitempty" json:"db,omitempty"`
	Until   []Check  `yaml:"until" json:"until"`
	// Interval between attempts (default 1s) and Timeout for the whole poll (default 30s).
	Interval string `yaml:"interval,omitempty" json:"interval,omitempty"`
	Timeout  string `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	// Backoff optionally grows the delay between attempts. Without it the interval is fixed.
	Backoff *Backoff `yaml:"backoff,omitempty" json:"backoff,omitempty"`
}

// Backoff grows a poll's delay: attempt k waits interval * factor^(k-1), capped at Max,
// then spread by +/- Jitter (a fraction, 0.2 = 20%) so parallel pollers don't synchronise.
type Backoff struct {
	Factor float64 `yaml:"factor,omitempty" json:"factor,omitempty"` // >= 1; default 2
	Max    string  `yaml:"max,omitempty" json:"max,omitempty"`       // delay cap; default none
	Jitter float64 `yaml:"jitter,omitempty" json:"jitter,omitempty"` // 0..1; default 0
}

// DB runs a read-only query against a database named under `databases:` in the env file.
// Results are available as nodes.<id>.rows (list of objects), nodes.<id>.row_count and
// nodes.<id>.out.<name>; `assert` checks run against them.
//
// Type "postgres" (default) uses Query/Args. Type "mongo" uses Database, Collection and
// either Filter (+Sort/Projection) for a find, or Pipeline for an aggregation.
type DB struct {
	Type       string `yaml:"type,omitempty" json:"type,omitempty"` // postgres (default) | mongo
	Connection string `yaml:"connection" json:"connection"`

	Query string `yaml:"query,omitempty" json:"query,omitempty"`
	Args  []any  `yaml:"args,omitempty" json:"args,omitempty"`

	Database   string           `yaml:"database,omitempty" json:"database,omitempty"`
	Collection string           `yaml:"collection,omitempty" json:"collection,omitempty"`
	Filter     map[string]any   `yaml:"filter,omitempty" json:"filter,omitempty"`
	Sort       []map[string]int `yaml:"sort,omitempty" json:"sort,omitempty"` // ordered: [{created_at: -1}, {_id: 1}]
	Projection map[string]any   `yaml:"projection,omitempty" json:"projection,omitempty"`
	Pipeline   []any            `yaml:"pipeline,omitempty" json:"pipeline,omitempty"`

	Timeout string `yaml:"timeout,omitempty" json:"timeout,omitempty"`   // default 10s
	MaxRows int    `yaml:"max_rows,omitempty" json:"max_rows,omitempty"` // default 1000
	// Extract maps output names to paths in {rows, row_count}, e.g. id: rows.0.id.
	Extract map[string]string `yaml:"extract,omitempty" json:"extract,omitempty"`
}

const (
	DBPostgres = "postgres"
	DBMongo    = "mongo"
)

// Kind returns the database type with the default applied.
func (d *DB) Kind() string {
	if d.Type == "" {
		return DBPostgres
	}
	return d.Type
}

func (d *DB) validate(id string) error {
	if d == nil || d.Connection == "" {
		return fmt.Errorf("node %s: db.connection is required", id)
	}
	switch d.Kind() {
	case DBPostgres:
		if strings.TrimSpace(d.Query) == "" {
			return fmt.Errorf("node %s: db.query is required for postgres", id)
		}
		if d.Database != "" || d.Collection != "" || d.Filter != nil || d.Pipeline != nil || d.Sort != nil || d.Projection != nil {
			return fmt.Errorf("node %s: database/collection/filter/pipeline/sort/projection are mongo-only fields", id)
		}
	case DBMongo:
		if d.Database == "" || d.Collection == "" {
			return fmt.Errorf("node %s: db.database and db.collection are required for mongo", id)
		}
		if d.Query != "" || d.Args != nil {
			return fmt.Errorf("node %s: query/args are postgres-only; mongo uses filter or pipeline", id)
		}
		if d.Pipeline != nil && (d.Filter != nil || d.Sort != nil || d.Projection != nil) {
			return fmt.Errorf("node %s: use either pipeline or filter/sort/projection, not both", id)
		}
		for _, s := range d.Sort {
			if len(s) != 1 {
				return fmt.Errorf("node %s: each sort entry must have exactly one field", id)
			}
		}
	default:
		return fmt.Errorf("node %s: db.type must be postgres or mongo", id)
	}
	if d.Timeout != "" {
		if _, err := time.ParseDuration(d.Timeout); err != nil {
			return fmt.Errorf("node %s: bad db.timeout %q", id, d.Timeout)
		}
	}
	if d.MaxRows < 0 {
		return fmt.Errorf("node %s: db.max_rows must be positive", id)
	}
	return nil
}

// Event waits for a Kafka event published since the run began, on a broker named under `brokers:`
// in the env file. The event is available as nodes.<id>.event.{key,value,headers,partition,offset}
// and nodes.<id>.out.<name>; `assert` checks run against it.
type Event struct {
	Connection string `yaml:"connection" json:"connection"`
	Topic      string `yaml:"topic" json:"topic"`
	// Match maps paths in the event to the values they must have, e.g. value.reference: R1.
	// The first event that satisfies all of them is the node's result.
	Match   map[string]any    `yaml:"match" json:"match"`
	Timeout string            `yaml:"timeout,omitempty" json:"timeout,omitempty"` // default 30s
	Extract map[string]string `yaml:"extract,omitempty" json:"extract,omitempty"` // e.g. id: value.id
}

func (e *Event) validate(id string) error {
	switch {
	case e == nil || e.Connection == "":
		return fmt.Errorf("node %s: event.connection is required", id)
	case e.Topic == "":
		return fmt.Errorf("node %s: event.topic is required", id)
	case strings.Contains(e.Topic, "{{"):
		return fmt.Errorf("node %s: event.topic must be a plain name, not a template (its position is recorded before any node runs)", id)
	case len(e.Match) == 0:
		return fmt.Errorf("node %s: event.match must have at least one entry", id)
	}
	if e.Timeout != "" {
		if d, err := time.ParseDuration(e.Timeout); err != nil || d <= 0 {
			return fmt.Errorf("node %s: bad event.timeout %q", id, e.Timeout)
		}
	}
	return nil
}

type Transform struct {
	// Set maps output names to values; strings may contain templates.
	// Outputs are available as nodes.<id>.out.<name>.
	Set map[string]any `yaml:"set" json:"set"`
}

var idRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// A node reference is only real in two places: inside a {{ ... }} template expression
// (".nodes.<id>"), or as the `path:` of a check ("nodes.<id>.response.status"). Anywhere
// else the text is just text: a URL host such as nodes.cluster.local, or a message
// mentioning "nodes.count", must not become a dependency.
var (
	tplRe     = regexp.MustCompile(`(?s)\{\{(.*?)\}\}`)
	tplRefRe  = regexp.MustCompile(`\.nodes\.([A-Za-z_][A-Za-z0-9_]*)`)
	pathRefRe = regexp.MustCompile(`^\.?nodes\.([A-Za-z_][A-Za-z0-9_]*)`)
)

// Load reads a flow and every flow it includes. Subflow paths are relative to the including
// file and must stay inside the directory of the top-level flow; a flow may not include
// itself, directly or through others, and nesting is limited to MaxSubflowDepth.
func Load(path string) (*Flow, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	root, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return nil, err
	}
	files := map[string]bool{}
	f, err := loadFile(path, root, nil, files)
	if err != nil {
		return nil, err
	}
	real, _ := realPath(abs)
	var rest []string
	for p := range files {
		if p != real {
			rest = append(rest, p)
		}
	}
	sort.Strings(rest)
	f.Files = append([]string{real}, rest...)
	return f, nil
}

// loadFile reads one file (path as the caller gave it, for messages) and resolves its subflows.
// stack holds the real paths of the files being loaded above this one.
func loadFile(path, root string, stack []string, files map[string]bool) (*Flow, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f Flow
	dec := yaml.NewDecoder(bytesReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, readableYAMLError(err))
	}
	if err := f.Validate(); err != nil {
		return nil, fmt.Errorf("invalid flow %s: %w", path, err)
	}
	real, err := realPath(path)
	if err != nil {
		return nil, err
	}
	files[real] = true
	stack = append(stack, real)
	for i := range f.Nodes {
		n := &f.Nodes[i]
		if n.Kind != KindFlow {
			continue
		}
		sub, err := loadSub(path, root, n, stack, files)
		if err != nil {
			return nil, fmt.Errorf("invalid flow %s: node %s: %w", path, n.ID, err)
		}
		n.Sub = sub
	}
	return &f, nil
}

func loadSub(parent, root string, n *Node, stack []string, files map[string]bool) (*Flow, error) {
	if filepath.IsAbs(n.Flow) {
		return nil, fmt.Errorf("flow path %q must be relative to this file", n.Flow)
	}
	p := filepath.Join(filepath.Dir(parent), n.Flow)
	real, err := realPath(p)
	if err != nil {
		return nil, fmt.Errorf("subflow %s: %w", n.Flow, err)
	}
	if rel, err := filepath.Rel(root, real); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("subflow %s is outside the directory of the top-level flow", n.Flow)
	}
	for _, s := range stack {
		if s == real {
			names := make([]string, 0, len(stack)+1)
			for _, x := range append(append([]string(nil), stack...), real) {
				names = append(names, filepath.Base(x))
			}
			return nil, fmt.Errorf("flows include themselves: %s", strings.Join(names, " -> "))
		}
	}
	if len(stack) >= MaxSubflowDepth {
		return nil, fmt.Errorf("subflows are nested more than %d deep", MaxSubflowDepth)
	}
	sub, err := loadFile(p, root, stack, files)
	if err != nil {
		return nil, err
	}
	if err := checkParams(sub, n); err != nil {
		return nil, fmt.Errorf("subflow %s: %w", n.Flow, err)
	}
	return sub, nil
}

// realPath is the absolute path of a file with symlinks resolved, so two spellings of one file
// compare equal and a link cannot lead out of the flow's directory.
func realPath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

// checkParams verifies a call against the callee's declared params: nothing unknown, nothing
// required left out.
func checkParams(sub *Flow, n *Node) error {
	declared := map[string]bool{}
	var missing []string
	for _, p := range sub.Params {
		declared[p.Name] = true
		if _, ok := n.Params[p.Name]; !ok && !p.HasDefault {
			missing = append(missing, p.Name)
		}
	}
	var unknown []string
	for k := range n.Params {
		if !declared[k] {
			unknown = append(unknown, k)
		}
	}
	sort.Strings(unknown)
	if len(unknown) > 0 {
		return fmt.Errorf("unknown param(s) %s (it declares: %s)", strings.Join(unknown, ", "), paramNames(sub))
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing required param(s) %s", strings.Join(missing, ", "))
	}
	return nil
}

func paramNames(f *Flow) string {
	if len(f.Params) == 0 {
		return "no params"
	}
	names := make([]string, len(f.Params))
	for i, p := range f.Params {
		names[i] = p.Name
	}
	return strings.Join(names, ", ")
}

func (f *Flow) Validate() error {
	if f.Version != 1 {
		return fmt.Errorf("version must be 1")
	}
	if f.Name == "" {
		return fmt.Errorf("name is required")
	}
	if len(f.Nodes) == 0 {
		return fmt.Errorf("flow has no nodes")
	}
	pseen := map[string]bool{}
	for _, p := range f.Params {
		if !idRe.MatchString(p.Name) {
			return fmt.Errorf("param name %q must match %s", p.Name, idRe)
		}
		if pseen[p.Name] {
			return fmt.Errorf("duplicate param %q", p.Name)
		}
		pseen[p.Name] = true
	}
	if err := f.checkLegacyKinds(); err != nil {
		return err
	}
	for _, nodes := range [][]Node{f.Nodes, f.Finally} {
		for i := range nodes {
			if err := nodes[i].resolveKind(); err != nil {
				return err
			}
		}
	}
	seen := map[string]bool{}
	mainIDs := map[string]bool{}
	all := append(append([]Node{}, f.Nodes...), f.Finally...)
	for i, n := range all {
		if i >= len(f.Nodes) {
			if err := n.validateCleanup(); err != nil {
				return err
			}
		}
		if err := n.checkTemplateFuncs(); err != nil {
			return err
		}
		if _, untraceable := n.refs(); untraceable && len(n.Needs) == 0 {
			return fmt.Errorf("node %s: a template reads .nodes in a way that cannot be traced to specific nodes (for example through a variable); list the nodes it uses under needs:", n.ID)
		}
		if c := n.Contract; c != nil {
			if n.Kind != KindRequest && n.Kind != KindPoll {
				return fmt.Errorf("node %s: contract is only valid on request and poll nodes", n.ID)
			}
			if c.Source == "" {
				return fmt.Errorf("node %s: contract.source is required", n.ID)
			}
			if c.OnViolation != "" && c.OnViolation != "fail" && c.OnViolation != "warn" {
				return fmt.Errorf("node %s: contract.on_violation must be fail or warn", n.ID)
			}
		}
		if !idRe.MatchString(n.ID) {
			return fmt.Errorf("node id %q must match %s", n.ID, idRe)
		}
		if seen[n.ID] {
			return fmt.Errorf("duplicate node id %q", n.ID)
		}
		seen[n.ID] = true
		if i < len(f.Nodes) {
			mainIDs[n.ID] = true
		}
		switch n.Kind {
		case KindRequest:
			if n.Request == nil || n.Request.URL == "" {
				return fmt.Errorf("node %s: request.url is required", n.ID)
			}
		case KindAssertion:
			if len(n.Assert) == 0 {
				return fmt.Errorf("node %s: assert must have at least one check", n.ID)
			}
		case KindPoll:
			if n.Poll == nil || (n.Poll.Request == nil) == (n.Poll.DB == nil) {
				return fmt.Errorf("node %s: poll needs exactly one of poll.request or poll.db", n.ID)
			}
			if n.Poll.Request != nil && n.Poll.Request.URL == "" {
				return fmt.Errorf("node %s: poll.request.url is required", n.ID)
			}
			if n.Poll.DB != nil {
				if err := n.Poll.DB.validate(n.ID); err != nil {
					return err
				}
			}
			if len(n.Poll.Until) == 0 {
				return fmt.Errorf("node %s: poll.until must have at least one check", n.ID)
			}
			for _, d := range []string{n.Poll.Interval, n.Poll.Timeout} {
				if d == "" {
					continue
				}
				if _, err := time.ParseDuration(d); err != nil {
					return fmt.Errorf("node %s: bad poll duration %q", n.ID, d)
				}
			}
			if b := n.Poll.Backoff; b != nil {
				if b.Factor != 0 && b.Factor < 1 {
					return fmt.Errorf("node %s: poll.backoff.factor must be >= 1", n.ID)
				}
				if b.Jitter < 0 || b.Jitter > 1 {
					return fmt.Errorf("node %s: poll.backoff.jitter must be between 0 and 1", n.ID)
				}
				if b.Max != "" {
					if d, err := time.ParseDuration(b.Max); err != nil || d <= 0 {
						return fmt.Errorf("node %s: bad poll.backoff.max %q", n.ID, b.Max)
					}
				}
			}
			if n.Contract != nil && n.Poll.Request == nil {
				return fmt.Errorf("node %s: contract on a poll node needs poll.request (db polls have no contract)", n.ID)
			}
		case KindDB:
			if err := n.DB.validate(n.ID); err != nil {
				return err
			}
			if len(n.Assert) == 0 && len(n.DB.Extract) == 0 {
				return fmt.Errorf("node %s: a db node needs assert or db.extract", n.ID)
			}
		case KindEvent:
			if err := n.Event.validate(n.ID); err != nil {
				return err
			}
		case KindTransform:
			if n.Transform == nil || len(n.Transform.Set) == 0 {
				return fmt.Errorf("node %s: transform.set is required", n.ID)
			}
		case KindFlow:
			if n.Flow == "" {
				return fmt.Errorf("node %s: flow is required (the path of the flow file to run)", n.ID)
			}
			if strings.Contains(n.Flow, "{{") {
				return fmt.Errorf("node %s: the flow path must be a plain path, not a template (nodes are written, not computed)", n.ID)
			}
			for k := range n.Params {
				if !idRe.MatchString(k) {
					return fmt.Errorf("node %s: param name %q must match %s", n.ID, k, idRe)
				}
			}
		default:
			return fmt.Errorf("node %s: unknown kind %q", n.ID, n.Kind)
		}
	}
	for name, v := range f.Outputs {
		if !idRe.MatchString(name) {
			return fmt.Errorf("output name %q must match %s", name, idRe)
		}
		var bad string
		scanTemplates(v, func(id string) {
			if !mainIDs[id] && bad == "" {
				bad = id
			}
		}, new(bool))
		if bad != "" {
			return fmt.Errorf("output %s reads node %q, which does not exist", name, bad)
		}
	}
	if _, err := f.Order(); err != nil {
		return err
	}
	_, err := f.FinallyOrder()
	return err
}

// checkLegacyKinds rejects `kind:` on every node at once. Flows written before 0.1.0 have it on
// most nodes, and naming only the first would mean one edit-and-rerun per node.
func (f *Flow) checkLegacyKinds() error {
	var legacy []Node
	for _, nodes := range [][]Node{f.Nodes, f.Finally} {
		for _, n := range nodes {
			if n.LegacyKind != "" {
				legacy = append(legacy, n)
			}
		}
	}
	switch len(legacy) {
	case 0:
		return nil
	case 1:
		return legacy[0].resolveKind() // the single-node message
	}
	ids := make([]string, len(legacy))
	for i, n := range legacy {
		ids[i] = n.ID
	}
	return fmt.Errorf("%d nodes still have a `kind:` line; delete it from each (a node's kind is now its body key: request, poll, db, event, transform, flow, or assert alone): %s",
		len(ids), strings.Join(ids, ", "))
}

// resolveKind sets a node's kind from its body key. A node has exactly one of request, poll,
// db, event, transform or flow (params counts as flow); with none of them, assert alone makes it an
// assertion. Writing the kind as well would say the same thing twice, and the two could disagree.
func (n *Node) resolveKind() error {
	if n.LegacyKind != "" {
		return fmt.Errorf("node %s: remove `kind: %s`; a node's kind is its body key (request, poll, db, event, transform, flow, or assert alone)", n.ID, n.LegacyKind)
	}
	var keys, kinds []string
	add := func(present bool, key, kind string) {
		if present {
			keys = append(keys, key)
			kinds = append(kinds, kind)
		}
	}
	add(n.Request != nil, "request", KindRequest)
	add(n.Poll != nil, "poll", KindPoll)
	add(n.DB != nil, "db", KindDB)
	add(n.Event != nil, "event", KindEvent)
	add(n.Transform != nil, "transform", KindTransform)
	add(n.Flow != "", "flow", KindFlow)
	add(n.Flow == "" && n.Params != nil, "params", KindFlow)
	var kind string
	switch {
	case len(keys) > 1:
		return fmt.Errorf("node %s has both %s and %s; a node does one thing", n.ID, keys[0], keys[1])
	case len(keys) == 1:
		kind = kinds[0]
	case n.Kind != "": // built in Go with no body; the kind's own checks report what is missing
		return nil
	case n.Assert != nil:
		kind = KindAssertion
	default:
		return fmt.Errorf("node %s has nothing to do: give it one of request, poll, db, event, transform or flow (or assert alone)", n.ID)
	}
	if n.Kind != "" && n.Kind != kind {
		return fmt.Errorf("node %s: kind %s does not match its %s body", n.ID, n.Kind, keys[0])
	}
	n.Kind = kind
	return nil
}

// validateCleanup holds what only cleanup nodes must satisfy: they change state through the
// API, so a database node (read-only) and a subflow (which would hide what is being cleaned up)
// are refused.
func (n Node) validateCleanup() error {
	switch n.Kind {
	case KindDB:
		return fmt.Errorf("finally node %s: db nodes are read-only and cannot clean up; use a request", n.ID)
	case KindEvent:
		return fmt.Errorf("finally node %s: event nodes are read-only and cannot clean up; use a request", n.ID)
	case KindFlow:
		return fmt.Errorf("finally node %s: a cleanup node cannot be a subflow; write the requests here", n.ID)
	case KindPoll:
		if n.Poll != nil && n.Poll.DB != nil {
			return fmt.Errorf("finally node %s: a cleanup poll must use poll.request, not poll.db", n.ID)
		}
	}
	return nil
}

// Deps returns explicit `needs` plus dependencies inferred from `nodes.<id>` references
// in template expressions and in the paths of checks (see refs).
func (n Node) Deps() []string {
	set := map[string]bool{}
	var out []string
	add := func(id string) {
		if id != n.ID && !set[id] {
			set[id] = true
			out = append(out, id)
		}
	}
	for _, d := range n.Needs {
		add(d)
	}
	ids, _ := n.refs()
	for _, id := range ids {
		add(id)
	}
	return out
}

// refs returns the node ids this node reads, and whether it also reads .nodes in a way that
// cannot be traced to specific nodes (for example `{{ with $n := .nodes }}`).
func (n Node) refs() (ids []string, untraceable bool) {
	add := func(id string) { ids = append(ids, id) }
	// A check's path reads the run context directly ("nodes.<id>.response.status"). These are
	// taken from the typed checks, not guessed from key names, so a request body field that
	// happens to be called "path" is data and never a reference.
	checks := n.Assert
	if n.Poll != nil {
		checks = append(append([]Check(nil), checks...), n.Poll.Until...)
	}
	for _, c := range checks {
		if m := pathRefRe.FindStringSubmatch(c.Path); m != nil {
			add(m[1])
		}
	}
	// Everything else is searched for templates.
	var generic any
	b, err := json.Marshal(n)
	if err != nil || json.Unmarshal(b, &generic) != nil {
		return ids, untraceable
	}
	scanTemplates(generic, add, &untraceable)
	return ids, untraceable
}

// scanTemplates walks a node (as generic JSON) and reports the node references inside every
// template string. Map keys are not scanned: keys are never rendered, so a template in a
// key is just text.
func scanTemplates(v any, add func(string), untraceable *bool) {
	switch x := v.(type) {
	case map[string]any:
		for _, e := range x {
			scanTemplates(e, add, untraceable)
		}
	case []any:
		for _, e := range x {
			scanTemplates(e, add, untraceable)
		}
	case string:
		if strings.Contains(x, "{{") {
			templateRefs(x, add, untraceable)
		}
	}
}

// templateRefs finds the nodes a template reads by parsing it, so `.nodes.a.out.x` and
// `(index .nodes "a").out.x` both count and text inside string literals does not.
func templateRefs(text string, add func(string), untraceable *bool) {
	t, err := template.New("").Funcs(templateStubs()).Parse(text)
	if err != nil || t.Tree == nil {
		// not a template Go can parse: fall back to a plain scan of the {{ }} bodies
		for _, body := range tplRe.FindAllStringSubmatch(text, -1) {
			for _, m := range tplRefRe.FindAllStringSubmatch(body[1], -1) {
				add(m[1])
			}
		}
		return
	}
	walkTemplate(t.Tree.Root, false, add, untraceable)
}

// scoped is true inside range / with, where `.` is no longer the root data.
func walkTemplate(n parse.Node, scoped bool, add func(string), untraceable *bool) {
	switch x := n.(type) {
	case nil:
	case *parse.ListNode:
		if x == nil {
			return
		}
		for _, c := range x.Nodes {
			walkTemplate(c, scoped, add, untraceable)
		}
	case *parse.ActionNode:
		walkTemplate(x.Pipe, scoped, add, untraceable)
	case *parse.PipeNode:
		if x == nil {
			return
		}
		for _, d := range x.Decl {
			walkTemplate(d, scoped, add, untraceable)
		}
		for _, c := range x.Cmds {
			walkTemplate(c, scoped, add, untraceable)
		}
	case *parse.CommandNode:
		// (index .nodes "id"): a lookup by literal id is traceable
		if len(x.Args) >= 3 {
			if id, ok := x.Args[0].(*parse.IdentifierNode); ok && id.Ident == "index" {
				if f, ok := x.Args[1].(*parse.FieldNode); ok && len(f.Ident) == 1 && f.Ident[0] == "nodes" {
					if lit, ok := x.Args[2].(*parse.StringNode); ok {
						add(lit.Text)
						for _, a := range x.Args[3:] {
							walkTemplate(a, scoped, add, untraceable)
						}
						return
					}
				}
			}
		}
		for _, a := range x.Args {
			walkTemplate(a, scoped, add, untraceable)
		}
	case *parse.FieldNode:
		if len(x.Ident) > 0 && x.Ident[0] == "nodes" {
			if len(x.Ident) >= 2 {
				add(x.Ident[1])
			} else {
				*untraceable = true
			}
		}
	case *parse.VariableNode:
		// $ is the root data, so $.nodes.a.out.x reads node a just like .nodes.a.out.x. Using
		// $ itself (or $.nodes as a whole) reads every node, which cannot be ordered.
		if len(x.Ident) >= 1 && x.Ident[0] == "$" {
			switch {
			case len(x.Ident) == 1: // bare $
				*untraceable = true
			case x.Ident[1] == "nodes" && len(x.Ident) >= 3:
				add(x.Ident[2])
			case x.Ident[1] == "nodes":
				*untraceable = true
			}
		}
	case *parse.DotNode:
		if !scoped { // . at the top level is the whole root data
			*untraceable = true
		}
	case *parse.ChainNode:
		walkTemplate(x.Node, scoped, add, untraceable)
	case *parse.IfNode:
		walkTemplate(x.Pipe, scoped, add, untraceable)
		walkTemplate(x.List, scoped, add, untraceable)
		walkTemplate(x.ElseList, scoped, add, untraceable)
	case *parse.RangeNode:
		walkTemplate(x.Pipe, scoped, add, untraceable)
		walkTemplate(x.List, true, add, untraceable)
		walkTemplate(x.ElseList, scoped, add, untraceable)
	case *parse.WithNode:
		walkTemplate(x.Pipe, scoped, add, untraceable)
		walkTemplate(x.List, true, add, untraceable)
		walkTemplate(x.ElseList, scoped, add, untraceable)
	case *parse.TemplateNode:
		walkTemplate(x.Pipe, scoped, add, untraceable)
	}
}

// Order returns nodes in topological order (Kahn's algorithm, stable by declaration order).
func (f *Flow) Order() ([]Node, error) { return orderNodes(f.Nodes, nil) }

// FinallyOrder returns the cleanup nodes in the order they run. They may depend on main nodes
// (already finished by then) and on earlier cleanup nodes.
func (f *Flow) FinallyOrder() ([]Node, error) {
	main := map[string]bool{}
	for _, n := range f.Nodes {
		main[n.ID] = true
	}
	for _, n := range f.Finally {
		if main[n.ID] {
			return nil, fmt.Errorf("duplicate node id %q", n.ID)
		}
	}
	return orderNodes(f.Finally, main)
}

// orderNodes sorts nodes topologically. Dependencies named in done are already satisfied and
// do not constrain the order; any other dependency must be one of nodes.
func orderNodes(nodes []Node, done map[string]bool) ([]Node, error) {
	byID := map[string]Node{}
	indeg := map[string]int{}
	rev := map[string][]string{}
	for _, n := range nodes {
		byID[n.ID] = n
	}
	var unknown []string
	for _, n := range nodes {
		for _, d := range n.Deps() {
			if _, ok := byID[d]; !ok {
				if !done[d] {
					unknown = append(unknown, fmt.Sprintf("node %s depends on unknown node %q", n.ID, d))
				}
				continue
			}
			indeg[n.ID]++
			rev[d] = append(rev[d], n.ID)
		}
	}
	if len(unknown) > 0 { // all at once: a renamed node is usually referenced from several places
		return nil, errors.New(strings.Join(unknown, "; "))
	}
	var out []Node
	placed := map[string]bool{}
	for len(out) < len(nodes) {
		progressed := false
		for _, n := range nodes {
			if !placed[n.ID] && indeg[n.ID] == 0 {
				placed[n.ID] = true
				out = append(out, n)
				for _, r := range rev[n.ID] {
					indeg[r]--
				}
				progressed = true
				break
			}
		}
		if !progressed {
			return nil, fmt.Errorf("cycle: %s (each node depends on the next, through needs: or a nodes.<id> reference)",
				strings.Join(findCycle(nodes, byID, placed), " -> "))
		}
	}
	return out, nil
}

// findCycle returns one dependency cycle among the nodes not yet placed, closed by repeating
// its first node (a -> b -> a). Every unplaced node still waits on another unplaced node, so
// following those dependencies from any of them must come back around.
func findCycle(nodes []Node, byID map[string]Node, placed map[string]bool) []string {
	var cur string
	for _, n := range nodes {
		if !placed[n.ID] {
			cur = n.ID
			break
		}
	}
	at := map[string]int{}
	var path []string
	for {
		if i, seen := at[cur]; seen {
			return append(path[i:], cur)
		}
		at[cur] = len(path)
		path = append(path, cur)
		for _, d := range byID[cur].Deps() {
			if _, inFlow := byID[d]; inFlow && !placed[d] {
				cur = d
				break
			}
		}
	}
}

// Waves groups nodes by dependency depth: every node in a wave depends only on earlier
// waves, so the nodes of one wave are independent of each other and may run together.
func (f *Flow) Waves() ([][]string, error) {
	order, err := f.Order()
	if err != nil {
		return nil, err
	}
	level := map[string]int{}
	var waves [][]string
	for _, n := range order {
		l := 0
		for _, d := range n.Deps() {
			if level[d]+1 > l {
				l = level[d] + 1
			}
		}
		level[n.ID] = l
		for len(waves) <= l {
			waves = append(waves, nil)
		}
		waves[l] = append(waves[l], n.ID)
	}
	return waves, nil
}

// TemplateFuncNames are the functions flows may call in templates, beyond Go's own control
// functions (eq, and, index ...). The runner implements them; the set is closed on purpose.
var TemplateFuncNames = []string{"lower", "upper", "b64enc", "prefix", "join", "first", "default",
	"urlquery", "html", "js", "print", "println", "printf"}

// templateStubs lets templates that call them parse here, where only the shape is read.
func templateStubs() template.FuncMap {
	m := template.FuncMap{}
	for _, n := range TemplateFuncNames {
		m[n] = func(...any) any { return nil }
	}
	return m
}

// checkTemplateFuncs rejects a template that calls a function flows do not have, at load
// rather than when the node runs.
func (n Node) checkTemplateFuncs() error {
	var generic any
	b, err := json.Marshal(n)
	if err != nil || json.Unmarshal(b, &generic) != nil {
		return nil
	}
	var bad error
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for _, e := range x {
				walk(e)
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		case string:
			if bad != nil || !strings.Contains(x, "{{") {
				return
			}
			if _, err := template.New("").Funcs(templateStubs()).Parse(x); err != nil && strings.Contains(err.Error(), "not defined") {
				bad = fmt.Errorf("node %s: %v (available functions: %s, and Go's eq, ne, lt, gt, and, or, not, index, len)",
					n.ID, err, strings.Join(TemplateFuncNames, ", "))
			}
		}
	}
	walk(generic)
	return bad
}

// Warnings lists things in the flow that are allowed but probably a mistake, subflows included.
// They are printed, never fatal.
func (f *Flow) Warnings() []string {
	var out []string
	for _, nodes := range [][]Node{f.Nodes, f.Finally} {
		for _, n := range nodes {
			if n.Poll != nil && n.Poll.Request != nil {
				m := strings.ToUpper(n.Poll.Request.Method)
				if m != "" && m != "GET" && m != "HEAD" && !strings.Contains(m, "{{") {
					out = append(out, fmt.Sprintf("node %s polls with %s: the request is sent again on every attempt, so it may create or change something each time; poll a GET of the result instead", n.ID, m))
				}
			}
			if n.Sub != nil {
				for _, w := range n.Sub.Warnings() {
					out = append(out, fmt.Sprintf("in %s (node %s): %s", n.Flow, n.ID, w))
				}
			}
		}
	}
	return out
}
