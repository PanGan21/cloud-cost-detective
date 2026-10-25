-- Evidence that shows that no cost existed, so its records are empty on purpose.
-- DuckDB cannot add a column to a table with an index, so the migration makes the index again.
DROP INDEX evidence_item_finding_idx;
ALTER TABLE evidence_item ADD COLUMN no_records_expected BOOLEAN DEFAULT false;
CREATE INDEX evidence_item_finding_idx ON evidence_item (finding_key);
