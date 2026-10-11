-- Milestone 1: imports, cost records, the daily rollup, jobs, settings, and saved views.
-- The tables have no primary keys: DuckDB changes an UPDATE of a list column in an
-- indexed table into a DELETE and an INSERT, which can fail inside one transaction.
-- The code makes the IDs unique.

CREATE TABLE mapping_profile (
    id VARCHAR NOT NULL,
    name VARCHAR NOT NULL,
    version INTEGER NOT NULL,
    built_in BOOLEAN NOT NULL,
    definition VARCHAR NOT NULL
);

CREATE TABLE import (
    id VARCHAR NOT NULL,
    source_name VARCHAR NOT NULL,
    fingerprint VARCHAR NOT NULL,
    kind VARCHAR NOT NULL,
    input_method VARCHAR NOT NULL,
    mapping_profile_id VARCHAR,
    mapping JSON,
    source_time_zone VARCHAR,
    state VARCHAR NOT NULL,
    created_at TIMESTAMP NOT NULL,
    rows_new BIGINT NOT NULL DEFAULT 0,
    rows_duplicate BIGINT NOT NULL DEFAULT 0,
    rows_conflict BIGINT NOT NULL DEFAULT 0,
    rows_rejected BIGINT NOT NULL DEFAULT 0,
    conflict_choice VARCHAR,
    partitions JSON,
    currency_set VARCHAR[],
    files JSON NOT NULL,
    columns JSON NOT NULL,
    preview_rows JSON NOT NULL,
    validation JSON,
    charge_period_from DATE,
    charge_period_to DATE
);

CREATE TABLE import_event (
    import_id VARCHAR NOT NULL,
    "at" TIMESTAMP NOT NULL,
    from_state VARCHAR,
    to_state VARCHAR NOT NULL,
    note VARCHAR
);

-- The normalized columns repeat cost_record, so that the commit is one INSERT ... SELECT.
-- "values" holds the source values of rejected rows only.
CREATE TABLE staged_row (
    import_id VARCHAR NOT NULL,
    ordinal BIGINT NOT NULL,
    source_file VARCHAR NOT NULL,
    source_row BIGINT NOT NULL,
    row_key VARCHAR,
    row_fingerprint VARCHAR,
    result VARCHAR NOT NULL,
    "values" JSON,
    problems JSON,
    line_item_id VARCHAR,
    occurrence INTEGER,
    provider VARCHAR,
    billing_account_id VARCHAR,
    sub_account_id VARCHAR,
    billing_period_start DATE,
    charge_period_start TIMESTAMP,
    charge_period_end TIMESTAMP,
    charge_date DATE,
    last_charge_date DATE,
    source_time_zone VARCHAR,
    service_category VARCHAR,
    service_name VARCHAR,
    resource_id VARCHAR,
    resource_name VARCHAR,
    region_id VARCHAR,
    sku_id VARCHAR,
    sku_price_id VARCHAR,
    pricing_category VARCHAR,
    consumed_quantity DECIMAL(38, 10),
    consumed_unit VARCHAR,
    charge_category VARCHAR,
    charge_frequency VARCHAR,
    cost_kind VARCHAR,
    billed_cost DECIMAL(38, 10),
    effective_cost DECIMAL(38, 10),
    list_cost DECIMAL(38, 10),
    currency VARCHAR,
    tags MAP(VARCHAR, VARCHAR),
    tags_raw MAP(VARCHAR, VARCHAR),
    missing_fields VARCHAR[],
    spread STRUCT(charge_date DATE, billed_cost DECIMAL(38, 10), effective_cost DECIMAL(38, 10), list_cost DECIMAL(38, 10), consumed_quantity DECIMAL(38, 10))[]
);

-- charge_frequency_inferred is true when the source had no charge frequency.
-- spread holds the daily parts of a charge that is longer than one day.
CREATE TABLE cost_record (
    id VARCHAR NOT NULL,
    import_id VARCHAR NOT NULL,
    source_file VARCHAR NOT NULL,
    source_row BIGINT NOT NULL,
    row_key VARCHAR NOT NULL,
    row_fingerprint VARCHAR NOT NULL,
    line_item_id VARCHAR,
    occurrence INTEGER NOT NULL,
    superseded_by_import VARCHAR,
    provider VARCHAR NOT NULL,
    billing_account_id VARCHAR NOT NULL,
    sub_account_id VARCHAR,
    billing_period_start DATE NOT NULL,
    charge_period_start TIMESTAMP NOT NULL,
    charge_period_end TIMESTAMP NOT NULL,
    charge_date DATE NOT NULL,
    last_charge_date DATE NOT NULL,
    source_time_zone VARCHAR NOT NULL,
    service_category VARCHAR,
    service_name VARCHAR NOT NULL,
    resource_id VARCHAR,
    resource_name VARCHAR,
    region_id VARCHAR,
    sku_id VARCHAR,
    sku_price_id VARCHAR,
    pricing_category VARCHAR,
    consumed_quantity DECIMAL(38, 10),
    consumed_unit VARCHAR,
    charge_category VARCHAR NOT NULL,
    charge_frequency VARCHAR NOT NULL,
    charge_frequency_inferred BOOLEAN NOT NULL,
    cost_kind VARCHAR NOT NULL,
    billed_cost DECIMAL(38, 10) NOT NULL,
    effective_cost DECIMAL(38, 10) NOT NULL,
    list_cost DECIMAL(38, 10),
    currency VARCHAR NOT NULL,
    tags MAP(VARCHAR, VARCHAR) NOT NULL,
    tags_raw MAP(VARCHAR, VARCHAR) NOT NULL,
    missing_fields VARCHAR[] NOT NULL,
    spread STRUCT(charge_date DATE, billed_cost DECIMAL(38, 10), effective_cost DECIMAL(38, 10), list_cost DECIMAL(38, 10), consumed_quantity DECIMAL(38, 10))[]
);

-- The daily parts of the active records: one part for a charge of one day,
-- one part for each day of a longer charge. Only the part on the charge date
-- counts the record.
CREATE VIEW cost_part AS
SELECT r.id, r.import_id, r.provider, r.billing_account_id, r.sub_account_id, r.billing_period_start,
       r.service_category, r.service_name, r.resource_id, r.region_id, r.sku_id, r.charge_category,
       r.charge_frequency, r.pricing_category, r.cost_kind, r.currency, r.tags, r.consumed_unit,
       r.charge_date, r.billed_cost, r.effective_cost, r.list_cost, r.consumed_quantity,
       CAST(1 AS BIGINT) AS record_count
FROM cost_record r
WHERE r.superseded_by_import IS NULL AND r.spread IS NULL
UNION ALL
SELECT r.id, r.import_id, r.provider, r.billing_account_id, r.sub_account_id, r.billing_period_start,
       r.service_category, r.service_name, r.resource_id, r.region_id, r.sku_id, r.charge_category,
       r.charge_frequency, r.pricing_category, r.cost_kind, r.currency, r.tags, r.consumed_unit,
       p.charge_date, p.billed_cost, p.effective_cost, p.list_cost, p.consumed_quantity,
       CAST(CASE WHEN p.charge_date = r.charge_date THEN 1 ELSE 0 END AS BIGINT) AS record_count
FROM cost_record r, UNNEST(r.spread) AS u(p)
WHERE r.superseded_by_import IS NULL AND r.spread IS NOT NULL;

CREATE TABLE daily_cost (
    charge_date DATE NOT NULL,
    provider VARCHAR NOT NULL,
    billing_account_id VARCHAR NOT NULL,
    sub_account_id VARCHAR,
    billing_period_start DATE NOT NULL,
    service_category VARCHAR,
    service_name VARCHAR NOT NULL,
    resource_id VARCHAR,
    region_id VARCHAR,
    sku_id VARCHAR,
    charge_category VARCHAR NOT NULL,
    charge_frequency VARCHAR NOT NULL,
    pricing_category VARCHAR,
    cost_kind VARCHAR NOT NULL,
    currency VARCHAR NOT NULL,
    tag_1 VARCHAR,
    tag_2 VARCHAR,
    tag_3 VARCHAR,
    tag_4 VARCHAR,
    tag_5 VARCHAR,
    tag_6 VARCHAR,
    tag_7 VARCHAR,
    tag_8 VARCHAR,
    billed_cost DECIMAL(38, 10) NOT NULL,
    effective_cost DECIMAL(38, 10) NOT NULL,
    list_cost DECIMAL(38, 10),
    consumed_quantity DECIMAL(38, 10),
    consumed_unit VARCHAR,
    record_count BIGINT NOT NULL
);

CREATE TABLE job (
    id VARCHAR NOT NULL,
    kind VARCHAR NOT NULL,
    status VARCHAR NOT NULL,
    progress INTEGER NOT NULL,
    message VARCHAR NOT NULL,
    import_id VARCHAR,
    created_at TIMESTAMP NOT NULL,
    started_at TIMESTAMP,
    finished_at TIMESTAMP,
    result JSON
);

CREATE TABLE setting (
    key VARCHAR NOT NULL,
    value JSON NOT NULL,
    updated_at TIMESTAMP NOT NULL
);

CREATE TABLE saved_view (
    id VARCHAR NOT NULL,
    name VARCHAR NOT NULL,
    query JSON NOT NULL,
    created_at TIMESTAMP NOT NULL
);
