package store

import (
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/gustavofsantos/mem1/internal/memory"
)

const (
	// statsDays is how many days Stats covers, today included.
	statsDays = 30
	// maxStats is the size limit of each list in Stats.
	maxStats = 10
)

// Use counts one use of each memory. For memory.Found it also counts the
// search, which may have found none.
func (s *Store) Use(use memory.Use, ids []string) error { return s.use(memory.Today(), use, ids) }

func (s *Store) use(today string, use memory.Use, ids []string) error {
	var column string
	switch use {
	case memory.Found, memory.Read:
		column = string(use)
	default:
		return memory.Errorf("a use is found or read, not %.40q", string(use))
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if use == memory.Found {
		if _, err := tx.Exec(`INSERT INTO searches VALUES (?, 1, ?)
			ON CONFLICT (day) DO UPDATE SET total = total + 1, empty = empty + excluded.empty`, today, len(ids) == 0); err != nil {
			return err
		}
	}
	for i, id := range ids {
		if slices.Contains(ids[:i], id) {
			continue
		}
		seq, m, err := get(tx, id)
		switch {
		case errors.Is(err, ErrNotFound):
			return memory.Errorf("no memory has the id %q. Search with: m1 find\nNothing was saved.", id)
		case err != nil:
			return err
		case m.Deleted:
			return memory.Errorf("the memory %s was deleted. Search with: m1 find\nNothing was saved.", id)
		}
		if _, err := tx.Exec("INSERT INTO uses (day, seq, "+column+") VALUES (?, ?, 1) ON CONFLICT (day, seq) DO UPDATE SET "+
			column+" = "+column+" + 1", today, seq); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Feedback saves what an author says about the latest revision of a memory.
func (s *Store) Feedback(id string, f memory.Feedback) error {
	return s.feedback(memory.Today(), id, f)
}

func (s *Store) feedback(today, id string, f memory.Feedback) error {
	f, err := f.Check()
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	seq, m, err := get(tx, id)
	if err != nil {
		return err
	}
	if m.Deleted {
		return ErrDeleted
	}
	if _, err := tx.Exec("INSERT INTO feedback (seq, revision, verdict, reason, author, day, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
		seq, m.Revision, string(f.Verdict), f.Reason, f.Author, today, time.Now().UnixMilli()); err != nil {
		return err
	}
	return tx.Commit()
}

// disputes returns why a memory is disputed, the latest first.
func (s *Store) disputes(seq int64) ([]memory.Feedback, error) {
	rows, err := s.db.Query("SELECT verdict, reason, author, created_at FROM disputes WHERE seq = ? ORDER BY n DESC", seq)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []memory.Feedback
	for rows.Next() {
		var f memory.Feedback
		var ms int64
		if err := rows.Scan(&f.Verdict, &f.Reason, &f.Author, &ms); err != nil {
			return nil, err
		}
		f.At = time.UnixMilli(ms)
		all = append(all, f)
	}
	return all, rows.Err()
}

// used returns the memories for which the count named by column is not zero,
// the greatest first.
func (s *Store) used(column, counts, from, today string) ([]memory.Used, error) {
	rows, err := s.db.Query("SELECT found, read, helped, unhelpful, "+columns+" FROM latest JOIN "+counts+` ON used = latest.seq
		WHERE deleted_at IS NULL AND `+column+" > 0 ORDER BY "+column+" DESC, read DESC, found DESC, latest.seq LIMIT ?", from, today, maxStats)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []memory.Used
	for rows.Next() {
		var u memory.Used
		if _, u.Memory, err = scan(rows, &u.Found, &u.Read, &u.Helped, &u.Unhelpful); err != nil {
			return nil, err
		}
		all = append(all, u)
	}
	return all, rows.Err()
}

// Stats sums up how much agents used the memories in the last days.
func (s *Store) Stats() (memory.Stats, error) { return s.stats(memory.Today()) }

func (s *Store) stats(today string) (st memory.Stats, err error) {
	from := memory.AddDays(today, 1-statsDays)
	// A day after today is from a clock that was wrong.
	var first sql.NullString
	if err := s.db.QueryRow("SELECT min(day) FROM searches WHERE day <= ?", today).Scan(&first); err != nil {
		return st, err
	}
	if !first.Valid {
		first.String = today
	}
	st.From, st.Until = max(from, first.String), today
	err = s.db.QueryRow("SELECT coalesce(sum(total), 0), coalesce(sum(empty), 0) FROM searches WHERE day BETWEEN ? AND ?", st.From, today).
		Scan(&st.Searches, &st.Empty)
	if err != nil {
		return st, err
	}
	const counts = `(SELECT seq AS used, sum(found) AS found, sum(read) AS read, sum(helped) AS helped, sum(unhelpful) AS unhelpful
		FROM (SELECT day, seq, found, read, 0 AS helped, 0 AS unhelpful FROM uses
			UNION ALL SELECT day, seq, 0, 0, verdict = 'helped', verdict = 'unhelpful' FROM feedback)
		WHERE day BETWEEN ? AND ? GROUP BY seq)`
	err = s.db.QueryRow(`SELECT count(*), count(nullif(found, 0)), count(nullif(read, 0)), count(nullif(helped, 0)), count(nullif(unhelpful, 0))
		FROM memories LEFT JOIN `+counts+` ON used = seq WHERE deleted_at IS NULL`, st.From, today).
		Scan(&st.Memories, &st.Found, &st.Read, &st.Helped, &st.Unhelpful)
	if err != nil {
		return st, err
	}
	if st.Best, err = s.used("helped", counts, st.From, today); err != nil {
		return st, err
	}
	if st.Worst, err = s.used("unhelpful", counts, st.From, today); err != nil {
		return st, err
	}
	st.Disputed, err = query(s.db, `JOIN (SELECT seq AS disputed, max(n) AS last FROM disputes GROUP BY seq) ON disputed = latest.seq
		WHERE deleted_at IS NULL ORDER BY last DESC LIMIT ?`, maxStats)
	if err != nil {
		return st, err
	}

	// Before the counts cover all the days, not being found says little.
	if first.String > from {
		st.UnfoundFrom = memory.AddDays(first.String, statsDays-1)
		return st, nil
	}
	start, err := time.ParseInLocation(time.DateOnly, from, time.Local)
	if err != nil {
		return st, err
	}
	// Agents see a critical memory without having to find it.
	st.Unfound, err = query(s.db, `WHERE deleted_at IS NULL AND importance < 2
		AND (SELECT created_at FROM revisions r WHERE r.seq = latest.seq AND r.revision = 1) < ?
		AND NOT EXISTS (SELECT 1 FROM uses u WHERE u.seq = latest.seq AND day BETWEEN ? AND ?)
		AND NOT EXISTS (SELECT 1 FROM feedback f WHERE f.seq = latest.seq AND day BETWEEN ? AND ?)
		ORDER BY created_at, latest.seq LIMIT ?`, start.UnixMilli(), from, today, from, today, maxStats)
	return st, err
}
