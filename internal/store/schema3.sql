-- What version 3 adds to schema.sql. Nothing can lose a revision, whatever
-- defect the program has.

CREATE TRIGGER revisions_kept BEFORE DELETE ON revisions BEGIN
  SELECT raise(ABORT, 'revisions are never deleted');
END;

-- Also refuses INSERT OR REPLACE, which would change one.
CREATE TRIGGER revisions_in_order BEFORE INSERT ON revisions
WHEN new.revision <> 1 + (SELECT coalesce(max(revision), 0) FROM revisions WHERE seq = new.seq) BEGIN
  SELECT raise(ABORT, 'a revision follows the latest one');
END;

-- A memory without its latest revision would not appear anywhere.
CREATE TRIGGER memories_begin BEFORE INSERT ON memories WHEN new.revision <> 0 BEGIN
  SELECT raise(ABORT, 'a memory begins without revisions');
END;
CREATE TRIGGER memories_latest BEFORE UPDATE OF revision ON memories
WHEN NOT EXISTS (SELECT 1 FROM revisions WHERE seq = new.seq AND revision = new.revision) BEGIN
  SELECT raise(ABORT, 'the latest revision does not exist');
END;
