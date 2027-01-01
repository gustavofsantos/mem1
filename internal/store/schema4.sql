-- What version 4 adds to schema3.sql: what a memory refers to.

-- The ids of other memories, sorted, with a space between them.
ALTER TABLE revisions ADD COLUMN refs TEXT NOT NULL DEFAULT '';

DROP VIEW latest;
CREATE VIEW latest AS
  SELECT m.seq, m.id, r.fact, r.details, r.importance, r.valid_from, r.valid_until, r.rrule, r.refs,
         r.revision, r.author, r.created_at, r.seq AS r_seq, m.deleted_at
  FROM memories m JOIN revisions r ON r.seq = m.seq AND r.revision = m.revision;
