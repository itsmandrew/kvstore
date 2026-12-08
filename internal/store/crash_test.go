package store_test

import (
	"bufio"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/itsmandrew/kvstore/internal/store"
)

const crashPathEnv = "KVSTORE_CRASH_PATH"

// TestCrashChild is not a real test: TestSurvivesSIGKILL runs it as a separate
// process that writes until it is killed.
func TestCrashChild(t *testing.T) {
	path := os.Getenv(crashPathEnv)
	if path == "" {
		t.Skip("only runs as a child of TestSurvivesSIGKILL")
	}

	s, err := store.OpenDurableStore(path) // default: SyncAlways
	if err != nil {
		t.Fatalf("OpenDurableStore() error: %v", err)
	}

	for i := 0; ; i++ { // runs until killed
		key := fmt.Appendf(nil, "key-%d", i)
		if err := s.Put(key, key); err != nil {
			t.Fatalf("Put() error: %v", err)
		}
		fmt.Printf("ack %s\n", key) // only after Put succeeded
	}
}

// Every key the child acknowledged must survive the child being killed. This
// covers a process crash, not a power cut: the OS keeps what was written.
func TestSurvivesSIGKILL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wal.log")

	// Run this test binary again, as the child
	cmd := exec.Command(os.Args[0], "-test.run=^TestCrashChild$")
	cmd.Env = append(os.Environ(), crashPathEnv+"="+path)

	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe() error: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("Start() error: %v", err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })

	var acked []string
	lines := bufio.NewReader(out)
	for {
		line, err := lines.ReadString('\n')
		if err != nil {
			break // child is gone; ignore any half-printed line
		}

		key, ok := strings.CutPrefix(strings.TrimSuffix(line, "\n"), "ack ")
		if !ok {
			continue
		}

		if len(acked) == 0 { // after the first ack, kill at a random moment
			delay := time.Duration(rand.IntN(100)) * time.Millisecond
			time.AfterFunc(delay, func() { _ = cmd.Process.Kill() })
		}
		acked = append(acked, key)
	}

	_ = cmd.Wait() // returns an error because we killed it

	// An exit code of -1 means a signal ended the child, not its own failure
	if len(acked) == 0 || cmd.ProcessState.ExitCode() != -1 {
		t.Fatalf("child was not killed mid-write: %d acks, %v", len(acked), cmd.ProcessState)
	}

	s, err := store.OpenDurableStore(path)
	if err != nil {
		t.Fatalf("reopen after kill: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	for _, key := range acked {
		got, err := s.Get([]byte(key))
		if err != nil || string(got) != key {
			t.Fatalf("acknowledged %s was lost: got %q, %v", key, got, err)
		}
	}
}
