-- Alarm storage foundation. No collector, notification, or HTTP endpoint is
-- enabled by this migration. Device control does not belong in these tables.
CREATE TABLE alarm_rules (
 id TEXT PRIMARY KEY,
 point_id TEXT NOT NULL REFERENCES points(id) ON DELETE RESTRICT,
 comparator TEXT NOT NULL CHECK(comparator IN ('high','low','boolean')),
 threshold REAL NOT NULL,
 deadband REAL NOT NULL CHECK(deadband >= 0),
 target INTEGER NOT NULL CHECK(target IN (0,1)),
 duration_ns INTEGER NOT NULL CHECK(duration_ns >= 0),
 max_gap_ns INTEGER NOT NULL CHECK(max_gap_ns >= 0 AND (duration_ns=0 OR max_gap_ns>0)),
 phase TEXT NOT NULL DEFAULT 'normal' CHECK(phase IN ('normal','pending','active')),
 phase_since_ns INTEGER,
 last_observed_ns INTEGER,
 active_sequence INTEGER,
 event_sequence INTEGER NOT NULL DEFAULT 0 CHECK(event_sequence >= 0),
 state_revision INTEGER NOT NULL DEFAULT 0 CHECK(state_revision >= 0),
 CHECK ((phase='active' AND active_sequence IS NOT NULL) OR (phase<>'active' AND active_sequence IS NULL))
);

CREATE INDEX alarm_rules_point ON alarm_rules(point_id);

CREATE TABLE alarm_events (
 rule_id TEXT NOT NULL REFERENCES alarm_rules(id) ON DELETE RESTRICT,
 sequence INTEGER NOT NULL CHECK(sequence > 0),
 kind TEXT NOT NULL CHECK(kind IN ('activated','recovered','acknowledged')),
 occurred_ns INTEGER NOT NULL,
 activation_sequence INTEGER,
 actor TEXT,
 PRIMARY KEY(rule_id,sequence),
 UNIQUE(rule_id,kind,activation_sequence),
 FOREIGN KEY(rule_id,activation_sequence) REFERENCES alarm_events(rule_id,sequence) ON DELETE RESTRICT,
 CHECK((kind='activated' AND activation_sequence IS NULL AND actor IS NULL)
       OR (kind='recovered' AND activation_sequence IS NOT NULL AND activation_sequence > 0 AND activation_sequence < sequence AND actor IS NULL)
       OR (kind='acknowledged' AND activation_sequence IS NOT NULL AND activation_sequence > 0 AND activation_sequence < sequence AND actor IS NOT NULL AND length(actor) BETWEEN 1 AND 128))
);
