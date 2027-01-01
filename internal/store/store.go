// Package store keeps memories in SQLite. Only the daemon opens it.
package store

import (
	"crypto/rand"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gustavofsantos/mem1/internal/memory"
	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

// maxHits bounds how many matches are read to rank them.
const maxHits = 1000

// ErrNotFound means no memory in use has the given id.
var ErrNotFound = errors.New("memory not found")

// ConflictError means the memory changed after the revision being edited.
type ConflictError struct{ Current memory.Memory }

func (e *ConflictError) Error() string { return "the memory changed while you were editing" }

// Store is the database. Its single connection locks the file, so that
// no other program changes it behind the daemon.
type Store struct{ db *sql.DB }

// Open opens or creates the database at path. It fails if another process
// still holds it after a few seconds.
func Open(path string) (*Store, error) {
	// Create the file first so that it is never readable by other users.
	// SQLite gives the WAL the same permissions.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	f.Close()

	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	slash := filepath.ToSlash(abs)
	if !strings.HasPrefix(slash, "/") { // Windows drive letter
		slash = "/" + slash
	}
	pragmas := url.Values{"_pragma": {
		"busy_timeout(5000)",
		"locking_mode(EXCLUSIVE)",
		"journal_mode(WAL)",
		"synchronous(FULL)",
		"foreign_keys(ON)",
	}}
	dsn := (&url.URL{Scheme: "file", Path: slash, RawQuery: pragmas.Encode()}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db}, nil
}

// schemaVersion grows with each change to the schema. Version 1 was a draft
// that never left development.
const schemaVersion = 2

func migrate(db *sql.DB) error {
	// Taking a write lock here makes the exclusive lock effective right away.
	if _, err := db.Exec("BEGIN EXCLUSIVE; COMMIT"); err != nil {
		return err
	}
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	switch {
	case version == schemaVersion:
		return nil
	case version > schemaVersion:
		return errors.New("the database was created by a newer mem1; update this binary")
	case version != 0:
		return errors.New("the database is from a draft of mem1 that this version cannot read; move mem1.db to another place to start again")
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(schema + fmt.Sprintf(";PRAGMA user_version = %d", schemaVersion)); err != nil {
		return err
	}
	return tx.Commit()
}

// Close releases the database.
func (s *Store) Close() error { return s.db.Close() }

// Add saves text as a new memory.
func (s *Store) Add(author, text string) (memory.Memory, error) {
	content, err := memory.Parse(text)
	if err != nil {
		return memory.Memory{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return memory.Memory{}, err
	}
	defer tx.Rollback()
	id, err := newID(tx)
	if err != nil {
		return memory.Memory{}, err
	}
	res, err := tx.Exec("INSERT INTO memories (id, revision) VALUES (?, 0)", id)
	if err != nil {
		return memory.Memory{}, err
	}
	seq, err := res.LastInsertId()
	if err != nil {
		return memory.Memory{}, err
	}
	m, err := revise(tx, seq, memory.Memory{ID: id}, author, content)
	if err != nil {
		return memory.Memory{}, err
	}
	return m, tx.Commit()
}

// Edit adds a revision to a memory. If revision is not zero, it must be the
// latest one. Saving the same text again changes nothing.
func (s *Store) Edit(id, author, text string, revision int) (memory.Memory, error) {
	content, err := memory.Parse(text)
	if err != nil {
		return memory.Memory{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return memory.Memory{}, err
	}
	defer tx.Rollback()
	seq, m, err := get(tx, id)
	if err != nil {
		return memory.Memory{}, err
	}
	if m.Deleted {
		return memory.Memory{}, ErrNotFound
	}
	if revision != 0 && revision != m.Revision {
		return memory.Memory{}, &ConflictError{Current: m}
	}
	if m.Content == content {
		return m, nil
	}
	if m, err = revise(tx, seq, m, author, content); err != nil {
		return memory.Memory{}, err
	}
	return m, tx.Commit()
}

// revise adds the next revision of m and indexes it.
func revise(tx *sql.Tx, seq int64, m memory.Memory, author string, content memory.Content) (memory.Memory, error) {
	for _, ref := range memory.Refs(content.Fact + "\n" + content.Details) {
		if _, _, err := get(tx, ref); errors.Is(err, ErrNotFound) {
			return m, memory.Errorf("[[%s]] does not name a memory. Nothing was saved.", ref)
		} else if err != nil {
			return m, err
		}
	}
	if err := checkImportant(tx, seq, content); err != nil {
		return m, err
	}
	m.Content, m.Author, m.Revision = content, author, m.Revision+1
	m.RevisedAt = time.UnixMilli(time.Now().UnixMilli())
	type statement struct {
		sql  string
		args []any
	}
	statements := []statement{
		{"INSERT INTO revisions (seq, revision, fact, details, important, applies, author, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
			[]any{seq, m.Revision, m.Fact, m.Details, m.Important, m.When.String(), m.Author, m.RevisedAt.UnixMilli()}},
		{"UPDATE memories SET revision = ? WHERE seq = ?", []any{m.Revision, seq}},
		{"DELETE FROM search WHERE rowid = ?", []any{seq}},
		{"INSERT INTO search (rowid, fact, details) VALUES (?, ?, ?)", []any{seq, m.Fact, m.Details}},
		{"DELETE FROM tags WHERE seq = ?", []any{seq}},
	}
	for _, tag := range memory.Tags(m.Fact + "\n" + m.Details) {
		statements = append(statements, statement{"INSERT INTO tags (tag, seq) VALUES (?, ?)", []any{tag, seq}})
	}
	for _, st := range statements {
		if _, err := tx.Exec(st.sql, st.args...); err != nil {
			return m, err
		}
	}
	return m, nil
}

// checkImportant refuses content if too many important memories would apply
// on some day of the next year.
func checkImportant(tx *sql.Tx, seq int64, content memory.Content) error {
	if !content.Important {
		return nil
	}
	others, err := query(tx, "WHERE important = 1 AND deleted_at IS NULL AND seq <> ?", seq)
	if err != nil {
		return err
	}
	day := memory.Day(time.Now())
	for range 366 {
		if content.When.Applies(day) {
			var same []string
			for _, m := range others {
				if m.When.Applies(day) {
					same = append(same, m.ID+" · "+m.Fact)
				}
			}
			if len(same) >= memory.MaxImportant {
				return memory.Errorf("at most %d important memories can apply at the same time. On %s there are:\n%s\n"+
					"Nothing was saved. Save this one without Important, or edit one of those.",
					memory.MaxImportant, day.Format(time.DateOnly), strings.Join(same, "\n"))
			}
		}
		day = day.AddDate(0, 0, 1)
	}
	return nil
}

// Delete hides a memory.
func (s *Store) Delete(id string) error {
	res, err := s.db.Exec("UPDATE memories SET deleted_at = ? WHERE id = ? AND deleted_at IS NULL", time.Now().UnixMilli(), id)
	return affected(res, err)
}

// Restore undoes Delete.
func (s *Store) Restore(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	seq, m, err := get(tx, id)
	if err != nil {
		return err
	}
	if err := checkImportant(tx, seq, m.Content); err != nil {
		return err
	}
	if err := affected(tx.Exec("UPDATE memories SET deleted_at = NULL WHERE seq = ? AND deleted_at IS NOT NULL", seq)); err != nil {
		return err
	}
	return tx.Commit()
}

func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	return ErrNotFound
}

// newID returns an unused id. The alphabet has no i, l, o or u, and its 32
// letters divide 256, so every id is equally likely.
func newID(tx *sql.Tx) (string, error) {
	const alphabet = "0123456789abcdefghjkmnpqrstvwxyz"
	for {
		b := make([]byte, 6)
		rand.Read(b)
		for i := range b {
			b[i] = alphabet[int(b[i])%len(alphabet)]
		}
		var used bool
		err := tx.QueryRow("SELECT EXISTS (SELECT 1 FROM memories WHERE id = ?)", string(b)).Scan(&used)
		if err != nil || !used {
			return string(b), err
		}
	}
}

// Get returns a memory and the ones it refers to, deleted or not.
func (s *Store) Get(id string) (memory.Full, error) {
	_, m, err := get(s.db, id)
	if err != nil {
		return memory.Full{}, err
	}
	if m.Deleted {
		return memory.Full{}, ErrNotFound
	}
	full := memory.Full{Memory: m}
	for _, ref := range memory.Refs(m.Fact + "\n" + m.Details) {
		_, r, err := get(s.db, ref)
		if err != nil {
			return memory.Full{}, err
		}
		full.Refs = append(full.Refs, r)
	}
	return full, nil
}

// Notices returns what should be seen today without being searched for.
func (s *Store) Notices() (memory.Notices, error) {
	all, err := query(s.db, "WHERE deleted_at IS NULL AND (important = 1 OR applies <> '') ORDER BY created_at DESC, seq DESC")
	if err != nil {
		return memory.Notices{}, err
	}
	today := memory.Day(time.Now())
	notices := memory.Notices{Important: []memory.Memory{}, Dates: []memory.Memory{}}
	for _, m := range all {
		switch {
		case m.Notice(today):
			notices.Important = append(notices.Important, m)
		case m.When.Near(today):
			notices.Dates = append(notices.Dates, m)
		}
	}
	return notices, nil
}

// Tags returns the tags in use, sorted so that subtags follow their parent.
// Parents that only appear in subtags are included.
func (s *Store) Tags() ([]memory.Tag, error) {
	rows, err := s.db.Query("SELECT tag, seq FROM tags JOIN memories USING (seq) WHERE deleted_at IS NULL")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	memories := map[string]map[int64]bool{}
	for rows.Next() {
		var tag string
		var seq int64
		if err := rows.Scan(&tag, &seq); err != nil {
			return nil, err
		}
		for i := 0; i <= len(tag); i++ {
			if i == len(tag) || tag[i] == '/' {
				if memories[tag[:i]] == nil {
					memories[tag[:i]] = map[int64]bool{}
				}
				memories[tag[:i]][seq] = true
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	tags := make([]memory.Tag, 0, len(memories))
	for name, in := range memories {
		tags = append(tags, memory.Tag{Name: name, Memories: len(in)})
	}
	slices.SortFunc(tags, func(a, b memory.Tag) int {
		return slices.Compare(strings.Split(a.Name, "/"), strings.Split(b.Name, "/"))
	})
	return tags, nil
}

// Find returns up to limit memories that best match query. Tags in the query
// are filters that include their subtags; any word may match. Without words,
// the latest come first. Important memories that apply today come before all.
func (s *Store) Find(text string, limit int) ([]memory.Memory, error) {
	where, args := "WHERE deleted_at IS NULL", []any{}
	for _, tag := range memory.Tags(text) {
		where += " AND seq IN (SELECT seq FROM tags WHERE tag = ? OR (tag > ? AND tag < ?))"
		args = append(args, tag, tag+"/", tag+"0") // "0" follows "/" in ASCII
	}
	if words := strings.TrimSpace(memory.WithoutTags(text)); words != "" {
		// A word in the fact says more about a memory than one in the details.
		where = "JOIN search ON search.rowid = seq " + where + " AND search MATCH ? ORDER BY bm25(search, 2, 1), seq DESC"
		args = append(args, matchExpr(words))
	} else {
		where += " ORDER BY created_at DESC, seq DESC"
	}
	found, err := query(s.db, where+" LIMIT ?", append(args, maxHits)...)
	if err != nil {
		return nil, err
	}
	today := memory.Day(time.Now())
	slices.SortStableFunc(found, func(a, b memory.Memory) int {
		switch {
		case a.Notice(today) == b.Notice(today):
			return 0
		case a.Notice(today):
			return -1
		}
		return 1
	})
	return found[:min(limit, len(found))], nil
}

// matchExpr builds an FTS5 query where any word may match. Longer words also
// match as prefixes, so "daemon" finds "daemons".
func matchExpr(words string) string {
	var terms []string
	for w := range strings.FieldsSeq(words) {
		term := `"` + strings.ReplaceAll(w, `"`, `""`) + `"`
		if utf8.RuneCountInString(w) >= 4 {
			term += "*"
		}
		terms = append(terms, term)
	}
	return strings.Join(terms, " OR ")
}

const columns = "seq, id, latest.fact, latest.details, important, applies, revision, author, created_at, deleted_at IS NOT NULL"

// queryer is a database or a transaction.
type queryer interface {
	Query(string, ...any) (*sql.Rows, error)
}

// get returns a memory even if it is deleted.
func get(q queryer, id string) (seq int64, m memory.Memory, err error) {
	rows, err := q.Query("SELECT "+columns+" FROM latest WHERE id = ?", id)
	if err != nil {
		return 0, m, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return 0, m, err
		}
		return 0, m, ErrNotFound
	}
	return scan(rows)
}

func query(q queryer, where string, args ...any) ([]memory.Memory, error) {
	rows, err := q.Query("SELECT "+columns+" FROM latest "+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := []memory.Memory{}
	for rows.Next() {
		_, m, err := scan(rows)
		if err != nil {
			return nil, err
		}
		found = append(found, m)
	}
	return found, rows.Err()
}

func scan(rows *sql.Rows) (seq int64, m memory.Memory, err error) {
	var applies string
	var ms int64
	if err := rows.Scan(&seq, &m.ID, &m.Fact, &m.Details, &m.Important, &applies, &m.Revision, &m.Author, &ms, &m.Deleted); err != nil {
		return 0, m, err
	}
	m.RevisedAt = time.UnixMilli(ms)
	m.When, err = memory.ParseSchedule(applies)
	return seq, m, err
}
