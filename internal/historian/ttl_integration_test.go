package historian

import (
	"context"
	"os"
	"testing"
)

// TestIoTDBTTLStatus verifies the read-only retention diagnostic against an
// isolated IoTDB: a fresh database reports unconfigured, applying the 365-day
// rule reports matching, and a different rule reports custom. The same rule
// matches when requested as the operator-configured retention. Run with
// MINISCADA_TEST_IOTDB_PORT set to a fresh, disposable loopback instance.
func TestIoTDBTTLStatus(t *testing.T) {
	port := os.Getenv("MINISCADA_TEST_IOTDB_PORT")
	if port == "" {
		t.Skip("MINISCADA_TEST_IOTDB_PORT not set")
	}
	d, e := NewIoTDB(Config{Host: "127.0.0.1", Port: port, Username: "root", Password: "root", PoolSize: 2, TimeoutMS: 5000})
	if e != nil {
		t.Fatal(e)
	}
	defer d.Close()
	ctx := context.Background()
	if e = d.Health(ctx); e != nil {
		t.Fatalf("health: %v", e)
	}
	// A fresh isolated database has no explicit rule for the target path.
	status, err := d.TTLStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Status != "unconfigured" || status.TargetFound || status.TargetPath != miniscadaTTLPath || status.ExpectedTTL != DefaultRetentionMS {
		t.Fatalf("fresh database: %+v", status)
	}
	session, err := d.pool.GetSession()
	if err != nil {
		t.Fatal(err)
	}
	err = session.ExecuteNonQueryStatement("SET TTL TO root.miniscada.** 31536000000")
	d.pool.PutBack(session)
	if err != nil {
		t.Fatalf("apply 365d: %v", err)
	}
	status, err = d.TTLStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Status != "matching" || !status.TargetFound || status.TargetTTL != DefaultRetentionMS || status.ExpectedTTL != DefaultRetentionMS {
		t.Fatalf("after 365d: %+v", status)
	}
	// A shorter rule is custom relative to the default, but matches if the
	// operator explicitly expects that same retention.
	const shorterTTL = int64(30 * 24 * 60 * 60 * 1000)
	session, err = d.pool.GetSession()
	if err != nil {
		t.Fatal(err)
	}
	err = session.ExecuteNonQueryStatement("SET TTL TO root.miniscada.** 2592000000")
	d.pool.PutBack(session)
	if err != nil {
		t.Fatalf("apply 30d: %v", err)
	}
	status, err = d.TTLStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Status != "custom" || !status.TargetFound || status.TargetTTL != shorterTTL || status.ExpectedTTL != DefaultRetentionMS {
		t.Fatalf("after 30d: %+v", status)
	}
	status, err = d.TTLStatusFor(ctx, shorterTTL)
	if err != nil {
		t.Fatal(err)
	}
	if status.Status != "matching" || !status.TargetFound || status.TargetTTL != shorterTTL || status.ExpectedTTL != shorterTTL {
		t.Fatalf("matching configured 30d: %+v", status)
	}
}
