package alarm

import (
	"math"
	"testing"
	"time"
)

var base = time.Unix(3600, 0).UTC()

func reading(seconds int, value float64, quality string) Sample {
	return Sample{At: base.Add(time.Duration(seconds) * time.Second), Quality: quality, Number: &value}
}

func requireRule(t *testing.T, c Config) Rule {
	t.Helper()
	r, err := NewRule(c)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestHighDelayDeadbandRestorationAndDuplicates(t *testing.T) {
	r := requireRule(t, Config{Comparator: High, Threshold: 70, Deadband: 5, Duration: 3 * time.Second, MaxGap: 2 * time.Second})
	type row struct {
		sec    int
		v      float64
		q      string
		phase  Phase
		change Change
	}
	var state State
	for _, x := range []row{
		{0, 70, "good", Pending, NoChange}, {2, 72, "good", Pending, NoChange},
		{3, 71, "good", Active, Activated}, {3, 50, "good", Active, NoChange},
		{4, 68, "good", Active, NoChange}, {5, 65, "good", Active, NoChange},
		{6, 0, "bad", Active, NoChange}, {7, 64.9, "good", Normal, Recovered},
		{8, 64.1, "good", Normal, NoChange},
	} {
		n, c := r.Step(state, reading(x.sec, x.v, x.q))
		state = n
		if n.Phase != x.phase || c != x.change {
			t.Fatalf("at %d: %v, %q", x.sec, n, c)
		}
	}
}

func TestPendingRequiresContinuousGoodSampleAndIgnoresLateFrame(t *testing.T) {
	r := requireRule(t, Config{Comparator: Low, Threshold: 20, Deadband: 2, Duration: 4 * time.Second, MaxGap: 2 * time.Second})
	var st State
	for _, x := range []Sample{reading(0, 20, "good"), reading(1, 19, "stale"), reading(2, 19, "good"), reading(6, 18, "good"), reading(5, 10, "good"), reading(8, 18, "good")} {
		var c Change
		st, c = r.Step(st, x)
		if c != NoChange {
			t.Fatalf("false alarm at %s", x.At)
		}
	}
	if !st.Since.Equal(base.Add(6*time.Second)) || !st.LastObserved.Equal(base.Add(8*time.Second)) {
		t.Fatalf("wrong timing: %+v", st)
	}
	st, ch := r.Step(st, reading(10, 20, "good"))
	if st.Phase != Active || ch != Activated {
		t.Fatalf("want low alarm; got %v %q", st, ch)
	}
	st, ch = r.Step(st, reading(11, 22, "good"))
	if st.Phase != Active || ch != NoChange {
		t.Fatalf("equality must hold active: %v %q", st, ch)
	}
	st, ch = r.Step(st, reading(12, 22.1, "good"))
	if st.Phase != Normal || ch != Recovered {
		t.Fatalf("want restored, got %v %q", st, ch)
	}
}

func TestBooleanAndInvalidSamples(t *testing.T) {
	r := requireRule(t, Config{Comparator: Boolean, Target: true})
	flag := true
	st, ch := r.Step(State{}, Sample{At: base, Quality: "good", Boolean: &flag})
	if st.Phase != Active || ch != Activated {
		t.Fatal("boolean did not activate")
	}
	st, ch = r.Step(st, reading(1, 1, "good"))
	if st.Phase != Active || ch != NoChange {
		t.Fatal("mis-typed sample recovered alarm")
	}
	flag = false
	st, ch = r.Step(st, Sample{At: base.Add(time.Second * 2), Quality: "good", Boolean: &flag})
	if st.Phase != Normal || ch != Recovered {
		t.Fatal("boolean did not recover")
	}
	numeric := requireRule(t, Config{Comparator: High, Threshold: 10})
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if _, ch := numeric.Step(State{}, reading(0, v, "good")); ch != NoChange {
			t.Fatal("non-finite sample was evaluated")
		}
	}
}

func TestRuleValidation(t *testing.T) {
	for _, bad := range []Config{
		{Comparator: "unknown"},
		{Comparator: High, Threshold: math.Inf(1)},
		{Comparator: Low, Threshold: math.MaxFloat64, Deadband: math.MaxFloat64},
		{Comparator: High, Threshold: 10, Deadband: -1},
		{Comparator: Boolean, Deadband: 1},
		{Comparator: High, Duration: time.Second},
		{Comparator: High, Duration: -time.Second},
	} {
		if _, err := NewRule(bad); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
}
