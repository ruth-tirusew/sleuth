package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

// command is one subcommand, in the order help lists them.
type command struct {
	name    string
	summary string
	run     func(args []string) int
}

func commands() []command {
	return []command{
		{"run", "Run a flow and write its evidence", func(a []string) int { return runFlow("run", a) }},
		{"validate", "Check a flow and print its execution order", func(a []string) int { return runFlow("validate", a) }},
		{"scaffold", "Generate a starter node from an OpenAPI operation", scaffold},
		{"diff", "Compare two versions of an OpenAPI document", diffSpecs},
		{"snapshot", "Save a contract's live OpenAPI document as its baseline", snapshotSpec},
		{"coverage", "Combine contract coverage across runs' evidence", coverageCmd},
		{"serve", "Start the local web dashboard", serveDashboard},
		{"version", "Print the version", func([]string) int { fmt.Println("sleuth", version); return 0 }},
	}
}

func printHelp(w io.Writer) {
	fmt.Fprint(w, "Sleuth runs API flows described in YAML and keeps evidence of what happened.\n\n")
	fmt.Fprint(w, "usage: sleuth <command> [flags] [args]\n\ncommands:\n")
	for _, c := range commands() {
		fmt.Fprintf(w, "  %-10s %s\n", c.name, c.summary)
	}
	fmt.Fprint(w, "\nRun 'sleuth help <command>' (or 'sleuth <command> -h') to see its flags.\n")
	fmt.Fprint(w, "Exit codes: 0 passed, 1 a check failed, 2 usage, flow or setup error, 3 infrastructure only.\n")
	fmt.Fprint(w, "Docs: https://gettingsleuth.com/docs/start/getting-started/\n")
}

// dispatch runs the named command, or explains that there is no such command.
func dispatch(name string, args []string) int {
	for _, c := range commands() {
		if c.name == name {
			return c.run(args)
		}
	}
	msg := fmt.Sprintf("sleuth: unknown command %q", name)
	if s := closestCommand(name); s != "" {
		msg += fmt.Sprintf("; did you mean %q?", s)
	}
	fmt.Fprintln(os.Stderr, msg)
	fmt.Fprintln(os.Stderr, "Run 'sleuth help' to see the commands.")
	return 2
}

// closestCommand suggests a command for a typo: one that starts with what was typed, or is at
// most two edits away from it.
func closestCommand(typed string) string {
	best, bestD := "", 3
	for _, c := range commands() {
		if len(typed) >= 2 && strings.HasPrefix(c.name, typed) {
			return c.name
		}
		if d := editDistance(typed, c.name); d < bestD {
			best, bestD = c.name, d
		}
	}
	return best
}

func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}

// cli parses one command's flags and reports usage errors the same way for every command.
type cli struct {
	fs    *flag.FlagSet
	usage string // e.g. "sleuth run [flags] <flow.yaml>"
}

func newCLI(name, usage string) *cli {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard) // errors and help are printed by parse, to the right stream
	return &cli{fs: fs, usage: usage}
}

// parse parses args and returns the positional arguments. Flags may come before or after them
// (`sleuth run flow.yaml -env e.yaml` works); everything after `--` is positional. When ok is
// false the command should return code: 0 after -h, 2 after a bad flag.
func (c *cli) parse(args []string) (pos []string, code int, ok bool) {
	for {
		if err := c.fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				c.printUsage(os.Stdout)
				return nil, 0, false
			}
			return nil, c.fail(err.Error()), false
		}
		rest := c.fs.Args()
		if len(rest) == 0 {
			return pos, 0, true
		}
		if n := len(args) - len(rest); n > 0 && args[n-1] == "--" {
			return append(pos, rest...), 0, true
		}
		pos, args = append(pos, rest[0]), rest[1:]
	}
}

// fail reports a usage error and returns exit code 2.
func (c *cli) fail(format string, a ...any) int {
	fmt.Fprintf(os.Stderr, "sleuth %s: %s\n", c.fs.Name(), fmt.Sprintf(format, a...))
	fmt.Fprintf(os.Stderr, "usage: %s\nRun 'sleuth %s -h' to see the flags.\n", c.usage, c.fs.Name())
	return 2
}

func (c *cli) printUsage(w io.Writer) {
	fmt.Fprintf(w, "usage: %s\n\nflags:\n", c.usage)
	c.fs.SetOutput(w)
	c.fs.PrintDefaults()
	c.fs.SetOutput(io.Discard)
}

// oneOf checks a flag that takes one of a few values; an empty value is allowed when optional.
func (c *cli) oneOf(flagName, value string, optional bool, allowed ...string) (int, bool) {
	if (optional && value == "") || contains(allowed, value) {
		return 0, true
	}
	return c.fail("-%s must be %s, got %q", flagName, strings.Join(allowed, " or "), value), false
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
