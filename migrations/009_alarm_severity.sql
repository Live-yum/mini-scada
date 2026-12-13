-- Existing identifiers, events and acknowledgement links stay immutable.
ALTER TABLE alarm_rules ADD COLUMN severity TEXT NOT NULL DEFAULT 'warning'
 CHECK(severity IN ('info','warning','critical'));
