-- Adds the 'shopping' kind. SQLite cannot alter a CHECK constraint, so the
-- table is rebuilt.
CREATE TABLE proposals_new (
    id              TEXT PRIMARY KEY,
    kind            TEXT NOT NULL CHECK (kind IN ('edit', 'import', 'shopping')),
    -- Set for edits only. No foreign key: PRAGMA foreign_keys applies to just
    -- one pooled connection, so cascades cannot be relied on.
    meal_id         TEXT,
    -- Edits only: the recipe's updated_at when the proposal was made.
    base_updated_at DATETIME,
    summary         TEXT NOT NULL DEFAULT '',
    payload         TEXT NOT NULL,
    created_at      DATETIME NOT NULL
);

-- In rowid order: the Pending list breaks ties on rowid.
INSERT INTO proposals_new (id, kind, meal_id, base_updated_at, summary, payload, created_at)
SELECT id, kind, meal_id, base_updated_at, summary, payload, created_at
FROM proposals
ORDER BY rowid;

DROP TABLE proposals;

ALTER TABLE proposals_new RENAME TO proposals;

CREATE INDEX idx_proposals_created_at ON proposals(created_at DESC);
