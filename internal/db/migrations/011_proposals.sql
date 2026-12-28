-- Changes suggested over MCP, held until a person approves them. They live in
-- their own table so no query over meals can ever surface a pending one.
CREATE TABLE proposals (
    id              TEXT PRIMARY KEY,
    kind            TEXT NOT NULL CHECK (kind IN ('edit', 'import')),
    -- Set for edits only. No foreign key: PRAGMA foreign_keys applies to just
    -- one pooled connection, so cascades cannot be relied on.
    meal_id         TEXT,
    -- Edits only: the recipe's updated_at when the proposal was made.
    base_updated_at DATETIME,
    summary         TEXT NOT NULL DEFAULT '',
    payload         TEXT NOT NULL,
    created_at      DATETIME NOT NULL
);

CREATE INDEX idx_proposals_created_at ON proposals(created_at DESC);
