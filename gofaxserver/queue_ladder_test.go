// This file is part of gofaxserver - https://github.com/sagostin/gofaxserver
// Copyright (C) 2025-2026 Shaun Agostinho
//
// This program is free software; you can redistribute it and/or
// modify it under the terms of the GNU General Public License
// as published by the Free Software Foundation; version 2
// of the License.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.
//
// You should have received a copy of the GNU General Public License
// along with this program; if not, write to the Free Software
// Foundation, Inc., 51 Franklin Street, Fifth Floor, Boston, MA  02110-1301, USA.

package gofaxserver

import (
	"reflect"
	"testing"
)

func ep(id uint, kind, scope string, prio uint) *Endpoint {
	return &Endpoint{ID: id, EndpointType: kind, Type: scope, Priority: prio}
}

func TestSortLadderPrioritiesAscending(t *testing.T) {
	byPriority := map[uint][]*Endpoint{
		2: {ep(3, "email", "number", 2)},
		0: {ep(1, "gateway", "number", 0)},
		1: {ep(2, "gateway", "number", 1)},
	}
	got := sortLadderPriorities(byPriority)
	want := []uint{0, 1, 2}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// 999 is the router's synthetic upstream-fallback level and must always sort
// last, even against priorities numerically greater than it.
func TestSortLadderPrioritiesPuts999Last(t *testing.T) {
	byPriority := map[uint][]*Endpoint{
		999:  {ep(1, "gateway", "global", 999)},
		0:    {ep(2, "gateway", "number", 0)},
		1000: {ep(3, "email", "number", 1000)},
		5:    {ep(4, "webhook", "number", 5)},
	}
	got := sortLadderPriorities(byPriority)
	want := []uint{0, 5, 1000, 999}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v (999 must be last)", got, want)
	}
}

func TestSortLadderPrioritiesEmpty(t *testing.T) {
	if got := sortLadderPriorities(map[uint][]*Endpoint{}); len(got) != 0 {
		t.Errorf("got %v, want empty", got)
	}
}

// TestSortLadderPrioritiesSingle999 guards the degenerate case where the only
// level IS the upstream fallback — the comparator must not drop it.
func TestSortLadderPrioritiesSingle999(t *testing.T) {
	got := sortLadderPriorities(map[uint][]*Endpoint{999: {ep(1, "gateway", "global", 999)}})
	if !reflect.DeepEqual(got, []uint{999}) {
		t.Errorf("got %v, want [999]", got)
	}
}

func TestIsGlobalUpstreamGatewayGroup(t *testing.T) {
	tests := []struct {
		name  string
		group []*Endpoint
		want  bool
	}{
		{
			name:  "empty is not a batch",
			group: nil,
			want:  false,
		},
		{
			name: "all global gateways collapse into one FreeSWITCH fan-out",
			group: []*Endpoint{
				{Type: "global", TypeID: 0, EndpointType: "gateway", Endpoint: "carrier_a"},
				{Type: "global", TypeID: 0, EndpointType: "gateway", Endpoint: "carrier_b"},
			},
			want: true,
		},
		{
			name: "a tenant-scoped gateway must not collapse",
			group: []*Endpoint{
				{Type: "global", TypeID: 0, EndpointType: "gateway", Endpoint: "carrier_a"},
				{Type: "tenant", TypeID: 4, EndpointType: "gateway", Endpoint: "pbx_x"},
			},
			want: false,
		},
		{
			name: "a global non-gateway (email) must not collapse",
			group: []*Endpoint{
				{Type: "global", TypeID: 0, EndpointType: "gateway", Endpoint: "carrier_a"},
				{Type: "global", TypeID: 0, EndpointType: "email", Endpoint: "ops@example.com"},
			},
			want: false,
		},
		{
			name: "a global gateway with a type_id must not collapse",
			group: []*Endpoint{
				{Type: "global", TypeID: 7, EndpointType: "gateway", Endpoint: "carrier_a"},
			},
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isGlobalUpstreamGatewayGroup(tc.group); got != tc.want {
				t.Errorf("isGlobalUpstreamGatewayGroup = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestLadderGroupingIsCrossType documents the behaviour the ladder exists for:
// a lower priority number wins regardless of endpoint kind, which is what lets
// an email endpoint act as a failover step after gateways.
func TestLadderGroupingIsCrossType(t *testing.T) {
	// gateway@0, gateway@1, email@2 — the email must be the LAST level, so it
	// only fires once both gateways failed.
	eps := []*Endpoint{
		ep(1, "gateway", "number", 0),
		ep(2, "gateway", "number", 1),
		ep(3, "email", "number", 2),
	}

	byPriority := map[uint][]*Endpoint{}
	for _, e := range eps {
		byPriority[e.Priority] = append(byPriority[e.Priority], e)
	}

	order := sortLadderPriorities(byPriority)
	if !reflect.DeepEqual(order, []uint{0, 1, 2}) {
		t.Fatalf("escalation order = %v, want [0 1 2]", order)
	}

	last := byPriority[order[len(order)-1]]
	if len(last) != 1 || last[0].EndpointType != "email" {
		t.Errorf("final escalation level = %+v, want the single email endpoint", last)
	}
}

// TestLadderSamePriorityShareALevel covers "fire both at priority 0": two
// endpoints at the same priority must land in ONE level so both are attempted
// before any escalation.
func TestLadderSamePriorityShareALevel(t *testing.T) {
	eps := []*Endpoint{
		ep(1, "email", "number", 0),
		ep(2, "email", "number", 0),
		ep(3, "gateway", "number", 1),
	}

	byPriority := map[uint][]*Endpoint{}
	for _, e := range eps {
		byPriority[e.Priority] = append(byPriority[e.Priority], e)
	}

	if len(byPriority) != 2 {
		t.Fatalf("expected 2 levels, got %d", len(byPriority))
	}
	if len(byPriority[0]) != 2 {
		t.Errorf("priority 0 level has %d endpoints, want 2 (both must fire)", len(byPriority[0]))
	}
	if got := byPriority[0][0].EndpointType; got != "email" {
		t.Errorf("priority 0 level kind = %q, want email", got)
	}
}
