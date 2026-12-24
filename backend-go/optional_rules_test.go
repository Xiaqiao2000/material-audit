package main

import (
	"slices"
	"testing"
)

func TestSelectedRulePoints(t *testing.T) {
	points := []Entity{
		{ID: "required", Body: pack(M{"rule_type": "mandatory"})},
		{ID: "a", Body: pack(M{"rule_type": "custom"})},
		{ID: "b", Body: pack(M{"rule_type": "custom"})},
		{ID: "c", Body: pack(M{"rule_type": "custom"})},
	}
	for _, tc := range []struct {
		name      string
		global    bool
		ids, want []string
	}{
		{"global baseline already loaded", true, nil, nil},
		{"only requested global options", true, []string{"c", "a", "c"}, []string{"a", "c"}},
		{"component cleared", false, nil, []string{"required"}},
		{"component mandatory cannot be omitted", false, []string{"c"}, []string{"required", "c"}},
		{"legacy component payload", false, []string{"b", "required"}, []string{"required", "b"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, point := range selectedRulePoints(points, tc.ids, tc.global, false) {
				got = append(got, str(point, "id"))
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("selected %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSelectedRulePointsRejectInvalid(t *testing.T) {
	points := []Entity{
		{ID: "required", Body: pack(M{"rule_type": "mandatory"})},
		{ID: "a", Body: pack(M{"rule_type": "custom"})},
	}
	for _, tc := range []struct {
		name   string
		global bool
		bad    string
		status int
	}{
		{"global mandatory", true, "required", 422},
		{"global stale", true, "stale", 409},
		{"component stale", false, "stale", 409},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				p, ok := recover().(problem)
				if !ok || p.status != tc.status {
					t.Fatalf("expected HTTP %d", tc.status)
				}
				if tc.status == 409 && !slices.Equal(stringsOf(p.details["invalid_point_ids"]), []string{tc.bad}) {
					t.Fatal("conflict must identify the invalid option")
				}
			}()
			selectedRulePoints(points, []string{"a", tc.bad}, tc.global, false)
		})
	}
}

func TestExplicitComponentOnlyUsesSelectedIDs(t *testing.T) {
	points := []Entity{
		{ID: "one", Body: pack(M{"rule_type": "mandatory"})},
		{ID: "two", Body: pack(M{"rule_type": "mandatory"})},
		{ID: "three", Body: pack(M{"rule_type": "custom"})},
	}
	for _, tc := range []struct{ ids, want []string }{
		{nil, nil}, {[]string{"two"}, []string{"two"}},
		{[]string{"three", "one", "three"}, []string{"one", "three"}},
	} {
		var got []string
		for _, p := range selectedRulePoints(points, tc.ids, false, true) {
			got = append(got, str(p, "id"))
		}
		if !slices.Equal(got, tc.want) {
			t.Fatalf("selected %v want %v", got, tc.want)
		}
	}
}
