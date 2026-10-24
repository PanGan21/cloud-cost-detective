-- Milestone 4: the AI assistant.
-- A conversation keeps its endpoint, model, mode, and privacy settings. ended_at is set when a change to one of them ends it.
-- privacy is the JSON text of share_account_ids, share_resource_ids, and tag_keys.
-- deleted_at is set by "Delete AI log". The delete can be undone until the next delete or the next server start.
CREATE TABLE ai_conversation (
    id VARCHAR NOT NULL,
    created_at TIMESTAMP NOT NULL,
    endpoint VARCHAR NOT NULL,
    model VARCHAR NOT NULL,
    mode VARCHAR NOT NULL,
    privacy VARCHAR NOT NULL,
    ended_at TIMESTAMP,
    deleted_at TIMESTAMP
);

-- One row is one question or one report paragraph. conversation_id is NULL for a report paragraph.
-- requests and responses hold the exact bodies, after redaction. The log never stores headers.
-- evidence maps each E-ID and F-ID to its query reference or finding key.
CREATE TABLE ai_log (
    id VARCHAR NOT NULL,
    conversation_id VARCHAR,
    source VARCHAR NOT NULL,
    turn INTEGER NOT NULL,
    "at" TIMESTAMP NOT NULL,
    question VARCHAR NOT NULL,
    requests JSON NOT NULL,
    responses JSON NOT NULL,
    answer JSON,
    evidence JSON NOT NULL,
    status VARCHAR NOT NULL,
    validation_result JSON,
    prompt_version VARCHAR NOT NULL,
    duration_ms BIGINT NOT NULL,
    endpoint VARCHAR NOT NULL,
    deleted_at TIMESTAMP
);

ALTER TABLE report ADD COLUMN ai_text BOOLEAN DEFAULT false;

-- One pseudonym for each real value, and one real value for each pseudonym. Two exports at the same
-- time could store duplicates before this version. The migration keeps the first row of each real
-- value, and gives a new number to a later real value with a pseudonym that is in use. Stored reports
-- do not change, because they hold the pseudonyms as text. Then both pairs become unique.
-- DuckDB checks a new unique index also against the rows that the same transaction deleted, so the
-- migration copies the rows into a new table.
CREATE TABLE pseudonym_fixed (
    kind VARCHAR NOT NULL,
    real_value VARCHAR NOT NULL,
    pseudonym VARCHAR NOT NULL
);
INSERT INTO pseudonym_fixed
WITH firsts AS (
    SELECT kind, real_value, pseudonym, rowid AS rid FROM pseudonym
    WHERE rowid IN (SELECT min(rowid) FROM pseudonym GROUP BY kind, real_value)
), ranked AS (
    SELECT *, row_number() OVER (PARTITION BY kind, pseudonym ORDER BY rid) AS dup,
        max(CAST(split_part(pseudonym, '-', 2) AS BIGINT)) OVER (PARTITION BY kind) AS top
    FROM firsts
)
SELECT kind, real_value,
    CASE WHEN dup = 1 THEN pseudonym
    ELSE kind || '-' || CAST(top + row_number() OVER (PARTITION BY kind, dup = 1 ORDER BY rid) AS VARCHAR) END
FROM ranked;
DROP TABLE pseudonym;
ALTER TABLE pseudonym_fixed RENAME TO pseudonym;
CREATE UNIQUE INDEX pseudonym_real_idx ON pseudonym (kind, real_value);
CREATE UNIQUE INDEX pseudonym_name_idx ON pseudonym (kind, pseudonym);
