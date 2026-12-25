package main

import (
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

func usage() string {
	return "usage: kv <command>"
}

// run is the whole CLI. it takes the output writers and returns the exit code,
// so tests can call it without starting a whole process.
func run(args []string, stdout, stderr io.Writer) (code int) {

	// Our own flag parser, ContinueOnError: a bad flag returns an error instead of kill
	// the program
	fs := flag.NewFlagSet("kv", flag.ContinueOnError)
	fs.SetOutput(stderr) // Parser's own messages go to our stderr

	// Declare the one flag we accept. dir is a pointer, filled in by Parse
	dir := fs.String("dir", "data", "folder that holds the store")
	segSize := fs.Int64("segment-size", 4<<20, "start a new log file after this many bytes")

	if err := fs.Parse(args); err != nil {
		return exitUsage
	}

	// Parse stops at the first non-flag word. What is left is the command and its
	// arguments, e.g ["put", "name", "andrew"]
	rest := fs.Args()
	if len(rest) == 0 {
		_, _ = fmt.Fprintln(stderr, usage())
		return exitUsage
	}

	// Open the store, this replays the log, so it can fail
	s, err := store.OpenSegmentStore(*dir, wal.WithMaxSegmentSize(*segSize)) // *dir reads the pointer
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "kv:", err)
		return exitFailure
	}

	// Runs when runs returns, whichever return it is. Failed Close can be the
	// first sign of a lost write, so report it and change the exit code.
	defer func() {
		// Failed Close can be the first sign of a lost write, so report it
		if err := s.Close(); err != nil {
			_, _ = fmt.Fprintln(stderr, "kv:", err)
			code = exitFailure
		}
	}()

	switch rest[0] {
	case "put":
		if len(rest) != 3 {
			_, _ = fmt.Fprintln(stderr, "usage: kv put <key> <value>")
			return exitUsage
		}
		if err := s.Put([]byte(rest[1]), []byte(rest[2])); err != nil {
			_, _ = fmt.Fprintln(stderr, "kv:", err)
			return exitFailure
		}
	case "get":
		if len(rest) != 2 {
			_, _ = fmt.Fprintln(stderr, "usage: kv get <key>")
			return exitUsage
		}
		v, err := s.Get([]byte(rest[1]))
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "kv:", err)
			return exitFailure
		}
		_, _ = fmt.Fprintln(stdout, string(v))
	case "del":
		if len(rest) != 2 {
			_, _ = fmt.Fprintln(stderr, "usage: kv del <key>")
			return exitUsage
		}
		if err := s.Delete([]byte(rest[1])); err != nil {
			_, _ = fmt.Fprintln(stderr, "kv:", err)
			return exitFailure
		}
	case "stats":
		if len(rest) != 1 {
			_, _ = fmt.Fprintln(stderr, "usage: kv stats")
			return exitUsage
		}
		st, err := s.Stats()

		if err != nil {
			_, _ = fmt.Fprintln(stderr, "kv:", err)
			return exitFailure
		}

		_, _ = fmt.Fprintf(stdout, "keys: %d\nsegments: %d\nbytes: %d\nlive bytes: %d\n",
			st.Keys, st.Segments, st.Bytes, st.LiveBytes)
	case "compact":
		if len(rest) != 1 {
			_, _ = fmt.Fprintln(stderr, "usage: kv compact")
			return exitUsage
		}
		if err := s.Merge(); err != nil {
			_, _ = fmt.Fprintln(stderr, "kv:", err)
			return exitFailure
		}
	default:
		_, _ = fmt.Fprintf(stderr, "kv: unknown command %q\n%s\n", rest[0], usage())
		return exitUsage
	}
	return exitOk
}
