CREATE TABLE memories (
  seq        INTEGER PRIMARY KEY,
  id         TEXT    NOT NULL UNIQUE,
  revision   INTEGER NOT NULL, -- the latest one
  deleted_at INTEGER           -- unix milliseconds; null while in use
) STRICT;

-- What a memory says. An edit adds a row; no row ever changes.
CREATE TABLE revisions (
  seq         INTEGER NOT NULL REFERENCES memories (seq),
  revision    INTEGER NOT NULL, -- starts at 1
  fact        TEXT    NOT NULL,
  details     TEXT    NOT NULL,
  importance  INTEGER NOT NULL CHECK (importance BETWEEN 0 AND 2), -- normal, high, critical
  valid_from  TEXT,             -- YYYY-MM-DD, like all days here
  valid_until TEXT,             -- included
  rrule       TEXT,             -- RFC 5545
  author      TEXT    NOT NULL,
  created_at  INTEGER NOT NULL, -- unix milliseconds
  PRIMARY KEY (seq, revision)
) STRICT, WITHOUT ROWID;

CREATE INDEX revisions_created ON revisions (created_at, seq);
CREATE INDEX revisions_critical ON revisions (seq) WHERE importance = 2;

CREATE TRIGGER revisions_immutable BEFORE UPDATE ON revisions BEGIN
  SELECT raise(ABORT, 'revisions never change');
END;

-- The tables below are indexes of the latest revisions.

CREATE TABLE tags (
  tag TEXT    NOT NULL,
  seq INTEGER NOT NULL REFERENCES memories (seq),
  PRIMARY KEY (tag, seq)
) STRICT, WITHOUT ROWID;
CREATE INDEX tags_seq ON tags (seq);

-- The days on which a memory applies, so that "what applies today" is a
-- range search. Memories that always apply have no rows.
CREATE TABLE periods (
  seq       INTEGER NOT NULL REFERENCES memories (seq),
  first_day TEXT    NOT NULL, -- empty if it has no beginning
  last_day  TEXT    NOT NULL, -- 9999-12-31 if it has no end
  PRIMARY KEY (seq, first_day)
) STRICT, WITHOUT ROWID;
CREATE INDEX periods_day ON periods (last_day, first_day);

-- Recurring periods are computed up to this day.
CREATE TABLE horizon (day TEXT NOT NULL) STRICT;
INSERT INTO horizon VALUES ('');

CREATE VIRTUAL TABLE search USING fts5 (
  fact,
  details,
  tokenize = 'unicode61 remove_diacritics 2'
);

CREATE VIEW latest AS
  SELECT m.seq, m.id, r.fact, r.details, r.importance, r.valid_from, r.valid_until, r.rrule,
         r.revision, r.author, r.created_at, r.seq AS r_seq, m.deleted_at
  FROM memories m JOIN revisions r ON r.seq = m.seq AND r.revision = m.revision;
