-- Milestone 6: connections and their fetches (section 5.9). It changes no data.
-- config holds the fields of the connector, never a secret. test_result is the stored test, NULL before a test
-- and after a change. fetched_to is the exclusive end of the newest committed period. state is the state that the
-- connector gives to its next fetch. deleted_at is NULL for a connection that the user did not delete. The user can
-- restore a deleted connection until the next delete of a connection or the next server start.
CREATE TABLE connection (
    id VARCHAR NOT NULL,
    connector VARCHAR NOT NULL,
    name VARCHAR NOT NULL,
    config JSON NOT NULL,
    interval_hours INTEGER NOT NULL,
    test_result JSON,
    tested_at TIMESTAMP,
    fetched_to TIMESTAMP,
    state JSON,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    deleted_at TIMESTAMP
);

-- status is the status of the job. import_ids is a JSON list, rows a JSON object with the new rows of each kind,
-- notes a JSON list of texts, and error a JSON object with the title, the detail, and the fix.
CREATE TABLE fetch_run (
    id VARCHAR NOT NULL,
    connection_id VARCHAR NOT NULL,
    job_id VARCHAR NOT NULL,
    "trigger" VARCHAR NOT NULL,
    started_at TIMESTAMP NOT NULL,
    finished_at TIMESTAMP,
    status VARCHAR NOT NULL,
    period_from TIMESTAMP,
    period_to TIMESTAMP,
    import_ids JSON NOT NULL,
    "rows" JSON NOT NULL,
    notes JSON NOT NULL,
    error JSON
);
CREATE INDEX fetch_run_connection_idx ON fetch_run (connection_id);

-- The three columns are NULL for a file of the user. They stay after the permanent delete of the connection,
-- so that the tie order of the origin rule (section 5.1.8) does not change.
ALTER TABLE import ADD COLUMN connection_id VARCHAR;
ALTER TABLE import ADD COLUMN connector VARCHAR;
ALTER TABLE import ADD COLUMN connection_added_at TIMESTAMP;
