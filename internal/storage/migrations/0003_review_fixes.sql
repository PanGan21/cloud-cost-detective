-- Milestone 2: evidence values that are the total of their records, and
-- suppressions that a user deleted, so that the user can undo the delete.
-- DuckDB cannot add a column to a table with an index, so the migration makes the index again.
DROP INDEX evidence_item_finding_idx;
ALTER TABLE evidence_item ADD COLUMN value_is_total BOOLEAN DEFAULT false;
CREATE INDEX evidence_item_finding_idx ON evidence_item (finding_key);

-- deleted_at is NULL for a suppression that the user did not delete.
-- reopened_keys holds the findings that the delete opened, which a restore hides again.
ALTER TABLE suppression ADD COLUMN deleted_at TIMESTAMP;
ALTER TABLE suppression ADD COLUMN reopened_keys JSON;
