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
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kataras/iris/v12"
)

// Routing diagnostics.
//
// Routing decisions are made from three independent sources of truth that can
// drift apart:
//
//	1. the database (endpoints, gateway_configs, tenant_numbers)
//	2. gofaxserver's in-memory maps (rebuilt only by loadEndpoints)
//	3. FreeSWITCH's sofia gateway registry (rebuilt by reloadxml + rescan)
//
// When a change appears not to take effect, the question is always "which of
// the three is stale?". This file answers it in one read-only call instead of
// requiring a restart-and-observe cycle.

// endpointDiag is one endpoint as seen by one layer.
type endpointDiag struct {
	ID           uint   `json:"id"`
	Type         string `json:"type"`
	TypeID       uint   `json:"type_id"`
	EndpointType string `json:"endpoint_type"`
	Endpoint     string `json:"endpoint"`
	Priority     uint   `json:"priority"`
	Bridge       bool   `json:"bridge"`
	// ResolvedNumber is the phone-number key a number-scoped endpoint resolved
	// to in memory. Empty when it failed to resolve (the endpoint is then
	// unreachable for routing).
	ResolvedNumber string `json:"resolved_number,omitempty"`
}

// gatewayDiag is one provisioned gateway as seen by one layer.
type gatewayDiag struct {
	Name       string `json:"name"`
	EndpointID uint   `json:"endpoint_id"`
	// FileExists reports whether the XML is present in gateway_config_dir.
	FileExists bool `json:"file_exists"`
	// State is FreeSWITCH's own view ("REGED", "NOREG", "not-loaded", ...).
	State string `json:"state"`
	// DBEndpointValue is the linked endpoint's stored "name:ip" value, which is
	// what feeds the inbound ACL.
	DBEndpointValue string `json:"db_endpoint_value,omitempty"`
	// InMemoryEndpointValue is the same row as currently held in memory.
	InMemoryEndpointValue string `json:"in_memory_endpoint_value,omitempty"`
}

// routingExplanation is the full diagnostic payload.
type routingExplanation struct {
	// Filter echoes the query parameters used.
	Number  string `json:"number,omitempty"`
	Gateway string `json:"gateway,omitempty"`

	// Database layer.
	DBEndpoints []endpointDiag `json:"db_endpoints"`
	DBGateways  []gatewayDiag  `json:"db_gateways"`

	// In-memory layer.
	MemoryEndpoints       []endpointDiag      `json:"memory_endpoints"`
	MemoryNumberEndpoints []string            `json:"memory_number_endpoint_keys"`
	MemoryUpstreams       []string            `json:"memory_upstreams"`
	MemoryACL             []string            `json:"memory_gateway_acl"`
	MemoryACLResolved     map[string][]string `json:"memory_gateway_acl_resolved"`
	MemoryEndpointCount   int                 `json:"memory_endpoint_count"`

	// FreeSWITCH layer.
	FSProfile     string   `json:"fs_profile"`
	FSGatewayDir  string   `json:"fs_gateway_dir"`
	FSFilesOnDisk []string `json:"fs_files_on_disk"`

	// Effective routing for ?number= (what getEndpointsForNumber would return).
	EffectiveEndpoints []endpointDiag `json:"effective_endpoints,omitempty"`

	// Mismatches is the actionable part: every detected divergence between the
	// layers. Empty means database, memory and FreeSWITCH agree.
	Mismatches []string `json:"mismatches"`
}

// handleExplainRouting reports database, in-memory and FreeSWITCH routing state
// side by side, plus a computed list of mismatches.
//
// Query parameters (both optional):
//
//	?number=15551234567   include the effective endpoint list for one number
//	?gateway=pbx_acme     restrict the gateway section to one gateway name
//
// Read-only. Safe to call at any time, including while calls are in flight.
func (s *Server) handleExplainRouting(ctx iris.Context) {
	number := strings.TrimSpace(ctx.URLParam("number"))
	gateway := strings.TrimSpace(ctx.URLParam("gateway"))

	out := routingExplanation{
		Number:            number,
		Gateway:           gateway,
		FSProfile:         gatewayProfile(),
		Mismatches:        []string{},
		MemoryACLResolved: map[string][]string{},
	}
	if dir, err := gatewayDir(); err == nil {
		out.FSGatewayDir = dir
		out.FSFilesOnDisk = listGatewayFiles(dir)
	} else {
		out.Mismatches = append(out.Mismatches,
			fmt.Sprintf("gateway provisioning disabled: %v (FreeSWITCH gateway state cannot be verified)", err))
	}

	// ---- Database layer -------------------------------------------------
	var dbEndpoints []Endpoint
	if err := s.DB.Find(&dbEndpoints).Error; err != nil {
		ctx.StatusCode(http.StatusInternalServerError)
		ctx.JSON(iris.Map{"error": "failed to read endpoints: " + err.Error()})
		return
	}
	for _, ep := range dbEndpoints {
		out.DBEndpoints = append(out.DBEndpoints, toEndpointDiag(ep))
	}
	sort.Slice(out.DBEndpoints, func(i, j int) bool { return out.DBEndpoints[i].ID < out.DBEndpoints[j].ID })

	var dbGateways []GatewayConfig
	if err := s.DB.Find(&dbGateways).Error; err != nil {
		ctx.StatusCode(http.StatusInternalServerError)
		ctx.JSON(iris.Map{"error": "failed to read gateway configs: " + err.Error()})
		return
	}

	// ---- In-memory layer (single consistent snapshot) -------------------
	s.mu.RLock()
	memByID := make(map[uint]Endpoint, len(s.Endpoints))
	for id, ep := range s.Endpoints {
		if ep != nil {
			memByID[id] = *ep
		}
	}
	upstreams := append([]string(nil), s.UpstreamFsGateways...)
	acl := append([]string(nil), s.GatewayEndpointsACL...)
	resolved := make(map[string][]string, len(s.GatewayACLResolved))
	for k, v := range s.GatewayACLResolved {
		resolved[k] = append([]string(nil), v...)
	}
	numberKeys := make([]string, 0, len(s.NumberEndpoints))
	for k := range s.NumberEndpoints {
		numberKeys = append(numberKeys, k)
	}
	// Resolve number-scoped endpoints to the key memory actually uses.
	numberByID := make(map[uint]string, len(s.TenantNumbers))
	for _, tn := range s.TenantNumbers {
		numberByID[tn.ID] = tn.Number
	}
	s.mu.RUnlock()

	sort.Strings(numberKeys)
	out.MemoryNumberEndpoints = numberKeys
	out.MemoryUpstreams = upstreams
	out.MemoryACL = acl
	out.MemoryACLResolved = resolved
	out.MemoryEndpointCount = len(memByID)

	for _, ep := range memByID {
		d := toEndpointDiag(ep)
		if ep.Type == "number" {
			d.ResolvedNumber = numberByID[ep.TypeID]
		}
		out.MemoryEndpoints = append(out.MemoryEndpoints, d)
	}
	sort.Slice(out.MemoryEndpoints, func(i, j int) bool { return out.MemoryEndpoints[i].ID < out.MemoryEndpoints[j].ID })

	// ---- Gateways: DB vs disk vs FreeSWITCH vs memory -------------------
	for _, gw := range dbGateways {
		if gateway != "" && gw.Name != gateway {
			continue
		}
		d := gatewayDiag{Name: gw.Name, EndpointID: gw.EndpointID}
		if out.FSGatewayDir != "" {
			if _, err := os.Stat(filepath.Join(out.FSGatewayDir, gw.Name+".xml")); err == nil {
				d.FileExists = true
			}
		}
		d.State = fsGatewayState(gw.Name)

		if gw.EndpointID != 0 {
			for _, ep := range dbEndpoints {
				if ep.ID == gw.EndpointID {
					d.DBEndpointValue = ep.Endpoint
					break
				}
			}
			if mem, ok := memByID[gw.EndpointID]; ok {
				d.InMemoryEndpointValue = mem.Endpoint
			}
		}
		out.DBGateways = append(out.DBGateways, d)
	}
	sort.Slice(out.DBGateways, func(i, j int) bool { return out.DBGateways[i].Name < out.DBGateways[j].Name })

	// ---- Effective routing for one number ------------------------------
	if number != "" {
		eps, err := s.getEndpointsForNumber(number)
		if err != nil {
			out.Mismatches = append(out.Mismatches,
				fmt.Sprintf("getEndpointsForNumber(%q) fails: %v", number, err))
		}
		for _, ep := range eps {
			out.EffectiveEndpoints = append(out.EffectiveEndpoints, toEndpointDiag(*ep))
		}
	}

	out.Mismatches = append(out.Mismatches, diffRoutingLayers(out, dbEndpoints, memByID, numberByID)...)

	ctx.JSON(out)
}

// diffRoutingLayers computes the actionable divergences between the database,
// the in-memory maps and FreeSWITCH.
func diffRoutingLayers(
	out routingExplanation,
	dbEndpoints []Endpoint,
	memByID map[uint]Endpoint,
	numberByID map[uint]string,
) []string {
	var problems []string
	add := func(format string, args ...interface{}) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}

	// 1. Endpoint rows missing from memory, or present with a different value.
	dbIDs := make(map[uint]Endpoint, len(dbEndpoints))
	for _, ep := range dbEndpoints {
		dbIDs[ep.ID] = ep
		if _, ok := memByID[ep.ID]; !ok {
			add("endpoint %d (%s/%s) exists in the database but is NOT in memory — routing will ignore it",
				ep.ID, ep.EndpointType, ep.Endpoint)
		}
	}
	for id, mem := range memByID {
		db, ok := dbIDs[id]
		if !ok {
			add("endpoint %d (%s/%s) is in memory but no longer exists in the database — routing will use a deleted row",
				id, mem.EndpointType, mem.Endpoint)
			continue
		}
		if db.Endpoint != mem.Endpoint {
			add("endpoint %d value differs: database %q vs memory %q — routing and ACL use the stale memory value",
				id, db.Endpoint, mem.Endpoint)
		}
		if db.Priority != mem.Priority || db.Bridge != mem.Bridge || db.Type != mem.Type ||
			db.TypeID != mem.TypeID || db.EndpointType != mem.EndpointType {
			add("endpoint %d metadata differs between database and memory (priority/bridge/scope/kind) — reload needed", id)
		}
	}

	// 2. Number-scoped endpoints whose number is not loaded.
	for _, ep := range dbEndpoints {
		if ep.Type != "number" {
			continue
		}
		if _, ok := numberByID[ep.TypeID]; !ok {
			add("number-scoped endpoint %d references tenant number id %d, which is NOT loaded in memory — "+
				"the endpoint is dropped from routing (reload tenant numbers, then endpoints)",
				ep.ID, ep.TypeID)
		}
	}

	// 3. ACL coverage: every gateway endpoint in the database must be in the
	//    in-memory ACL, or inbound calls from it are rejected with 401.
	memACL := make(map[string]bool, len(out.MemoryACL))
	for _, a := range out.MemoryACL {
		memACL[a] = true
	}
	for _, ep := range dbEndpoints {
		if ep.EndpointType != "gateway" {
			continue
		}
		if !memACL[ep.Endpoint] {
			add("gateway endpoint %d (%q) is missing from the in-memory inbound ACL — inbound calls from it will be rejected 401",
				ep.ID, ep.Endpoint)
		}
	}
	for _, a := range out.MemoryACL {
		found := false
		for _, ep := range dbEndpoints {
			if ep.EndpointType == "gateway" && ep.Endpoint == a {
				found = true
				break
			}
		}
		if !found {
			add("in-memory ACL entry %q has no matching gateway endpoint in the database — stale ACL still accepts inbound calls", a)
		}
	}

	// 4. Hostname ACL entries that resolved to nothing (fail closed).
	for _, a := range out.MemoryACL {
		host, ok := splitGatewayACLHost(a)
		if !ok || net.ParseIP(host) != nil {
			continue
		}
		if len(out.MemoryACLResolved[a]) == 0 {
			add("hostname ACL entry %q has no resolved IPs — inbound calls from that host are rejected 401 until DNS resolves", a)
		}
	}

	// 5. Gateways: disk, FreeSWITCH and endpoint value agreement.
	for _, gw := range out.DBGateways {
		if out.FSGatewayDir != "" && !gw.FileExists {
			add("gateway %q has a database row but no XML file in %s — FreeSWITCH cannot load it",
				gw.Name, out.FSGatewayDir)
		}
		if gw.State == "not-loaded" || gw.State == "unknown" {
			add("gateway %q is not loaded in FreeSWITCH (state=%s) — rescan or repair it",
				gw.Name, gw.State)
		}
		if gw.DBEndpointValue != "" && gw.InMemoryEndpointValue == "" {
			add("gateway %q links endpoint %d, which is not in memory — its ACL entry is not active",
				gw.Name, gw.EndpointID)
		}
		if gw.DBEndpointValue != "" && gw.InMemoryEndpointValue != "" &&
			gw.DBEndpointValue != gw.InMemoryEndpointValue {
			add("gateway %q endpoint value differs: database %q vs memory %q",
				gw.Name, gw.DBEndpointValue, gw.InMemoryEndpointValue)
		}
	}

	// 6. XML files on disk with no database row.
	if out.FSGatewayDir != "" {
		tracked := make(map[string]bool, len(out.DBGateways))
		for _, gw := range out.DBGateways {
			tracked[gw.Name+".xml"] = true
		}
		for _, f := range out.FSFilesOnDisk {
			if !tracked[f] {
				add("gateway XML %q is on disk with no database row — it is unmanaged (adopt or delete it)", f)
			}
		}
	}

	sort.Strings(problems)
	return problems
}

func toEndpointDiag(ep Endpoint) endpointDiag {
	return endpointDiag{
		ID:           ep.ID,
		Type:         ep.Type,
		TypeID:       ep.TypeID,
		EndpointType: ep.EndpointType,
		Endpoint:     ep.Endpoint,
		Priority:     ep.Priority,
		Bridge:       ep.Bridge,
	}
}

// listGatewayFiles returns the gateway XML basenames in dir, ignoring the
// hidden temp files writeGatewayFile creates.
func listGatewayFiles(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".xml") {
			continue
		}
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}
