-- Legacy rules had no cutover time. Zero preserves their historic semantics;
-- all rules newly created through the API have a server receive-time cutoff.
ALTER TABLE alarm_rules ADD COLUMN effective_from_ns INTEGER NOT NULL DEFAULT 0;
