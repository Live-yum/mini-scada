-- Preserve existing MQTT alarm IDs and activation records on upgrade.
ALTER TABLE alarm_rules ADD COLUMN endpoint_link TEXT NOT NULL DEFAULT ''
 CHECK(endpoint_link IN ('','mqtt','modbus_tcp','opcua'));
UPDATE alarm_rules SET endpoint_link='mqtt' WHERE mqtt_link=1;
CREATE INDEX alarm_rules_endpoint_link ON alarm_rules(point_id,endpoint_link) WHERE endpoint_link<>'';
