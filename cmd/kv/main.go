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

func usage() string {
	return "usage: kv <command>"
}

var commands = map[string]bool{"put": true, "get": true, "del": true, "stats": true, "compact": true}

const helpIntro = `usage: kv [options] <command>

commands:
  put <key> <value>   store a value under a key
  get <key>           print the value of a key
  del <key>           delete a key
  stats               print key, segment and byte counts
  compact             merge closed segments to reclaim space
  help                show this text

options (they go before the command):
`

// run is the whole CLI. it takes the output writers and returns the exit code,
// so tests can call it without starting a whole process.
func run(args []string, stdout, stderr io.Writer) (code int) {

	// Our own flag parser, ContinueOnError: a bad flag returns an error instead of kill
	// the program
	fs := flag.NewFlagSet("kv", flag.ContinueOnError)
	fs.SetOutput(stderr) // Parser's own messages go to our stderr
	fs.Usage = func() {} // We print our own help, so the parsers stays quiet

	// Declare the one flag we accept. dir is a pointer, filled in by Parse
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
	// arguments, e.g ["put", "name", "andrew"]
	rest := fs.Args()

	// Rest is empty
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

		before, err := s.Stats()
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "kv:", err)
			return exitFailure
		}

		if err := s.Merge(); err != nil {
			_, _ = fmt.Fprintln(stderr, "kv:", err)
			return exitFailure
		}

		after, err := s.Stats()
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "kv:", err)
			return exitFailure
		}
		_, _ = fmt.Fprintf(stdout, "segments: %d -> %d\nbytes: %d -> %d\n",
			before.Segments, after.Segments, before.Bytes, after.Bytes)

	default:
		_, _ = fmt.Fprintf(stderr, "kv: unknown command %q\n%s\n", rest[0], usage())
		return exitUsage
	}
	return exitOk
}
