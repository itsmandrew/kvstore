package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/itsmandrew/kvstore/internal/store"
	"github.com/itsmandrew/kvstore/internal/wal"
)

// Exit codes. A script can tell "you typed it wrong" from "the store failed".
const (
	exitOk      = 0 // Command worked
	exitFailure = 1 // Command was valid but failed (store error, key not found)
	exitUsage   = 2 // Bad command line (no command, unknown command, wrong arguments)
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// usage is the one-line hint printed when no command is given.
func usage() string {
	return "usage: kv <command>"
}

// run is the whole CLI. It takes the output writers and returns the exit code,
// so tests can call it without starting a whole process.
func run(args []string, stdout, stderr io.Writer) (code int) {
	// Our own flag parser. ContinueOnError: a bad flag returns an error instead of
	// killing the program.
	fs := flag.NewFlagSet("kv", flag.ContinueOnError)
	fs.SetOutput(stderr) // Parser's own messages go to our stderr
	fs.Usage = func() {} // We print our own help, so the parser stays quiet

	// Declare the flags we accept. Each is a pointer, filled in by Parse.
	dir := fs.String("dir", "data", "folder that holds the store")
	segSize := fs.Int64("segment-size", 4<<20, "start a new log file after this many bytes")

	printHelp := func() {
		_, _ = fmt.Fprint(stdout, helpIntro)
		fs.SetOutput(stdout)
		fs.PrintDefaults()
		fs.SetOutput(stderr)
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printHelp()
			return exitOk
		}
		_, _ = fmt.Fprintln(stderr, "run 'kv help' for usage")
		return exitUsage
	}

	// Parse stops at the first non-flag word. What is left is the command and its
	// arguments, e.g. ["put", "name", "andrew"].
	rest := fs.Args()

	// No command was given.
	if len(rest) == 0 {
		_, _ = fmt.Fprintln(stderr, usage())
		return exitUsage
	}

	// Help and bad commands never need the store, so do not open (or create) it.
	if rest[0] == "help" {
		printHelp()
		return exitOk
	}

	if !commands[rest[0]] {
		_, _ = fmt.Fprintf(stderr, "kv: unknown command %q\nrun 'kv help' for usage\n", rest[0])
		return exitUsage
	}

	// Open the store. This replays the log, so it can fail.
	s, err := store.OpenSegmentStore(*dir, wal.WithMaxSegmentSize(*segSize))
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "kv:", err)
		return exitFailure
	}

	// Runs when run returns, whichever return it is. A failed Close can be the
	// first sign of a lost write, so report it and change the exit code.
	defer func() {
		if err := s.Close(); err != nil {
			_, _ = fmt.Fprintln(stderr, "kv:", err)
			code = exitFailure
		}
	}()

	// Every command reports problems by returning an error. This is the one place
	// that turns an error into a message and an exit code.
	if err := execute(s, rest, stdout); err != nil {
		var ue usageError
		if errors.As(err, &ue) {
			_, _ = fmt.Fprintln(stderr, ue)
			return exitUsage
		}
		_, _ = fmt.Fprintln(stderr, "kv:", err)
		return exitFailure
	}
	return exitOk
}
