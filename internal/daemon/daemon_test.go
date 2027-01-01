package daemon

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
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

func TestPanicIsAnAnswer(t *testing.T) {
	var log bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	defer slog.SetDefault(before)

	d := &daemon{dir: "/data"}
	for _, method := range []string{"GET", "POST"} {
		log.Reset()
		w := httptest.NewRecorder()
		d.respond(w, httptest.NewRequest(method, "/memories", nil), func(*http.Request) (any, error) { panic("private words") })
		body := w.Body.String()
		if w.Code != http.StatusInternalServerError || !strings.Contains(body, "daemon.log") {
			t.Errorf("%s: %d %s", method, w.Code, body)
		}
		if saves := method != "GET"; strings.Contains(body, "Nothing was saved") != saves {
			t.Errorf("%s: %s", method, body)
		}
		if strings.Contains(log.String()+body, "private") {
			t.Errorf("%s: what the panic says can be content:\n%s\n%s", method, log.String(), body)
		}
		if !strings.Contains(log.String(), "daemon_test.go") {
			t.Errorf("%s: the log does not say where it was:\n%s", method, log.String())
		}
	}
}
