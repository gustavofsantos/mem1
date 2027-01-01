package tui

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/gustavofsantos/mem1/internal/client"
	"github.com/gustavofsantos/mem1/internal/post"
)

// draft is a text being written in the person's editor. It lives in a file
// until the daemon accepts it, so nothing typed is ever lost.
type draft struct {
	verb     string // add, reply, quote or edit
	id       string // the post it is about; empty for add
	rev      int    // edit only: the revision that was on screen
	original string // what the editor opens with
	path     string // set by open
	opened   time.Time
}

// open prepares the file in dir, or finds the one left from last time, and
// returns the command that edits it.
func (d *draft) open(dir string) (*exec.Cmd, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if d.path == "" {
		name := d.verb
		if d.id != "" {
			name += "-" + d.id
		}
		if d.verb == "edit" {
			// An edit left unfinished still belongs to the revision it began from.
			if old, _ := filepath.Glob(filepath.Join(dir, name+"-*.md")); len(old) > 0 {
				fmt.Sscanf(strings.TrimPrefix(filepath.Base(old[0]), name+"-"), "%d.md", &d.rev)
			}
			name += fmt.Sprintf("-%d", d.rev)
		}
		d.path = filepath.Join(dir, name+".md")
	}
	f, err := os.OpenFile(d.path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err == nil {
		_, err = f.WriteString(d.original)
		err = errors.Join(err, f.Close())
	}
	if err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	info, err := os.Stat(d.path)
	if err != nil {
		return nil, err
	}
	d.opened = info.ModTime()
	editor, err := editor()
	if err != nil {
		return nil, err
	}
	return exec.Command(editor[0], append(editor[1:], d.path)...), nil
}

// editor returns the command in $VISUAL or $EDITOR, or else the first common
// editor that is installed.
func editor() ([]string, error) {
	for _, name := range []string{"VISUAL", "EDITOR"} {
		if command := strings.Fields(os.Getenv(name)); len(command) > 0 {
			return command, nil
		}
	}
	for _, name := range []string{"nvim", "vim", "vi", "nano"} {
		if _, err := exec.LookPath(name); err == nil {
			return []string{name}, nil
		}
	}
	return nil, errors.New("no editor found; set $EDITOR")
}

func (d draft) text() string {
	text, _ := os.ReadFile(d.path)
	return strings.ReplaceAll(string(text), "\r\n", "\n")
}

// finished reports whether the draft should be saved now that the editor is
// closed: it was written to the file, left cleanly and says something new.
// A draft that says nothing new is dropped; any other stays for next time.
func (d draft) finished(clean bool) bool {
	text := strings.TrimSpace(d.text())
	if text == "" || text == strings.TrimSpace(d.original) {
		os.Remove(d.path)
		return false
	}
	info, err := os.Stat(d.path)
	return clean && err == nil && !info.ModTime().Equal(d.opened)
}

// save returns the id of the post that was written.
func (d draft) save(c *client.Client) (string, error) {
	var posts []post.Post
	var err error
	switch text := d.text(); d.verb {
	case "add", "quote":
		posts, err = c.Add(post.Me, text)
	case "reply":
		posts, err = c.Reply(d.id, post.Me, text)
	case "edit":
		_, err = c.Edit(d.id, post.Me, text, d.rev)
	}
	if err != nil {
		return "", err
	}
	os.Remove(d.path)
	if d.verb == "edit" {
		return d.id, nil
	}
	return posts[0].ID, nil
}
