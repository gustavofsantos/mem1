package tui

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/gustavofsantos/mem1/internal/api"
	"github.com/gustavofsantos/mem1/internal/client"
	"github.com/gustavofsantos/mem1/internal/memory"
)

// draft is a text being written in the person's editor. It lives in a file
// until the daemon accepts it, so nothing typed is ever lost.
type draft struct {
	verb     string // add or edit
	id       string // edit only
	revision int    // edit only: the one that was on screen
	original string // what the editor opens with
	path     string // set by open
	opened   time.Time
}

// open prepares the file in dir, or finds the one left from last time, and
// returns the command that edits it.
func (d *draft) open(dir string) (*exec.Cmd, error) {
	editor, err := editor()
	if err != nil {
		return nil, err
	}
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
				fmt.Sscanf(strings.TrimPrefix(filepath.Base(old[0]), name+"-"), "%d.md", &d.revision)
			}
			name += fmt.Sprintf("-%d", d.revision)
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

// text returns what the person wrote, without the fields.
func (d draft) text() string {
	text, _ := d.read()
	return text
}

// fields are the lines at the end of a draft. They exist only here: agents
// have options instead.
var fields = []string{"Importance", "From", "Until", "RRule", "Refs"}

func fieldValues(c memory.Content) []string {
	return []string{c.Importance.String(), c.From, c.Until, c.RRule, c.Refs}
}

// fieldsOf returns the fields of a memory that have a value, as set does.
func fieldsOf(c memory.Content) []string {
	var set []string
	for i, value := range fieldValues(c) {
		if value != "" {
			set = append(set, fields[i]+": "+value)
		}
	}
	return set
}

// template writes a memory the way read takes it.
func template(c memory.Content) string {
	values := fieldValues(c)
	text := c.Text() + "\n\n\n"
	if c.Details != "" {
		text = c.Text() + "\n\n"
	}
	for i, name := range fields {
		text += strings.TrimSpace(name+": "+values[i]) + "\n"
	}
	return text
}

// read separates the text of a draft from its fields, whose names come in
// lower case. A field that was removed has no value.
func (d draft) read() (text string, values map[string]string) {
	b, _ := os.ReadFile(d.path)
	lines := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	values = map[string]string{}
	end := len(lines)
	for ; end > 0; end-- {
		name, value, ok := strings.Cut(strings.TrimSpace(lines[end-1]), ":")
		if name == "" && !ok {
			continue
		}
		if !ok || !slices.ContainsFunc(fields, func(f string) bool { return strings.EqualFold(f, name) }) {
			break
		}
		values[strings.ToLower(name)] = strings.TrimSpace(value)
	}
	return strings.Join(lines[:end], "\n"), values
}

// set returns the fields that have a value, as written.
func (d draft) set() []string {
	_, values := d.read()
	var set []string
	for _, name := range fields {
		if value := values[strings.ToLower(name)]; value != "" {
			set = append(set, name+": "+value)
		}
	}
	return set
}

// change returns what the draft sets, which is everything.
func (d draft) change() (memory.Change, error) {
	text, values := d.read()
	fact, details := memory.Split(text)
	importance, err := memory.ParseImportance(cmp.Or(values["importance"], "normal"))
	from, until, rrule, refs := values["from"], values["until"], values["rrule"], values["refs"]
	return memory.Change{Fact: &fact, Details: &details, Importance: &importance, From: &from, Until: &until, RRule: &rrule, Refs: &refs}, err
}

// finished reports whether the draft should be saved now that the editor is
// closed: it was written to the file, left cleanly and says something new.
// A draft that says nothing new is dropped; any other stays for next time.
func (d draft) finished(clean bool) bool {
	b, _ := os.ReadFile(d.path)
	if text := strings.TrimSpace(string(b)); text == strings.TrimSpace(d.original) || strings.TrimSpace(d.text()) == "" {
		os.Remove(d.path)
		return false
	}
	info, err := os.Stat(d.path)
	return clean && err == nil && !info.ModTime().Equal(d.opened)
}

// save returns the id of the memory that was written.
func (d draft) save(c *client.Client) (string, error) {
	change, err := d.change()
	if err != nil {
		return "", &api.Error{Message: err.Error()}
	}
	var m memory.Memory
	if d.verb == "edit" {
		m, err = c.Edit(d.id, memory.Me, change, d.revision)
	} else {
		m, err = c.Add(memory.Me, change)
	}
	if err != nil {
		return "", err
	}
	os.Remove(d.path)
	return m.ID, nil
}

// Edit changes one memory in the person's editor, outside the interface. What
// is not saved stays as a draft, which the interface opens too.
func Edit(c *client.Client, dir, id string) error {
	defer c.Lock(id)()
	m, err := c.Get(id)
	if err != nil {
		return err
	}
	d := draft{verb: "edit", id: id, revision: m.Revision, original: template(m.Content)}
	cmd, err := d.open(filepath.Join(dir, "drafts"))
	if err != nil {
		return err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err = cmd.Run()
	if exit := (*exec.ExitError)(nil); err != nil && !errors.As(err, &exit) {
		d.finished(false) // a draft nobody saw must not come back
		return fmt.Errorf("the editor did not open: %w. Set $EDITOR", err)
	}
	again := "What you wrote opens again with: m1 edit " + id
	if !d.finished(err == nil) {
		if _, err := os.Stat(d.path); err == nil {
			return errors.New("the editor closed without saving, so nothing was changed. " + again)
		}
		return nil // nothing new was written
	}
	_, err = d.save(c)
	var failure *api.Error
	if errors.As(err, &failure) && failure.Current != nil {
		// Saving again is now a choice, as in the interface.
		next := strings.TrimSuffix(d.path, fmt.Sprintf("-%d.md", d.revision)) + fmt.Sprintf("-%d.md", failure.Current.Revision)
		if err := os.Rename(d.path, next); err != nil {
			return err
		}
		return fmt.Errorf("%w. Nothing was saved. It now says:\n\n%s\n%s\nSaving it there replaces the above", err, template(failure.Current.Content), again)
	}
	if err != nil {
		return fmt.Errorf("%w\n%s", err, again)
	}
	return nil
}
