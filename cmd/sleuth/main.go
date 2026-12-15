// sleuth runs API flow specs and emits evidence.
//
// Exit codes:
//
//	0 all passed
//	1 assertion, contract or poll-timeout failure (the system responded wrongly / off-spec / never converged)
//	2 usage, config, secret or flow-spec error (results can't be trusted)
//	3 infrastructure failure only (timeout/connection; safe for CI to retry)
//
// When a run has several kinds of failure, 2 wins over 1, and 1 over 3.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/ruth-tirusew/sleuth/internal/atomicfile"
	"github.com/ruth-tirusew/sleuth/internal/flow"
	"github.com/ruth-tirusew/sleuth/internal/registry"
	"github.com/ruth-tirusew/sleuth/internal/report"
	"github.com/ruth-tirusew/sleuth/internal/runner"
	"github.com/ruth-tirusew/sleuth/internal/serve"
	"github.com/ruth-tirusew/sleuth/internal/shape"
)

func main() { os.Exit(run(os.Args[1:])) }

func run(args []string) int {
	if len(args) == 0 {
		printHelp(os.Stderr)
		return 2
	}
	switch args[0] {
	case "-h", "-help", "--help":
		printHelp(os.Stdout)
		return 0
	case "help":
		if len(args) > 1 {
			return dispatch(args[1], []string{"-h"})
		}
		printHelp(os.Stdout)
		return 0
	case "-version", "--version":
		return dispatch("version", nil)
	}
	return dispatch(args[0], args[1:])
}

// runFlow is `sleuth run` and `sleuth validate`, which share their flags.
func runFlow(cmd string, args []string) int {
	c := newCLI(cmd, "sleuth "+cmd+" [flags] <flow.yaml>")
	fs := c.fs
	envPath := fs.String("env", "", "environment config file (vars + secret names)")
	outPath := fs.String("out", "", "evidence JSON path (default evidence/<flow>-<timestamp>-<run id>.json)")
	parallel := fs.Int("parallel", 1, "run up to N independent nodes at once (order is set by needs: and nodes.<id> references only)")
	shapesPath := fs.String("shapes", "", "compare this run's response shapes with a recorded snapshot (see -record-shapes)")
	recordShapes := fs.String("record-shapes", "", "after a passing run, record the shape of each step's response to this file")
	mergeShapes := fs.Bool("merge", false, "with -record-shapes: widen an existing snapshot with this run instead of replacing it")
	force := fs.Bool("force", false, "with -record-shapes: replace an existing snapshot (the old one is kept as FILE.prev) or record from a failed run")
	shapeFail := fs.String("shape-drift-fail", "", "fail when responses differ from the snapshot by at least this severity: breaking | any (default: report only)")
	runTimeout := fs.Duration("timeout", 0, "stop the whole run after this long (e.g. 10m): work in flight is stopped, unstarted nodes are skipped, exit 3")
	runID := fs.String("run-id", "", "value of {{ .run.id }} (default: eight random digits); pin it to repeat a run with the same data")
	cleanupGrace := fs.Duration("cleanup-timeout", 0, "time allowed for finally: nodes, which run even after -timeout (default 30s)")
	defaultCoverage := report.CoverageList
	if os.Getenv("CI") == "true" { // set by GitHub Actions, GitLab CI and most CI systems
		defaultCoverage = report.CoverageCount
	}
	coverageMode := fs.String("coverage", defaultCoverage, "how much registry coverage the printed report shows: list | count | off (count when CI=true); the evidence always has all of it")
	junitPath := fs.String("junit", "", "also write the results as JUnit XML to this file, for CI")
	specFail := fs.String("spec-drift-fail", "", "fail when a contract source differs from its saved baseline by at least this severity: breaking | review (default: report only)")
	pos, code, ok := c.parse(args)
	if !ok {
		return code
	}
	switch {
	case len(pos) == 0:
		return c.fail("missing the flow file")
	case len(pos) > 1:
		return c.fail("expected one flow file, got %d: %s", len(pos), strings.Join(pos, " "))
	case *parallel < 1:
		return c.fail("-parallel must be at least 1, got %d", *parallel)
	case *runTimeout < 0:
		return c.fail("-timeout cannot be negative")
	case *cleanupGrace < 0:
		return c.fail("-cleanup-timeout cannot be negative")
	case *shapeFail != "" && *shapesPath == "":
		return c.fail("-shape-drift-fail needs -shapes FILE to compare with")
	case *mergeShapes && *recordShapes == "":
		return c.fail("-merge only applies with -record-shapes FILE")
	case *force && *recordShapes == "":
		return c.fail("-force only applies with -record-shapes FILE")
	}
	if code, ok := c.oneOf("spec-drift-fail", *specFail, true, "breaking", "review"); !ok {
		return code
	}
	if code, ok := c.oneOf("shape-drift-fail", *shapeFail, true, "breaking", "any"); !ok {
		return code
	}
	if code, ok := c.oneOf("coverage", *coverageMode, false, report.CoverageList, report.CoverageCount, report.CoverageOff); !ok {
		return code
	}
	f, err := flow.Load(pos[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 2
	}
	for _, w := range f.Warnings() {
		fmt.Fprintln(os.Stderr, "warning:", w)
	}
	switch cmd {
	case "validate":
		order, _ := f.Order()
		ids := make([]string, len(order))
		for i, n := range order {
			ids[i] = n.ID
		}
		fmt.Printf("OK: %s (%s)\n", f.Name, strings.Join(ids, " -> "))
		printSubflows(f, "  ")
		if *parallel > 1 {
			printWaves(f, *parallel)
		}
		return 0
	case "run":
		env, err := runner.LoadEnv(*envPath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			return 2
		}
		// From here on anything printed can carry a secret (a URL in an error, a value in a
		// failed check), so it all goes through the same masking as the evidence file.
		known := env.SecretValues()
		fail := func(prefix string, err error) int {
			fmt.Fprintln(os.Stderr, report.MaskText(prefix+err.Error(), known))
			return 2
		}
		// An output that cannot be written is a setup error too: finding out after the run would
		// mean the flow already acted on the system and its results are lost.
		for _, o := range []struct{ flag, path string }{{"-out", *outPath}, {"-junit", *junitPath}, {"-record-shapes", *recordShapes}} {
			if o.path != "" {
				if err := checkWritable(o.path); err != nil {
					return fail("error: "+o.flag+": ", err)
				}
			}
		}
		if *outPath == "" {
			if err := checkDirWritable("evidence"); err != nil {
				return fail("error: evidence directory (set -out to write elsewhere): ", err)
			}
		}
		var snap *shape.Snapshot
		if *shapesPath != "" { // a snapshot that cannot be read is a setup error, before anything runs
			if snap, err = shape.Load(*shapesPath); err != nil {
				return fail("error: ", err)
			}
		}
		flowSHA := flowFingerprint(f)
		envName := strings.TrimSuffix(filepath.Base(*envPath), filepath.Ext(*envPath))
		// Ctrl-C (or SIGTERM) stops the run but not its cleanup; a second one ends the process.
		sigCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		finished := make(chan struct{})
		go func() {
			<-sigCtx.Done()
			select {
			case <-finished: // the run ended on its own; stopSignals cancelled the context
			default:
				fmt.Fprintln(os.Stderr, "interrupted: stopping, then running cleanup (press Ctrl-C again to quit now)")
				stopSignals()
			}
		}()
		r, secrets, err := runner.Run(f, env, runner.Options{Context: sigCtx, RunID: *runID, EnvName: envName, Parallel: *parallel, FailOnSpecDrift: *specFail,
			CaptureShapes: snap != nil || *recordShapes != "", Timeout: *runTimeout, CleanupGrace: *cleanupGrace})
		close(finished)
		stopSignals()
		if err != nil {
			return fail("error: ", err)
		}
		if snap != nil {
			report.AddBehaviourDrift(r, report.BehaviourInput{Path: *shapesPath, Snap: snap, FailOn: *shapeFail, Flow: f.Name, FlowSHA: flowSHA, Now: time.Now()})
		}
		// The report is printed first: if a file still cannot be written (the disk filled up
		// during the run), the results are not lost with it.
		var printed strings.Builder
		report.PrintWith(&printed, r, report.PrintOptions{Coverage: *coverageMode})
		fmt.Print(report.MaskText(printed.String(), append(known, secrets...)))
		out := *outPath
		if out == "" {
			out = report.DefaultEvidencePath("evidence", r)
		}
		if err := report.WriteJSON(out, r, secrets); err != nil {
			return fail("error writing evidence: ", err)
		}
		fmt.Println("evidence:", out)
		if *junitPath != "" {
			if err := report.WriteJUnit(*junitPath, r, append(known, secrets...)); err != nil {
				return fail("error writing JUnit XML: ", err)
			}
		}
		if *recordShapes != "" {
			if code := recordShapesFile(*recordShapes, r, f.Name, flowSHA, envName, *mergeShapes, *force); code != 0 {
				if code == noRecord { // the run's own result is still the exit code
					return exitCode(r)
				}
				return code
			}
		}
		return exitCode(r)
	}
	return 2 // unreachable: runFlow is only registered for run and validate
}

// snapshotSpec saves the live OpenAPI document of a contract source as its baseline, so later runs can
// report what changed since: sleuth snapshot -env e.yaml -source NAME [-out file] [-force]
func snapshotSpec(args []string) int {
	c := newCLI("snapshot", "sleuth snapshot -env env.yaml -source NAME [-out file] [-force]")
	fs := c.fs
	envPath := fs.String("env", "", "env file whose contracts: names the source")
	source := fs.String("source", "", "contract source name")
	out := fs.String("out", "", "where to write it (default: the source's baselines: entry, else baselines/<source>.openapi.json next to the env file)")
	force := fs.Bool("force", false, "overwrite an existing baseline")
	pos, code, ok := c.parse(args)
	switch {
	case !ok:
		return code
	case *envPath == "":
		return c.fail("-env is required")
	case *source == "":
		return c.fail("-source is required")
	case len(pos) > 0:
		return c.fail("takes no arguments, got: %s", strings.Join(pos, " "))
	}
	env, err := runner.LoadEnv(*envPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 2
	}
	loc, err := env.ContractLocation(*source)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 2
	}
	configured, err := env.BaselineLocation(*source)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 2
	}
	dest := *out
	if dest == "" {
		dest = configured
	}
	if dest == "" {
		dest = filepath.Join(filepath.Dir(*envPath), "baselines", *source+".openapi.json")
	}
	raw, err := registry.Fetch(loc)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: contract source", *source+":", err)
		return 2
	}
	sp, err := registry.Parse(loc, raw)
	if err != nil { // never save something that is not an OpenAPI document
		fmt.Fprintln(os.Stderr, "error:", err)
		return 2
	}
	if _, err := os.Stat(dest); err == nil && !*force {
		fmt.Fprintf(os.Stderr, "error: %s already exists. It is what drift is measured against; review `sleuth diff %s %s` first, then pass -force to replace it.\n", dest, dest, loc)
		return 2
	}
	if asJSON, err := registry.ToJSON(raw); err == nil { // a YAML spec is saved as JSON, like any baseline
		raw = asJSON
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, raw, "", "  "); err != nil {
		pretty.Reset()
		pretty.Write(raw)
	}
	pretty.WriteByte('\n')
	kept := ""
	if prev, err := os.ReadFile(dest); err == nil { // -force: keep the baseline being replaced, as shape snapshots do
		if err := atomicfile.Write(dest+".prev", prev, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "error: could not keep the previous baseline:", err)
			return 2
		}
		kept = "; the previous baseline is " + dest + ".prev"
	}
	if err := atomicfile.Write(dest, pretty.Bytes(), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 2
	}
	fmt.Printf("saved %s (%d operations) to %s%s\n", *source, len(sp.Operations()), dest, kept)
	if configured == "" {
		rel, relErr := filepath.Rel(filepath.Dir(*envPath), dest)
		if relErr != nil {
			rel = dest
		}
		fmt.Printf("add to %s so runs compare against it:\n  baselines:\n    %s: %s\n", *envPath, *source, rel)
	}
	return 0
}

// diffSpecs compares two versions of a published OpenAPI document and reports what a client
// written against the old one would trip over: sleuth diff [-fail-on breaking|review|never] OLD NEW
func diffSpecs(args []string) int {
	c := newCLI("diff", "sleuth diff [-fail-on breaking|review|never] [-json] OLD NEW   (each a file path or http(s) URL of an OpenAPI 3.x document)")
	fs := c.fs
	failOn := fs.String("fail-on", "breaking", "exit 1 when there is a change of this severity or worse: breaking | review | never")
	asJSON := fs.Bool("json", false, "print the result as JSON")
	pos, code, ok := c.parse(args)
	if !ok {
		return code
	}
	if len(pos) != 2 {
		return c.fail("expected two OpenAPI documents, OLD and NEW; got %d", len(pos))
	}
	if code, ok := c.oneOf("fail-on", *failOn, false, "breaking", "review", "never"); !ok {
		return code
	}
	oldS, err := registry.Load(pos[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: old:", err)
		return 2
	}
	newS, err := registry.Load(pos[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "error: new:", err)
		return 2
	}
	changes := registry.Diff(oldS, newS)
	count := map[registry.Severity]int{}
	for _, c := range changes {
		count[c.Severity]++
	}
	if *asJSON {
		b, _ := json.MarshalIndent(map[string]any{
			"old": pos[0], "new": pos[1], "changes": changes,
			"breaking": count[registry.Breaking], "review": count[registry.Review], "info": count[registry.Info],
		}, "", "  ")
		fmt.Println(string(b))
	} else {
		fmt.Printf("Comparing %s -> %s\n", pos[0], pos[1])
		if len(changes) == 0 {
			fmt.Println("\nNo differences that affect a client.")
		}
		last := registry.Severity("")
		for _, c := range changes {
			if c.Severity != last {
				last = c.Severity
				fmt.Printf("\n%s (%d)\n", strings.ToUpper(string(c.Severity)), count[c.Severity])
			}
			where := c.Operation
			if where == "" {
				where = "(document)"
			}
			loc := ""
			if c.Where != "operation" {
				loc = " [" + c.Where + "] " + c.Path
			}
			fmt.Printf("  %s%s  %s\n", where, strings.TrimRight(loc, " "), c.Message)
		}
		fmt.Printf("\n%d breaking, %d to review, %d compatible\n", count[registry.Breaking], count[registry.Review], count[registry.Info])
	}
	if (*failOn == "breaking" && count[registry.Breaking] > 0) || (*failOn == "review" && count[registry.Breaking]+count[registry.Review] > 0) {
		return 1
	}
	return 0
}

// serveDashboard runs the local web dashboard: sleuth serve [-dir flows] [-env env.yaml]
func serveDashboard(args []string) int {
	c := newCLI("serve", "sleuth serve [-dir flows] [-env env.yaml] [-addr 127.0.0.1:8787] [-evidence dir]")
	fs := c.fs
	dir := fs.String("dir", ".", "directory whose .yaml/.yml files are the flows")
	envPath := fs.String("env", "", "default env file, for flows without a paired <name>.env.yaml next to them")
	addr := fs.String("addr", "127.0.0.1:8787", "listen address (loopback only)")
	evidence := fs.String("evidence", "evidence", "directory for each run's evidence JSON (empty: don't write)")
	pos, code, ok := c.parse(args)
	if !ok {
		return code
	}
	if len(pos) > 0 {
		return c.fail("takes no arguments (use -dir for the flows directory), got: %s", strings.Join(pos, " "))
	}
	if err := serve.CheckAddr(*addr); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 2
	}
	if _, err := os.Stat(*dir); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 2
	}
	if *envPath != "" { // a typo here is a startup error; unset variables are reported per flow on the page
		if st, err := os.Stat(*envPath); err != nil || st.IsDir() {
			fmt.Fprintln(os.Stderr, "error: -env", *envPath, "is not a readable file")
			return 2
		}
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 2
	}
	token := hex.EncodeToString(raw[:])
	srv := serve.New(serve.Config{Dir: *dir, EnvPath: *envPath, EvidenceDir: *evidence, Token: token})
	fmt.Printf("sleuth dashboard: http://%s/#token=%s\n", *addr, token)
	fmt.Println("runs flows with this process's secrets; only this machine can reach it, and only with that token. Ctrl-C to stop.")
	if err := srv.Serve(*addr); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 2
	}
	return 0
}

// printWaves shows what --parallel would run together, so a missing needs: shows up
// before a run rather than as a flaky one.
func printWaves(f *flow.Flow, n int) {
	waves, err := f.Waves()
	if err != nil {
		return
	}
	together := false
	for _, w := range waves {
		if len(w) > 1 {
			together = true
		}
	}
	if !together {
		fmt.Printf("parallel (up to %d): nothing to overlap, every node depends on the one before it\n", n)
		return
	}
	fmt.Printf("parallel (up to %d): nodes in the same wave may run at the same time\n", n)
	for i, w := range waves {
		fmt.Printf("  wave %d: %s\n", i+1, strings.Join(w, ", "))
	}
	fmt.Println("  anything that must run before another node needs `needs:` (or a nodes.<id> reference)")
}

func exitCode(r *report.Run) int {
	if r.Interrupted {
		return 130 // the conventional code for a run ended by Ctrl-C
	}
	kinds := map[string]bool{}
	if r.Drift != nil && r.Drift.Behaviour != nil && r.Drift.Behaviour.Failing {
		kinds[runner.KindContract] = true // the system answered, but not as it did when the snapshot was recorded
	}
	if r.Drift != nil {
		for _, sd := range r.Drift.SpecDrift {
			if sd.Failing { // the spec moved under the flow: the same class as a contract failure
				kinds[runner.KindContract] = true
			}
		}
	}
	for _, s := range report.Flatten(r.Steps) {
		if s.Status == report.Failed {
			kinds[s.ErrorKind] = true
		}
	}
	switch {
	case kinds[runner.KindSpec]:
		return 2
	case kinds[runner.KindAssertion], kinds[runner.KindContract], kinds[runner.KindTimeout]:
		return 1
	case kinds[runner.KindInfra]:
		return 3
	case kinds[runner.KindCleanup]:
		return 1 // only cleanup failed: state may have leaked, so not safe to retry blindly
	}
	return 0
}

// scaffold prints a starter node (plus a status assertion) for one operation of a
// provider's OpenAPI document: sleuth scaffold -env e.yaml -source api "GET /users/{id}"
func scaffold(args []string) int {
	c := newCLI("scaffold", `sleuth scaffold -source NAME (-env env.yaml | -spec openapi.json) [-id ID] "GET /path"`+"\n"+
		"       sleuth scaffold -source NAME (-env ... | -spec ...) -list")
	fs := c.fs
	envPath := fs.String("env", "", "env file whose contracts: names the OpenAPI source")
	source := fs.String("source", "", "contract source name (as used in `contract:`)")
	specLoc := fs.String("spec", "", "OpenAPI file or URL (alternative to resolving -source via -env)")
	id := fs.String("id", "", "node id (default: derived from the operation)")
	list := fs.Bool("list", false, "list the operations in the contract instead")
	pos, code, ok := c.parse(args)
	switch {
	case !ok:
		return code
	case *source == "":
		return c.fail("-source is required")
	case *list && len(pos) > 0:
		return c.fail("-list takes no operation, got: %s", strings.Join(pos, " "))
	case !*list && len(pos) != 1:
		return c.fail(`expected one operation in quotes, such as "GET /users/{id}"; got %d argument(s)`, len(pos))
	}
	var spec *registry.Spec
	var err error
	if *specLoc != "" {
		spec, err = registry.Load(*specLoc)
	} else {
		var env *runner.EnvConfig
		if env, err = runner.LoadEnv(*envPath); err == nil {
			spec, err = runner.LoadContract(env, *source)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 2
	}
	if *list {
		for _, k := range spec.Operations() {
			fmt.Println(k)
		}
		return 0
	}
	method, path, ok := strings.Cut(strings.TrimSpace(pos[0]), " ")
	if !ok {
		fmt.Fprintln(os.Stderr, `error: operation must look like "GET /path"`)
		return 2
	}
	op, found := spec.Find(method, path)
	if !found {
		fmt.Fprintf(os.Stderr, "error: %s %s is not in the contract (try -list)\n", method, path)
		return 2
	}
	nodeID := *id
	if nodeID == "" {
		nodeID = registry.NodeID(op.Key)
	}
	fmt.Print(spec.ScaffoldNode(op, *source, nodeID))
	return 0
}

// flowFingerprint hashes the flow's file and the files of its subflows, so a snapshot notices a
// change in any of them. For a flow with no subflows it is the hash of the file itself.
func flowFingerprint(f *flow.Flow) string {
	h := sha256.New()
	for _, p := range f.Files {
		b, _ := os.ReadFile(p)
		h.Write(b)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// printSubflows lists the flows a flow includes, indented by nesting.
func printSubflows(f *flow.Flow, indent string) {
	for _, n := range f.Nodes {
		if n.Sub == nil {
			continue
		}
		var ids []string
		if order, err := n.Sub.Order(); err == nil {
			for _, m := range order {
				ids = append(ids, m.ID)
			}
		}
		fmt.Printf("%s%s -> %s (%s)\n", indent, n.ID, n.Flow, strings.Join(ids, " -> "))
		printSubflows(n.Sub, indent+"  ")
	}
}
