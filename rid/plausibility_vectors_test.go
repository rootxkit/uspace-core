package rid

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/rootxkit/uspace-core/core"
	"github.com/rootxkit/uspace-core/vectors"
)

// The plausibility and overlap cases of rid_identity.json (Q-A29): one
// fresh Plausibility per case, every counter compared.

type plausibilityPolicyIn struct {
	MaxRangeM               *float64 `json:"max_range_m"`
	MaxGroundSpeedMS        *float64 `json:"max_ground_speed_ms"`
	MaxVerticalSpeedMS      *float64 `json:"max_vertical_speed_ms"`
	MaxImpliedSpeedMS       *float64 `json:"max_implied_speed_ms"`
	JumpSlackM              *float64 `json:"jump_slack_m"`
	TimeToleranceS          *float64 `json:"time_tolerance_s"`
	ForgetAfterS            *float64 `json:"forget_after_s"`
	MaxAircraft             *int     `json:"max_aircraft"`
	MaxReceiversPerAircraft *int     `json:"max_receivers_per_aircraft"`
	SureRangeM              *float64 `json:"sure_range_m"`
	MaxOverlapReceivers     *int     `json:"max_overlap_receivers"`
}

func (in plausibilityPolicyIn) policy() PlausibilityPolicy {
	p := DefaultPlausibilityPolicy()
	setF := func(dst *float64, v *float64) {
		if v != nil {
			*dst = *v
		}
	}
	setI := func(dst *int, v *int) {
		if v != nil {
			*dst = *v
		}
	}
	setF(&p.MaxRangeM, in.MaxRangeM)
	setF(&p.MaxGroundSpeedMS, in.MaxGroundSpeedMS)
	setF(&p.MaxVerticalSpeedMS, in.MaxVerticalSpeedMS)
	setF(&p.MaxImpliedSpeedMS, in.MaxImpliedSpeedMS)
	setF(&p.JumpSlackM, in.JumpSlackM)
	setF(&p.TimeToleranceS, in.TimeToleranceS)
	setF(&p.ForgetAfterS, in.ForgetAfterS)
	setI(&p.MaxAircraft, in.MaxAircraft)
	setI(&p.MaxReceiversPerAircraft, in.MaxReceiversPerAircraft)
	setF(&p.SureRangeM, in.SureRangeM)
	setI(&p.MaxOverlapReceivers, in.MaxOverlapReceivers)
	return p
}

type plausibilityStep struct {
	AtS               float64  `json:"at_s"`
	Aircraft          string   `json:"aircraft"`
	Receiver          string   `json:"receiver"`
	LatDeg            float64  `json:"lat_deg"`
	LonDeg            float64  `json:"lon_deg"`
	SpeedHorizontalMS *float64 `json:"speed_horizontal_ms"`
	SpeedVerticalMS   *float64 `json:"speed_vertical_ms"`
}

type plausibilityInput struct {
	Kind      string                `json:"kind"`
	Policy    plausibilityPolicyIn  `json:"policy"`
	Receivers map[string][2]float64 `json:"receivers"`
	Steps     []plausibilityStep    `json:"steps"`
}

type plausibilityVerdict struct {
	Reasons     []Reason `json:"reasons"`
	RangeJudged bool     `json:"range_judged"`
	JumpJudged  bool     `json:"jump_judged"`
}

type plausibilityExpected struct {
	PerStep  []*plausibilityVerdict `json:"per_step"`
	Counters map[string]uint64      `json:"counters"`
}

type overlapReceiver struct {
	ID     string  `json:"id"`
	LatDeg float64 `json:"lat_deg"`
	LonDeg float64 `json:"lon_deg"`
}

type overlapInput struct {
	Kind      string               `json:"kind"`
	Policy    plausibilityPolicyIn `json:"policy"`
	Position  core.LatLon          `json:"position"`
	HeardBy   []string             `json:"heard_by"`
	Receivers []overlapReceiver    `json:"receivers"`
}

type overlapExpected struct {
	UnheardBy *[]string         `json:"unheard_by"`
	Counters  map[string]uint64 `json:"counters"`
}

// kindOf is the case's input.kind, "" for a tracker sequence.
func kindOf(t *testing.T, c vectors.Case) string {
	t.Helper()
	var k struct {
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(c.Input, &k); err != nil {
		t.Fatalf("input: %v", err)
	}
	return k.Kind
}

// compareCounters requires the vector to name exactly the judge's
// counters, and each to match.
func compareCounters(t *testing.T, got *core.Counters, want map[string]uint64) {
	t.Helper()
	if len(want) != len(PlausibilityCounters) {
		t.Errorf("counters: the vector names %d, the judge has %d", len(want), len(PlausibilityCounters))
	}
	for _, name := range PlausibilityCounters {
		w, ok := want[name]
		if !ok {
			t.Errorf("counters: %s missing from the vector", name)
		}
		if g := got.Get(name); g != w {
			t.Errorf("counters.%s: got %d, want %d", name, g, w)
		}
	}
}

func runPlausibilityCase(t *testing.T, c vectors.Case) {
	t.Helper()
	var in plausibilityInput
	var exp plausibilityExpected
	c.Decode(t, &in, &exp)
	if len(exp.PerStep) != len(in.Steps) {
		t.Fatalf("%d steps, %d expected verdicts", len(in.Steps), len(exp.PerStep))
	}
	j := NewPlausibility(in.Policy.policy())
	for i, st := range in.Steps {
		s := Sighting{
			Aircraft: st.Aircraft, Receiver: st.Receiver,
			Position:          core.LatLon{LatDeg: st.LatDeg, LonDeg: st.LonDeg},
			SpeedHorizontalMS: st.SpeedHorizontalMS, SpeedVerticalMS: st.SpeedVerticalMS,
			At: rxAt(st.AtS),
		}
		if rx, ok := in.Receivers[st.Receiver]; ok {
			s.ReceiverPosition = &core.LatLon{LatDeg: rx[0], LonDeg: rx[1]}
		}
		got, err := j.Judge(s)
		field := fmt.Sprintf("per_step[%d]", i)
		want := exp.PerStep[i]
		if want == nil {
			if err == nil {
				t.Errorf("%s: judged %+v, want refused", field, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: refused (%v), want %+v", field, err, *want)
			continue
		}
		reasons := got.Reasons
		if reasons == nil {
			reasons = []Reason{}
		}
		if !slices.Equal(reasons, want.Reasons) || got.RangeJudged != want.RangeJudged || got.JumpJudged != want.JumpJudged {
			t.Errorf("%s: got reasons %v range_judged %v jump_judged %v, want %v %v %v", field,
				reasons, got.RangeJudged, got.JumpJudged, want.Reasons, want.RangeJudged, want.JumpJudged)
		}
		if got.Plausible() != (len(want.Reasons) == 0) {
			t.Errorf("%s: Plausible() %v with reasons %v", field, got.Plausible(), got.Reasons)
		}
	}
	compareCounters(t, j.Counters(), exp.Counters)
}

func runOverlapCase(t *testing.T, c vectors.Case) {
	t.Helper()
	var in overlapInput
	var exp overlapExpected
	c.Decode(t, &in, &exp)
	j := NewPlausibility(in.Policy.policy())
	rs := make([]ReceiverPosition, 0, len(in.Receivers))
	for _, r := range in.Receivers {
		rs = append(rs, ReceiverPosition{ID: r.ID, Position: core.LatLon{LatDeg: r.LatDeg, LonDeg: r.LonDeg}})
	}
	got, err := j.Unheard(in.Position, in.HeardBy, rs)
	switch {
	case exp.UnheardBy == nil:
		if err == nil || got != nil {
			t.Errorf("unheard_by: got %v (err %v), want refused", got, err)
		}
	case err != nil:
		t.Errorf("unheard_by: refused (%v), want %v", err, *exp.UnheardBy)
	case !slices.Equal(got, *exp.UnheardBy) || got == nil:
		t.Errorf("unheard_by: got %#v, want %v", got, *exp.UnheardBy)
	}
	compareCounters(t, j.Counters(), exp.Counters)
}
