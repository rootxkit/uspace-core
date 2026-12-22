package f3411

import (
	"strings"
	"testing"
)

func flightJSON(id, track string) string {
	return `{"id":"` + id + `","aircraft_type":"Helicopter","current_state":{"timestamp":{"value":"2026-11-12T10:00:00Z","format":"RFC3339"},` +
		`"timestamp_accuracy":0,"speed_accuracy":"SAUnknown","speed":10,"track":` + track + `,"vertical_speed":0,"position":{"lat":41.7,"lng":44.8,"alt":600}}}`
}

// One flight with a value out of range hides no other: it alone is left
// out and named, where UnmarshalGetFlightsResponse refuses the response.
func TestReadGetFlightsResponse(t *testing.T) {
	const ts = `"timestamp":{"value":"2026-11-12T10:00:00Z","format":"RFC3339"}`
	body := []byte(`{` + ts + `,"flights":[` + flightJSON("a", "90") + `,` + flightJSON("b", "360") + `,` + flightJSON("", "10") + `,` + flightJSON("c", "361") + `]}`)
	if _, err := UnmarshalGetFlightsResponse(body); err == nil {
		t.Fatal("the strict reader took a track of 360")
	}
	r, refused, err := ReadGetFlightsResponse(body)
	if err != nil || len(*r.Flights) != 2 || (*r.Flights)[0].Id != "a" || (*r.Flights)[1].Id != "c" {
		t.Fatalf("%+v %v", r, err)
	}
	if len(refused) != 2 || refused[0].ID != "b" || !strings.Contains(refused[0].Err.Error(), "flights[1].current_state.track") || refused[1].ID != "" {
		t.Fatalf("refused %+v", refused)
	}
	good := []byte(`{` + ts + `,"flights":[` + flightJSON("a", "90") + `]}`)
	if r, refused, err := ReadGetFlightsResponse(good); err != nil || len(refused) != 0 || len(*r.Flights) != 1 {
		t.Fatalf("%v %v %v", r, refused, err)
	}
	if r, _, err := ReadGetFlightsResponse([]byte(`{` + ts + `}`)); err != nil || r.Flights != nil {
		t.Fatalf("no flights member: %v %v", r, err)
	}
	for name, bad := range map[string]string{"not JSON": `{`, "no timestamp": `{"flights":[]}`, "wrong type": `{` + ts + `,"flights":{}}`} {
		if r, _, err := ReadGetFlightsResponse([]byte(bad)); err == nil || r != nil {
			t.Errorf("%s: read", name)
		}
	}
}
