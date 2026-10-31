-- Milestone 5: metrics, inventory, resource identity, and savings.
-- Like in 0001, the tables have no primary keys and the code makes the keys unique.

-- The normalized columns repeat metric_sample, so that the commit is one INSERT ... SELECT.
-- "values" holds the source values of rejected rows only. label_key is the sorted labels as text.
CREATE TABLE staged_metric (
    import_id VARCHAR NOT NULL,
    ordinal BIGINT NOT NULL,
    source_file VARCHAR NOT NULL,
    source_row BIGINT NOT NULL,
    row_key VARCHAR,
    result VARCHAR NOT NULL,
    "values" JSON,
    problems JSON,
    alias VARCHAR,
    ts TIMESTAMP,
    metric_name VARCHAR,
    "value" DOUBLE,
    unit VARCHAR,
    labels MAP(VARCHAR, VARCHAR),
    label_key VARCHAR
);

CREATE TABLE staged_inventory (
    import_id VARCHAR NOT NULL,
    ordinal BIGINT NOT NULL,
    source_file VARCHAR NOT NULL,
    source_row BIGINT NOT NULL,
    row_key VARCHAR,
    result VARCHAR NOT NULL,
    "values" JSON,
    problems JSON,
    alias VARCHAR,
    resource_type VARCHAR,
    state VARCHAR,
    attached_to VARCHAR,
    size_bytes DOUBLE,
    instance_type VARCHAR,
    retention_days BIGINT,
    labels MAP(VARCHAR, VARCHAR),
    observed_at TIMESTAMP
);

-- value is a DOUBLE, because metrics are not money. The commit writes the rows in the
-- order of alias, metric_name, and ts, so that DuckDB can skip blocks.
CREATE TABLE metric_sample (
    import_id VARCHAR NOT NULL,
    source_file VARCHAR NOT NULL,
    source_row BIGINT NOT NULL,
    alias VARCHAR NOT NULL,
    ts TIMESTAMP NOT NULL,
    metric_name VARCHAR NOT NULL,
    "value" DOUBLE NOT NULL,
    unit VARCHAR NOT NULL,
    labels MAP(VARCHAR, VARCHAR) NOT NULL,
    label_key VARCHAR NOT NULL
);

-- retention_days is NULL when it is not known. 0 means "never expires".
CREATE TABLE inventory_record (
    import_id VARCHAR NOT NULL,
    source_file VARCHAR NOT NULL,
    source_row BIGINT NOT NULL,
    alias VARCHAR NOT NULL,
    resource_type VARCHAR NOT NULL,
    state VARCHAR,
    attached_to VARCHAR,
    size_bytes DOUBLE,
    instance_type VARCHAR,
    retention_days BIGINT,
    labels MAP(VARCHAR, VARCHAR) NOT NULL,
    observed_at TIMESTAMP NOT NULL
);

-- One row for each alias. The key is alias_source and alias.
-- billing_resource_id is NULL for the methods none and none_manual.
-- candidates is a JSON list of billing resource IDs for an ambiguous match.
CREATE TABLE resource_identity (
    alias_source VARCHAR NOT NULL,
    alias VARCHAR NOT NULL,
    billing_resource_id VARCHAR,
    match_method VARCHAR NOT NULL,
    reason VARCHAR,
    candidates JSON NOT NULL,
    updated_at TIMESTAMP NOT NULL
);

-- One row for each optimization finding with an estimate. The avoidable amounts are NULL
-- when the price source is none. The measured columns are NULL until the user resolves the finding.
CREATE TABLE savings_estimate (
    finding_key VARCHAR NOT NULL,
    baseline_cost DECIMAL(38, 10) NOT NULL,
    avoidable_low DECIMAL(38, 10),
    avoidable_expected DECIMAL(38, 10),
    avoidable_high DECIMAL(38, 10),
    formula VARCHAR NOT NULL,
    assumptions JSON NOT NULL,
    price_source VARCHAR NOT NULL,
    price_source_detail VARCHAR,
    status VARCHAR NOT NULL,
    resolved_on DATE,
    before_from DATE,
    before_to DATE,
    after_from DATE,
    after_to DATE,
    measured_status VARCHAR,
    measured_reason VARCHAR,
    measured_value DECIMAL(38, 10),
    measured_value_per_unit DECIMAL(38, 10),
    measured_unit VARCHAR,
    measured_confidence VARCHAR,
    measured_caveats JSON,
    measured_at TIMESTAMP
);

CREATE INDEX savings_estimate_finding_idx ON savings_estimate (finding_key);

CREATE TABLE assumption_override (
    finding_key VARCHAR NOT NULL,
    assumption_id VARCHAR NOT NULL,
    "value" VARCHAR NOT NULL,
    created_at TIMESTAMP NOT NULL
);

-- region_id is NULL for a price that applies to all regions.
CREATE TABLE user_price (
    id VARCHAR NOT NULL,
    provider VARCHAR NOT NULL,
    sku_or_type VARCHAR NOT NULL,
    region_id VARCHAR,
    unit VARCHAR NOT NULL,
    amount DECIMAL(38, 10) NOT NULL,
    currency VARCHAR NOT NULL,
    note VARCHAR,
    created_at TIMESTAMP NOT NULL
);
