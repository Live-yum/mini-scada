-- Scope the workbench query to active rules without scanning inactive history.
CREATE INDEX idx_alarm_rules_active_overview ON alarm_rules(severity,id) WHERE phase='active';
