PRAGMA foreign_keys=ON;
PRAGMA journal_mode=WAL;
PRAGMA busy_timeout=5000;
CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY, applied_ms INTEGER NOT NULL);
CREATE TABLE admin(
 id INTEGER PRIMARY KEY CHECK(id=1), username TEXT NOT NULL UNIQUE,
 password_hash TEXT NOT NULL, updated_ms INTEGER NOT NULL
);
CREATE TABLE sessions(
 token_hash TEXT PRIMARY KEY, expires_ms INTEGER NOT NULL, created_ms INTEGER NOT NULL,
 csrf_hash TEXT NOT NULL
);
CREATE INDEX sessions_exp ON sessions(expires_ms);
CREATE TABLE settings(
 key TEXT PRIMARY KEY, value_json TEXT NOT NULL CHECK(json_valid(value_json)),
 version INTEGER NOT NULL DEFAULT 1, updated_ms INTEGER NOT NULL
);
CREATE TABLE connections(
 id TEXT PRIMARY KEY, name TEXT NOT NULL COLLATE NOCASE UNIQUE,
 protocol TEXT NOT NULL CHECK(protocol IN ('opcua','modbus_tcp','modbus_rtu','mqtt','http','simulator')),
 group_name TEXT NOT NULL DEFAULT '', description TEXT NOT NULL DEFAULT '',
 enabled INTEGER NOT NULL DEFAULT 0 CHECK(enabled IN (0,1)),
 options_json TEXT NOT NULL CHECK(json_valid(options_json)), secret_blob BLOB,
 version INTEGER NOT NULL DEFAULT 1, created_ms INTEGER NOT NULL, updated_ms INTEGER NOT NULL
);
CREATE TABLE points(
 id TEXT PRIMARY KEY, connection_id TEXT NOT NULL REFERENCES connections(id) ON DELETE RESTRICT,
 code TEXT NOT NULL COLLATE NOCASE UNIQUE, name TEXT NOT NULL,
 device_label TEXT NOT NULL DEFAULT '', description TEXT NOT NULL DEFAULT '',
 source_key TEXT NOT NULL, source_json TEXT NOT NULL CHECK(json_valid(source_json)),
 type TEXT NOT NULL CHECK(type IN ('bool','int32','int64','float32','float64','text')),
 unit TEXT NOT NULL DEFAULT '', precision INTEGER NOT NULL DEFAULT 2 CHECK(precision BETWEEN 0 AND 12),
 enabled INTEGER NOT NULL DEFAULT 1 CHECK(enabled IN (0,1)), archived INTEGER NOT NULL DEFAULT 0 CHECK(archived IN (0,1)),
 scan_ms INTEGER NOT NULL DEFAULT 1000 CHECK(scan_ms>0),
 history_mode TEXT NOT NULL DEFAULT 'interval' CHECK(history_mode IN ('off','interval','change','all')),
 history_ms INTEGER NOT NULL DEFAULT 10000 CHECK(history_ms>0),
 deadband REAL NOT NULL DEFAULT 0 CHECK(deadband>=0),
 scale TEXT NOT NULL DEFAULT '1', offset TEXT NOT NULL DEFAULT '0', invert INTEGER NOT NULL DEFAULT 0 CHECK(invert IN (0,1)),
 limits_json TEXT NOT NULL DEFAULT '{}' CHECK(json_valid(limits_json)),
 max_silence_ms INTEGER NOT NULL DEFAULT 60000 CHECK(max_silence_ms>=0),
 version INTEGER NOT NULL DEFAULT 1, created_ms INTEGER NOT NULL, updated_ms INTEGER NOT NULL
);
CREATE UNIQUE INDEX point_source_active ON points(connection_id,source_key) WHERE archived=0;
CREATE INDEX points_connection ON points(connection_id,archived,enabled);
CREATE INDEX points_name ON points(name);
CREATE TABLE point_aliases(
 point_id TEXT NOT NULL REFERENCES points(id) ON DELETE CASCADE, alias TEXT NOT NULL,
 normalized TEXT NOT NULL, PRIMARY KEY(point_id,alias)
);
CREATE INDEX alias_lookup ON point_aliases(normalized);
CREATE TABLE connection_events(
 id INTEGER PRIMARY KEY, connection_id TEXT NOT NULL REFERENCES connections(id) ON DELETE CASCADE,
 time_ms INTEGER NOT NULL, state TEXT NOT NULL, reason TEXT NOT NULL DEFAULT ''
);
CREATE INDEX conn_event_time ON connection_events(connection_id,time_ms);
CREATE TABLE audit_logs(
 id INTEGER PRIMARY KEY, time_ms INTEGER NOT NULL, action TEXT NOT NULL, object_type TEXT NOT NULL,
 object_id TEXT, request_id TEXT, outcome TEXT NOT NULL, details_json TEXT NOT NULL DEFAULT '{}' CHECK(json_valid(details_json))
);
CREATE INDEX audit_time ON audit_logs(time_ms);
CREATE TABLE folders(
 id TEXT PRIMARY KEY, parent_id TEXT REFERENCES folders(id) ON DELETE RESTRICT,
 name TEXT NOT NULL, name_norm TEXT NOT NULL, version INTEGER NOT NULL DEFAULT 1,
 created_ms INTEGER NOT NULL, updated_ms INTEGER NOT NULL,
 CHECK(parent_id IS NULL OR parent_id<>id)
);
CREATE UNIQUE INDEX folder_path ON folders(COALESCE(parent_id,''),name_norm);
CREATE TABLE screens(
 id TEXT PRIMARY KEY, folder_id TEXT REFERENCES folders(id) ON DELETE RESTRICT,
 name TEXT NOT NULL, name_norm TEXT NOT NULL, slug TEXT NOT NULL UNIQUE,
 mode TEXT NOT NULL CHECK(mode IN ('editable','appearance','hybrid')),
 draft_version_id TEXT, published_version_id TEXT,
 version INTEGER NOT NULL DEFAULT 1, created_ms INTEGER NOT NULL, updated_ms INTEGER NOT NULL,
 FOREIGN KEY(draft_version_id) REFERENCES screen_versions(id) DEFERRABLE INITIALLY DEFERRED,
 FOREIGN KEY(published_version_id) REFERENCES screen_versions(id) DEFERRABLE INITIALLY DEFERRED
);
CREATE UNIQUE INDEX screen_path ON screens(COALESCE(folder_id,''),name_norm);
CREATE TABLE screen_versions(
 id TEXT PRIMARY KEY, screen_id TEXT NOT NULL REFERENCES screens(id) ON DELETE RESTRICT,
 revision INTEGER NOT NULL, scene_json TEXT NOT NULL CHECK(json_valid(scene_json)),
 scene_sha256 TEXT NOT NULL, created_ms INTEGER NOT NULL, note TEXT NOT NULL DEFAULT '',
 UNIQUE(screen_id,revision)
);
CREATE TABLE assets(
 sha256 TEXT PRIMARY KEY, mime TEXT NOT NULL, size_bytes INTEGER NOT NULL CHECK(size_bytes>=0),
 storage_key TEXT NOT NULL UNIQUE, created_ms INTEGER NOT NULL
);
CREATE TABLE version_assets(
 version_id TEXT NOT NULL REFERENCES screen_versions(id) ON DELETE CASCADE,
 asset_hash TEXT NOT NULL REFERENCES assets(sha256) ON DELETE RESTRICT,
 kind TEXT NOT NULL CHECK(kind IN ('image','preview','original','compat','font')),
 PRIMARY KEY(version_id,asset_hash,kind)
);
CREATE TABLE version_bindings(
 version_id TEXT NOT NULL REFERENCES screen_versions(id) ON DELETE CASCADE,
 object_id TEXT NOT NULL, property TEXT NOT NULL, point_id TEXT NOT NULL REFERENCES points(id) ON DELETE RESTRICT,
 PRIMARY KEY(version_id,object_id,property,point_id)
);
CREATE INDEX bind_point ON version_bindings(point_id);
CREATE TABLE version_links(
 version_id TEXT NOT NULL REFERENCES screen_versions(id) ON DELETE CASCADE,
 object_id TEXT NOT NULL, target_screen_id TEXT NOT NULL REFERENCES screens(id) ON DELETE RESTRICT,
 PRIMARY KEY(version_id,object_id,target_screen_id)
);
CREATE TABLE view_tokens(
 id TEXT PRIMARY KEY, screen_id TEXT NOT NULL REFERENCES screens(id) ON DELETE CASCADE,
 version_id TEXT REFERENCES screen_versions(id),
 token_hash TEXT NOT NULL UNIQUE, expires_ms INTEGER, revoked_ms INTEGER, created_ms INTEGER NOT NULL
);
CREATE TABLE view_sessions(
 token_hash TEXT PRIMARY KEY, view_token_id TEXT NOT NULL REFERENCES view_tokens(id) ON DELETE CASCADE,
 expires_ms INTEGER NOT NULL
);
CREATE TABLE import_batches(
 id TEXT PRIMARY KEY, kind TEXT NOT NULL CHECK(kind IN ('MGP','ZIP','HT')),
 folder_id TEXT REFERENCES folders(id) ON DELETE RESTRICT,
 mode TEXT NOT NULL CHECK(mode IN ('editable','appearance','hybrid')),
 conflict_policy TEXT NOT NULL CHECK(conflict_policy IN ('skip','rename','overwrite')),
 status TEXT NOT NULL, version INTEGER NOT NULL DEFAULT 1,
 converter_version TEXT, created_ms INTEGER NOT NULL, updated_ms INTEGER NOT NULL
);
CREATE TABLE import_files(
 id TEXT PRIMARY KEY, batch_id TEXT NOT NULL REFERENCES import_batches(id) ON DELETE CASCADE,
 name TEXT NOT NULL, relative_path TEXT NOT NULL, sha256 TEXT NOT NULL,
 size_bytes INTEGER NOT NULL, storage_key TEXT NOT NULL, status TEXT NOT NULL, error_code TEXT,
 UNIQUE(batch_id,relative_path)
);
CREATE TABLE import_screens(
 id TEXT PRIMARY KEY, file_id TEXT NOT NULL REFERENCES import_files(id) ON DELETE CASCADE,
 source_path TEXT NOT NULL, source_version TEXT, name TEXT NOT NULL,
 width REAL NOT NULL CHECK(width>0), height REAL NOT NULL CHECK(height>0),
 staging_key TEXT NOT NULL, status TEXT NOT NULL,
 target_screen_id TEXT REFERENCES screens(id) ON DELETE SET NULL,
 version_id TEXT REFERENCES screen_versions(id) ON DELETE SET NULL,
 UNIQUE(file_id,source_path)
);
CREATE TABLE import_object_maps(
 import_screen_id TEXT NOT NULL REFERENCES import_screens(id) ON DELETE CASCADE,
 source_object_id TEXT NOT NULL, target_object_id TEXT NOT NULL, source_type TEXT NOT NULL,
 raw_extension_json TEXT NOT NULL DEFAULT '{}' CHECK(json_valid(raw_extension_json)),
 PRIMARY KEY(import_screen_id,source_object_id,target_object_id)
);
CREATE TABLE import_candidates(
 id TEXT PRIMARY KEY, import_screen_id TEXT NOT NULL REFERENCES import_screens(id) ON DELETE CASCADE,
 source_object_id TEXT, raw_expression TEXT, name TEXT NOT NULL,
 x REAL, y REAL, source TEXT, confidence TEXT NOT NULL,
 details_json TEXT NOT NULL DEFAULT '{}' CHECK(json_valid(details_json)), status TEXT NOT NULL,
 version INTEGER NOT NULL DEFAULT 1
);
CREATE TABLE import_mappings(
 candidate_id TEXT NOT NULL REFERENCES import_candidates(id) ON DELETE CASCADE,
 object_id TEXT NOT NULL, property TEXT NOT NULL,
 point_id TEXT NOT NULL REFERENCES points(id) ON DELETE RESTRICT,
 confirmed_ms INTEGER NOT NULL, PRIMARY KEY(candidate_id,object_id,property)
);
CREATE TABLE import_diagnostics(
 id INTEGER PRIMARY KEY, batch_id TEXT NOT NULL REFERENCES import_batches(id) ON DELETE CASCADE,
 file_id TEXT REFERENCES import_files(id) ON DELETE CASCADE,
 import_screen_id TEXT REFERENCES import_screens(id) ON DELETE CASCADE,
 source_object_id TEXT, severity TEXT NOT NULL CHECK(severity IN ('info','warning','error')),
 code TEXT NOT NULL, message TEXT NOT NULL, details_json TEXT NOT NULL DEFAULT '{}' CHECK(json_valid(details_json))
);
CREATE INDEX import_diag_batch ON import_diagnostics(batch_id,severity);
CREATE TABLE point_imports(
 id TEXT PRIMARY KEY, sha256 TEXT NOT NULL, staging_key TEXT NOT NULL,
 status TEXT NOT NULL, report_json TEXT NOT NULL CHECK(json_valid(report_json)),
 version INTEGER NOT NULL DEFAULT 1, created_ms INTEGER NOT NULL, expires_ms INTEGER NOT NULL
);
CREATE TABLE idempotency_keys(
 scope TEXT NOT NULL, key TEXT NOT NULL, request_hash TEXT NOT NULL,
 response_json TEXT NOT NULL CHECK(json_valid(response_json)), expires_ms INTEGER NOT NULL,
 PRIMARY KEY(scope,key)
);
CREATE TABLE history_outbox(
 id INTEGER PRIMARY KEY AUTOINCREMENT, point_id TEXT NOT NULL REFERENCES points(id) ON DELETE RESTRICT,
 time_ms INTEGER NOT NULL, received_ms INTEGER NOT NULL, sample_json TEXT NOT NULL CHECK(json_valid(sample_json)),
 bytes INTEGER NOT NULL CHECK(bytes>=0), attempts INTEGER NOT NULL DEFAULT 0,
 next_retry_ms INTEGER NOT NULL DEFAULT 0, created_ms INTEGER NOT NULL
);
CREATE INDEX outbox_retry ON history_outbox(id,next_retry_ms);
CREATE TABLE history_stats(
 key TEXT PRIMARY KEY, value INTEGER NOT NULL DEFAULT 0, updated_ms INTEGER NOT NULL
);
-- 可选 P1：启用 MQTT 数据转发时才加入相应 migration
CREATE TABLE forwarders(
 id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE, enabled INTEGER NOT NULL DEFAULT 0,
 options_json TEXT NOT NULL CHECK(json_valid(options_json)), secret_blob BLOB,
 version INTEGER NOT NULL DEFAULT 1, created_ms INTEGER NOT NULL, updated_ms INTEGER NOT NULL
);
CREATE TABLE forwarder_points(
 forwarder_id TEXT NOT NULL REFERENCES forwarders(id) ON DELETE CASCADE,
 point_id TEXT NOT NULL REFERENCES points(id) ON DELETE RESTRICT,
 PRIMARY KEY(forwarder_id,point_id)
);

