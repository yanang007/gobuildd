// Package cli is a thin command table for gobuildd's binaries, on the
// standard library flag package. Only flags before the command name are
// parsed; everything after it goes to the command untouched.
package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
)

// Command is one subcommand.
type Command struct {
	Name    string
	Args    string // argument synopsis shown in usage, e.g. "<tool> [args...]"
	Summary string // one line shown in usage
	Run     func(args []string) int
}

// App is a binary's command table.
type App struct {
	Name, Version, Summary string
	Commands               []Command
	Flags                  func(*flag.FlagSet)
	Default                func() int // runs when there are no arguments
	Stdout, Stderr         io.Writer

	// Hint, if set, returns an extra line printed after the error for an
	// unknown command name, or "" for none.
	Hint func(name string) string
}

// Run dispatches args and returns the exit code.
func (a *App) Run(args []string) int {
	fs := flag.NewFlagSet(a.Name, flag.ContinueOnError)
	if a.Flags != nil {
		a.Flags(fs)
	}
	fs.SetOutput(a.Stderr)
	fs.Usage = func() {}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			a.help(a.Stdout)
			return 0
		}
		a.usage(a.Stderr)
		return 2
	}
	args = fs.Args()
	if len(args) == 0 && a.Default != nil {
		return a.Default()
	}
	if len(args) > 0 {
		switch args[0] {
		case "help":
			a.help(a.Stdout)
			return 0
		case "version":
			fmt.Fprintf(a.Stdout, "%s %s\n", a.Name, a.Version)
			return 0
		}
		for _, c := range a.Commands {
			if c.Name == args[0] {
				return c.Run(args[1:])
			}
		}
		fmt.Fprintf(a.Stderr, "%s: unknown command %q\n", a.Name, args[0])
		if a.Hint != nil {
			if h := a.Hint(args[0]); h != "" {
				fmt.Fprintf(a.Stderr, "%s: %s\n", a.Name, h)
			}
		}
	}
	a.usage(a.Stderr)
	return 2
}

// Fail returns the exit code for a command's error: 0 for nil, otherwise it
// prints "<name>: <err>" to Stderr and returns 1.
func (a *App) Fail(err error) int {
	if err == nil {
		return 0
	}
	fmt.Fprintf(a.Stderr, "%s: %v\n", a.Name, err)
	return 1
}

// help writes the summary and usage to w.
func (a *App) help(w io.Writer) {
	if a.Summary != "" {
		fmt.Fprintf(w, "%s\n\n", a.Summary)
	}
	a.usage(w)
}

// usage writes the synopsis and command list to w.
func (a *App) usage(w io.Writer) {
	fmt.Fprintf(w, "usage: %s <command> [args...]\n\ncommands:\n", a.Name)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, c := range a.Commands {
		fmt.Fprintf(tw, "  %s\t%s\n", strings.TrimSpace(c.Name+" "+c.Args), c.Summary)
	}
	fmt.Fprintf(tw, "  help\tshow this help\n")
	fmt.Fprintf(tw, "  version\tprint the version\n")
	tw.Flush()
}
