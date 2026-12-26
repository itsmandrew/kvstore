package main

import (
	"fmt"
	"io"

	"github.com/itsmandrew/kvstore/internal/store"
)

// usageError is a mistake in how kv was called, not a failure of the store.
type usageError string

func (e usageError) Error() string { return string(e) }

// commands are the words kv understands. Anything else is a usage error.
// Keep it in step with helpIntro and execute below.
var commands = map[string]bool{"put": true, "get": true, "del": true, "stats": true, "compact": true}

// helpIntro is the first half of the help text. The flag list is added after it.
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

// execute runs one command. rest[0] is the command name and the rest are its arguments.
func execute(s *store.SegmentStore, rest []string, stdout io.Writer) error {
	name, args := rest[0], rest[1:]

	switch name {
	case "put":
		if len(args) != 2 {
			return usageError("usage: kv put <key> <value>")
		}
		return cmdPut(s, args[0], args[1])
	case "get":
		if len(args) != 1 {
			return usageError("usage: kv get <key>")
		}
		return cmdGet(s, args[0], stdout)
	case "del":
		if len(args) != 1 {
			return usageError("usage: kv del <key>")
		}
		return cmdDel(s, args[0])
	case "stats":
		if len(args) != 0 {
			return usageError("usage: kv stats")
		}
		return cmdStats(s, stdout)
	case "compact":
		if len(args) != 0 {
			return usageError("usage: kv compact")
		}
		return cmdCompact(s, stdout)
	}
	return usageError(fmt.Sprintf("unknown command %q", name))
}

// cmdPut stores a value under a key
func cmdPut(s *store.SegmentStore, key, value string) error {
	return s.Put([]byte(key), []byte(value))
}

// cmdGet prints the value of a key
func cmdGet(s *store.SegmentStore, key string, out io.Writer) error {
	v, err := s.Get([]byte(key))
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, string(v))
	return err
}

// cmdDel deletes a key.
func cmdDel(s *store.SegmentStore, key string) error {
	return s.Delete([]byte(key))
}

// cmdStats prints the key, segment and byte counts.
func cmdStats(s *store.SegmentStore, out io.Writer) error {
	st, err := s.Stats()
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "keys: %d\nsegments: %d\nbytes: %d\nlive bytes: %d\n",
		st.Keys, st.Segments, st.Bytes, st.LiveBytes)
	return err
}

// cmdCompact merges the closed segments and prints the size before and after.
func cmdCompact(s *store.SegmentStore, out io.Writer) error {
	before, err := s.Stats()
	if err != nil {
		return err
	}
	if err := s.Merge(); err != nil {
		return err
	}
	after, err := s.Stats()
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "segments: %d -> %d\nbytes: %d -> %d\n",
		before.Segments, after.Segments, before.Bytes, after.Bytes)
	return err
}
