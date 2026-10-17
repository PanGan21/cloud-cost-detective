-- Milestone 2: analysis runs, findings, evidence, review events, and suppressions.
-- Like in 0001, the tables have no primary keys and the code makes the IDs unique.
-- The indexes cover only columns that never change, so that an UPDATE stays an UPDATE.
-- Lists are JSON, not LIST columns, for the same reason.

-- rules: one entry for each rule that the run examined, with its ID, version,
-- parameters, status, and reason. coverage: the first date, the data end date,
-- and the number of days with data. reference_date is NULL for a run on a
-- workspace with no cost data, which only ends the findings.
CREATE TABLE analysis_run (
    id BIGINT NOT NULL,
    job_id VARCHAR,
    started_at TIMESTAMP NOT NULL,
    finished_at TIMESTAMP,
    reference_date DATE,
    lookback_days INTEGER NOT NULL,
    engine_version VARCHAR NOT NULL,
    rules JSON NOT NULL,
    coverage JSON NOT NULL
);

-- scope_key is the canonical scope text (domain.ScopeKey). Suppressions match on it.
-- event_start and event_end are NULL for continuous rules.
-- params holds the rule limits that made the finding.
CREATE TABLE finding (
    "key" VARCHAR NOT NULL,
    rule_id VARCHAR NOT NULL,
    rule_version VARCHAR NOT NULL,
    scope JSON NOT NULL,
    scope_key VARCHAR NOT NULL,
    event_start DATE,
    event_end DATE,
    title VARCHAR NOT NULL,
    observation JSON NOT NULL,
    why_it_matters VARCHAR NOT NULL,
    params JSON NOT NULL,
    confidence VARCHAR NOT NULL,
    confidence_reasons JSON NOT NULL,
    risk VARCHAR NOT NULL,
    risk_reasons JSON NOT NULL,
    missing_data JSON NOT NULL,
    next_steps JSON NOT NULL,
    currency VARCHAR NOT NULL,
    impact DECIMAL(38, 10) NOT NULL,
    impact_label VARCHAR NOT NULL,
    priority DECIMAL(38, 10) NOT NULL,
    status VARCHAR NOT NULL,
    detection_state VARCHAR NOT NULL,
    no_longer_detected_at TIMESTAMP,
    suppression_id VARCHAR,
    first_seen_run BIGINT NOT NULL,
    last_seen_run BIGINT NOT NULL,
    first_seen_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL
);

CREATE INDEX finding_key_idx ON finding ("key");

-- value and previous are domain.ObservedValue as JSON.
CREATE TABLE evidence_item (
    finding_key VARCHAR NOT NULL,
    evidence_id VARCHAR NOT NULL,
    "position" INTEGER NOT NULL,
    label VARCHAR NOT NULL,
    "value" JSON NOT NULL,
    previous JSON,
    query_ref JSON
);

CREATE INDEX evidence_item_finding_idx ON evidence_item (finding_key);

-- The changes that analysis runs made to each finding, for its history.
CREATE TABLE finding_event (
    finding_key VARCHAR NOT NULL,
    run_id BIGINT NOT NULL,
    "at" TIMESTAMP NOT NULL,
    kind VARCHAR NOT NULL,
    note VARCHAR,
    from_version VARCHAR,
    to_version VARCHAR
);

CREATE INDEX finding_event_finding_idx ON finding_event (finding_key);

-- previous_status and previous_suppression_id are the review status and the
-- suppression link before the action, which an undo restores.
-- seq orders the actions of one finding, because two actions can have the same time.
CREATE TABLE review_event (
    id VARCHAR NOT NULL,
    finding_key VARCHAR NOT NULL,
    "at" TIMESTAMP NOT NULL,
    action VARCHAR NOT NULL,
    reason VARCHAR,
    note VARCHAR,
    previous_status VARCHAR NOT NULL,
    suppression_id VARCHAR,
    previous_suppression_id VARCHAR,
    undone_at TIMESTAMP,
    seq BIGINT NOT NULL
);

CREATE INDEX review_event_finding_idx ON review_event (finding_key);

-- expires_at is NULL for a suppression with no expiry.
CREATE TABLE suppression (
    id VARCHAR NOT NULL,
    rule_id VARCHAR NOT NULL,
    scope_key VARCHAR NOT NULL,
    scope JSON NOT NULL,
    reason VARCHAR NOT NULL,
    created_at TIMESTAMP NOT NULL,
    expires_at TIMESTAMP,
    source_finding_key VARCHAR NOT NULL
);
