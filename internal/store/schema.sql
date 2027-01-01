CREATE TABLE posts (
  seq        INTEGER PRIMARY KEY,
  id         TEXT    NOT NULL UNIQUE,
  thread     TEXT    NOT NULL, -- id of the first post
  pos        INTEGER NOT NULL, -- 1 for the first post
  body       TEXT    NOT NULL,
  author     TEXT    NOT NULL,
  created_at INTEGER NOT NULL, -- unix milliseconds
  rev        INTEGER NOT NULL DEFAULT 1,
  deleted_at INTEGER,          -- null while the post is live
  UNIQUE (thread, pos)
) STRICT;

-- What a post said before each edit.
CREATE TABLE revisions (
  seq         INTEGER NOT NULL REFERENCES posts (seq),
  rev         INTEGER NOT NULL,
  body        TEXT    NOT NULL,
  author      TEXT    NOT NULL,
  replaced_at INTEGER NOT NULL,
  PRIMARY KEY (seq, rev)
) STRICT, WITHOUT ROWID;

CREATE TABLE tags (
  tag TEXT    NOT NULL,
  seq INTEGER NOT NULL REFERENCES posts (seq),
  PRIMARY KEY (tag, seq)
) STRICT, WITHOUT ROWID;
CREATE INDEX tags_seq ON tags (seq);

CREATE TABLE refs (
  seq    INTEGER NOT NULL REFERENCES posts (seq),
  target TEXT    NOT NULL REFERENCES posts (id),
  quote  INTEGER NOT NULL, -- 1 for ![[id]], 0 for [[id]]
  PRIMARY KEY (seq, target, quote)
) STRICT, WITHOUT ROWID;
CREATE INDEX refs_target ON refs (target);

CREATE VIRTUAL TABLE posts_fts USING fts5 (
  body,
  content = 'posts',
  content_rowid = 'seq',
  tokenize = 'unicode61 remove_diacritics 2'
);

CREATE TRIGGER posts_fts_insert AFTER INSERT ON posts BEGIN
  INSERT INTO posts_fts (rowid, body) VALUES (new.seq, new.body);
END;

CREATE TRIGGER posts_fts_update AFTER UPDATE OF body ON posts BEGIN
  INSERT INTO posts_fts (posts_fts, rowid, body) VALUES ('delete', old.seq, old.body);
  INSERT INTO posts_fts (rowid, body) VALUES (new.seq, new.body);
END;
