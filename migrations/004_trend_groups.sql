CREATE TABLE trend_groups (
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 description TEXT NOT NULL DEFAULT '',
 version INTEGER NOT NULL DEFAULT 1,
 created_ms INTEGER NOT NULL,
 updated_ms INTEGER NOT NULL
);
CREATE TABLE trend_group_points (
 group_id TEXT NOT NULL REFERENCES trend_groups(id) ON DELETE CASCADE,
 point_id TEXT NOT NULL REFERENCES points(id) ON DELETE RESTRICT,
 position INTEGER NOT NULL CHECK(position >= 0 AND position < 20),
 PRIMARY KEY(group_id, point_id),
 UNIQUE(group_id, position)
);
