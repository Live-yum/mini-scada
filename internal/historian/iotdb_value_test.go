package historian

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

const decodePointID = "0123456789abcdef0123456789abcdef"

// fakeStoredRow implements storedRow without a running IoTDB server so the
// quality/value decoding of a persisted row can be asserted directly.
type fakeStoredRow struct {
	at            time.Time
	q             int32
	qErr          error
	null          bool
	nullErr       error
	value         any
	valueErr      error
	raw           string
	rawErr        error
	received      int64
	receivedErr   error
	sourceKind    int32
	sourceKindErr error
	sourceMS      int64
	sourceMSErr   error
}

func (r fakeStoredRow) GetCurrentRowTime() time.Time { return r.at }

func (r fakeStoredRow) GetIntByIndex(column int32) (int32, error) {
	switch column {
	case 3:
		return r.q, r.qErr
	case 6:
		return r.sourceKind, r.sourceKindErr
	}
	return 0, errors.New("unexpected integer column")
}

func (r fakeStoredRow) IsNullByIndex(column int32) (bool, error) {
	if column != 2 {
		return false, errors.New("unexpected null column")
	}
	return r.null, r.nullErr
}

func (r fakeStoredRow) GetObjectByIndex(column int32) (any, error) {
	if column != 2 {
		return nil, errors.New("unexpected value column")
	}
	return r.value, r.valueErr
}

func (r fakeStoredRow) GetStringByIndex(column int32) (string, error) {
	if column != 4 {
		return "", errors.New("unexpected text column")
	}
	return r.raw, r.rawErr
}

func (r fakeStoredRow) GetLongByIndex(column int32) (int64, error) {
	switch column {
	case 5:
		return r.received, r.receivedErr
	case 7:
		return r.sourceMS, r.sourceMSErr
	}
	return 0, errors.New("unexpected long column")
}

func decodeRowBase() fakeStoredRow {
	return fakeStoredRow{
		at:         time.UnixMilli(1700000000123),
		q:          1,
		value:      42.5,
		raw:        "Good",
		received:   1700000000200,
		sourceKind: 1,
		sourceMS:   1700000000100,
	}
}

// TestDecodeStoredSampleQualityValuePolicy pins the F4 rule: a stored value is
// decoded for good and uncertain quality only (int64 becomes a decimal string);
// bad/stale/unknown always decode to a nil value even when a legacy row still
// stores one, so history cannot expose a reading the live path cleared.
func TestDecodeStoredSampleQualityValuePolicy(t *testing.T) {
	cases := []struct {
		name      string
		typ       string
		mutate    func(*fakeStoredRow)
		wantErr   bool
		quality   string
		wantValue any
	}{
		{name: "good carries value", typ: "float64", quality: "good", wantValue: 42.5},
		{name: "uncertain carries value", typ: "float64", mutate: func(r *fakeStoredRow) { r.q = 2 }, quality: "uncertain", wantValue: 42.5},
		{name: "uncertain without value", typ: "float64", mutate: func(r *fakeStoredRow) { r.q, r.null, r.value = 2, true, nil }, quality: "uncertain", wantValue: nil},
		{name: "bad legacy value is dropped", typ: "float64", mutate: func(r *fakeStoredRow) { r.q = 3 }, quality: "bad", wantValue: nil},
		{name: "stale legacy value is dropped", typ: "float64", mutate: func(r *fakeStoredRow) { r.q = 4 }, quality: "stale", wantValue: nil},
		{name: "unknown legacy value is dropped", typ: "float64", mutate: func(r *fakeStoredRow) { r.q = 0 }, quality: "unknown", wantValue: nil},
		{name: "good without value", typ: "float64", mutate: func(r *fakeStoredRow) { r.null, r.value = true, nil }, quality: "good", wantValue: nil},
		{name: "int64 uncertain is decimal string", typ: "int64", mutate: func(r *fakeStoredRow) { r.q, r.value = 2, int64(9223372036854775807) }, quality: "uncertain", wantValue: "9223372036854775807"},
		{name: "int64 bad is dropped", typ: "int64", mutate: func(r *fakeStoredRow) { r.q, r.value = 3, int64(7) }, quality: "bad", wantValue: nil},
		{name: "int64 wrong stored type", typ: "int64", mutate: func(r *fakeStoredRow) { r.q, r.value = 2, float64(7) }, wantErr: true},
		{name: "invalid stored quality", typ: "float64", mutate: func(r *fakeStoredRow) { r.q = 5 }, wantErr: true},
		{name: "quality read error", typ: "float64", mutate: func(r *fakeStoredRow) { r.qErr = errors.New("read failed") }, wantErr: true},
		{name: "null flag read error", typ: "float64", mutate: func(r *fakeStoredRow) { r.nullErr = errors.New("read failed") }, wantErr: true},
		{name: "value read error", typ: "float64", mutate: func(r *fakeStoredRow) { r.q, r.valueErr = 2, errors.New("read failed") }, wantErr: true},
		{name: "raw quality read error", typ: "float64", mutate: func(r *fakeStoredRow) { r.rawErr = errors.New("read failed") }, wantErr: true},
		{name: "received time read error", typ: "float64", mutate: func(r *fakeStoredRow) { r.receivedErr = errors.New("read failed") }, wantErr: true},
		{name: "source kind read error", typ: "float64", mutate: func(r *fakeStoredRow) { r.sourceKindErr = errors.New("read failed") }, wantErr: true},
		{name: "source time read error", typ: "float64", mutate: func(r *fakeStoredRow) { r.sourceMSErr = errors.New("read failed") }, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			row := decodeRowBase()
			if tc.mutate != nil {
				tc.mutate(&row)
			}
			got, err := decodeStoredSample(row, decodePointID, tc.typ)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %#v", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.PointID != decodePointID || got.Type != tc.typ || got.TimeMS != row.at.UnixMilli() {
				t.Fatalf("identity: %#v", got)
			}
			if got.Quality != tc.quality {
				t.Fatalf("quality=%q want %q", got.Quality, tc.quality)
			}
			if !reflect.DeepEqual(got.Value, tc.wantValue) {
				t.Fatalf("value=%#v want %#v", got.Value, tc.wantValue)
			}
		})
	}
}

func TestDecodeStoredSampleMetadata(t *testing.T) {
	row := decodeRowBase()
	got, err := decodeStoredSample(row, decodePointID, "float64")
	if err != nil {
		t.Fatal(err)
	}
	if got.RawQuality != "Good" || got.ReceivedMS != 1700000000200 || got.SourceKind != 1 || got.SourceMS != 1700000000100 {
		t.Fatalf("metadata: %#v", got)
	}
}
