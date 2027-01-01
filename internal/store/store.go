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

const (
	maxResults = 10
	// maxHits bounds how many matching posts are read to build the results.
	maxHits = 200
)

// ErrNotFound means no post has the given id.
var ErrNotFound = errors.New("post não encontrado")

// Store is the database. Its single connection holds an exclusive lock, so
// two daemons can never run on the same file.
type Store struct{ db *sql.DB }

// Result is one thread returned by Find.
type Result struct {
	Root  post.Post  `json:"root"`
	Posts int        `json:"posts"`
	Match *post.Post `json:"match,omitempty"` // best post, when it is not Root
}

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
		return errors.New("o banco foi criado por uma versão mais nova do mem1; atualize o binário")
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
func (s *Store) Add(text string) ([]post.Post, error) { return s.write("", text) }

// Reply appends text to the end of the thread that contains id and returns
// the new posts.
func (s *Store) Reply(id, text string) ([]post.Post, error) {
	if id == "" {
		return nil, ErrNotFound
	}
	return s.write(id, text)
}

func (s *Store) write(replyTo, text string) ([]post.Post, error) {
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
		err := tx.QueryRow(`SELECT thread, max(pos) FROM posts
			WHERE thread = (SELECT thread FROM posts WHERE id = ?)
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
		p := post.Post{ID: id, Pos: last + i + 1, Body: body, CreatedAt: now}
		res, err := tx.Exec("INSERT INTO posts (id, thread, pos, body, created_at) VALUES (?, ?, ?, ?, ?)",
			p.ID, thread, p.Pos, p.Body, now.UnixMilli())
		if err != nil {
			return nil, err
		}
		seq, err := res.LastInsertId()
		if err != nil {
			return nil, err
		}
		for _, tag := range post.Tags(body) {
			if _, err := tx.Exec("INSERT INTO tags (tag, seq) VALUES (?, ?)", tag, seq); err != nil {
				return nil, err
			}
		}
		posts = append(posts, p)
	}
	return posts, tx.Commit()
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

// Thread returns every post of the thread that contains id.
func (s *Store) Thread(id string) ([]post.Post, error) {
	rows, err := s.db.Query(`SELECT id, pos, body, created_at FROM posts
		WHERE thread = (SELECT thread FROM posts WHERE id = ?) ORDER BY pos`, id)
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

// Find returns the threads that best match query. Tags in the query are
// filters; any word may match. Without words, the most recently active
// threads come first.
func (s *Store) Find(query string) ([]Result, error) {
	where, args := "1", []any{}
	for _, tag := range post.Tags(query) {
		where += " AND p.thread IN (SELECT t.thread FROM tags JOIN posts t USING (seq) WHERE tag = ?)"
		args = append(args, tag)
	}

	words := strings.TrimSpace(post.WithoutTags(query))
	var q string
	if words == "" {
		q = `SELECT p.thread, '' FROM posts p WHERE ` + where + ` GROUP BY p.thread ORDER BY max(p.seq) DESC LIMIT ?`
		args = append(args, maxResults)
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
	for rows.Next() && len(hits) < maxResults {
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

	results := make([]Result, 0, len(hits))
	for _, h := range hits {
		posts, err := s.Thread(h.thread)
		if err != nil {
			return nil, err
		}
		r := Result{Root: posts[0], Posts: len(posts)}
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

func scan(rows *sql.Rows) (post.Post, error) {
	var p post.Post
	var ms int64
	err := rows.Scan(&p.ID, &p.Pos, &p.Body, &ms)
	p.CreatedAt = time.UnixMilli(ms)
	return p, err
}
