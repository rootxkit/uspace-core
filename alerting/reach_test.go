package alerting

import (
	"testing"

	"github.com/rootxkit/uspace-core/core"
	"github.com/rootxkit/uspace-core/geodesy"
)

// meetHeadOn flies two aircraft at each other at aMS and bMS, a sample a
// second each, and returns the seconds to the loss of separation at the
// first alert, and at how far apart.
func meetHeadOn(t *testing.T, cfg Config, aMS, bMS float64) (losS, distM float64) {
	t.Helper()
	m := NewMonitor(cfg)
	yes, alt := true, 1000.0
	base := core.LatLon{LatDeg: 41.7, LonDeg: 44.8}
	const apartM, t0 = 12000.0, 1e9
	for s := 0.0; (aMS+bMS)*s < apartM; s++ {
		for i, p := range []core.LatLon{geodesy.Destination(base, 0, aMS*s), geodesy.Destination(base, 0, apartM-bMS*s)} {
			id, v := "a", aMS
			if i == 1 {
				id, v = "b", -bMS
			}
			ev := m.Observe(Track{ID: id, Pos: p, AltAMSLM: &alt, AltSource: core.AltGeodetic, VNMS: v, Flying: &yes,
				CapturedAtS: t0 + s, RxAtS: t0 + s, Source: id}, t0+s)
			if len(ev.Raised) > 0 {
				d := ev.Raised[0].Detail
				return d["los_start_s"].(float64), d["d_horizontal_now_m"].(float64)
			}
		}
	}
	t.Fatal("no conflict raised")
	return 0, 0
}

// With ConflictReachM the 60 s window is reached at every speed the reach
// covers; without it, the default, the pair is found at the neighbour
// radius as before (the pair of the test, E-01).
func TestConflictReachGivesTheWholeWindow(t *testing.T) {
	for _, c := range []struct{ aMS, bMS, withoutMaxS float64 }{{15, 15, 25}, {15, 70, 9}, {5, 5, 60}} {
		cfg := DefaultConfig()
		if s, d := meetHeadOn(t, cfg, c.aMS, c.bMS); s > c.withoutMaxS || d > cfg.Policy.NeighbourRadiusM && c.aMS > 5 {
			t.Errorf("%v and %v m/s without a reach: %.1f s before, %.0f m apart", c.aMS, c.bMS, s, d)
		}
		cfg.ConflictReachM = 8000
		if s, _ := meetHeadOn(t, cfg, c.aMS, c.bMS); s < 57 || s > 60 {
			t.Errorf("%v and %v m/s with a reach of 8000 m: %.1f s before, want the window's 60", c.aMS, c.bMS, s)
		}
	}
	// The reach bounds the search.
	cfg := DefaultConfig()
	cfg.ConflictReachM = 2000
	if _, d := meetHeadOn(t, cfg, 15, 70); d > 2000 {
		t.Errorf("paired %.0f m apart, reach 2000", d)
	}
}

func TestSearchRadius(t *testing.T) {
	pol := DefaultConfig().Policy
	a, b := stateOf(&Track{VNMS: 15}), stateOf(&Track{VEMS: 5, CapturedAtS: 2})
	for reach, want := range map[float64]float64{0: 800, 800: 800, 1000: 1000, 5000: 60 + 20*62} {
		if got := searchRadiusM(a, b, pol, reach); got != want {
			t.Errorf("reach %v: %v, want %v", reach, got, want)
		}
	}
	if got := searchRadiusM(stateOf(&Track{}), stateOf(&Track{}), pol, 5000); got != 800 {
		t.Errorf("two hovering: %v, never below the neighbour radius", got)
	}
}
