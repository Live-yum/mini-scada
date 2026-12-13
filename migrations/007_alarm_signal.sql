-- Keep older rule IDs, events and the native value comparator constraint.
-- Non-value alarm conditions select their own trusted acquisition signal.
ALTER TABLE alarm_rules ADD COLUMN signal TEXT NOT NULL DEFAULT ''
 CHECK(signal IN ('','stale') AND (signal='' OR
 (comparator='boolean' AND duration_ns=0 AND max_gap_ns=0 AND threshold=0 AND deadband=0)));
