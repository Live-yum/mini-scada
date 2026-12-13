package storage

import (
	"path/filepath"
	"testing"

	"mini-scada/migrations"
)

func TestAlarmMigrationAddsEmptyLedgerToExistingV4(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.db")
	old := openMigrationTestDB(t, dir)
	defer old.Close()
	if err := migrate(old, path, migrations.All[:4]); err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms)
		VALUES('prior','prior-config','simulator','{}',0,0)`); err != nil {
		t.Fatal(err)
	}
	if tableExists(t, old, "alarm_rules") || tableExists(t, old, "alarm_events") {
		t.Fatal("alarm tables existed before migration")
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	upgraded, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()
	var name string
	if err := upgraded.QueryRow(`SELECT name FROM connections WHERE id='prior'`).Scan(&name); err != nil || name != "prior-config" {
		t.Fatalf("existing configuration changed: %q %v", name, err)
	}
	for _, query := range []string{`SELECT count(*) FROM alarm_rules`, `SELECT count(*) FROM alarm_events`} {
		var n int
		if err := upgraded.QueryRow(query).Scan(&n); err != nil || n != 0 {
			t.Fatalf("migration did not install an empty alarm table: %d %v", n, err)
		}
	}
}

func TestAlarmEffectiveTimeMigrationPreservesVersionFiveAlarmHistory(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.db")
	old := openMigrationTestDB(t, dir)
	defer old.Close()
	if err := migrate(old, path, migrations.All[:5]); err != nil {
		t.Fatal(err)
	}
	_, err := old.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('legacy','Legacy','simulator','{}',0,0);
 INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES('p','legacy','pv','PV','key','{}','float64',0,0);
 INSERT INTO alarm_rules(id,point_id,comparator,threshold,deadband,target,duration_ns,max_gap_ns,phase,active_sequence,event_sequence)
 VALUES('r','p','high',5,0,0,0,0,'active',1,1);
 INSERT INTO alarm_events(rule_id,sequence,kind,occurred_ns) VALUES('r',1,'activated',1);`)
	if err != nil {
		t.Fatal(err)
	}
	if err = old.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var cutoff, seq, number int
	var phase, signal string
	if err = db.QueryRow(`SELECT r.effective_from_ns,r.phase,r.signal,r.active_sequence,(SELECT count(*) FROM alarm_events) FROM alarm_rules r WHERE r.id='r'`).Scan(&cutoff, &phase, &signal, &seq, &number); err != nil || cutoff != 0 || signal != "" || phase != "active" || seq != 1 || number != 1 {
		t.Fatalf("legacy alarm changed: cutoff=%d phase=%s activation=%d rows=%d err=%v", cutoff, phase, seq, number, err)
	}
}

func TestAlarmMQTTLinkMigrationPreservesStaleLedger(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.db")
	old := openMigrationTestDB(t, dir)
	defer old.Close()
	if err := migrate(old, path, migrations.All[:7]); err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('legacy','Legacy','simulator','{}',0,0);
  INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES('p','legacy','pv','PV','key','{}','float64',0,0);
  INSERT INTO alarm_rules(id,point_id,comparator,threshold,deadband,target,duration_ns,max_gap_ns,phase,active_sequence,event_sequence,signal)
  VALUES('r','p','boolean',0,0,0,0,0,'active',1,1,'stale');
  INSERT INTO alarm_events(rule_id,sequence,kind,occurred_ns) VALUES('r',1,'activated',1);`); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var signal, phase string
	var flag, sequence, events int
	if err := db.QueryRow(`SELECT signal,mqtt_link,phase,active_sequence,(SELECT count(*) FROM alarm_events) FROM alarm_rules WHERE id='r'`).Scan(&signal, &flag, &phase, &sequence, &events); err != nil || signal != "stale" || flag != 0 || phase != "active" || sequence != 1 || events != 1 {
		t.Fatalf("prior ledger changed: %q %d %q %d %d %v", signal, flag, phase, sequence, events, err)
	}
}

func TestAlarmConfigurationMigrationPreservesActiveV10Ledger(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.db")
	old := openMigrationTestDB(t, dir)
	defer old.Close()
	if err := migrate(old, path, migrations.All[:10]); err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('legacy','Legacy','simulator','{}',0,0);
 INSERT INTO points(id,connection_id,code,name,source_key,source_json,type,created_ms,updated_ms) VALUES('p','legacy','pv','PV','key','{}','float64',0,0);
 INSERT INTO alarm_rules(id,point_id,comparator,threshold,deadband,target,duration_ns,max_gap_ns,phase,active_sequence,event_sequence,severity)
 VALUES('r','p','high',10,0,0,0,0,'active',1,2,'critical');
 INSERT INTO alarm_events(rule_id,sequence,kind,occurred_ns) VALUES('r',1,'activated',1);
 INSERT INTO alarm_events(rule_id,sequence,kind,occurred_ns,activation_sequence,actor) VALUES('r',2,'acknowledged',2,1,'admin:1');`); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var enabled, version, active int
	var phase, severity, actor string
	err = db.QueryRow(`SELECT r.enabled,r.configuration_version,r.phase,r.active_sequence,r.severity,e.actor
 FROM alarm_rules r JOIN alarm_events e ON e.rule_id=r.id AND e.kind='acknowledged' AND e.activation_sequence=r.active_sequence
 WHERE r.id='r'`).Scan(&enabled, &version, &phase, &active, &severity, &actor)
	if err != nil || enabled != 1 || version != 1 || phase != "active" || active != 1 || severity != "critical" || actor != "admin:1" {
		t.Fatalf("migration changed v10 state: enabled=%d version=%d phase=%s active=%d severity=%s actor=%s err=%v",
			enabled, version, phase, active, severity, actor, err)
	}
}
