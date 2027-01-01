CREATE TABLE posts (
  seq        INTEGER PRIMARY KEY,
  id         TEXT    NOT NULL UNIQUE,
  thread     TEXT    NOT NULL, -- id of the first post
  pos        INTEGER NOT NULL, -- 1 for the first post
  body       TEXT    NOT NULL,
  created_at INTEGER NOT NULL, -- unix milliseconds
  UNIQUE (thread, pos)
) STRICT;

CREATE TABLE tags (
  tag TEXT    NOT NULL,
  seq INTEGER NOT NULL REFERENCES posts (seq) ON DELETE CASCADE,
  PRIMARY KEY (tag, seq)
) STRICT, WITHOUT ROWID;

CREATE VIRTUAL TABLE posts_fts USING fts5 (
  body,
  content = 'posts',
  content_rowid = 'seq',
  tokenize = 'unicode61 remove_diacritics 2'
);

CREATE TRIGGER posts_fts_insert AFTER INSERT ON posts BEGIN
  INSERT INTO posts_fts (rowid, body) VALUES (new.seq, new.body);
END;
