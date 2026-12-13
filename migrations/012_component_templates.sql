-- Whole-project readonly component geometry. Templates are detached from any
-- drawing, point, connection or asset. Archive/restore does not delete drafts.
CREATE TABLE component_templates(
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 document_json TEXT NOT NULL CHECK(length(document_json)<=262144),
 object_count INTEGER NOT NULL CHECK(object_count BETWEEN 1 AND 50),
 version INTEGER NOT NULL DEFAULT 1 CHECK(version>=1),
 archived INTEGER NOT NULL DEFAULT 0 CHECK(archived IN (0,1))
);
CREATE INDEX component_templates_state_id ON component_templates(archived,id);
