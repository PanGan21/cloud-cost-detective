-- Milestone 7: the trust state of the plugins of the workspace, and the mapping profiles of mapping plugins
-- (section 5.11). It changes no data. A rule plugin or a program with no row is off. sha256 is the pinned
-- plugin hash. disabled_reason is NULL or changed. plugin is the plugin name of a profile, NULL for a built-in
-- or user profile.
CREATE TABLE plugin_state (
    name VARCHAR NOT NULL,
    type VARCHAR NOT NULL,
    version VARCHAR NOT NULL,
    sha256 VARCHAR NOT NULL,
    enabled BOOLEAN NOT NULL,
    enabled_at TIMESTAMP,
    disabled_reason VARCHAR,
    updated_at TIMESTAMP NOT NULL
);

ALTER TABLE mapping_profile ADD COLUMN plugin VARCHAR;
