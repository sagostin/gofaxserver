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
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/sirupsen/logrus"
)

// aclResolver resolves hostname-valued gateway ACL entries to IPs.
// Package-level var so tests can stub DNS.
var aclResolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
} = net.DefaultResolver

// aclResolveTimeout bounds a single DNS lookup during ACL resolution.
const aclResolveTimeout = 5 * time.Second

// splitGatewayACLHost returns the host portion of a "name:host" gateway ACL
// entry. Gateway names never contain ':' (see gatewayNameRe), so splitting
// on the first colon is unambiguous.
func splitGatewayACLHost(entry string) (host string, ok bool) {
	idx := strings.Index(entry, ":")
	if idx < 0 || idx+1 >= len(entry) {
		return "", false
	}
	return entry[idx+1:], true
}

// resolveGatewayACLs resolves hostname-valued gateway ACL entries to their
// IP addresses. Literal-IP and legacy IP-only entries are skipped (they match
// directly in fsGatewayACL). Returns the resolved map plus the entries whose
// lookup failed. Performs DNS lookups — call without holding s.mu.
func resolveGatewayACLs(entries []string) (resolved map[string][]string, failures map[string]error) {
	resolved = make(map[string][]string)
	failures = make(map[string]error)
	for _, entry := range entries {
		host, ok := splitGatewayACLHost(entry)
		if !ok || net.ParseIP(host) != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), aclResolveTimeout)
		addrs, err := aclResolver.LookupIPAddr(ctx, host)
		cancel()
		if err != nil {
			failures[entry] = err
			continue
		}
		ips := make([]string, 0, len(addrs))
		for _, a := range addrs {
			ips = append(ips, a.IP.String())
		}
		resolved[entry] = ips
	}
	return resolved, failures
}

// this will control the endpoints, endpoints are the gateways/sip trunks,
// or webhooks that will be used to deliver faxes and such

/*

- we will support adding endpoints to tenants dynamically via the api and the web interface (eventually)
- will need to figure out how to be able to add new xml to freeswitch to configure new FS gateways / endpoints

*/

// endpoints are assigned to either a tenant or a tenant's number, so we can have multiple numbers with different endpoints
// when an endpoint has a tenant endpoint and a tenant endpoint, the number endpoint will take priority

type Endpoint struct {
	ID           uint   `gorm:"primaryKey" json:"id"`
	Type         string `json:"type"`          // tenant, or number, or "global"
	TypeID       uint   `json:"type_id"`       // id of type, either tenant or number id
	EndpointType string `json:"endpoint_type"` // webhook, gateway (gateway is for freeswitch), or email, or freeswitch (which would be in the format of say /external/sofia/gateway/gatewayname or something else for TDM routing)
	Endpoint     string `json:"endpoint"`      // if type=gateway then this is the freeswitch gateway name, otherwise, it's the webhook url, or email address (or multiple email addresses separated by semi-colons), gateways will have gatewayname:publicIP for acl rules / matching
	Priority     uint   `json:"priority"`      // priority from 0 to any? 0 being the highest priority - if priority is 666 then we will ignore it as an option for sending out? or should we handle based on general var in
	Bridge       bool   `json:"bridge"`        // if gateway for fax is set to bridge / from a bridge enabled gateway, it will use bridge mode instead of rxfax and txfax
}

// todo

// loadEndpoints loads all Endpoint records from the database into the in-memory maps.
//
// This is the ONLY writer of the routing maps (TenantEndpoints, NumberEndpoints,
// Endpoints, UpstreamFsGateways, GatewayEndpointsACL, GatewayACLResolved). The
// add/update/remove helpers below are DB-only and every caller must follow them
// with a loadEndpoints() call. Incremental map surgery used to leave the ACL and
// the by-name index stale, which is what made reprovisioning a gateway require a
// process restart to take effect.
//
// The whole new state is built into locals first — including the DNS resolution,
// which must not hold s.mu because lookups block — and then swapped in under a
// single Lock(). That removes the window where GatewayEndpointsACL was new but
// GatewayACLResolved was still old (hostname ACL entries briefly failing closed).
func (s *Server) loadEndpoints() error {
	var endpoints []Endpoint
	if err := s.DB.Find(&endpoints).Error; err != nil {
		return fmt.Errorf("failed to load endpoints: %w", err)
	}

	// Snapshot the tenant-number ID -> number mapping. Number-scoped endpoints
	// resolve their key through it, so it must be current: callers that change
	// tenant numbers must reload numbers BEFORE endpoints (see ReloadData).
	s.mu.RLock()
	numberByID := make(map[uint]string, len(s.TenantNumbers))
	for _, tn := range s.TenantNumbers {
		numberByID[tn.ID] = tn.Number
	}
	s.mu.RUnlock()

	tenantEndpoints := make(map[uint][]*Endpoint)
	numberEndpoints := make(map[string][]*Endpoint)
	byID := make(map[uint]*Endpoint, len(endpoints))
	acl := make([]string, 0, len(endpoints))
	upstreams := make([]string, 0)
	seenUpstream := make(map[string]bool)
	var dropped []Endpoint

	for i := range endpoints {
		ep := endpoints[i] // per-iteration copy; &ep is safe (Go 1.22+ loop vars)
		byID[ep.ID] = &ep

		if ep.EndpointType == "gateway" {
			// Gateway endpoints define the inbound ACL, regardless of scope —
			// including number-scoped ones whose number failed to resolve below.
			acl = append(acl, ep.Endpoint)
		}

		switch ep.Type {
		case "global":
			if ep.EndpointType == "gateway" {
				// Dedupe: several global endpoints may alias one gateway, and a
				// repeated name would be dialed twice in the failover dialstring.
				gwName := strings.Split(ep.Endpoint, ":")[0]
				if !seenUpstream[gwName] {
					seenUpstream[gwName] = true
					upstreams = append(upstreams, gwName)
				}
			}
		case "tenant":
			tenantEndpoints[ep.TypeID] = append(tenantEndpoints[ep.TypeID], &ep)
		case "number":
			numberStr, ok := numberByID[ep.TypeID]
			if !ok {
				dropped = append(dropped, ep)
				continue
			}
			numberEndpoints[numberStr] = append(numberEndpoints[numberStr], &ep)
		}
	}

	// Resolve hostname-valued ACL entries outside the lock — DNS lookups may
	// block and must not stall inbound call handling. Entries that fail to
	// resolve here fail closed (no IPs) until the gateway monitor re-resolves.
	resolved, failures := resolveGatewayACLs(acl)
	for entry, err := range failures {
		s.LogManager.SendLog(s.LogManager.BuildLog(
			"Endpoint.Load",
			fmt.Sprintf("gateway ACL entry %q failed DNS resolution: %v (inbound calls will fail ACL until resolved)", entry, err),
			logrus.WarnLevel,
			map[string]interface{}{"endpoint": entry},
		))
	}

	// Single atomic swap — readers never observe a half-updated routing state.
	s.mu.Lock()
	s.TenantEndpoints = tenantEndpoints
	s.NumberEndpoints = numberEndpoints
	s.Endpoints = byID
	s.GatewayEndpointsACL = acl
	s.GatewayACLResolved = resolved
	s.UpstreamFsGateways = upstreams
	s.mu.Unlock()

	for _, ep := range dropped {
		s.LogManager.SendLog(s.LogManager.BuildLog(
			"Endpoint.Load",
			fmt.Sprintf("number-scoped endpoint %d dropped: tenant number id %d is not loaded (reload tenant numbers, then endpoints)",
				ep.ID, ep.TypeID),
			logrus.WarnLevel,
			map[string]interface{}{"endpoint_id": ep.ID, "type_id": ep.TypeID, "endpoint": ep.Endpoint},
		))
	}

	// Endpoint changes may legitimize a previously banned source IP (e.g. a
	// customer's PBX was added after it tripped the brute-force sentry).
	s.reconcileBans()
	return nil
}

// reconcileBans releases sentry bans whose IP now matches a gateway ACL.
// Nil-safe: a no-op while the sentry is disabled or not yet started
// (loadEndpoints runs before sentry init during Server.Start).
func (s *Server) reconcileBans() {
	if s.IPSentry != nil {
		s.IPSentry.Reconcile()
	}
}

// validateEndpointScope checks an endpoint's scope against the DATABASE rather
// than the in-memory maps, so validation does not depend on reload ordering and
// cannot be fooled by a stale TenantNumbers map.
func (s *Server) validateEndpointScope(endpoint *Endpoint) error {
	switch endpoint.Type {
	case "global":
		return nil
	case "tenant":
		var n int64
		if err := s.DB.Model(&Tenant{}).Where("id = ?", endpoint.TypeID).Count(&n).Error; err != nil {
			return fmt.Errorf("failed to validate tenant scope: %w", err)
		}
		if n == 0 {
			return fmt.Errorf("tenant with id %d not found", endpoint.TypeID)
		}
		return nil
	case "number":
		var n int64
		if err := s.DB.Model(&TenantNumber{}).Where("id = ?", endpoint.TypeID).Count(&n).Error; err != nil {
			return fmt.Errorf("failed to validate number scope: %w", err)
		}
		if n == 0 {
			return fmt.Errorf("tenant number with id %d not found", endpoint.TypeID)
		}
		return nil
	default:
		return fmt.Errorf("unknown endpoint type: %s", endpoint.Type)
	}
}

// addEndpointToDB persists a new endpoint to the database.
//
// DB-only by design: the in-memory routing maps are rebuilt exclusively by
// loadEndpoints(), which every caller must invoke afterwards. Incremental map
// updates used to skip GatewayEndpointsACL and GatewayACLResolved entirely, so
// a newly created gateway endpoint stayed invisible to inbound ACL checks (and
// a renamed one kept its old ACL entry) until something else forced a reload.
func (s *Server) addEndpointToDB(endpoint *Endpoint) error {
	if err := s.validateEndpointScope(endpoint); err != nil {
		return err
	}
	if err := s.DB.Create(endpoint).Error; err != nil {
		return fmt.Errorf("failed to add endpoint to database: %w", err)
	}
	return nil
}

// removeEndpointFromDB deletes an endpoint row. DB-only — see addEndpointToDB.
//
// Removing an endpoint used to surgically splice it out of the scope maps and
// return early, which left the by-name index holding the deleted row and could
// drop a gateway from UpstreamFsGateways while other global endpoints still
// referenced it. A full reload rebuilds both from scratch instead.
func (s *Server) removeEndpointFromDB(endpointID uint) error {
	if err := s.DB.Delete(&Endpoint{}, endpointID).Error; err != nil {
		return fmt.Errorf("failed to delete endpoint from database: %w", err)
	}
	return nil
}

// updateEndpoint saves an endpoint row. DB-only — see addEndpointToDB.
//
// Scope is validated against the database, so a number-scoped endpoint can be
// updated even when its tenant number is not yet in memory; loadEndpoints
// resolves it on the following reload.
func (s *Server) updateEndpoint(endpoint *Endpoint) error {
	if err := s.validateEndpointScope(endpoint); err != nil {
		return err
	}
	if err := s.DB.Save(endpoint).Error; err != nil {
		return fmt.Errorf("failed to update endpoint in database: %w", err)
	}
	return nil
}

func (s *Server) fsGatewayACL(ip string) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, k := range s.GatewayEndpointsACL {
		// Gateway endpoints are stored as "name:publicIP". Compare the IP
		// portion exactly — substring matching would let e.g. source IP
		// "92.168.1.1" match an ACL entry for "192.168.1.10".
		if idx := strings.Index(k, ":"); idx >= 0 {
			if k[idx+1:] == ip {
				return k, nil
			}
			continue
		}
		// Legacy entries without an IP suffix match only on exact equality
		// (e.g. an entry that is just an IP address).
		if k == ip {
			return k, nil
		}
	}

	// Hostname-valued entries match against their last successful DNS
	// resolution (see resolveGatewayACLs / gateway monitor refresh).
	for _, k := range s.GatewayEndpointsACL {
		for _, resolvedIP := range s.GatewayACLResolved[k] {
			if resolvedIP == ip {
				return k, nil
			}
		}
	}

	return "", errors.New("unable to find matching gateway from sending IP")
}

// Upstreams returns a snapshot of the upstream FreeSWITCH gateway names.
//
// Every caller must read UpstreamFsGateways through this accessor: loadEndpoints
// replaces the slice under s.mu.Lock(), so unlocked reads race with a reload and
// can observe a torn or stale list (and concurrent map/slice access is a data
// race the race detector flags).
func (s *Server) Upstreams() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]string(nil), s.UpstreamFsGateways...)
}

// getEndpointByName gets the endpoint by given endpoint name - eg. pbx_test
//
// Multiple endpoints can route onto the same gateway (gateway alias
// endpoints), so exact gateway-name matches (the part before ":") are
// preferred over the legacy substring match; the substring pass remains as a
// fallback for callers passing partial names. Ties are broken by lowest
// endpoint ID so the result is deterministic — map iteration order is not, and
// an arbitrary pick made alias behaviour differ between calls.
//
// Reads s.Endpoints under RLock: loadEndpoints swaps the whole map, and an
// unlocked iteration here could otherwise return a deleted endpoint or race.
func (s *Server) getEndpointByName(name string) (*Endpoint, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var exact, substring *Endpoint
	for _, ep := range s.Endpoints {
		gwName, _, _ := strings.Cut(ep.Endpoint, ":")
		if gwName == name {
			if exact == nil || ep.ID < exact.ID {
				exact = ep
			}
			continue
		}
		if strings.Contains(ep.Type+"/"+ep.Endpoint, name) {
			if substring == nil || ep.ID < substring.ID {
				substring = ep
			}
		}
	}
	if exact != nil {
		return exact, nil
	}
	if substring != nil {
		return substring, nil
	}

	return nil, errors.New("unable to find endpoint by name")
}

// getTenantByGateway resolves the tenant that owns a gateway endpoint:
// tenant-scoped gateway endpoints map directly; number-scoped ones map
// through their tenant number. Global (upstream) gateways match nothing, so
// carrier trunks never resolve to a tenant. Used as a fallback when
// number-based tenant lookup fails — e.g. an unregistered caller ID
// arriving on a per-tenant PBX trunk, where the arrival gateway is the only
// reliable tenant signal.
func (s *Server) getTenantByGateway(gateway string) (*Tenant, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	matches := func(ep *Endpoint) bool {
		return ep.EndpointType == "gateway" && strings.Split(ep.Endpoint, ":")[0] == gateway
	}
	for tenantID, eps := range s.TenantEndpoints {
		for _, ep := range eps {
			if matches(ep) {
				if t, ok := s.Tenants[tenantID]; ok {
					return t, nil
				}
			}
		}
	}
	for number, eps := range s.NumberEndpoints {
		for _, ep := range eps {
			if matches(ep) {
				if tn, ok := s.TenantNumbers[number]; ok {
					if t, ok := s.Tenants[tn.TenantID]; ok {
						return t, nil
					}
				}
			}
		}
	}
	return nil, fmt.Errorf("no tenant found for gateway %s", gateway)
}

func endpointGatewayDialstring(endpoints []string, dstNum string) string {
	var dsGateways string

	for n, gw := range endpoints {
		if n > 0 {
			dsGateways += "," // prepend comma before all but the first
		}
		dsGateways += fmt.Sprintf("sofia/gateway/%v/%v", gw, dstNum)
	}

	return dsGateways
}

// bridgeGatewayTagVar is the per-leg channel variable that records which
// upstream gateway an upstream-direction bridge leg was dialed through. Each
// b-leg exports it to the a-leg on answer (export_vars), so the winning
// gateway shows up as variable_gofax_bridge_gw on the a-leg's events.
const bridgeGatewayTagVar = "gofax_bridge_gw"

// bridgeAttempt records one dialed upstream b-leg of a bridged call: the
// gateway it went out on (from the leg's gofax_bridge_gw tag, set at channel
// creation so even failed attempts carry it) and the hangup cause that leg
// produced. Failed bridges never answer, so CHANNEL_BRIDGE-based attribution
// never fires — the attempts list is how the responding gateway is
// identified in that case.
type bridgeAttempt struct {
	Gateway     string
	HangupCause string
}

// resolveUpstreamBridgeGateway returns the gateway to attribute an upstream
// bridge to. An answered bridge has already resolved its winning gateway
// (current != "upstream") and is left alone; a failed bridge attributes to
// the last attempted gateway — the one whose response became the call's
// final hangup cause. No attempts recorded → the placeholder is kept.
func resolveUpstreamBridgeGateway(current string, attempts []bridgeAttempt) string {
	if current != "upstream" || len(attempts) == 0 {
		return current
	}
	return attempts[len(attempts)-1].Gateway
}

// outboundGatewayTagVar is the per-leg channel variable that records which
// gateway an outbound (txfax) call leg was dialed through. Unlike the bridge
// case there is no b-leg: the originated channel IS the gateway leg, so the
// winning leg's variable rides the channel directly and shows up as
// variable_gofax_gw on its events (spandsp custom events carry channel
// variables).
const outboundGatewayTagVar = "gofax_gw"

// endpointGatewayDialstringTagged builds the same comma-separated failover
// dialstring as endpointGatewayDialstring, but tags every leg with
// bridgeGatewayTagVar=<gw> and export_vars so the a-leg learns which gateway
// actually answered once bridged. Gateway attribution only — the failover
// order and call flow are unchanged.
func endpointGatewayDialstringTagged(endpoints []string, dstNum string) string {
	var dsGateways string

	for n, gw := range endpoints {
		if n > 0 {
			dsGateways += ","
		}
		dsGateways += fmt.Sprintf("[%s=%v,export_vars=%s]sofia/gateway/%v/%v",
			bridgeGatewayTagVar, gw, bridgeGatewayTagVar, gw, dstNum)
	}

	return dsGateways
}

// endpointGatewayDialstringOutboundTagged builds the same comma-separated
// failover dialstring as endpointGatewayDialstring, but tags every leg with
// outboundGatewayTagVar=<gw> so the winning channel (the txfax leg itself)
// carries variable_gofax_gw on its events and the actual gateway used can be
// recorded on the job result. Gateway attribution only — the failover order
// and call flow are unchanged.
func endpointGatewayDialstringOutboundTagged(endpoints []string, dstNum string) string {
	var dsGateways string

	for n, gw := range endpoints {
		if n > 0 {
			dsGateways += ","
		}
		dsGateways += fmt.Sprintf("[%s=%v]sofia/gateway/%v/%v",
			outboundGatewayTagVar, gw, gw, dstNum)
	}

	return dsGateways
}
