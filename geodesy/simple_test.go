package geodesy

import (
	"math"
	"testing"

	"github.com/rootxkit/uspace-core/core"
)

func ringOf(lonLat ...float64) Ring {
	var r Ring
	for i := 0; i < len(lonLat); i += 2 {
		r = append(r, core.LatLon{LatDeg: lonLat[i+1], LonDeg: lonLat[i]})
	}
	return append(r, r[0])
}

// Each ring refused is one whose area even-odd containment misreads, or
// has none; its twin beside it is accepted.
func TestSimpleRing(t *testing.T) {
	star := make([]float64, 0, 10)
	for i := range 5 {
		a := float64(i) * 4 * math.Pi / 5
		star = append(star, 44.8+0.01*math.Sin(a), 41.7+0.01*math.Cos(a))
	}
	square := []float64{44.8, 41.7, 44.9, 41.7, 44.9, 41.8, 44.8, 41.8}
	for name, c := range map[string]struct {
		ring Ring
		ok   bool
	}{
		"triangle":              {ringOf(44.8, 41.7, 44.9, 41.7, 44.9, 41.8), true},
		"square":                {ringOf(square...), true},
		"square, a vertex mid":  {ringOf(44.8, 41.7, 44.85, 41.7, 44.9, 41.7, 44.9, 41.8, 44.8, 41.8), true},
		"square, one repeated":  {ringOf(44.8, 41.7, 44.8, 41.7, 44.9, 41.7, 44.9, 41.8, 44.8, 41.8), true},
		"concave":               {ringOf(44.8, 41.7, 44.9, 41.7, 44.85, 41.75, 44.9, 41.8, 44.8, 41.8), true},
		"across the 180th":      {ringOf(179.9, 10, -179.9, 10, -179.9, 10.1, 179.9, 10.1), true},
		"bow tie":               {ringOf(44.8, 41.7, 44.9, 41.8, 44.9, 41.7, 44.8, 41.8), false},
		"bow tie at the 180th":  {ringOf(179.9, 10, -179.9, 10.1, -179.9, 10, 179.9, 10.1), false},
		"pentagram":             {ringOf(star...), false},
		"traced twice":          {ringOf(append(append([]float64{}, square...), square...)...), false},
		"touching itself":       {ringOf(44.8, 41.7, 44.9, 41.7, 44.9, 41.8, 44.85, 41.7, 44.8, 41.8), false},
		"a spike":               {ringOf(44.8, 41.7, 44.9, 41.7, 44.9, 41.8, 44.9, 41.75, 44.8, 41.8), false},
		"a spike at the start":  {ringOf(44.8, 41.7, 44.9, 41.7, 44.9, 41.8, 44.95, 41.7), false},
		"a line there and back": {ringOf(44.8, 41.7, 44.9, 41.7, 45.0, 41.7), false},
		"a point":               {ringOf(44.8, 41.7, 44.8, 41.7, 44.8, 41.7), false},
	} {
		if err := SimpleRing(c.ring); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
	if SimpleRing(nil) == nil {
		t.Error("an empty ring is simple")
	}
	if in := (Polygon{Rings: []Ring{ringOf(star...)}}).Contains(core.LatLon{LatDeg: 41.7, LonDeg: 44.8}); in {
		t.Error("the centre of a pentagram reads inside: the reason for SimpleRing is gone")
	}
}
