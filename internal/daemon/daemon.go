// Package daemon is the only process that opens the database. It serves
// clients over a unix socket and never touches the network.
package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/gustavofsantos/mem1/internal/api"
	"github.com/gustavofsantos/mem1/internal/memory"
	"github.com/gustavofsantos/mem1/internal/store"
)

// IdleTimeout is how long the daemon stays up with no requests and no one
// watching for changes.
const IdleTimeout = 30 * time.Minute

const (
	maxBody = 1 << 20
	// maxSocketPath is the limit on macOS, the smallest of all.
	maxSocketPath = 103
	// lockTimeout is how long to wait for a daemon that is stopping.
	lockTimeout = 5 * time.Second
)

// Run serves dir until it is told to stop, receives a signal or is idle. It
// returns nil right away if another daemon is already serving dir.
func Run(dir string, idle time.Duration) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	socket := api.Socket(dir)
	if len(socket) > maxSocketPath {
		return fmt.Errorf("the path %s is too long for a socket; set MEM1_DIR to a shorter one", socket)
	}
	lock, err := acquire(dir, socket)
	if lock == nil {
		return err
	}
	defer lock.Close()
	st, err := store.Open(filepath.Join(dir, "mem1.db"))
	if err != nil {
		return err
	}
	defer st.Close()

	// Holding the lock proves that any socket here is a leftover.
	if err := os.Remove(socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	ln, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	if err := os.Chmod(socket, 0o600); err != nil {
		ln.Close()
		return err
	}

	d := &daemon{dir: dir, store: st, build: api.Build(), stop: make(chan struct{}), watchers: map[chan struct{}]bool{}, editing: map[string]int{}}
	srv := &http.Server{Handler: d.handler()}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	slog.Info("started", "pid", os.Getpid())

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	tick := time.NewTicker(max(idle/10, time.Millisecond))
	defer tick.Stop()
	for reason := ""; reason == ""; {
		select {
		case err := <-served:
			return err
		case s := <-signals:
			reason = s.String()
		case <-d.stop:
			reason = "replaced"
		case <-tick.C:
			if d.idleFor() >= idle {
				reason = "idle"
			}
		}
		if reason != "" {
			slog.Info("stopping", "reason", reason)
		}
	}
	d.stopOnce.Do(func() { close(d.stop) }) // ends the watchers, which Shutdown waits for
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return srv.Shutdown(ctx)
}

// acquire makes this process the only daemon of dir. It waits for one that is
// stopping, and returns nil if one is serving.
func acquire(dir, socket string) (*os.File, error) {
	deadline := time.Now().Add(lockTimeout)
	for {
		lock, err := tryLock(filepath.Join(dir, "daemon.lock"))
		if err == nil {
			return lock, nil
		}
		if file := (*os.PathError)(nil); errors.As(err, &file) {
			return nil, err // the file did not open, so waiting does not help
		}
		if conn, err := net.Dial("unix", socket); err == nil {
			conn.Close()
			return nil, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("another m1 daemon holds %s but does not answer (%w). Stop that process and try again", dir, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

type daemon struct {
	dir      string
	store    *store.Store
	build    string
	stop     chan struct{}
	stopOnce sync.Once

	mu       sync.Mutex
	active   int // requests in progress, watchers included
	lastSeen time.Time
	watchers map[chan struct{}]bool
	editing  map[string]int // how many editors a person has open on each memory
}

func (d *daemon) idleFor() time.Duration {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.active > 0 {
		return 0
	}
	return time.Since(d.lastSeen)
}

func (d *daemon) count(n int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.active += n
	d.lastSeen = time.Now()
}

func (d *daemon) handler() http.Handler {
	d.lastSeen = time.Now()
	mux := http.NewServeMux()
	read := func(pattern string, h func(*http.Request) (any, error)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) { d.respond(w, r, h) })
	}
	write := func(pattern string, h func(*http.Request) (any, error)) {
		read(pattern, func(r *http.Request) (any, error) {
			v, err := h(r)
			if err == nil {
				d.changed()
			}
			return v, err
		})
	}

	read("GET /health", func(*http.Request) (any, error) { return api.Health{Build: d.build}, nil })
	read("GET /memories", func(r *http.Request) (any, error) {
		limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
		if err != nil || limit < 1 {
			return nil, memory.Errorf("limit must be a positive number")
		}
		return d.store.Find(r.URL.Query().Get("q"), limit)
	})
	read("GET /memories/{id}", func(r *http.Request) (any, error) { return d.store.Get(r.PathValue("id")) })
	read("GET /notices", func(*http.Request) (any, error) { return d.store.Notices() })
	read("GET /tags", func(*http.Request) (any, error) { return d.store.Tags() })
	read("GET /stats", func(*http.Request) (any, error) { return d.store.Stats() })
	// Not a write: no memory changes, so who watches has nothing to read again.
	read("POST /uses", func(r *http.Request) (any, error) {
		in, err := decode[api.Use](r)
		if err != nil {
			return nil, err
		}
		return nil, d.store.Use(in.Use, in.IDs)
	})
	write("POST /memories", func(r *http.Request) (any, error) {
		in, err := decode[api.Write](r)
		if err != nil {
			return nil, err
		}
		return d.store.Add(in.Author, in.Change)
	})
	write("PUT /memories/{id}", func(r *http.Request) (any, error) {
		in, err := decode[api.Write](r)
		if err != nil {
			return nil, err
		}
		if err := d.free(r.PathValue("id"), in.Author); err != nil {
			return nil, err
		}
		return d.store.Edit(r.PathValue("id"), in.Author, in.Change, in.Revision)
	})
	write("POST /memories/{id}/feedback", func(r *http.Request) (any, error) {
		in, err := decode[memory.Feedback](r)
		if err != nil {
			return nil, err
		}
		return nil, d.store.Feedback(r.PathValue("id"), in)
	})
	write("DELETE /memories/{id}", func(r *http.Request) (any, error) {
		if err := d.free(r.PathValue("id"), r.URL.Query().Get("author")); err != nil {
			return nil, err
		}
		return nil, d.store.Delete(r.PathValue("id"))
	})
	write("POST /memories/{id}/restore", func(r *http.Request) (any, error) { return nil, d.store.Restore(r.PathValue("id")) })
	read("POST /shutdown", func(*http.Request) (any, error) {
		d.stopOnce.Do(func() { close(d.stop) })
		return nil, nil
	})
	mux.HandleFunc("GET /changes", d.watch)
	mux.HandleFunc("POST /memories/{id}/lock", d.lock)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.count(1)
		defer d.count(-1)
		mux.ServeHTTP(w, r)
	})
}

// watch sends one line each time something is written, until either side
// leaves. It carries no content: clients read again what they show.
func (d *daemon) watch(w http.ResponseWriter, r *http.Request) {
	ch := make(chan struct{}, 1)
	d.mu.Lock()
	d.watchers[ch] = true
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		delete(d.watchers, ch)
		d.mu.Unlock()
	}()
	out := http.NewResponseController(w)
	for {
		// The first line tells the client that it will miss nothing from here on.
		if _, err := w.Write([]byte("\n")); err != nil || out.Flush() != nil {
			return
		}
		select {
		case <-ch:
		case <-r.Context().Done():
			return
		case <-d.stop:
			return
		}
	}
}

// lock keeps agents from changing a memory while a person edits it. It lasts as
// long as the connection, so an editor that crashes leaves no lock behind.
func (d *daemon) lock(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	add := func(n int) {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.editing[id] += n; d.editing[id] == 0 {
			delete(d.editing, id)
		}
	}
	add(1)
	defer add(-1)
	// The line tells the client that the lock is there.
	if _, err := w.Write([]byte("\n")); err != nil || http.NewResponseController(w).Flush() != nil {
		return
	}
	select {
	case <-r.Context().Done():
	case <-d.stop:
	}
}

// free refuses a change by an agent to a memory that a person is editing. The
// author is a hint, not proof: this avoids accidents, it does not authorize.
func (d *daemon) free(id, author string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if author == memory.Me || d.editing[id] == 0 {
		return nil
	}
	return memory.Errorf("a person is editing the memory %s. Nothing was changed.\nTell them what you would change, or try again later.", id)
}

func (d *daemon) changed() {
	d.mu.Lock()
	defer d.mu.Unlock()
	for ch := range d.watchers {
		select {
		case ch <- struct{}{}:
		default: // already has one pending
		}
	}
}

func decode[T any](r *http.Request) (T, error) {
	var in T
	body := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxBody))
	body.DisallowUnknownFields()
	if err := body.Decode(&in); err != nil {
		return in, memory.Errorf("bad request: %v", err)
	}
	return in, nil
}

var errPanic = errors.New("the request panicked")

// try turns a panic into an error. Without an answer, the client would make
// the same request again.
func (d *daemon) try(r *http.Request, h func(*http.Request) (any, error)) (v any, err error) {
	defer func() {
		if p := recover(); p != nil {
			// Only what the runtime says is known to have no content.
			reason := fmt.Sprintf("%T", p)
			if failure, ok := p.(runtime.Error); ok {
				reason = failure.Error()
			}
			slog.Error("request panicked", "route", r.Pattern, "reason", reason, "stack", string(debug.Stack()))
			v, err = nil, errPanic
		}
	}()
	return h(r)
}

func (d *daemon) respond(w http.ResponseWriter, r *http.Request, h func(*http.Request) (any, error)) {
	v, err := d.try(r, h)
	status := http.StatusOK
	if err != nil {
		out := api.Error{Message: err.Error()}
		var rule *memory.Error
		var conflict *store.ConflictError
		switch {
		case errors.Is(err, errPanic): // already logged
			status = http.StatusInternalServerError
			out.Message = fmt.Sprintf("m1 has a defect that this request found. Report it with the end of %s", api.Log(d.dir))
			if r.Method != http.MethodGet {
				out.Message += ". Nothing was saved."
			}
		case errors.As(err, &rule):
			status = http.StatusUnprocessableEntity
		case errors.As(err, &conflict):
			status = http.StatusConflict
			out.Current = &conflict.Current
		case errors.Is(err, store.ErrNotFound):
			status = http.StatusNotFound
		default:
			status = http.StatusInternalServerError
			out.Message = fmt.Sprintf("%s failed: %v", filepath.Join(d.dir, "mem1.db"), err)
			if r.Method != http.MethodGet {
				out.Message += ". Nothing was saved."
			}
			// The pattern, not the URL: a URL can hold what someone searched for.
			slog.Error("request failed", "route", r.Pattern, "error", err)
		}
		v = out
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
