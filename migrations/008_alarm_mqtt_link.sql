-- Keep V7 immutable. MQTT link rules use separate typed evidence, not the
-- point value or staleness signal.
ALTER TABLE alarm_rules ADD COLUMN mqtt_link INTEGER NOT NULL DEFAULT 0
 CHECK(mqtt_link IN (0,1) AND (mqtt_link=0 OR
 (signal='' AND comparator='boolean' AND duration_ns=0 AND max_gap_ns=0 AND threshold=0 AND deadband=0)));
