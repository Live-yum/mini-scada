package turso

import (
	"database/sql"
	"strconv"
	"testing"
)

// Explicit whitelist: benchmark flags never pass arbitrary SQL to a driver.
func configureProbe(t *testing.T, db *sql.DB, trial *measure) {
	t.Helper()
	type knob struct {
		engine, name string
		value        int
	}
	settings := map[string]knob{
		"cache16m":    {"turso", "cache_size", -16384},
		"temp_memory": {"turso", "temp_store", 2},
		"gc256":       {"turso-mvcc", "mvcc_gc_threshold", 256},
		"cp8":         {"turso-mvcc", "mvcc_checkpoint_threshold", 8192},
		"cp16":        {"turso-mvcc", "mvcc_checkpoint_threshold", 16384},
		"cp32":        {"turso-mvcc", "mvcc_checkpoint_threshold", 32768},
		"cp64":        {"turso-mvcc", "mvcc_checkpoint_threshold", 65536},
		"cp128":       {"turso-mvcc", "mvcc_checkpoint_threshold", 131072},
		"cp256":       {"turso-mvcc", "mvcc_checkpoint_threshold", 262144},
	}
	if trial.Profile != "" && trial.Profile != "default" {
		knob, ok := settings[trial.Profile]
		if !ok || trial.Engine != knob.engine {
			t.Fatal("invalid profile/engine pair")
		}
		want := strconv.Itoa(knob.value)
		if trial.Profile != "cp32" && trial.Profile != "cp64" && trial.Profile != "cp128" {
			_, err := db.Exec("PRAGMA " + knob.name + "=" + want)
			require(t, err)
		}
		require(t, expectPragma(db, knob.name, want))
	}
	if trial.Engine == "turso-mvcc" {
		require(t, db.QueryRow("PRAGMA mvcc_checkpoint_threshold").Scan(&trial.CheckpointBytes))
		require(t, db.QueryRow("PRAGMA mvcc_gc_threshold").Scan(&trial.GCThreshold))
		require(t, db.QueryRow("PRAGMA mvcc_group_commit").Scan(&trial.GroupCommit))
	}
	require(t, db.QueryRow("PRAGMA cache_size").Scan(&trial.CacheSetting))
	require(t, db.QueryRow("PRAGMA temp_store").Scan(&trial.TempSetting))
	require(t, expectPragma(db, "synchronous", "2"))
}
