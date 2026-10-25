-- Milestone 3: stored reports and the pseudonyms of redaction.
-- period and compare_period are JSON objects with "from" and "to". statuses is a JSON list.
-- snapshot holds all numbers and texts of the report, so that a download never changes.
-- deleted_at is NULL for a report that the user did not delete. The user can restore a deleted report
-- until the next delete of a report or the next server start.
CREATE TABLE report (
    id VARCHAR NOT NULL,
    created_at TIMESTAMP NOT NULL,
    format VARCHAR NOT NULL,
    period JSON NOT NULL,
    compare_period JSON NOT NULL,
    statuses JSON NOT NULL,
    redacted BOOLEAN NOT NULL,
    snapshot JSON NOT NULL,
    deleted_at TIMESTAMP
);

-- kind is account or resource. pseudonym is the kind and a number, for example account-1.
-- Reports and the AI assistant share the map, so one ID has the same pseudonym everywhere.
CREATE TABLE pseudonym (
    kind VARCHAR NOT NULL,
    real_value VARCHAR NOT NULL,
    pseudonym VARCHAR NOT NULL
);
CREATE INDEX pseudonym_kind_idx ON pseudonym (kind, real_value);
