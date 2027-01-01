// Package client talks to the daemon, starting it when needed.
package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/gustavofsantos/mem1/internal/api"
	"github.com/gustavofsantos/mem1/internal/memory"
)

const startTimeout = 10 * time.Second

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
	var exited chan error // not nil once a daemon was started
	for {
		var health api.Health
		err := c.call("GET", "/health", nil, &health)
		switch {
		case err == nil && (build == "" || health.Build == build):
			return nil
		case err == nil:
			// It may already be stopping, so the answer does not matter.
			_ = c.Shutdown()
		case exited == nil:
			if exited, err = c.start(); err != nil {
				return fmt.Errorf("starting the daemon: %w", err)
			}
		}
		select {
		case err := <-exited:
			if err == nil {
				exited = nil // another daemon was serving; look again
				continue
			}
			return fmt.Errorf("the daemon did not start: %w\n%s", err, c.logTail())
		case <-time.After(20 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the daemon did not answer: %w\n%s", err, c.logTail())
		}
	}
}

// start runs the daemon detached from this process and its terminal.
func (c *Client) start() (chan error, error) {
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	log, err := os.OpenFile(api.Log(c.dir), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	defer log.Close()
	cmd := exec.Command(exe, "daemon")
	cmd.Dir = c.dir
	cmd.Env = append(os.Environ(), "MEM1_DIR="+c.dir)
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = detached
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	return exited, nil
}

func (c *Client) logTail() string {
	log, _ := os.ReadFile(api.Log(c.dir))
	lines := strings.Split(strings.TrimSpace(string(log)), "\n")
	return strings.Join(lines[max(0, len(lines)-3):], "\n")
}

// Shutdown asks the daemon to stop. The next Connect starts it again.
func (c *Client) Shutdown() error { return c.call("POST", "/shutdown", nil, nil) }

// Add saves a new memory.
func (c *Client) Add(author string, change memory.Change) (memory.Memory, error) {
	var out memory.Memory
	err := c.call("POST", "/memories", api.Write{Author: author, Change: change}, &out)
	return out, err
}

// Edit adds a revision to a memory. If revision is not zero and is no longer
// the latest, the error is an *api.Error that holds the current memory.
func (c *Client) Edit(id, author string, change memory.Change, revision int) (memory.Memory, error) {
	var out memory.Memory
	err := c.call("PUT", "/memories/"+url.PathEscape(id), api.Write{Author: author, Change: change, Revision: revision}, &out)
	return out, err
}

// Delete hides a memory.
func (c *Client) Delete(id string) error {
	return c.call("DELETE", "/memories/"+url.PathEscape(id), nil, nil)
}

// Restore undoes Delete.
func (c *Client) Restore(id string) error {
	return c.call("POST", "/memories/"+url.PathEscape(id)+"/restore", nil, nil)
}

// Get returns a memory and the ones it refers to.
func (c *Client) Get(id string) (memory.Full, error) {
	var out memory.Full
	err := c.call("GET", "/memories/"+url.PathEscape(id), nil, &out)
	return out, err
}

// Find returns up to limit memories; an empty query returns the latest ones.
func (c *Client) Find(query string, limit int) ([]memory.Memory, error) {
	var out []memory.Memory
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

// Watch calls changed after every write, until ctx ends. It reconnects, and
// restarts the daemon, as needed.
func (c *Client) Watch(ctx context.Context, changed func()) {
	for ctx.Err() == nil {
		if c.ensure("") == nil {
			c.watch(ctx, changed)
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
}

func (c *Client) watch(ctx context.Context, changed func()) {
	req, err := http.NewRequestWithContext(ctx, "GET", "http://mem1/changes", nil)
	if err != nil {
		return
	}
	res, err := c.http.Do(req)
	if err != nil {
		return
	}
	defer res.Body.Close()
	for lines := bufio.NewScanner(res.Body); lines.Scan(); {
		changed()
	}
}

// call makes one request. The host in the URL is a placeholder: every
// request goes to the unix socket.
func (c *Client) call(method, path string, in, out any) error {
	body := &bytes.Buffer{}
	if in != nil {
		if err := json.NewEncoder(body).Encode(in); err != nil {
			return err
		}
	}
	req, err := http.NewRequest(method, "http://mem1"+path, body)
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
