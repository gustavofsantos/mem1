CREATE TABLE memories (
  seq        INTEGER PRIMARY KEY,
  id         TEXT    NOT NULL UNIQUE,
  revision   INTEGER NOT NULL, -- the latest one
  deleted_at INTEGER           -- unix milliseconds; null while in use
) STRICT;

-- What a memory says. An edit adds a row; no row ever changes.
CREATE TABLE revisions (
  seq        INTEGER NOT NULL REFERENCES memories (seq),
  revision   INTEGER NOT NULL, -- starts at 1
  fact       TEXT    NOT NULL,
  details    TEXT    NOT NULL,
  important  INTEGER NOT NULL,
  applies    TEXT    NOT NULL, -- a schedule; empty means always
  author     TEXT    NOT NULL,
  created_at INTEGER NOT NULL, -- unix milliseconds
  PRIMARY KEY (seq, revision)
) STRICT, WITHOUT ROWID;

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

CREATE VIRTUAL TABLE search USING fts5 (
  fact,
  details,
  tokenize = 'unicode61 remove_diacritics 2'
);

CREATE VIEW latest AS
  SELECT m.seq, m.id, r.fact, r.details, r.important, r.applies,
         r.revision, r.author, r.created_at, m.deleted_at
  FROM memories m JOIN revisions r ON r.seq = m.seq AND r.revision = m.revision;
