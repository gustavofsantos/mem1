-- What version 5 adds to schema4.sql: how much agents use the memories, and what
-- they say about them. Unlike the indexes, this cannot be computed again. It
-- never holds what someone searched for.

CREATE TABLE uses (
  day    TEXT    NOT NULL,
  seq    INTEGER NOT NULL REFERENCES memories (seq),
  found  INTEGER NOT NULL DEFAULT 0, -- searches that it matched and that printed it
  read   INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (day, seq)
) STRICT, WITHOUT ROWID;

CREATE TABLE searches (
  day   TEXT    PRIMARY KEY,
  total INTEGER NOT NULL,
  empty INTEGER NOT NULL -- those that found nothing
) STRICT, WITHOUT ROWID;
-- The first row tells since when there are counts.
INSERT INTO searches VALUES (date('now', 'localtime'), 0, 0);

-- No row ever changes.
CREATE TABLE feedback (
  n          INTEGER PRIMARY KEY, -- a later one is greater
  seq        INTEGER NOT NULL,
  revision   INTEGER NOT NULL,
  verdict    TEXT    NOT NULL CHECK (verdict IN ('helped', 'unhelpful', 'outdated', 'wrong')),
  reason     TEXT    NOT NULL, -- of outdated and wrong; empty in the others
  author     TEXT    NOT NULL,
  day        TEXT    NOT NULL,
  created_at INTEGER NOT NULL, -- unix milliseconds
  FOREIGN KEY (seq, revision) REFERENCES revisions (seq, revision)
) STRICT;
CREATE INDEX feedback_seq ON feedback (seq);

-- The feedback that still says that a memory does not hold: nobody changed its
-- text or its dates since then, or said that it helped.
CREATE VIEW disputes AS
  SELECT f.*
  FROM feedback f
  JOIN revisions was ON was.seq = f.seq AND was.revision = f.revision
  JOIN latest ON latest.seq = f.seq
  WHERE f.verdict IN ('outdated', 'wrong')
    AND latest.fact = was.fact AND latest.details = was.details
    AND latest.valid_from IS was.valid_from AND latest.valid_until IS was.valid_until AND latest.rrule IS was.rrule
    AND NOT EXISTS (SELECT 1 FROM feedback h WHERE h.seq = f.seq AND h.n > f.n AND h.verdict = 'helped');
