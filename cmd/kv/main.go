package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/itsmandrew/kvstore/internal/store"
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
	if err := fs.Parse(args); err != nil {
		return 2
	}

	// Parse stops at the first non-flag word. What is left is the command and its
	// arguments, e.g ["put", "name", "andrew"]
	rest := fs.Args()
	if len(rest) == 0 {
		_, _ = fmt.Fprintln(stderr, usage())
		return 2
	}

	// Open the store, this replays the log, so it can fail
	s, err := store.OpenSegmentStore(*dir) // *dir reads the pointer
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "kv:", err)
		return 1
	}

	// Runs when runs returns, whichever return it is. Failed Close can be the
	// first sign of a lost write, so report it and change the exit code.
	defer func() {
		// Failed Close can be the first sign of a lost write, so report it
		if err := s.Close(); err != nil {
			_, _ = fmt.Fprintln(stderr, "kv:", err)
			code = 1
		}
	}()

	switch rest[0] {
	case "put":
		if len(rest) != 3 {
			_, _ = fmt.Fprintln(stderr, "usage: kv put <key> <value>")
			return 2
		}
		if err := s.Put([]byte(rest[1]), []byte(rest[2])); err != nil {
			_, _ = fmt.Fprintln(stderr, "kv:", err)
			return 1
		}
	case "get":
		if len(rest) != 2 {
			_, _ = fmt.Fprintln(stderr, "usage: kv get <key>")
			return 2
		}
		v, err := s.Get([]byte(rest[1]))
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "kv:", err)
			return 1
		}
		_, _ = fmt.Fprintln(stdout, string(v))
	case "del":
		if len(rest) != 2 {
			_, _ = fmt.Fprintln(stderr, "usage: kv del <key>")
			return 2
		}
		if err := s.Delete([]byte(rest[1])); err != nil {
			_, _ = fmt.Fprintln(stderr, "kv:", err)
			return 1
		}
	default:
		_, _ = fmt.Fprintf(stderr, "kv: unknown command %q\n%s\n", rest[0], usage())
		return 2
	}
	return 0
}
