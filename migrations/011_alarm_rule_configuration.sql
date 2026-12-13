-- Definitions retain their immutable IDs and event ledgers. Configuration
-- versions are independent of the per-sample progression revision.
ALTER TABLE alarm_rules ADD COLUMN enabled INTEGER NOT NULL DEFAULT 1 CHECK(enabled IN (0,1));
ALTER TABLE alarm_rules ADD COLUMN configuration_version INTEGER NOT NULL DEFAULT 1 CHECK(configuration_version >= 1);
