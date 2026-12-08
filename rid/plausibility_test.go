package rid

import (
	"errors"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rootxkit/uspace-core/core"
	"github.com/rootxkit/uspace-core/geodesy"
)

var plausHome = core.LatLon{LatDeg: defaultLatDeg, LonDeg: 44.8271}

// sightingAt is a valid sighting of aircraft "a" by "rx-1" at the
// receiver's position, at s seconds on the vector clock.
func sightingAt(s float64, north, east float64) Sighting {
	p := geodesy.Destination(plausHome, 0, north)
	p = geodesy.Destination(p, 90, east)
	rx := plausHome
	return Sighting{Aircraft: "a", Receiver: "rx-1", ReceiverPosition: &rx, Position: p, At: rxAt(s)}
}

func fp(v float64) *float64 { return &v }

func mustJudge(t *testing.T, j *Plausibility, s Sighting) Verdict {
	t.Helper()
	v, err := j.Judge(s)
	if err != nil {
		t.Fatalf("judge %+v: %v", s, err)
	}
	return v
}

func hasReason(v Verdict, r Reason) bool {
	for _, x := range v.Reasons {
		if x == r {
			return true
		}
	}
	return false
}

func TestDefaultPlausibilityPolicyValues(t *testing.T) {
	p := DefaultPlausibilityPolicy()
	want := PlausibilityPolicy{
		MaxRangeM: 20000, MaxGroundSpeedMS: 150, MaxVerticalSpeedMS: 50, MaxImpliedSpeedMS: 150,
		JumpSlackM: 200, TimeToleranceS: 1, ForgetAfterS: 60, MaxAircraft: 50000,
		MaxReceiversPerAircraft: 8, SureRangeM: 200, MaxOverlapReceivers: 10000,
	}
	if p != want {
		t.Fatalf("defaults %+v, want %+v", p, want)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("defaults refused: %v", err)
	}
	if err := (PlausibilityPolicy{}).Validate(); err != nil {
		t.Fatalf("zero policy (all defaults) refused: %v", err)
	}
	if got := NewPlausibility(PlausibilityPolicy{}).Policy(); got != want {
		t.Fatalf("zero policy became %+v", got)
	}
}

func TestPlausibilityPolicyValidateRefusesEachField(t *testing.T) {
	bad := []struct {
		field string
		set   func(*PlausibilityPolicy)
	}{
		{"max_range_m", func(p *PlausibilityPolicy) { p.MaxRangeM = -1 }},
		{"max_ground_speed_ms", func(p *PlausibilityPolicy) { p.MaxGroundSpeedMS = math.NaN() }},
		{"max_vertical_speed_ms", func(p *PlausibilityPolicy) { p.MaxVerticalSpeedMS = math.Inf(1) }},
		{"max_implied_speed_ms", func(p *PlausibilityPolicy) { p.MaxImpliedSpeedMS = -5 }},
		{"jump_slack_m", func(p *PlausibilityPolicy) { p.JumpSlackM = math.Inf(-1) }},
		{"time_tolerance_s", func(p *PlausibilityPolicy) { p.TimeToleranceS = -1 }},
		{"forget_after_s", func(p *PlausibilityPolicy) { p.ForgetAfterS = math.NaN() }},
		{"sure_range_m", func(p *PlausibilityPolicy) { p.SureRangeM = -1 }},
		{"max_aircraft", func(p *PlausibilityPolicy) { p.MaxAircraft = -1 }},
		{"max_receivers_per_aircraft", func(p *PlausibilityPolicy) { p.MaxReceiversPerAircraft = -2 }},
		{"max_overlap_receivers", func(p *PlausibilityPolicy) { p.MaxOverlapReceivers = -3 }},
	}
	for _, b := range bad {
		t.Run(b.field, func(t *testing.T) {
			p := DefaultPlausibilityPolicy()
			b.set(&p)
			err := p.Validate()
			var fe *core.FieldError
			if !errors.As(err, &fe) || fe.Field != b.field {
				t.Fatalf("Validate = %v, want a FieldError on %s", err, b.field)
			}
			// New never disarms a check: the bad value takes the default.
			if NewPlausibility(p).Policy() != DefaultPlausibilityPolicy() {
				t.Fatalf("New kept %+v", NewPlausibility(p).Policy())
			}
		})
	}
}

func TestPlausibilityPolicyCustomKept(t *testing.T) {
	p := PlausibilityPolicy{MaxRangeM: 5000, MaxAircraft: 3}
	got := NewPlausibility(p).Policy()
	if got.MaxRangeM != 5000 || got.MaxAircraft != 3 || got.JumpSlackM != 200 {
		t.Fatalf("policy %+v", got)
	}
}

// E-02: an ordinary flight says nothing is wrong, and the verdict
// carries the numbers it judged.
func TestJudgeOrdinaryFlightReadsPlausible(t *testing.T) {
	j := NewPlausibility(PlausibilityPolicy{})
	v := mustJudge(t, j, sightingAt(0, 500, 0))
	if !v.Plausible() || v.Reasons != nil || !v.RangeJudged || v.JumpJudged || v.RangeM == nil || v.JumpM != nil {
		t.Fatalf("first verdict %+v", v)
	}
	if math.Abs(*v.RangeM-500) > 0.5 {
		t.Fatalf("range %v, want about 500 m", *v.RangeM)
	}
	s := sightingAt(1, 510, 0)
	s.SpeedHorizontalMS, s.SpeedVerticalMS = fp(10), fp(-2)
	v = mustJudge(t, j, s)
	if !v.Plausible() || !v.JumpJudged || v.JumpM == nil || v.JumpIntervalS == nil || *v.JumpIntervalS != 1 || math.Abs(*v.JumpM-10) > 0.1 {
		t.Fatalf("second verdict %+v", v)
	}
	if j.Aircraft() != 1 || j.Counters().Get(CounterPlausibilityJudged) != 2 || j.Counters().Get(CounterPlausibilityFlagged) != 0 {
		t.Fatalf("aircraft %d counters %v", j.Aircraft(), j.Counters().Snapshot())
	}
}

// Each reason, at the threshold (not flagged) and just past it (flagged).
func TestJudgeEachReasonAtItsThreshold(t *testing.T) {
	cases := []struct {
		name    string
		reason  Reason
		counter string
		at, off func() Sighting
	}{
		{"range", ReasonBeyondRange, CounterImplausibleBeyondRange,
			func() Sighting { return sightingAt(0, 19990, 0) }, func() Sighting { return sightingAt(0, 20010, 0) }},
		{"ground speed", ReasonGroundSpeed, CounterImplausibleGroundSpeed,
			func() Sighting { s := sightingAt(0, 0, 0); s.SpeedHorizontalMS = fp(150); return s },
			func() Sighting { s := sightingAt(0, 0, 0); s.SpeedHorizontalMS = fp(150.25); return s }},
		{"vertical speed up", ReasonVerticalSpeed, CounterImplausibleVerticalSpeed,
			func() Sighting { s := sightingAt(0, 0, 0); s.SpeedVerticalMS = fp(50); return s },
			func() Sighting { s := sightingAt(0, 0, 0); s.SpeedVerticalMS = fp(50.5); return s }},
		{"vertical speed down", ReasonVerticalSpeed, CounterImplausibleVerticalSpeed,
			func() Sighting { s := sightingAt(0, 0, 0); s.SpeedVerticalMS = fp(-50); return s },
			func() Sighting { s := sightingAt(0, 0, 0); s.SpeedVerticalMS = fp(-50.5); return s }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			j := NewPlausibility(PlausibilityPolicy{})
			if v := mustJudge(t, j, c.at()); !v.Plausible() {
				t.Fatalf("at the threshold: %+v", v)
			}
			s := c.off()
			s.Aircraft = "b"
			v := mustJudge(t, j, s)
			if len(v.Reasons) != 1 || v.Reasons[0] != c.reason {
				t.Fatalf("past the threshold: %+v", v)
			}
			if j.Counters().Get(c.counter) != 1 || j.Counters().Get(CounterPlausibilityFlagged) != 1 {
				t.Fatalf("counters %v", j.Counters().Snapshot())
			}
		})
	}
}

func TestJudgePositionJumpAgainstSlackAndTime(t *testing.T) {
	j := NewPlausibility(PlausibilityPolicy{})
	mustJudge(t, j, sightingAt(0, 0, 0))
	// 10 s allow 150 m/s * 10 s + 200 m slack = 1700 m.
	if v := mustJudge(t, j, sightingAt(10, 1690, 0)); hasReason(v, ReasonPositionJump) {
		t.Fatalf("1690 m in 10 s flagged: %+v", v)
	}
	if v := mustJudge(t, j, sightingAt(20, 1690+1720, 0)); !hasReason(v, ReasonPositionJump) {
		t.Fatalf("1720 m in 10 s not flagged: %+v", v)
	}
	if got := j.Counters().Get(CounterImplausiblePositionJump); got != 1 {
		t.Fatalf("position_jump %d", got)
	}
}

func TestJudgeTimeReversedPerReceiver(t *testing.T) {
	j := NewPlausibility(PlausibilityPolicy{})
	mustJudge(t, j, sightingAt(10, 0, 0))
	other := sightingAt(5, 0, 0)
	other.Receiver = "rx-2"
	if v := mustJudge(t, j, other); hasReason(v, ReasonTimeReversed) {
		t.Fatalf("another receiver's earlier time flagged: %+v", v)
	}
	if v := mustJudge(t, j, sightingAt(9, 0, 0)); hasReason(v, ReasonTimeReversed) {
		t.Fatalf("1 s back (the tolerance) flagged: %+v", v)
	}
	if v := mustJudge(t, j, sightingAt(8.9, 0, 0)); !hasReason(v, ReasonTimeReversed) {
		t.Fatalf("1.1 s back not flagged: %+v", v)
	}
	// rx-2's own newest time moves forward and is judged against.
	other.At = rxAt(12)
	mustJudge(t, j, other)
	other.At = rxAt(10)
	if v := mustJudge(t, j, other); !hasReason(v, ReasonTimeReversed) {
		t.Fatalf("rx-2 2 s back not flagged: %+v", v)
	}
}

func TestJudgeRangeUnjudgedWithoutReceiverPosition(t *testing.T) {
	j := NewPlausibility(PlausibilityPolicy{})
	s := sightingAt(0, 50000, 0)
	s.ReceiverPosition = nil
	v := mustJudge(t, j, s)
	if v.RangeJudged || v.RangeM != nil || !v.Plausible() {
		t.Fatalf("verdict %+v", v)
	}
	if j.Counters().Get(CounterPlausibilityRangeUnjudged) != 1 {
		t.Fatalf("counters %v", j.Counters().Snapshot())
	}
	// The twin: with the position the same sighting is judged and flagged.
	v = mustJudge(t, j, sightingAt(1, 50000, 0))
	if !v.RangeJudged || !hasReason(v, ReasonBeyondRange) {
		t.Fatalf("with a receiver position %+v", v)
	}
}

func TestJudgeRefusesEachInvalidField(t *testing.T) {
	long := strings.Repeat("x", MaxPlausibilityKeyLen+1)
	bad := []struct {
		field string
		set   func(*Sighting)
	}{
		{"aircraft", func(s *Sighting) { s.Aircraft = "" }},
		{"aircraft", func(s *Sighting) { s.Aircraft = long }},
		{"receiver", func(s *Sighting) { s.Receiver = "" }},
		{"receiver", func(s *Sighting) { s.Receiver = long }},
		{"position", func(s *Sighting) { s.Position.LatDeg = 91 }},
		{"position", func(s *Sighting) { s.Position.LonDeg = math.NaN() }},
		{"receiver_position", func(s *Sighting) { s.ReceiverPosition = &core.LatLon{LatDeg: math.Inf(1)} }},
		{"at", func(s *Sighting) { s.At = time.Time{} }},
		{"speed_horizontal_ms", func(s *Sighting) { s.SpeedHorizontalMS = fp(-1) }},
		{"speed_horizontal_ms", func(s *Sighting) { s.SpeedHorizontalMS = fp(math.NaN()) }},
		{"speed_vertical_ms", func(s *Sighting) { s.SpeedVerticalMS = fp(math.Inf(-1)) }},
	}
	for i, b := range bad {
		t.Run(b.field+strconv.Itoa(i), func(t *testing.T) {
			j := NewPlausibility(PlausibilityPolicy{})
			s := sightingAt(0, 0, 0)
			b.set(&s)
			v, err := j.Judge(s)
			var fe *core.FieldError
			if !errors.As(err, &fe) || fe.Field != b.field || v.Reasons != nil || v.RangeJudged {
				t.Fatalf("Judge = %+v, %v; want a FieldError on %s", v, err, b.field)
			}
			if j.Counters().Get(CounterPlausibilityRefused) != 1 || j.Counters().Get(CounterPlausibilityJudged) != 0 || j.Aircraft() != 0 {
				t.Fatalf("counters %v aircraft %d", j.Counters().Snapshot(), j.Aircraft())
			}
		})
	}
	// The accept twin: the longest id is judged.
	j := NewPlausibility(PlausibilityPolicy{})
	s := sightingAt(0, 0, 0)
	s.Aircraft, s.Receiver = long[1:], long[1:]
	mustJudge(t, j, s)
}

// E-10: past MaxAircraft the aircraft judged longest ago goes, counted.
func TestJudgeAircraftBoundExceeded(t *testing.T) {
	j := NewPlausibility(PlausibilityPolicy{MaxAircraft: 3})
	for i := range 10 {
		s := sightingAt(float64(i), 0, 0)
		s.Aircraft = "a" + strconv.Itoa(i)
		mustJudge(t, j, s)
		if j.Aircraft() > 3 {
			t.Fatalf("%d aircraft held, bound 3", j.Aircraft())
		}
	}
	if got := j.Counters().Get(CounterPlausibilityAircraftEvicted); got != 7 {
		t.Fatalf("evicted %d, want 7", got)
	}
	// a9 is kept and judged; a0 starts afresh.
	far := sightingAt(10, 0, 9000)
	far.Aircraft = "a9"
	if v := mustJudge(t, j, far); !v.JumpJudged || !hasReason(v, ReasonPositionJump) {
		t.Fatalf("kept aircraft %+v", v)
	}
	far.Aircraft = "a0"
	if v := mustJudge(t, j, far); v.JumpJudged {
		t.Fatalf("evicted aircraft judged against %+v", v)
	}
}

// E-10: past MaxReceiversPerAircraft the receiver with the oldest time
// goes, counted, and ties go by id.
func TestJudgeReceiverBoundExceeded(t *testing.T) {
	j := NewPlausibility(PlausibilityPolicy{MaxReceiversPerAircraft: 2})
	for i, rx := range []string{"rx-b", "rx-a", "rx-c", "rx-d"} {
		s := sightingAt(10, 0, 0)
		if i >= 2 {
			s.At = rxAt(11)
		}
		s.Receiver = rx
		mustJudge(t, j, s)
	}
	if got := j.Counters().Get(CounterPlausibilityReceiversEvicted); got != 2 {
		t.Fatalf("receivers evicted %d, want 2", got)
	}
	// rx-a and rx-b (both at 10 s) are gone: an earlier time is not
	// reversed for rx-a; rx-d is kept and is.
	for _, rx := range []string{"rx-a"} {
		s := sightingAt(5, 0, 0)
		s.Receiver = rx
		if v := mustJudge(t, j, s); hasReason(v, ReasonTimeReversed) {
			t.Fatalf("forgotten %s judged reversed: %+v", rx, v)
		}
	}
	s := sightingAt(5, 0, 0)
	s.Receiver = "rx-d"
	if v := mustJudge(t, j, s); !hasReason(v, ReasonTimeReversed) {
		t.Fatalf("kept rx-d not judged reversed: %+v", v)
	}
}

func TestForgetDropsSilentAircraft(t *testing.T) {
	j := NewPlausibility(PlausibilityPolicy{})
	a, b := sightingAt(0, 0, 0), sightingAt(50, 0, 0)
	b.Aircraft = "b"
	mustJudge(t, j, a)
	mustJudge(t, j, b)
	if n := j.Forget(rxAt(60)); n != 0 {
		t.Fatalf("forgot %d at exactly 60 s", n)
	}
	if n := j.Forget(rxAt(60.5)); n != 1 || j.Aircraft() != 1 {
		t.Fatalf("forgot %d, %d held", n, j.Aircraft())
	}
	if got := j.Counters().Get(CounterPlausibilityAircraftForgotten); got != 1 {
		t.Fatalf("forgotten %d", got)
	}
	// The forgotten aircraft starts afresh.
	far := sightingAt(61, 0, 15000)
	if v := mustJudge(t, j, far); v.JumpJudged {
		t.Fatalf("forgotten aircraft judged against %+v", v)
	}
	if n := j.Forget(rxAt(1000)); n != 2 || j.Aircraft() != 0 {
		t.Fatalf("forgot %d, %d held", n, j.Aircraft())
	}
}

func TestJudgeOutOfOrderKeepsNewestPosition(t *testing.T) {
	j := NewPlausibility(PlausibilityPolicy{})
	mustJudge(t, j, sightingAt(10, 0, 0))
	old := sightingAt(9, 0, 50)
	old.Receiver = "rx-2"
	mustJudge(t, j, old)
	// Judged against 10 s at 0 m, not 9 s at 50 m: 1 s and 0 m.
	v := mustJudge(t, j, sightingAt(11, 0, 0))
	if v.JumpM == nil || *v.JumpM > 0.001 || *v.JumpIntervalS != 1 {
		t.Fatalf("verdict %+v", v)
	}
}

// Nearly antipodal points do not converge in Vincenty; the great circle
// answers and the range is still judged.
func TestJudgeAntipodalFallsBackToGreatCircle(t *testing.T) {
	a, b := core.LatLon{LatDeg: 0, LonDeg: 0}, core.LatLon{LatDeg: 0.5, LonDeg: 179.7}
	if _, err := geodesy.DistanceM(a, b); err == nil {
		t.Skip("Vincenty converged for this pair; the fallback is not exercised")
	}
	j := NewPlausibility(PlausibilityPolicy{})
	v := mustJudge(t, j, Sighting{Aircraft: "a", Receiver: "r", ReceiverPosition: &a, Position: b, At: rxAt(0)})
	if !v.RangeJudged || v.RangeM == nil || *v.RangeM < 1.9e7 || !hasReason(v, ReasonBeyondRange) {
		t.Fatalf("verdict %+v", v)
	}
}

func TestUnheardNamesCloseReceiversThatDidNotHear(t *testing.T) {
	j := NewPlausibility(PlausibilityPolicy{})
	near := geodesy.Destination(plausHome, 0, 150)
	far := geodesy.Destination(plausHome, 0, 250)
	rs := []ReceiverPosition{{"rx-c", near}, {"rx-a", plausHome}, {"rx-b", near}, {"rx-c", near}, {"rx-far", far}}
	got, err := j.Unheard(plausHome, []string{"rx-a"}, rs)
	if err != nil || len(got) != 2 || got[0] != "rx-b" || got[1] != "rx-c" {
		t.Fatalf("Unheard = %v, %v", got, err)
	}
	// The twin: all heard is an empty, non-nil answer.
	got, err = j.Unheard(plausHome, []string{"rx-a", "rx-b", "rx-c"}, rs)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("Unheard = %#v, %v", got, err)
	}
	c := j.Counters()
	if c.Get(CounterOverlapJudged) != 2 || c.Get(CounterUnheardByNeighbour) != 1 || c.Get(CounterOverlapRefused) != 0 {
		t.Fatalf("counters %v", c.Snapshot())
	}
}

func TestUnheardRefusals(t *testing.T) {
	j := NewPlausibility(PlausibilityPolicy{MaxOverlapReceivers: 2})
	ok := []ReceiverPosition{{"a", plausHome}, {"b", plausHome}}
	bad := []struct {
		field    string
		pos      core.LatLon
		heard    []string
		receiver []ReceiverPosition
	}{
		{"position", core.LatLon{LatDeg: math.NaN()}, nil, ok},
		{"receivers", plausHome, nil, append(ok, ReceiverPosition{"c", plausHome})},
		{"heard_by", plausHome, []string{"a", "b", "c"}, ok},
		{"receivers[1]", plausHome, nil, []ReceiverPosition{{"a", plausHome}, {"", plausHome}}},
		{"receivers[0]", plausHome, nil, []ReceiverPosition{{"a", core.LatLon{LatDeg: -91}}}},
	}
	for _, b := range bad {
		got, err := j.Unheard(b.pos, b.heard, b.receiver)
		var fe *core.FieldError
		if got != nil || !errors.As(err, &fe) || fe.Field != b.field {
			t.Errorf("%s: Unheard = %v, %v", b.field, got, err)
		}
	}
	if got := j.Counters().Get(CounterOverlapRefused); got != uint64(len(bad)) {
		t.Fatalf("refused %d", got)
	}
	// At the bound (E-10 twin) the question is answered.
	if _, err := j.Unheard(plausHome, []string{"a", "b"}, ok); err != nil {
		t.Fatalf("at the bound: %v", err)
	}
}

func TestPlausibilityCountersListed(t *testing.T) {
	seen := map[string]bool{}
	for _, n := range PlausibilityCounters {
		if seen[n] {
			t.Fatalf("%s listed twice", n)
		}
		seen[n] = true
	}
	for _, r := range []Reason{ReasonBeyondRange, ReasonGroundSpeed, ReasonPositionJump, ReasonTimeReversed, ReasonVerticalSpeed} {
		if !seen["implausible_"+string(r)] {
			t.Fatalf("no counter for %s", r)
		}
	}
	if len(PlausibilityCounters) != 15 {
		t.Fatalf("%d counters", len(PlausibilityCounters))
	}
}

func BenchmarkPlausibilityJudge(b *testing.B) {
	j := NewPlausibility(PlausibilityPolicy{})
	s := sightingAt(0, 300, 0)
	s.SpeedHorizontalMS, s.SpeedVerticalMS = fp(12), fp(1)
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		s.At = rxAt(float64(i) * 0.1)
		if _, err := j.Judge(s); err != nil {
			b.Fatal(err)
		}
	}
}

func FuzzPlausibilityJudge(f *testing.F) {
	f.Add("a", "rx-1", 41.7, 44.8, 41.7, 44.8, 12.0, 1.0, 0.0, 0.5, 41.8, 44.9)
	f.Add("", "", 91.0, 0.0, math.NaN(), 0.0, -1.0, math.Inf(1), -1e9, 1e9, 0.0, 180.0)
	f.Fuzz(func(t *testing.T, aircraft, receiver string, lat, lon, rxLat, rxLon, sh, sv, at1, at2, lat2, lon2 float64) {
		j := NewPlausibility(PlausibilityPolicy{MaxAircraft: 2, MaxReceiversPerAircraft: 1})
		rx := core.LatLon{LatDeg: rxLat, LonDeg: rxLon}
		base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		clamp := func(s float64) time.Duration {
			if !core.IsFinite(s) || math.Abs(s) > 1e6 {
				return 0
			}
			return time.Duration(s * float64(time.Second))
		}
		for _, st := range []Sighting{
			{Aircraft: aircraft, Receiver: receiver, ReceiverPosition: &rx, Position: core.LatLon{LatDeg: lat, LonDeg: lon}, SpeedHorizontalMS: &sh, SpeedVerticalMS: &sv, At: base.Add(clamp(at1))},
			{Aircraft: aircraft, Receiver: receiver + "2", Position: core.LatLon{LatDeg: lat2, LonDeg: lon2}, At: base.Add(clamp(at2))},
		} {
			v, err := j.Judge(st)
			if err != nil && (v.Reasons != nil || v.RangeJudged) {
				t.Fatalf("refused with a verdict: %+v", v)
			}
		}
		if _, err := j.Unheard(core.LatLon{LatDeg: lat, LonDeg: lon}, []string{receiver}, []ReceiverPosition{{receiver, rx}}); err == nil && !rx.Valid() {
			t.Fatal("invalid receiver accepted")
		}
		if j.Aircraft() > 2 {
			t.Fatalf("%d aircraft over the bound", j.Aircraft())
		}
	})
}
