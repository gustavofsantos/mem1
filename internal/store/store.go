// Package store keeps posts in SQLite. Only the daemon opens it.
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

	"github.com/gustavofsantos/mem1/internal/post"
	_ "modernc.org/sqlite"
)

// migrations run in order; PRAGMA user_version counts the ones applied.
// Never edit an entry that was released: append a new one.
var migrations = []string{schema}

//go:embed schema.sql
var schema string

// maxHits bounds how many matching posts are read to build the results.
const maxHits = 1000

// ErrNotFound means no live post has the given id.
var ErrNotFound = errors.New("post not found")

// ConflictError means the post changed after the revision being edited.
type ConflictError struct{ Current post.Post }

func (e *ConflictError) Error() string { return "the post changed while you were editing" }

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

func migrate(db *sql.DB) error {
	// Taking a write lock here makes the exclusive lock effective right away.
	if _, err := db.Exec("BEGIN EXCLUSIVE; COMMIT"); err != nil {
		return err
	}
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > len(migrations) {
		return errors.New("the database was created by a newer mem1; update this binary")
	}
	for i := version; i < len(migrations); i++ {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i] + fmt.Sprintf(";PRAGMA user_version = %d", i+1)); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// Close releases the database.
func (s *Store) Close() error { return s.db.Close() }

// Add saves text as a new thread and returns its posts.
func (s *Store) Add(author, text string) ([]post.Post, error) { return s.write("", author, text) }

// Reply appends text to the end of the thread that contains id and returns
// the new posts.
func (s *Store) Reply(id, author, text string) ([]post.Post, error) {
	if id == "" {
		return nil, ErrNotFound
	}
	return s.write(id, author, text)
}

func (s *Store) write(replyTo, author, text string) ([]post.Post, error) {
	bodies, err := post.Split(text)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var thread string
	var last int
	if replyTo != "" {
		// Deleted posts keep their position, so count them too.
		err := tx.QueryRow(`SELECT thread, max(pos) FROM posts
			WHERE thread = (SELECT thread FROM posts WHERE id = ? AND deleted_at IS NULL)
			GROUP BY thread`, replyTo).Scan(&thread, &last)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
	}

	now := time.UnixMilli(time.Now().UnixMilli())
	posts := make([]post.Post, 0, len(bodies))
	for i, body := range bodies {
		id, err := newID(tx)
		if err != nil {
			return nil, err
		}
		if thread == "" {
			thread = id
		}
		p := post.Post{ID: id, Pos: last + i + 1, Body: body, Author: author, CreatedAt: now, Rev: 1}
		res, err := tx.Exec("INSERT INTO posts (id, thread, pos, body, author, created_at) VALUES (?, ?, ?, ?, ?, ?)",
			p.ID, thread, p.Pos, p.Body, p.Author, now.UnixMilli())
		if err != nil {
			return nil, err
		}
		seq, err := res.LastInsertId()
		if err != nil {
			return nil, err
		}
		if err := index(tx, seq, body); err != nil {
			return nil, err
		}
		posts = append(posts, p)
	}
	return posts, tx.Commit()
}

// index replaces the tags and references recorded for a post.
func index(tx *sql.Tx, seq int64, body string) error {
	for _, table := range []string{"tags", "refs"} {
		if _, err := tx.Exec("DELETE FROM "+table+" WHERE seq = ?", seq); err != nil {
			return err
		}
	}
	for _, tag := range post.Tags(body) {
		if _, err := tx.Exec("INSERT INTO tags (tag, seq) VALUES (?, ?)", tag, seq); err != nil {
			return err
		}
	}
	for _, ref := range post.Refs(body) {
		var live bool
		if err := tx.QueryRow("SELECT EXISTS (SELECT 1 FROM posts WHERE id = ? AND deleted_at IS NULL)", ref.ID).Scan(&live); err != nil {
			return err
		}
		if !live {
			return post.Errorf("[[%s]] does not name a post. Nothing was saved.", ref.ID)
		}
		if _, err := tx.Exec("INSERT OR IGNORE INTO refs (seq, target, quote) VALUES (?, ?, ?)", seq, ref.ID, ref.Quote); err != nil {
			return err
		}
	}
	return nil
}

// Edit replaces the text of one post and keeps the old text as a revision.
// If rev is not zero, it must be the current revision.
func (s *Store) Edit(id, author, text string, rev int) (post.Post, error) {
	bodies, err := post.Split(text)
	if err != nil {
		return post.Post{}, err
	}
	if len(bodies) > 1 {
		return post.Post{}, post.Errorf("edit replaces one post, and the text has %d. Nothing was saved.\nUse reply to continue the thread.", len(bodies))
	}
	tx, err := s.db.Begin()
	if err != nil {
		return post.Post{}, err
	}
	defer tx.Rollback()

	var seq int64
	p, err := scan(tx.QueryRow("SELECT "+columns+", seq FROM posts WHERE id = ? AND deleted_at IS NULL", id), &seq)
	if err != nil {
		return post.Post{}, err
	}
	if rev != 0 && rev != p.Rev {
		return post.Post{}, &ConflictError{Current: p}
	}
	if p.Body == bodies[0] {
		return p, nil
	}
	if _, err := tx.Exec("INSERT INTO revisions (seq, rev, body, author, replaced_at) VALUES (?, ?, ?, ?, ?)",
		seq, p.Rev, p.Body, p.Author, time.Now().UnixMilli()); err != nil {
		return post.Post{}, err
	}
	p.Body, p.Author, p.Rev = bodies[0], author, p.Rev+1
	if _, err := tx.Exec("UPDATE posts SET body = ?, author = ?, rev = ? WHERE seq = ?", p.Body, p.Author, p.Rev, seq); err != nil {
		return post.Post{}, err
	}
	if err := index(tx, seq, p.Body); err != nil {
		return post.Post{}, err
	}
	return p, tx.Commit()
}

// Delete hides a post or, if it is the first one, its whole thread. It
// refuses while a live post elsewhere quotes what would be hidden.
func (s *Store) Delete(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	p, err := scan(tx.QueryRow("SELECT "+columns+" FROM posts WHERE id = ? AND deleted_at IS NULL", id))
	if err != nil {
		return err
	}
	scope := "id = ?"
	if p.Pos == 1 {
		scope = "thread = ?"
	}
	rows, err := tx.Query(`SELECT DISTINCT q.id FROM refs JOIN posts q USING (seq)
		WHERE refs.quote = 1 AND q.deleted_at IS NULL
		AND refs.target IN (SELECT id FROM posts WHERE deleted_at IS NULL AND `+scope+`)
		AND q.id NOT IN (SELECT id FROM posts WHERE `+scope+`)`, id, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	var quotes []string
	for rows.Next() {
		var q string
		if err := rows.Scan(&q); err != nil {
			return err
		}
		quotes = append(quotes, q)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if quotes != nil {
		return post.Errorf("%s is quoted by %s. Edit that first.", id, strings.Join(quotes, ", "))
	}
	if _, err := tx.Exec("UPDATE posts SET deleted_at = ? WHERE deleted_at IS NULL AND "+scope, time.Now().UnixMilli(), id); err != nil {
		return err
	}
	return tx.Commit()
}

// Restore undoes Delete, bringing back exactly what it hid.
func (s *Store) Restore(id string) error {
	res, err := s.db.Exec(`UPDATE posts SET deleted_at = NULL
		WHERE (id = ?1 OR thread = ?1) AND deleted_at = (SELECT deleted_at FROM posts WHERE id = ?1)`, id)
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
		err := tx.QueryRow("SELECT EXISTS (SELECT 1 FROM posts WHERE id = ?)", string(b)).Scan(&used)
		if err != nil || !used {
			return string(b), err
		}
	}
}

// Thread returns the live posts of the thread that contains id, and what
// they quote. Quotes inside quotes are not followed.
func (s *Store) Thread(id string) (post.Thread, error) {
	posts, err := s.posts(id)
	if err != nil {
		return post.Thread{}, err
	}
	t := post.Thread{Posts: posts, Quoted: map[string][]post.Post{}}
	for _, p := range posts {
		for _, ref := range post.Refs(p.Body) {
			if !ref.Quote || t.Quoted[ref.ID] != nil {
				continue
			}
			quoted, err := s.posts(ref.ID)
			if errors.Is(err, ErrNotFound) {
				continue
			}
			if err != nil {
				return post.Thread{}, err
			}
			if quoted[0].ID != ref.ID {
				quoted = slices.DeleteFunc(quoted, func(p post.Post) bool { return p.ID != ref.ID })
			}
			t.Quoted[ref.ID] = quoted
		}
	}
	return t, nil
}

func (s *Store) posts(id string) ([]post.Post, error) {
	rows, err := s.db.Query(`SELECT `+columns+` FROM posts
		WHERE thread = (SELECT thread FROM posts WHERE id = ? AND deleted_at IS NULL)
		AND deleted_at IS NULL ORDER BY pos`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var posts []post.Post
	for rows.Next() {
		p, err := scan(rows)
		if err != nil {
			return nil, err
		}
		posts = append(posts, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if posts == nil {
		return nil, ErrNotFound
	}
	return posts, nil
}

// Tags returns the tags in use, sorted so that subtags follow their parent.
// Parents that only appear in subtags are included.
func (s *Store) Tags() ([]post.Tag, error) {
	rows, err := s.db.Query("SELECT DISTINCT tag, thread FROM tags JOIN posts USING (seq) WHERE deleted_at IS NULL")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	threads := map[string]map[string]bool{}
	for rows.Next() {
		var tag, thread string
		if err := rows.Scan(&tag, &thread); err != nil {
			return nil, err
		}
		for i := 0; i <= len(tag); i++ {
			if i == len(tag) || tag[i] == '/' {
				if threads[tag[:i]] == nil {
					threads[tag[:i]] = map[string]bool{}
				}
				threads[tag[:i]][thread] = true
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	tags := make([]post.Tag, 0, len(threads))
	for name, in := range threads {
		tags = append(tags, post.Tag{Name: name, Threads: len(in)})
	}
	slices.SortFunc(tags, func(a, b post.Tag) int {
		return slices.Compare(strings.Split(a.Name, "/"), strings.Split(b.Name, "/"))
	})
	return tags, nil
}

// Find returns up to limit threads that best match query. Tags in the query are
// filters that include their subtags; any word may match. Without words, the most recently active
// threads come first.
func (s *Store) Find(query string, limit int) ([]post.Result, error) {
	where, args := "p.deleted_at IS NULL", []any{}
	for _, tag := range post.Tags(query) {
		where += ` AND p.thread IN (SELECT t.thread FROM tags JOIN posts t USING (seq)
			WHERE t.deleted_at IS NULL AND (tag = ? OR (tag > ? AND tag < ?)))`
		args = append(args, tag, tag+"/", tag+"0") // "0" follows "/" in ASCII
	}

	words := strings.TrimSpace(post.WithoutTags(query))
	var q string
	if words == "" {
		q = `SELECT p.thread, '' FROM posts p WHERE ` + where + ` GROUP BY p.thread ORDER BY max(p.seq) DESC LIMIT ?`
		args = append(args, limit)
	} else {
		q = `SELECT p.thread, p.id FROM posts_fts JOIN posts p ON p.seq = posts_fts.rowid
			WHERE posts_fts MATCH ? AND ` + where + ` ORDER BY rank, p.seq DESC LIMIT ?`
		args = append([]any{matchExpr(words)}, append(args, maxHits)...)
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type hit struct{ thread, id string }
	var hits []hit
	seen := map[string]bool{}
	for rows.Next() && len(hits) < limit {
		var h hit
		if err := rows.Scan(&h.thread, &h.id); err != nil {
			return nil, err
		}
		if !seen[h.thread] {
			seen[h.thread] = true
			hits = append(hits, h)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close() // the only connection is needed below

	results := make([]post.Result, 0, len(hits))
	for _, h := range hits {
		posts, err := s.posts(h.thread)
		if err != nil {
			return nil, err
		}
		r := post.Result{Root: posts[0], Posts: len(posts)}
		for _, p := range posts[1:] {
			if p.ID == h.id {
				r.Match = &p
			}
		}
		results = append(results, r)
	}
	return results, nil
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

const columns = "id, pos, body, author, created_at, rev"

// scan reads columns, then any extra ones into extra.
func scan(row interface{ Scan(...any) error }, extra ...any) (post.Post, error) {
	var p post.Post
	var ms int64
	err := row.Scan(append([]any{&p.ID, &p.Pos, &p.Body, &p.Author, &ms, &p.Rev}, extra...)...)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	p.CreatedAt = time.UnixMilli(ms)
	return p, err
}
