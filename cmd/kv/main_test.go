package main

import (
	"bytes"
	"testing"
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
