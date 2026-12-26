package main

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/itsmandrew/kvstore/internal/record"
)

func TestUsage(t *testing.T) {
	got := usage()
	want := "usage: kv <command>"
	if got != want {
		t.Errorf("usage() = %q, want %q", got, want)
	}
}

func TestPutThenGet(t *testing.T) {
	dir := t.TempDir()

	var out, errOut bytes.Buffer
	if code := run([]string{"-dir", dir, "put", "name", "andrew"}, &out, &errOut); code != exitOk {
		t.Fatalf("put exit code = %d, stderr: %s", code, errOut.String())
	}
	// Second call is a fresh "process": must read what the first one wrote
	out.Reset()
	if code := run([]string{"-dir", dir, "get", "name"}, &out, &errOut); code != exitOk {
		t.Fatalf("get exit code = %d, stderr: %s", code, errOut.String())
	}

	if got, want := out.String(), "andrew\n"; got != want {
		t.Errorf("get output = %q, want %q", got, want)
	}
}

func TestDelete(t *testing.T) {
	dir := t.TempDir()
	var out, errOut bytes.Buffer

	if code := run([]string{"-dir", dir, "put", "name", "andrew"}, &out, &errOut); code != exitOk {
		t.Fatalf("put exit code = %d, stderr: %s", code, errOut.String())
	}

	if code := run([]string{"-dir", dir, "del", "name"}, &out, &errOut); code != exitOk {
		t.Fatalf("del exit code = %d, stderr: %s", code, errOut.String())
	}

	// Key is gone, in a fresh "process"
	out.Reset()
	if code := run([]string{"-dir", dir, "get", "name"}, &out, &errOut); code != exitFailure {
		t.Errorf("get after del exit code = %d, want %d", code, exitFailure)
	}

	if out.Len() != 0 {
		t.Errorf("get after del printed %q to stdout, want nothing", out.String())
	}
}

func TestStats(t *testing.T) {
	dir := t.TempDir()
	var out, errOut bytes.Buffer

	for _, kv := range [][2]string{{"a", "1"}, {"b", "22"}} {
		if code := run([]string{"-dir", dir, "put", kv[0], kv[1]}, &out, &errOut); code != exitOk {
			t.Fatalf("put exit code = %d, stderr: %s", code, errOut.String())
		}
	}

	out.Reset()
	if code := run([]string{"-dir", dir, "stats"}, &out, &errOut); code != exitOk {
		t.Fatalf("stats exit code = %d, stderr: %s", code, errOut.String())
	}

	// Two records, nothing overwritten or deleted, so every byte is live
	size := record.EncodedSize(1, 1) + record.EncodedSize(1, 2)
	want := fmt.Sprintf("keys: 2\nsegments: 1\nbytes: %d\nlive bytes: %d\n", size, size)

	if got := out.String(); got != want {
		t.Errorf("stats output = %q, want %q", got, want)
	}
}

func TestCompact(t *testing.T) {
	dir := t.TempDir()

	for i := range 20 {
		runKV(t, dir, "put", "a", fmt.Sprintf("v%d", i))
	}

	segBefore, sizeBefore := statsOf(t, dir)
	if segBefore < 2 {
		t.Fatalf("setup: %d segments, want several so there is something to merge", segBefore)
	}

	runKV(t, dir, "compact")

	segAfter, sizeAfter := statsOf(t, dir)
	if sizeAfter >= sizeBefore {
		t.Errorf("bytes after compact = %d, want fewer than %d", sizeAfter, sizeBefore)
	}

	if segAfter >= segBefore {
		t.Errorf("segments after compact = %d, want fewer than %d", segAfter, segBefore)
	}
	if got, want := runKV(t, dir, "get", "a"), "v19\n"; got != want {
		t.Errorf("get after compact = %q, want %q", got, want)
	}

}

func TestHelp(t *testing.T) {
	for _, command := range []string{"help", "-h"} {
		t.Run(command, func(t *testing.T) {
			dir := t.TempDir()
			var out, errOut bytes.Buffer
			if code := run([]string{"-dir", dir, command}, &out, &errOut); code != exitOk {
				t.Fatalf("exit code = %d, want %d, stderr: %s", code, exitOk, errOut.String())
			}

			// The help text lists every command and flag.
			for _, word := range []string{"put", "get", "del", "stats", "compact", "-dir", "-segment-size"} {
				if !strings.Contains(out.String(), word) {
					t.Errorf("help output is missing %q, got:\n%s", word, out.String())
				}
			}

			// Asking for help must not open the store, so it creates nothing
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
				t.Errorf("help touched the data folder: %v, %v", entries, err)
			}
		})
	}
}

func TestNoCommandIsAUsageError(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"-dir", t.TempDir()}, &out, &errOut); code != exitUsage {
		t.Errorf("exit code = %d, want %d", code, exitUsage)
	}
}

func TestCompactReportsWhatItDid(t *testing.T) {
	dir := t.TempDir()
	for i := range 20 {
		runKV(t, dir, "put", "a", fmt.Sprintf("v%d", i))
	}
	segBefore, sizeBefore := statsOf(t, dir)
	got := runKV(t, dir, "compact")

	segAfter, sizeAfter := statsOf(t, dir)
	want := fmt.Sprintf("segments: %d -> %d\nbytes: %d -> %d\n", segBefore, segAfter, sizeBefore, sizeAfter)

	if got != want {
		t.Errorf("compact output = %q, want %q", got, want)
	}
}

func TestWrongArgumentCountsAreUsageErrors(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"put with no value", []string{"put", "k"}},
		{"put with no key", []string{"put"}},
		{"put with extra", []string{"put", "k", "v", "x"}},
		{"get with no key", []string{"get"}},
		{"get with extra", []string{"get", "k", "x"}},
		{"del with no key", []string{"del"}},
		{"del with extra", []string{"del", "k", "x"}},
		{"stats with extra", []string{"stats", "x"}},
		{"compact with extra", []string{"compact", "x"}},
		{"unknown command", []string{"bogus"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			args := append([]string{"-dir", t.TempDir()}, tt.args...)
			if code := run(args, &out, &errOut); code != exitUsage {
				t.Errorf("exit code = %d, want %d, stderr: %s", code, exitUsage, errOut.String())
			}
		})
	}
}

func runKV(t *testing.T, dir string, args ...string) string {
	t.Helper()
	var out, errOut bytes.Buffer

	full := append([]string{"-dir", dir, "-segment-size", "100"}, args...)
	if code := run(full, &out, &errOut); code != exitOk {
		t.Fatalf("kv %v exit code = %d, stderr: %s", args, code, errOut.String())
	}
	return out.String()
}

func statsOf(t *testing.T, dir string) (segments int, size int64) {
	t.Helper()
	var keys int
	var live int64

	out := runKV(t, dir, "stats")
	if _, err := fmt.Sscanf(out, "keys: %d\nsegments: %d\nbytes: %d\nlive bytes: %d\n", &keys, &segments, &size, &live); err != nil {
		t.Fatalf("cannot parse stats output %q: %v", out, err)
	}
	return segments, size
}
