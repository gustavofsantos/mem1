// Package store keeps memories in SQLite. Only the daemon opens it.
package store

import (
	"crypto/rand"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gustavofsantos/mem1/internal/memory"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// schema is version 2, and never changes: databases of that version exist.
//
//go:embed schema.sql
var schema string

// schema3 is what version 3 adds to it, and never changes either.
//
//go:embed schema3.sql
var schema3 string

// schema4 is what version 4 adds to that, and never changes either.
//
//go:embed schema4.sql
var schema4 string

// schema5 is what version 5 adds to that.
//
//go:embed schema5.sql
var schema5 string

// ErrNotFound means no memory in use has the given id.
var ErrNotFound = errors.New("memory not found")

// ErrDeleted is the ErrNotFound of a memory that was deleted.
var ErrDeleted = fmt.Errorf("%w: it was deleted", ErrNotFound)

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
	if err := migrate(db, path); err != nil {
		db.Close()
		return nil, explain(path, err)
	}
	return &Store{db}, nil
}

// schemaVersion grows with each change to the schema. Version 1 was a draft
// that never left development.
const schemaVersion = 5

// explain says what to do about a database that did not open.
func explain(path string, err error) error {
	var failure *sqlite.Error
	if errors.As(err, &failure) {
		switch failure.Code() & 0xff { // the rest is detail about the same problem
		case sqlite3.SQLITE_BUSY, sqlite3.SQLITE_LOCKED:
			return fmt.Errorf("another program is using %s. Close it and try again", path)
		case sqlite3.SQLITE_FULL, sqlite3.SQLITE_IOERR:
			return fmt.Errorf("opening %s: %w. Check that the disk works and has free space", path, err)
		case sqlite3.SQLITE_NOTADB, sqlite3.SQLITE_CORRUPT:
			return fmt.Errorf("%s is damaged or is not a database: %w. Put a backup in its place, or move it away to start empty", path, err)
		}
	}
	return fmt.Errorf("opening %s: %w", path, err)
}

func migrate(db *sql.DB, path string) error {
	// Taking a write lock here makes the exclusive lock effective right away.
	if _, err := db.Exec("BEGIN EXCLUSIVE; COMMIT"); err != nil {
		return err
	}
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	var statements string
	switch {
	case version == schemaVersion:
		return nil
	case version > schemaVersion:
		return errors.New("the database was created by a newer mem1; update this binary")
	case version == 4:
		statements = schema5
	case version == 3:
		statements = schema4 + ";" + schema5
	case version == 2:
		statements = schema3 + ";" + schema4 + ";" + schema5
	case version == 0:
		statements = schema + ";" + schema3 + ";" + schema4 + ";" + schema5
	default:
		return errors.New("the database is from a draft of mem1 that this version cannot read; move mem1.db to another place to start again")
	}
	if version > 0 {
		if err := backup(db, filepath.Join(filepath.Dir(path), fmt.Sprintf("mem1-version%d.db", version))); err != nil {
			return err
		}
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(statements + fmt.Sprintf(";PRAGMA user_version = %d", schemaVersion)); err != nil {
		return err
	}
	return tx.Commit()
}

// backup copies the database to path before a migration. The copy has its
// final name only when it is complete.
func backup(db *sql.DB, path string) (err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("copying it to %s before an update: %w. Nothing was changed", path, err)
		}
	}()
	part := path + ".tmp"
	if err := os.Remove(part); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// SQLite takes an empty file, and this one other users cannot read.
	f, err := os.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	_, err = db.Exec("VACUUM INTO ?", part)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(part, path)
	}
	if err != nil {
		os.Remove(part)
	}
	return err
}

// Close releases the database.
func (s *Store) Close() error { return s.db.Close() }

// Add saves a new memory.
func (s *Store) Add(author string, change memory.Change) (memory.Memory, error) {
	if err := memory.CheckAuthor(author); err != nil {
		return memory.Memory{}, err
	}
	content, err := change.Apply(memory.Content{})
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
// latest one. An edit that changes nothing adds no revision.
func (s *Store) Edit(id, author string, change memory.Change, revision int) (memory.Memory, error) {
	if err := memory.CheckAuthor(author); err != nil {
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
		return memory.Memory{}, ErrDeleted
	}
	if revision != 0 && revision != m.Revision {
		return memory.Memory{}, &ConflictError{Current: m}
	}
	content, err := change.Apply(m.Content)
	if err != nil {
		return memory.Memory{}, err
	}
	if m.Content == content {
		return m, nil
	}
	if m, err = revise(tx, seq, m, author, content); err != nil {
		return memory.Memory{}, err
	}
	return m, tx.Commit()
}

// freeMilli returns the first millisecond from now on that no revision has.
// Two writes can happen in the same one, and the latest must still come first.
func freeMilli(tx *sql.Tx, now int64) (int64, error) {
	for ; ; now++ {
		var taken bool
		err := tx.QueryRow("SELECT EXISTS (SELECT 1 FROM revisions WHERE created_at = ?)", now).Scan(&taken)
		if err != nil || !taken {
			return now, err
		}
	}
}

// checkRefs refuses the references that m does not have yet and cannot have.
// One that it has stays, also after the other memory is deleted.
func checkRefs(tx *sql.Tx, m memory.Memory, refs string) error {
	had := strings.Fields(m.Refs)
	for _, ref := range strings.Fields(refs) {
		if slices.Contains(had, ref) {
			continue
		}
		if ref == m.ID {
			return memory.Errorf("%s cannot refer to itself. Nothing was saved.", ref)
		}
		_, other, err := get(tx, ref)
		switch {
		case errors.Is(err, ErrNotFound):
			return memory.Errorf("no memory has the id %q. Search with: m1 find\nNothing was saved.", ref)
		case err != nil:
			return err
		case other.Deleted:
			return memory.Errorf("the memory %s was deleted. Search with: m1 find\nNothing was saved.", ref)
		}
	}
	return nil
}

// revise adds the next revision of m and indexes it.
func revise(tx *sql.Tx, seq int64, m memory.Memory, author string, content memory.Content) (memory.Memory, error) {
	if err := checkRefs(tx, m, content.Refs); err != nil {
		return m, err
	}
	today := memory.Today()
	periods, err := content.Periods(today, memory.Horizon)
	if err != nil {
		return m, err
	}
	if err := checkCritical(tx, seq, content, today); err != nil {
		return m, err
	}
	m.Content, m.Author, m.Revision = content, author, m.Revision+1
	now, err := freeMilli(tx, time.Now().UnixMilli())
	if err != nil {
		return m, err
	}
	m.RevisedAt = time.UnixMilli(now)
	type statement struct {
		sql  string
		args []any
	}
	statements := []statement{
		{`INSERT INTO revisions (seq, revision, fact, details, importance, valid_from, valid_until, rrule, refs, author, created_at)
			VALUES (?, ?, ?, ?, ?, nullif(?, ''), nullif(?, ''), nullif(?, ''), ?, ?, ?)`,
			[]any{seq, m.Revision, m.Fact, m.Details, int(m.Importance), m.From, m.Until, m.RRule, m.Refs, m.Author, m.RevisedAt.UnixMilli()}},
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
	if err := setPeriods(tx, seq, content.Validity, periods); err != nil {
		return m, err
	}
	// A change to the text or the dates answers a dispute, and others do not.
	disputed, err := texts(tx, "SELECT verdict FROM disputes WHERE seq = ? ORDER BY n DESC LIMIT 1", seq)
	if err != nil {
		return m, err
	}
	m.Disputed = memory.Verdict(strings.Join(disputed, ""))
	return m, verify(tx, seq, m, periods)
}

// verify reads back what revise wrote. Only a defect makes it fail, and then
// nothing may be saved: revisions never change, so it could not be corrected.
// Its errors go to the log, so they do not say what the memory does.
func verify(tx *sql.Tx, seq int64, m memory.Memory, periods []memory.Period) error {
	wrong := func(what string) error { return fmt.Errorf("the %s of %s was not written as it should", what, m.ID) }
	gotSeq, got, err := get(tx, m.ID)
	if errors.Is(err, ErrNotFound) || err == nil && (gotSeq != seq || got != m) {
		return wrong("latest revision")
	} else if err != nil {
		return err
	}
	var indexed bool
	err = tx.QueryRow("SELECT EXISTS (SELECT 1 FROM search WHERE rowid = ? AND fact = ? AND details = ?)", seq, m.Fact, m.Details).Scan(&indexed)
	if err != nil {
		return err
	}
	if !indexed {
		return wrong("search index")
	}
	var days []string
	if m.Validity != (memory.Validity{}) {
		for _, p := range periods {
			days = append(days, p.First+" "+p.Last)
		}
	}
	for _, index := range []struct {
		name, sql string
		want      []string
	}{
		{"index of tags", "SELECT tag FROM tags WHERE seq = ?", memory.Tags(m.Fact + "\n" + m.Details)},
		{"index of periods", "SELECT first_day || ' ' || last_day FROM periods WHERE seq = ?", days},
	} {
		got, err := texts(tx, index.sql, seq)
		if err != nil {
			return err
		}
		slices.Sort(got)
		slices.Sort(index.want)
		if !slices.Equal(got, index.want) {
			return wrong(index.name)
		}
	}
	return nil
}

// texts returns the only column of a query.
func texts(tx *sql.Tx, sql string, args ...any) ([]string, error) {
	rows, err := tx.Query(sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []string
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			return nil, err
		}
		all = append(all, text)
	}
	return all, rows.Err()
}

func setPeriods(tx *sql.Tx, seq int64, v memory.Validity, periods []memory.Period) error {
	if _, err := tx.Exec("DELETE FROM periods WHERE seq = ?", seq); err != nil {
		return err
	}
	if v == (memory.Validity{}) {
		return nil
	}
	for _, p := range periods {
		if _, err := tx.Exec("INSERT INTO periods (seq, first_day, last_day) VALUES (?, ?, ?)", seq, p.First, p.Last); err != nil {
			return err
		}
	}
	return nil
}

// margin is how long before the horizon the periods are computed again, so
// that it happens about once a month.
const margin = 30

// refresh moves the horizon as days go by.
func (s *Store) refresh(today string) error {
	var horizon string
	if err := s.db.QueryRow("SELECT day FROM horizon").Scan(&horizon); err != nil {
		return err
	}
	// A horizon that is too far was computed while the clock was wrong, and the
	// days before that are missing.
	if horizon >= memory.AddDays(today, memory.Horizon-margin) && horizon <= memory.AddDays(today, memory.Horizon) {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Deleted ones too: they can be restored. Those that do not recur may begin
	// after the previous horizon.
	dated, err := query(tx, "WHERE coalesce(valid_from, valid_until, rrule) IS NOT NULL")
	if err != nil {
		return err
	}
	for _, m := range dated {
		var seq int64
		if err := tx.QueryRow("SELECT seq FROM memories WHERE id = ?", m.ID).Scan(&seq); err != nil {
			return err
		}
		periods, err := m.Periods(today, memory.Horizon)
		if err != nil {
			// Its label says so too. The others must still be seen.
			slog.Error("a memory has no dates", "id", m.ID, "error", err)
		}
		if err := setPeriods(tx, seq, m.Validity, periods); err != nil {
			return err
		}
	}
	if _, err := tx.Exec("UPDATE horizon SET day = ?", memory.AddDays(today, memory.Horizon)); err != nil {
		return err
	}
	return tx.Commit()
}

// checkCritical refuses content if too many critical memories would apply on
// the same day.
func checkCritical(tx *sql.Tx, seq int64, content memory.Content, today string) error {
	if content.Importance != memory.Critical {
		return nil
	}
	periods, err := content.Periods(today, memory.Horizon)
	if err != nil {
		return err
	}
	others, err := query(tx, "WHERE importance = 2 AND deleted_at IS NULL AND seq <> ?", seq)
	if err != nil {
		return err
	}
	// The number that apply only grows on the first day of a period.
	days := []string{today}
	theirs := make([][]memory.Period, len(others))
	for i, m := range others {
		if theirs[i], err = m.Periods(today, memory.Horizon); err != nil {
			return memory.Errorf("%v in the critical memory %s, so the days it applies on are unknown. Nothing was saved.\n"+
				"Correct it first with: m1 edit set %s --rrule <rule>. See: m1 guide dates", err, m.ID, m.ID)
		}
		for _, p := range theirs[i] {
			days = append(days, max(p.First, today))
		}
	}
	for _, p := range periods {
		days = append(days, max(p.First, today))
	}
	slices.Sort(days)
	in := func(periods []memory.Period, day string) bool {
		return slices.ContainsFunc(periods, func(p memory.Period) bool { return p.First <= day && day <= p.Last })
	}
	for _, day := range slices.Compact(days) {
		if !in(periods, day) {
			continue
		}
		var same []string
		for i, m := range others {
			if in(theirs[i], day) {
				same = append(same, m.ID+" · "+m.Fact)
			}
		}
		if len(same) >= memory.MaxCritical {
			return memory.Errorf("at most %d critical memories can apply on the same day. On %s there are:\n%s\n"+
				"Nothing was saved. Use high for this one, or edit one of those.",
				memory.MaxCritical, day, strings.Join(same, "\n"))
		}
	}
	return nil
}

// Delete hides a memory.
func (s *Store) Delete(id string) error {
	err := affected(s.db.Exec("UPDATE memories SET deleted_at = ? WHERE id = ? AND deleted_at IS NULL", time.Now().UnixMilli(), id))
	if errors.Is(err, ErrNotFound) {
		if _, _, err := get(s.db, id); err == nil {
			return ErrDeleted
		}
	}
	return err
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
	today := memory.Today()
	if err := checkCritical(tx, seq, m.Content, today); err != nil {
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

// Get returns a memory, the ones it refers to, deleted or not, and the ones that
// refer to it.
func (s *Store) Get(id string) (memory.Full, error) {
	seq, m, err := get(s.db, id)
	if err != nil {
		return memory.Full{}, err
	}
	if m.Deleted {
		return memory.Full{}, ErrDeleted
	}
	full := memory.Full{Memory: m}
	for _, ref := range strings.Fields(m.Refs) {
		_, r, err := get(s.db, ref)
		if err != nil {
			return memory.Full{}, err
		}
		full.References = append(full.References, r)
	}
	if full.Disputes, err = s.disputes(seq); err != nil {
		return full, err
	}
	full.ReferredBy, err = query(s.db, "WHERE deleted_at IS NULL AND instr(refs, ?) > 0 ORDER BY created_at DESC", id)
	return full, err
}

// Notices returns what should be seen today without being searched for.
func (s *Store) Notices() (memory.Notices, error) { return s.notices(memory.Today()) }

func (s *Store) notices(today string) (n memory.Notices, err error) {
	if err := s.refresh(today); err != nil {
		return n, err
	}
	// The + keeps SQLite on the index of critical ones, which are few.
	n.Critical, err = query(s.db, `WHERE importance = 2 AND deleted_at IS NULL
		AND (coalesce(valid_from, valid_until, rrule) IS NULL
			OR EXISTS (SELECT 1 FROM periods p WHERE p.seq = latest.seq AND p.first_day <= ?1 AND p.last_day >= ?1))
		ORDER BY +created_at DESC, +r_seq DESC`, today)
	if err != nil {
		return n, err
	}
	// Something that began and has no end is no news.
	n.Dates, err = query(s.db, `JOIN (SELECT seq AS near, min(first_day) AS day FROM periods INDEXED BY periods_day
			WHERE last_day >= ?1 AND first_day <= ?2 AND (last_day < ?3 OR first_day > ?1) GROUP BY seq) ON near = latest.seq
		WHERE deleted_at IS NULL AND (importance < 2 OR day > ?1)
		ORDER BY importance DESC, day, latest.seq`, today, memory.AddDays(today, memory.Soon), memory.Forever)
	return n, err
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

// Find returns up to limit memories that match query. Tags in the query are
// filters that include their subtags; any word may match. With words, the most
// relevant come first, and importance adds to it; without, the latest.
func (s *Store) Find(text string, limit int) ([]memory.Memory, error) {
	if err := memory.CheckQuery(text); err != nil {
		return nil, err
	}
	where, args := "WHERE deleted_at IS NULL", []any{}
	for _, tag := range memory.Tags(text) {
		where += " AND latest.seq IN (SELECT seq FROM tags WHERE tag = ? OR (tag > ? AND tag < ?))"
		args = append(args, tag, tag+"/", tag+"0") // "0" follows "/" in ASCII
	}
	words := strings.TrimSpace(memory.WithoutTags(text))
	match := matchExpr(words)
	if words != "" && match == "" && len(args) == 0 {
		return []memory.Memory{}, nil // only punctuation, which is not indexed
	}
	if match != "" {
		// bm25 is lower for a better match. Importance multiplies it: if it came
		// first, a few important memories that share one common word with the
		// query would hide the one that answers it. What ended is no longer
		// important. A word in the fact says more about a memory than one in the
		// details.
		where = "JOIN search ON search.rowid = latest.seq " + where + ` AND search MATCH ?
			ORDER BY bm25(search, 2, 1) * (1 + 0.5 * CASE WHEN valid_until < ? THEN 0 ELSE importance END), latest.seq DESC`
		args = append(args, match, memory.Today())
	} else {
		where += " ORDER BY created_at DESC, r_seq DESC"
	}
	return query(s.db, where+" LIMIT ?", append(args, limit)...)
}

// matchExpr builds an FTS5 query where any word may match. Longer words also
// match as prefixes, so "daemon" finds "daemons". It is empty if no word has a
// letter or a number: the comma of "#tag, " is not a word to look for.
func matchExpr(text string) string {
	var terms []string
	for _, w := range queryWords(text) {
		term := `"` + w + `"`
		if utf8.RuneCountInString(w) >= 4 {
			term += "*"
		}
		terms = append(terms, term)
	}
	return strings.Join(terms, " OR ")
}

// camelParts finds the words in chargeOnce or HTTPServer.
var camelParts = regexp.MustCompile(`[A-Z]+[a-z]*|[a-z]+|[0-9]+`)

// queryWords returns the distinct words of text, in lower case. They are split
// where the index splits them, since FTS5 would look for store/store.go as
// three words in a row. A name in camel case, which the index keeps whole, also
// gives its parts.
func queryWords(text string) []string {
	var words []string
	add := func(w string) {
		if w = strings.ToLower(w); !slices.Contains(words, w) {
			words = append(words, w)
		}
	}
	whole := strings.FieldsFunc(text, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r)
	})
	// What is only marks, such as a loose accent, is not a word.
	whole = slices.DeleteFunc(whole, func(w string) bool {
		return !strings.ContainsFunc(w, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) })
	})
	for _, w := range whole {
		add(w)
	}
	for _, w := range whole {
		if strings.ContainsFunc(w, func(r rune) bool { return r >= utf8.RuneSelf }) {
			continue // the parts of an accented word would be pieces of it
		}
		if parts := splitCamel(w); len(parts) > 1 {
			for _, part := range parts {
				if len(part) > 1 {
					add(part)
				}
			}
		}
	}
	return words
}

// splitCamel splits HTTPServer2 into HTTP, Server and 2.
func splitCamel(w string) []string {
	var parts []string
	for _, part := range camelParts.FindAllString(w, -1) {
		// The last capital of a run begins the next word.
		if i := strings.IndexFunc(part, unicode.IsLower); i > 1 {
			parts = append(parts, part[:i-1], part[i-1:])
		} else {
			parts = append(parts, part)
		}
	}
	return parts
}

const columns = `latest.seq, id, latest.fact, latest.details, importance,
	coalesce(valid_from, ''), coalesce(valid_until, ''), coalesce(rrule, ''), refs,
	revision, author, created_at, deleted_at IS NOT NULL,
	coalesce((SELECT verdict FROM disputes d WHERE d.seq = latest.seq ORDER BY n DESC LIMIT 1), '')`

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

// scan reads columns, and into before what the query has before them.
func scan(rows *sql.Rows, before ...any) (seq int64, m memory.Memory, err error) {
	var ms int64
	into := append(before, &seq, &m.ID, &m.Fact, &m.Details, &m.Importance, &m.From, &m.Until, &m.RRule, &m.Refs, &m.Revision, &m.Author, &ms, &m.Deleted, &m.Disputed)
	if err := rows.Scan(into...); err != nil {
		return 0, m, err
	}
	m.RevisedAt = time.UnixMilli(ms)
	return seq, m, nil
}
