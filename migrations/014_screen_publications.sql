CREATE TABLE screen_publications (
 version_id TEXT NOT NULL REFERENCES screen_versions(id) ON DELETE CASCADE,
 screen_revision INTEGER NOT NULL,
 published_ms INTEGER NOT NULL,
 actor TEXT NOT NULL,
 note TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(version_id,screen_revision)
);
