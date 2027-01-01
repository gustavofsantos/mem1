package daemon

import (
	"os"
	"testing"
	"time"

	"github.com/gustavofsantos/mem1/internal/api"
)

func TestStopsWhenIdleAndCleansUp(t *testing.T) {
	dir := t.TempDir()
	done := make(chan error, 1)
	go func() { done <- Run(dir, 50*time.Millisecond) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still running")
	}
	if _, err := os.Stat(api.Socket(dir)); !os.IsNotExist(err) {
		t.Errorf("socket left behind: %v", err)
	}
}
