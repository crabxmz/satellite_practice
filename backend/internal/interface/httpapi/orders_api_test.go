package httpapi

import "testing"

type orderJSON struct {
	ID, Name, Customer, Mode, CreatedBy string
	Lat, Lon                            float64
	Priority                            int
	Plans                               []struct {
		PlanID, Status string
		Acquisitions   int
	}
}

func TestCreateOrderAndPlanBindings(t *testing.T) {
	srv := newAuthServer(t)
	order := map[string]any{"name": "Osaka bay reclamation", "customer": "Port authority", "lat": 34.62, "lon": 135.25, "priority": 2, "mode": "spotlight"}

	// Creating an order changes the order book: signed-in operators only.
	do(t, srv, "POST", "/api/v1/targets", "", order, nil, 401, nil)
	tok := login(t, srv, "alice", "a-pass")
	var o orderJSON
	do(t, srv, "POST", "/api/v1/targets", tok, order, nil, 201, &o)
	if o.ID != "ORD-109" || o.CreatedBy != "alice" || o.Lat != 34.62 || len(o.Plans) != 0 {
		t.Fatalf("created %+v", o)
	}
	do(t, srv, "POST", "/api/v1/targets", tok, order, nil, 409, nil) // same name
	// An unplanned order says so explicitly: "plans": [], not a missing field.
	var raw []map[string]any
	do(t, srv, "GET", "/api/v1/targets", "", nil, nil, 200, &raw)
	for _, r := range raw {
		if ps, ok := r["plans"].([]any); !ok || len(ps) != 0 {
			t.Fatalf("order %v: plans = %#v, want []", r["id"], r["plans"])
		}
	}
	for _, bad := range []map[string]any{
		{"name": "", "customer": "c", "lat": 0, "lon": 0, "priority": 1, "mode": "stripmap"},
		{"name": "x", "customer": "c", "lat": 91, "lon": 0, "priority": 1, "mode": "stripmap"},
		{"name": "x", "customer": "c", "lat": 0, "lon": 0, "priority": 4, "mode": "stripmap"},
		{"name": "x", "customer": "c", "lat": 0, "lon": 0, "priority": 1, "mode": "scansar"},
	} {
		do(t, srv, "POST", "/api/v1/targets", tok, bad, nil, 400, nil)
	}

	// The new order is plannable: put it in a plan and the order book shows the binding.
	var plan struct {
		ID      string
		Version int
	}
	do(t, srv, "POST", "/api/v1/plans", tok, map[string]any{"name": "Osaka", "start": now.Add(30 * 60e9), "durationHours": 24}, nil, 201, &plan)
	var opps []struct {
		SatelliteID                  int
		SuggestedStart, SuggestedEnd string
	}
	do(t, srv, "GET", "/api/v1/opportunities?target="+o.ID+"&start="+now.Add(3600e9).Format("2006-01-02T15:04:05Z")+"&duration=20h", "", nil, nil, 200, &opps)
	if len(opps) == 0 {
		t.Fatal("no opportunities for the new order")
	}
	add := map[string]any{"version": plan.Version, "activities": []map[string]any{{"type": "imaging", "satelliteId": opps[0].SatelliteID, "targetId": o.ID, "start": opps[0].SuggestedStart, "end": opps[0].SuggestedEnd}}}
	do(t, srv, "POST", "/api/v1/plans/"+plan.ID+"/activities", tok, add, nil, 200, nil)

	var book []orderJSON
	do(t, srv, "GET", "/api/v1/targets", "", nil, nil, 200, &book)
	found := false
	for _, b := range book {
		if b.ID == o.ID {
			found = true
			if len(b.Plans) != 1 || b.Plans[0].PlanID != plan.ID || b.Plans[0].Status != "draft" || b.Plans[0].Acquisitions != 1 {
				t.Errorf("bindings %+v, want one draft plan %s with 1 acquisition", b.Plans, plan.ID)
			}
		} else if len(b.Plans) != 0 {
			t.Errorf("order %s bound to %+v, want none", b.ID, b.Plans)
		}
	}
	if !found {
		t.Fatal("new order missing from the order book")
	}
}
