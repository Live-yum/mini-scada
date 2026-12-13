package transport

import (
	"context"
	"errors"
	"testing"
)

func TestEnforceMQTTImportLimits(t *testing.T) {
	db := newAssetGCTestDB(t)
	if _, err := db.Exec("INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('mq','m','mqtt','{\"broker\":\"tcp://127.0.0.1:1\",\"timeoutMs\":1000,\"allowInsecure\":true,\"maxPoints\":1}',0,0)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO connections(id,name,protocol,options_json,created_ms,updated_ms) VALUES('sim','s','simulator','{}',0,0)"); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	rows := []importPoint{{ConnectionID: "mq", Status: "ready"}, {ConnectionID: "mq", Status: "ready"}}
	if err = enforceMQTTImportLimits(context.Background(), tx, rows); err == nil {
		t.Fatal("over-limit import accepted")
	} else {
		var limitErr *mqttImportLimitError
		if !errors.As(err, &limitErr) || limitErr.Limit != 1 || limitErr.Adding != 2 || limitErr.Used != 0 {
			t.Fatalf("limit error: %+v", err)
		}
	}
	_ = tx.Rollback()
	tx, err = db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	fitting := []importPoint{{ConnectionID: "mq", Status: "ready"}, {ConnectionID: "mq", Status: "conflict"}}
	if err = enforceMQTTImportLimits(context.Background(), tx, fitting); err != nil {
		t.Fatalf("fitting import rejected: %v", err)
	}
	if err = enforceMQTTImportLimits(context.Background(), tx, []importPoint{{ConnectionID: "sim", Status: "ready"}}); err != nil {
		t.Fatalf("non-mqtt rejected: %v", err)
	}
}
