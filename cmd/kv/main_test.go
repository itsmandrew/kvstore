package main

import "testing"

func TestUsage(t *testing.T) {
	got := usage()
	want := "usage: kv <command>"
	if got != want {
		t.Errorf("usage() = %q, want %q", got, want)
	}
}
