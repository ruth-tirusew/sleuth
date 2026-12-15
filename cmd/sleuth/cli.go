package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/ruth-tirusew/sleuth/internal/suggest"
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
		{"version", "Print the version", func([]string) int { fmt.Println(versionLine()); return 0 }},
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
	fmt.Fprint(w, "Docs: https://github.com/ruth-tirusew/sleuth#readme\n")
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

// closestCommand suggests a command for a typo.
func closestCommand(typed string) string {
	var names []string
	for _, c := range commands() {
		names = append(names, c.name)
	}
	return suggest.Closest(typed, names)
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

// checkWritable reports whether a file can be written at path, without creating anything:
// the run has not started, and a later setup error must not leave files or directories behind.
func checkWritable(path string) error {
	fi, err := os.Stat(path)
	switch {
	case err == nil && fi.IsDir():
		return fmt.Errorf("%s is a directory, not a file", path)
	case err == nil: // replacing it: opening for writing (without truncating) proves it can be
		f, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err != nil {
			return fmt.Errorf("cannot write %s: %w", path, errors.Unwrap(err))
		}
		return f.Close()
	}
	return checkDirWritable(filepath.Dir(path))
}

// checkDirWritable reports whether files can be created in dir, which need not exist yet: the
// nearest directory that does exist must accept new entries, since the rest is created later.
func checkDirWritable(dir string) error {
	for at := dir; ; at = filepath.Dir(at) {
		fi, err := os.Stat(at)
		if err == nil {
			if !fi.IsDir() {
				return fmt.Errorf("%s is not a directory", at)
			}
			f, err := os.CreateTemp(at, ".sleuth-write-check-*")
			if err != nil {
				return fmt.Errorf("cannot write to %s: %w", at, errors.Unwrap(err))
			}
			f.Close()
			return os.Remove(f.Name())
		}
		if parent := filepath.Dir(at); parent == at {
			return err // reached the root without finding an existing directory
		}
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
