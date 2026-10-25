-- Findings that ended in a run with other limits than the run that last found them.
-- DuckDB cannot add a column to a table with an index, so the migration makes the index again.
DROP INDEX finding_key_idx;
ALTER TABLE finding ADD COLUMN ended_by_limits BOOLEAN DEFAULT false;
CREATE INDEX finding_key_idx ON finding ("key");
