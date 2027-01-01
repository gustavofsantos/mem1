// Package client talks to the daemon, starting it when needed.
package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/gustavofsantos/mem1/internal/api"
	"github.com/gustavofsantos/mem1/internal/memory"
)

const (
	startTimeout = 10 * time.Second
	// callTimeout is far above what any request takes; it only ends the wait
	// for a daemon that is stuck.
	callTimeout = 30 * time.Second
	// maxRestarts is how many times to start again a daemon that ends without
	// saying why, as one does when it is killed.
	maxRestarts = 5
	// lockTimeout is how long a person waits for the editor to open.
	lockTimeout = time.Second
)

// Client is a connection to the daemon that serves one directory.
type Client struct {
	dir  string
	http *http.Client
}

// Connect returns a client for dir. It starts the daemon if none is running,
// and replaces one that was started from another build of mem1.
func Connect(dir string) (*Client, error) {
	c := New(dir)
	return c, c.ensure(api.Build())
}

// New returns a client without checking that the daemon is running.
func New(dir string) *Client {
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", api.Socket(dir))
	}
	return &Client{dir: dir, http: &http.Client{Transport: &http.Transport{DialContext: dial}}}
}

// ensure waits until a daemon answers. An empty build accepts any daemon.
func (c *Client) ensure(build string) error {
	deadline := time.Now().Add(startTimeout)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	var exited chan error // not nil once a daemon was started
	logged := c.logSize()
	restarts := 0
	for {
		var health api.Health
		err := c.send(ctx, "GET", "/health", nil, &health)
		switch {
		case err == nil && (build == "" || health.Build == build):
			return nil
		case err == nil:
			// It may already be stopping, so the answer does not matter.
			_ = c.shutdown(ctx)
		case ctx.Err() != nil: // it took the connection but did not answer
		case exited == nil:
			if exited, err = c.start(); err != nil {
				return err
			}
		}
		select {
		case err := <-exited:
			if err == nil {
				exited = nil // another daemon was serving; look again
				continue
			}
			if reason := c.logSince(logged); reason != "" {
				return fmt.Errorf("the daemon did not start: %s", reason)
			}
			if restarts < maxRestarts {
				restarts++
				exited = nil
				continue
			}
			return fmt.Errorf("the daemon did not start: %w, and nothing in %s says why", err, api.Log(c.dir))
		case <-time.After(20 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the daemon of %s did not answer in %v. Stop the process \"m1 daemon\" and try again", c.dir, startTimeout)
		}
	}
}

// start runs the daemon detached from this process and its terminal.
func (c *Client) start() (chan error, error) {
	unwritable := func(err error) error {
		return fmt.Errorf("m1 keeps the memories in %s and must be able to write there: %w", c.dir, err)
	}
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		return nil, unwritable(err)
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	log, err := os.OpenFile(api.Log(c.dir), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, unwritable(err)
	}
	defer log.Close()
	cmd := exec.Command(exe, "daemon")
	cmd.Dir = c.dir
	cmd.Env = append(os.Environ(), "MEM1_DIR="+c.dir)
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = detached
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("the daemon did not start: %w", err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	return exited, nil
}

func (c *Client) logSize() int64 {
	info, err := os.Stat(api.Log(c.dir))
	if err != nil {
		return 0
	}
	return info.Size()
}

// logSince returns the last error in the log after the first size bytes, which
// are about earlier daemons. A crash has no such line: then it is the first one
// that is not about a normal start or stop.
func (c *Client) logSince(size int64) string {
	log, _ := os.ReadFile(api.Log(c.dir))
	text := strings.TrimSpace(string(log[min(size, int64(len(log))):]))
	if i := strings.LastIndex("\n"+text, "\nerror: "); i >= 0 {
		return text[i+len("error: "):]
	}
	for line := range strings.Lines(text) {
		if !strings.Contains(line, " INFO ") {
			return strings.TrimSpace(line)
		}
	}
	return ""
}

// Shutdown asks the daemon to stop. The next Connect starts it again.
func (c *Client) Shutdown() error { return c.shutdown(context.Background()) }

// shutdown does not use call, which would start a daemon to stop it.
func (c *Client) shutdown(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	return c.send(ctx, "POST", "/shutdown", nil, nil)
}

// Add saves a new memory.
func (c *Client) Add(author string, change memory.Change) (memory.Memory, error) {
	var out memory.Memory
	if err := change.CheckText(); err != nil {
		return out, &api.Error{Message: err.Error()}
	}
	err := c.call("POST", "/memories", api.Write{Author: author, Change: change}, &out)
	return out, err
}

// Edit adds a revision to a memory. If revision is not zero and is no longer
// the latest, the error is an *api.Error that holds the current memory.
func (c *Client) Edit(id, author string, change memory.Change, revision int) (memory.Memory, error) {
	var out memory.Memory
	if err := change.CheckText(); err != nil {
		return out, &api.Error{Message: err.Error()}
	}
	err := c.call("PUT", "/memories/"+url.PathEscape(id), api.Write{Author: author, Change: change, Revision: revision}, &out)
	return out, err
}

// Delete hides a memory.
func (c *Client) Delete(id, author string) error {
	return c.call("DELETE", "/memories/"+url.PathEscape(id)+"?author="+url.QueryEscape(author), nil, nil)
}

// Lock keeps agents from changing a memory until release is called or this
// process ends. Without a daemon that answers soon, the person can still edit:
// the revision then tells whether the memory changed.
func (c *Client) Lock(id string) (release func()) {
	ctx, cancel := context.WithCancel(context.Background())
	held := make(chan struct{})
	var once sync.Once
	go c.follow(ctx, "POST", "/memories/"+url.PathEscape(id)+"/lock", func() { once.Do(func() { close(held) }) })
	select {
	case <-held:
	case <-time.After(lockTimeout):
	}
	return cancel
}

// Restore undoes Delete.
func (c *Client) Restore(id string) error {
	return c.call("POST", "/memories/"+url.PathEscape(id)+"/restore", nil, nil)
}

// Get returns a memory, the ones it refers to and the ones that refer to it.
func (c *Client) Get(id string) (memory.Full, error) {
	var out memory.Full
	err := c.call("GET", "/memories/"+url.PathEscape(id), nil, &out)
	return out, err
}

// Find returns up to limit memories; an empty query returns the latest ones.
func (c *Client) Find(query string, limit int) ([]memory.Memory, error) {
	var out []memory.Memory
	if err := memory.CheckQuery(query); err != nil {
		return nil, err
	}
	err := c.call("GET", fmt.Sprintf("/memories?limit=%d&q=%s", limit, url.QueryEscape(query)), nil, &out)
	return out, err
}

// Notices returns what should be seen today without being searched for.
func (c *Client) Notices() (memory.Notices, error) {
	var out memory.Notices
	err := c.call("GET", "/notices", nil, &out)
	return out, err
}

// Tags returns the tags in use.
func (c *Client) Tags() ([]memory.Tag, error) {
	var out []memory.Tag
	err := c.call("GET", "/tags", nil, &out)
	return out, err
}

// Use counts one use of each memory, or a search that found none.
func (c *Client) Use(use memory.Use, ids ...string) error {
	return c.call("POST", "/uses", api.Use{Use: use, IDs: ids}, nil)
}

// Feedback saves what an author says about a memory.
func (c *Client) Feedback(id string, f memory.Feedback) error {
	f, err := f.Check() // before JSON replaces invalid UTF-8 silently
	if err != nil {
		return err
	}
	return c.call("POST", "/memories/"+url.PathEscape(id)+"/feedback", f, nil)
}

// Stats sums up how much agents used the memories in the last days.
func (c *Client) Stats() (memory.Stats, error) {
	var out memory.Stats
	err := c.call("GET", "/stats", nil, &out)
	return out, err
}

// Watch calls changed after every write, until ctx ends.
func (c *Client) Watch(ctx context.Context, changed func()) {
	c.follow(ctx, "GET", "/changes", changed)
}

// follow calls line for each line of an answer that does not end, until ctx
// does. It reconnects, and restarts the daemon, as needed.
func (c *Client) follow(ctx context.Context, method, path string, line func()) {
	for ctx.Err() == nil {
		if c.ensure("") == nil {
			c.stream(ctx, method, path, line)
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
}

func (c *Client) stream(ctx context.Context, method, path string, line func()) {
	req, err := http.NewRequestWithContext(ctx, method, "http://mem1"+path, nil)
	if err != nil {
		return
	}
	res, err := c.http.Do(req)
	if err != nil {
		return
	}
	defer res.Body.Close()
	for lines := bufio.NewScanner(res.Body); lines.Scan(); {
		line()
	}
}

// call makes one request, and makes it again while the daemon stops before it
// could have done anything. Errors never have the URL, which can hold what
// someone searched for.
func (c *Client) call(method, path string, in, out any) error {
	for deadline := time.Now().Add(startTimeout); ; {
		ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
		err := c.send(ctx, method, path, in, out)
		cancel()
		var lost *url.Error // no answer, as opposed to an answer that says no
		if !errors.As(err, &lost) {
			return err
		}
		var network *net.OpError
		unsent := errors.As(err, &network) && network.Op == "dial"
		switch {
		case !unsent && method != "GET":
			return fmt.Errorf("the daemon stopped answering: %w. The change may have been saved or not: look with m1 find before you repeat it", lost.Err)
		case lost.Timeout() || time.Now().After(deadline):
			return fmt.Errorf("the daemon stopped answering: %w. Nothing was changed. Try again", lost.Err)
		}
		if err := c.ensure(""); err != nil {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// send makes one request. The host in the URL is a placeholder: every
// request goes to the unix socket.
func (c *Client) send(ctx context.Context, method, path string, in, out any) error {
	body := &bytes.Buffer{}
	if in != nil {
		if err := json.NewEncoder(body).Encode(in); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://mem1"+path, body)
	if err != nil {
		return err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		failure := &api.Error{}
		if err := json.NewDecoder(res.Body).Decode(failure); err != nil {
			return fmt.Errorf("the daemon answered %s", res.Status)
		}
		return failure
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}
