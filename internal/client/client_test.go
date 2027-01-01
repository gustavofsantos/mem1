package client

import (
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gustavofsantos/mem1/internal/api"
)

// A daemon that drops every request must not be asked as fast as possible.
func TestRepeatsWithPauses(t *testing.T) {
	dir := t.TempDir()
	ln, err := net.Listen("unix", api.Socket(dir))
	if err != nil {
		t.Fatal(err)
	}
	var asked atomic.Int32
	works := time.Now().Add(400 * time.Millisecond)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("{}")) })
	mux.HandleFunc("GET /tags", func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		if time.Now().Before(works) {
			panic(http.ErrAbortHandler) // closes the connection without an answer
		}
		w.Write([]byte("[]"))
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	defer srv.Close()

	if _, err := New(dir).Tags(); err != nil {
		t.Fatal(err)
	}
	if n := asked.Load(); n < 2 || n > 100 {
		t.Errorf("asked %d times in 400ms", n)
	}
}
