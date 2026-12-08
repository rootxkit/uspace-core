package rid

import (
	"container/list"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/rootxkit/uspace-core/core"
	"github.com/rootxkit/uspace-core/geodesy"
)

// Reason names why a sighting is implausible. The names are stable: the
// vectors compare them, and each is also counted as "implausible_" +
// the reason.
type Reason string

// The reasons of Plausibility.Judge, in the order a Verdict lists them
// (alphabetical).
const (
	// ReasonBeyondRange: the position is farther from the receiver that
	// heard it than PlausibilityPolicy.MaxRangeM.
	ReasonBeyondRange Reason = "beyond_range"
	// ReasonGroundSpeed: the declared ground speed is above
	// MaxGroundSpeedMS.
	ReasonGroundSpeed Reason = "ground_speed"
	// ReasonPositionJump: the aircraft is farther from its newest known
	// position than MaxImpliedSpeedMS allows in the time between, after
	// JumpSlackM for position error, whichever receivers heard the two.
	ReasonPositionJump Reason = "position_jump"
	// ReasonTimeReversed: the sighting is earlier, by more than
	// TimeToleranceS, than the same receiver's newest of the aircraft.
	ReasonTimeReversed Reason = "time_reversed"
	// ReasonVerticalSpeed: the declared vertical speed, up or down, is
	// above MaxVerticalSpeedMS.
	ReasonVerticalSpeed Reason = "vertical_speed"
)

// Counter names of Plausibility (E-09). They are stable: the vectors
// compare every one.
const (
	// CounterPlausibilityJudged counts sightings judged.
	CounterPlausibilityJudged = "plausibility_judged"
	// CounterPlausibilityFlagged counts sightings with at least one
	// reason.
	CounterPlausibilityFlagged = "plausibility_flagged"
	// CounterPlausibilityRefused counts sightings refused as invalid
	// input: not judged, not kept.
	CounterPlausibilityRefused = "plausibility_refused"
	// CounterPlausibilityRangeUnjudged counts sightings whose receiver
	// position was unknown, so the range was not judged.
	CounterPlausibilityRangeUnjudged = "plausibility_range_unjudged"
	// CounterPlausibilityAircraftForgotten counts aircraft forgotten
	// after ForgetAfterS unheard, by Judge or Forget.
	CounterPlausibilityAircraftForgotten = "plausibility_aircraft_forgotten"
	// CounterPlausibilityAircraftEvicted counts aircraft forgotten at
	// MaxAircraft, the one judged longest ago first (E-10).
	CounterPlausibilityAircraftEvicted = "plausibility_aircraft_evicted"
	// CounterPlausibilityReceiversEvicted counts receivers an aircraft
	// forgot at MaxReceiversPerAircraft, the one with the oldest time
	// first (E-10).
	CounterPlausibilityReceiversEvicted = "plausibility_receivers_evicted"
	// CounterImplausibleBeyondRange and the four below count each reason
	// of a Verdict: "implausible_" + the Reason.
	CounterImplausibleBeyondRange   = "implausible_" + string(ReasonBeyondRange)
	CounterImplausibleGroundSpeed   = "implausible_" + string(ReasonGroundSpeed)
	CounterImplausiblePositionJump  = "implausible_" + string(ReasonPositionJump)
	CounterImplausibleTimeReversed  = "implausible_" + string(ReasonTimeReversed)
	CounterImplausibleVerticalSpeed = "implausible_" + string(ReasonVerticalSpeed)
	// CounterOverlapJudged counts Unheard questions answered.
	CounterOverlapJudged = "overlap_judged"
	// CounterOverlapRefused counts Unheard questions refused as invalid
	// input.
	CounterOverlapRefused = "overlap_refused"
	// CounterUnheardByNeighbour counts Unheard answers that named at
	// least one receiver.
	CounterUnheardByNeighbour = "implausible_unheard_by_neighbour"
)

// PlausibilityCounters lists every counter of Plausibility, so a caller
// can show the zeros too (E-02).
var PlausibilityCounters = []string{
	CounterPlausibilityJudged, CounterPlausibilityFlagged, CounterPlausibilityRefused,
	CounterPlausibilityRangeUnjudged, CounterPlausibilityAircraftForgotten,
	CounterPlausibilityAircraftEvicted, CounterPlausibilityReceiversEvicted,
	CounterImplausibleBeyondRange, CounterImplausibleGroundSpeed, CounterImplausibleVerticalSpeed,
	CounterImplausiblePositionJump, CounterImplausibleTimeReversed,
	CounterOverlapJudged, CounterOverlapRefused, CounterUnheardByNeighbour,
}

// PlausibilityPolicy are the thresholds of Plausibility (INV-03). A field
// zero, negative or not finite takes its default in NewPlausibility, so
// a missing value never disarms a check (E-15); Validate says which.
// The defaults are chosen not to flag a real small UAS; their basis is
// on each field.
type PlausibilityPolicy struct {
	// MaxRangeM is the farthest a receiver can hear a broadcast. Default
	// 20000 m: Bluetooth 5 Long Range (coded PHY) and Wi-Fi NaN or Beacon
	// Remote ID are received at a few kilometres in line of sight (ASTM
	// F3411-22a and ASD-STAN prEN 4709-002 fix the transmit power, not a
	// range), so 20 km is several times the best reported reception.
	MaxRangeM float64
	// MaxGroundSpeedMS is the highest believable declared ground speed.
	// Default 150 m/s (540 km/h): the ODID Location carries up to
	// 254.25 m/s (F3411-22a, speed multiplier), and no multirotor or
	// small fixed-wing UAS, racing drones included, flies 150 m/s.
	MaxGroundSpeedMS float64
	// MaxVerticalSpeedMS is the highest believable declared vertical
	// speed, up or down. Default 50 m/s: the field carries -62 to
	// +62 m/s in 0.5 m/s steps (63 is unknown), and no small UAS climbs
	// or descends at 50 m/s.
	MaxVerticalSpeedMS float64
	// MaxImpliedSpeedMS is the highest speed two positions of one
	// aircraft may imply. Default 150 m/s, as MaxGroundSpeedMS.
	MaxImpliedSpeedMS float64
	// JumpSlackM is the distance between two positions of one aircraft
	// never judged a jump, whatever the time between: position error,
	// and two receivers placing one frame a little apart in time.
	// Default 200 m (a GNSS fix's ODID horizontal accuracy code is under
	// 30 m).
	JumpSlackM float64
	// TimeToleranceS is how much earlier than its newest sighting of an
	// aircraft a receiver may report it before the time is judged
	// reversed. Default 1 s, the broadcast tolerance of rid_time.json
	// (timeplace.BroadcastPolicy.ToleranceS).
	TimeToleranceS float64
	// ForgetAfterS is how long an aircraft is kept unheard; a later
	// sighting starts afresh and its jump is not judged. Default 60 s.
	ForgetAfterS float64
	// MaxAircraft bounds the aircraft kept (E-10). Default 50000, the
	// Tracker's bound.
	MaxAircraft int
	// MaxReceiversPerAircraft bounds the receivers whose newest time an
	// aircraft keeps for ReasonTimeReversed (E-10). Default 8.
	MaxReceiversPerAircraft int
	// SureRangeM is how close a working receiver is to an aircraft
	// before Unheard expects it to hear it. Default 200 m: every Remote
	// ID transport, Bluetooth 4 legacy advertising included, is heard
	// at that distance in the open.
	SureRangeM float64
	// MaxOverlapReceivers bounds the receivers and the hearers one
	// Unheard question may name (E-10). Default 10000.
	MaxOverlapReceivers int
}

// DefaultPlausibilityPolicy returns the documented defaults: 20000 m,
// 150 m/s, 50 m/s, 150 m/s, 200 m, 1 s, 60 s, 50000 aircraft, 8
// receivers per aircraft, 200 m and 10000 receivers.
func DefaultPlausibilityPolicy() PlausibilityPolicy {
	return PlausibilityPolicy{
		MaxRangeM: 20000, MaxGroundSpeedMS: 150, MaxVerticalSpeedMS: 50, MaxImpliedSpeedMS: 150,
		JumpSlackM: 200, TimeToleranceS: 1, ForgetAfterS: 60, MaxAircraft: 50000,
		MaxReceiversPerAircraft: 8, SureRangeM: 200, MaxOverlapReceivers: 10000,
	}
}

// policyFloat is one float field of PlausibilityPolicy, by its name.
type policyFloat struct {
	name string
	v    *float64
	def  float64
}

func (p *PlausibilityPolicy) floats(def PlausibilityPolicy) []policyFloat {
	return []policyFloat{
		{"max_range_m", &p.MaxRangeM, def.MaxRangeM},
		{"max_ground_speed_ms", &p.MaxGroundSpeedMS, def.MaxGroundSpeedMS},
		{"max_vertical_speed_ms", &p.MaxVerticalSpeedMS, def.MaxVerticalSpeedMS},
		{"max_implied_speed_ms", &p.MaxImpliedSpeedMS, def.MaxImpliedSpeedMS},
		{"jump_slack_m", &p.JumpSlackM, def.JumpSlackM},
		{"time_tolerance_s", &p.TimeToleranceS, def.TimeToleranceS},
		{"forget_after_s", &p.ForgetAfterS, def.ForgetAfterS},
		{"sure_range_m", &p.SureRangeM, def.SureRangeM},
	}
}

// policyInt is one int field of PlausibilityPolicy, by its name.
type policyInt struct {
	name string
	v    *int
	def  int
}

func (p *PlausibilityPolicy) ints(def PlausibilityPolicy) []policyInt {
	return []policyInt{
		{"max_aircraft", &p.MaxAircraft, def.MaxAircraft},
		{"max_receivers_per_aircraft", &p.MaxReceiversPerAircraft, def.MaxReceiversPerAircraft},
		{"max_overlap_receivers", &p.MaxOverlapReceivers, def.MaxOverlapReceivers},
	}
}

// Validate reports the fields NewPlausibility would replace by their
// default: a float that is negative or not finite, an int that is
// negative. Zero is the default and valid. A process validates its
// policy at start and refuses to start on an error.
func (p PlausibilityPolicy) Validate() error {
	def := DefaultPlausibilityPolicy()
	for _, f := range p.floats(def) {
		if !core.IsFinite(*f.v) || *f.v < 0 {
			return core.Fieldf(f.name, "%v is not a finite value of at least 0 (0 means the default %v)", *f.v, f.def)
		}
	}
	for _, f := range p.ints(def) {
		if *f.v < 0 {
			return core.Fieldf(f.name, "%d is negative (0 means the default %d)", *f.v, f.def)
		}
	}
	return nil
}

// withDefaults is p with every field that is not a positive finite
// value replaced by its default.
func (p PlausibilityPolicy) withDefaults() PlausibilityPolicy {
	def := DefaultPlausibilityPolicy()
	for _, f := range p.floats(def) {
		if !core.IsFinite(*f.v) || *f.v <= 0 {
			*f.v = f.def
		}
	}
	for _, f := range p.ints(def) {
		if *f.v <= 0 {
			*f.v = f.def
		}
	}
	return p
}

// MaxPlausibilityKeyLen bounds the length of an aircraft or receiver id
// a sighting may carry (E-10): the judge keeps them as map keys.
const MaxPlausibilityKeyLen = 256

// Sighting is one position of one aircraft as one receiver heard it.
type Sighting struct {
	// Aircraft is the track the position belongs to: Observation.DroneID,
	// so one serial heard by several receivers is one aircraft.
	Aircraft string
	// Receiver is the id of the receiver that heard it.
	Receiver string
	// ReceiverPosition is where that receiver is; nil when unknown, and
	// then the range is not judged (plausibility_range_unjudged).
	ReceiverPosition *core.LatLon
	// Position is the Location's position.
	Position core.LatLon
	// SpeedHorizontalMS and SpeedVerticalMS are the Location's declared
	// speeds (vertical positive up); nil when unknown, and then not
	// judged.
	SpeedHorizontalMS *float64
	SpeedVerticalMS   *float64
	// At is when the position was true, on one clock for all receivers:
	// the placed capture time (timeplace), never the arrival of a batch.
	At time.Time
}

// Verdict is what Judge says of one sighting. It only flags: the
// caller publishes, stores and judges the sighting as before.
type Verdict struct {
	// Reasons are why the sighting is implausible, sorted; empty when it
	// is plausible.
	Reasons []Reason
	// RangeJudged is false when the receiver's position was unknown.
	RangeJudged bool
	// JumpJudged is false for an aircraft's first sighting, or its first
	// after ForgetAfterS unheard or after it was evicted.
	JumpJudged bool
	// RangeM is the distance from the receiver, when RangeJudged.
	RangeM *float64
	// JumpM and JumpIntervalS are the distance from the aircraft's newest
	// position and the time between the two (absolute), when JumpJudged.
	JumpM         *float64
	JumpIntervalS *float64
}

// Plausible reports whether the verdict names no reason.
func (v Verdict) Plausible() bool { return len(v.Reasons) == 0 }

// ReceiverPosition is a receiver Unheard may expect to have heard an
// aircraft: one the caller knows is working (enabled, reporting).
type ReceiverPosition struct {
	ID       string
	Position core.LatLon
}

// heard is the newest time one receiver heard an aircraft.
type heard struct {
	receiver string
	at       time.Time
}

// aircraftState is what the judge keeps of one aircraft.
type aircraftState struct {
	key   string
	pos   core.LatLon
	at    time.Time
	heard []heard
}

// Plausibility judges whether broadcast Remote ID sightings are
// physically plausible (uspace-authority Q-A29). Broadcast Remote ID is
// unsigned: one transmitter can invent serials and positions. Plausibility
// names what no real aircraft or receiver would produce and counts it;
// it never drops, holds back or changes anything, and it commands
// nothing.
//
// A Plausibility is not safe for concurrent use: run one per goroutine,
// or serialise the calls, as for a Tracker. Its Counters are safe.
type Plausibility struct {
	p        PlausibilityPolicy
	cnt      *core.Counters
	lru      *list.List // of *aircraftState, judged most recently at the front
	aircraft map[string]*list.Element
}

// NewPlausibility returns a judge with policy p; a field of p that is
// not a positive finite value takes its default.
func NewPlausibility(p PlausibilityPolicy) *Plausibility {
	return &Plausibility{p: p.withDefaults(), cnt: &core.Counters{}, lru: list.New(), aircraft: map[string]*list.Element{}}
}

// Policy returns the policy in use, after defaulting.
func (j *Plausibility) Policy() PlausibilityPolicy { return j.p }

// Counters returns the judge's counters.
func (j *Plausibility) Counters() *core.Counters { return j.cnt }

// Aircraft returns the number of aircraft kept.
func (j *Plausibility) Aircraft() int { return len(j.aircraft) }

// distanceM is the geodesic distance, or the great circle where Vincenty
// does not converge (nearly antipodal points): either is far beyond any
// threshold there. Both positions are valid.
func distanceM(a, b core.LatLon) float64 {
	if d, err := geodesy.DistanceM(a, b); err == nil {
		return d
	}
	return geodesy.HaversineM(a, b)
}

func (s *Sighting) check() error {
	switch {
	case s.Aircraft == "" || len(s.Aircraft) > MaxPlausibilityKeyLen:
		return core.Fieldf("aircraft", "must be 1 to %d bytes", MaxPlausibilityKeyLen)
	case s.Receiver == "" || len(s.Receiver) > MaxPlausibilityKeyLen:
		return core.Fieldf("receiver", "must be 1 to %d bytes", MaxPlausibilityKeyLen)
	case !s.Position.Valid():
		return core.Fieldf("position", "not a finite position on the globe")
	case s.ReceiverPosition != nil && !s.ReceiverPosition.Valid():
		return core.Fieldf("receiver_position", "not a finite position on the globe")
	case s.At.IsZero():
		return core.Fieldf("at", "missing")
	case s.SpeedHorizontalMS != nil && (!core.IsFinite(*s.SpeedHorizontalMS) || *s.SpeedHorizontalMS < 0):
		return core.Fieldf("speed_horizontal_ms", "not a finite speed of at least 0")
	case s.SpeedVerticalMS != nil && !core.IsFinite(*s.SpeedVerticalMS):
		return core.Fieldf("speed_vertical_ms", "not a finite speed")
	}
	return nil
}

// Judge says whether s is plausible, and keeps s as the aircraft's
// newest position when it is not older than the one kept. A sighting
// that is not valid input (an empty or overlong id, a position off the
// globe, no time, a speed not finite) returns a *core.FieldError naming
// the field, is counted (plausibility_refused) and changes nothing.
func (j *Plausibility) Judge(s Sighting) (Verdict, error) {
	if err := s.check(); err != nil {
		j.cnt.Inc(CounterPlausibilityRefused)
		return Verdict{}, err
	}
	j.cnt.Inc(CounterPlausibilityJudged)
	var v Verdict
	var reasons []Reason
	if s.ReceiverPosition == nil {
		j.cnt.Inc(CounterPlausibilityRangeUnjudged)
	} else {
		d := distanceM(*s.ReceiverPosition, s.Position)
		v.RangeJudged, v.RangeM = true, &d
		if d > j.p.MaxRangeM {
			reasons = append(reasons, ReasonBeyondRange)
		}
	}
	if sp := s.SpeedHorizontalMS; sp != nil && *sp > j.p.MaxGroundSpeedMS {
		reasons = append(reasons, ReasonGroundSpeed)
	}
	if sp := s.SpeedVerticalMS; sp != nil && math.Abs(*sp) > j.p.MaxVerticalSpeedMS {
		reasons = append(reasons, ReasonVerticalSpeed)
	}
	st := j.take(s)
	if st == nil {
		j.keep(&aircraftState{key: s.Aircraft, pos: s.Position, at: s.At, heard: []heard{{s.Receiver, s.At}}})
	} else {
		reasons = append(reasons, j.judgeAgainst(st, &s, &v)...)
		j.keep(st)
	}
	slices.Sort(reasons)
	v.Reasons = reasons
	if len(reasons) > 0 {
		j.cnt.Inc(CounterPlausibilityFlagged)
		for _, r := range reasons {
			j.cnt.Inc("implausible_" + string(r))
		}
	}
	return v, nil
}

// take removes and returns the state of s's aircraft, or nil when there
// is none or it is ForgetAfterS older than s (counted forgotten).
func (j *Plausibility) take(s Sighting) *aircraftState {
	e, ok := j.aircraft[s.Aircraft]
	if !ok {
		return nil
	}
	st := j.lru.Remove(e).(*aircraftState)
	delete(j.aircraft, s.Aircraft)
	if s.At.Sub(st.at).Seconds() > j.p.ForgetAfterS {
		j.cnt.Inc(CounterPlausibilityAircraftForgotten)
		return nil
	}
	return st
}

// keep stores st as the most recently judged aircraft, evicting the one
// judged longest ago at MaxAircraft (E-10).
func (j *Plausibility) keep(st *aircraftState) {
	for len(j.aircraft) >= j.p.MaxAircraft {
		old := j.lru.Remove(j.lru.Back()).(*aircraftState)
		delete(j.aircraft, old.key)
		j.cnt.Inc(CounterPlausibilityAircraftEvicted)
	}
	j.aircraft[st.key] = j.lru.PushFront(st)
}

// judgeAgainst judges s against the aircraft's kept state and updates
// it: the jump against its newest position, the time against the same
// receiver's newest. It returns the reasons found.
func (j *Plausibility) judgeAgainst(st *aircraftState, s *Sighting, v *Verdict) []Reason {
	var reasons []Reason
	d := distanceM(st.pos, s.Position)
	dt := math.Abs(s.At.Sub(st.at).Seconds())
	v.JumpJudged, v.JumpM, v.JumpIntervalS = true, &d, &dt
	if moved := d - j.p.JumpSlackM; moved > 0 && moved > j.p.MaxImpliedSpeedMS*dt {
		reasons = append(reasons, ReasonPositionJump)
	}
	i := slices.IndexFunc(st.heard, func(h heard) bool { return h.receiver == s.Receiver })
	if i >= 0 && s.At.Sub(st.heard[i].at).Seconds() < -j.p.TimeToleranceS {
		reasons = append(reasons, ReasonTimeReversed)
	}
	if !s.At.Before(st.at) {
		st.pos, st.at = s.Position, s.At
	}
	switch {
	case i >= 0:
		if s.At.After(st.heard[i].at) {
			st.heard[i].at = s.At
		}
	default:
		if len(st.heard) >= j.p.MaxReceiversPerAircraft {
			oldest := 0
			for k, h := range st.heard {
				o := st.heard[oldest]
				if h.at.Before(o.at) || (h.at.Equal(o.at) && h.receiver < o.receiver) {
					oldest = k
				}
			}
			st.heard = slices.Delete(st.heard, oldest, oldest+1)
			j.cnt.Inc(CounterPlausibilityReceiversEvicted)
		}
		st.heard = append(st.heard, heard{s.Receiver, s.At})
	}
	return reasons
}

// Forget drops the aircraft whose newest sighting is more than
// ForgetAfterS before now, counts them (plausibility_aircraft_forgotten)
// and returns how many. Judge forgets a stale aircraft by itself when it
// is sighted again; Forget bounds the memory of those never sighted
// again.
func (j *Plausibility) Forget(now time.Time) int {
	n := 0
	for e := j.lru.Back(); e != nil; {
		prev := e.Prev()
		st := e.Value.(*aircraftState)
		if now.Sub(st.at).Seconds() > j.p.ForgetAfterS {
			j.lru.Remove(e)
			delete(j.aircraft, st.key)
			n++
		}
		e = prev
	}
	if n > 0 {
		j.cnt.Add(CounterPlausibilityAircraftForgotten, uint64(n))
	}
	return n
}

// Unheard is the per-receiver expected overlap: the ids of the
// receivers within SureRangeM of an aircraft at pos that are not among
// heardBy, the receivers that heard it, sorted and each once. A
// non-empty answer is counted (implausible_unheard_by_neighbour): a
// spoofed position placed beside a receiver that heard nothing, or a
// receiver that has stopped hearing.
//
// The caller decides what "heard" and "working" mean and must pass
// receivers it knows are working (enabled and reporting within the
// window) and heardBy over a window long enough for every transport's
// message period (several seconds), or a receiver that simply has not
// reported yet is named. An invalid question (pos or a receiver off the
// globe, an empty receiver id, more than MaxOverlapReceivers receivers
// or hearers) returns a *core.FieldError and a nil answer, counted
// (overlap_refused): never an empty answer that reads as "all heard".
func (j *Plausibility) Unheard(pos core.LatLon, heardBy []string, receivers []ReceiverPosition) ([]string, error) {
	if err := j.checkOverlap(pos, heardBy, receivers); err != nil {
		j.cnt.Inc(CounterOverlapRefused)
		return nil, err
	}
	j.cnt.Inc(CounterOverlapJudged)
	out := []string{}
	for _, r := range receivers {
		if slices.Contains(heardBy, r.ID) || slices.Contains(out, r.ID) {
			continue
		}
		if distanceM(r.Position, pos) <= j.p.SureRangeM {
			out = append(out, r.ID)
		}
	}
	slices.Sort(out)
	if len(out) > 0 {
		j.cnt.Inc(CounterUnheardByNeighbour)
	}
	return out, nil
}

func (j *Plausibility) checkOverlap(pos core.LatLon, heardBy []string, receivers []ReceiverPosition) error {
	if !pos.Valid() {
		return core.Fieldf("position", "not a finite position on the globe")
	}
	if len(receivers) > j.p.MaxOverlapReceivers {
		return core.Fieldf("receivers", "%d receivers, at most %d", len(receivers), j.p.MaxOverlapReceivers)
	}
	if len(heardBy) > j.p.MaxOverlapReceivers {
		return core.Fieldf("heard_by", "%d receivers, at most %d", len(heardBy), j.p.MaxOverlapReceivers)
	}
	for i, r := range receivers {
		if r.ID == "" || !r.Position.Valid() {
			return core.Fieldf("receivers["+strconv.Itoa(i)+"]", "needs an id and a finite position on the globe")
		}
	}
	return nil
}
