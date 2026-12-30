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
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sirupsen/logrus"
)

type Router struct {
	server   *Server
	numbers  []string // list of supported numbers, this will dynamically be reloaded when/if we add more numbers n garbage
	dialplan []string // list of supported dialplans, this will dynamically be reloaded when/if we add more dialplans n garbage
}

func NewRouter(server *Server) *Router {
	return &Router{server: server}
}

func (r *Router) Start() {
	// we will have multiple channels to route messages to/from freeswitch, along with channels for the inbound webhook requests, etc.
	for {
		// these are inbound messages from freeswitch (carrier trunks, vs pbx trunks)
		fax := <-r.server.FaxJobRouting
		go r.routeFax(fax)
	}
}

func (r *Router) routeFax(fax *FaxJob) {
	start := time.Now()

	// --- Pre-transform snapshot for logs
	origSrc := fax.CallerIdNumber
	origDst := fax.CalleeNumber

	// Apply dialplan transforms
	srcNum, dstNum := fax.CallerIdNumber, fax.CalleeNumber
	if !fax.Recovered {
		srcNum = r.server.Dialplan().ApplyTransformationRules(srcNum)
		dstNum = r.server.Dialplan().ApplyTransformationRules(dstNum)
		fax.Ts = time.Now()
	}
	fax.CalleeNumber = dstNum
	fax.CallerIdNumber = srcNum

	// Resolve tenants / caller ID meta
	var (
		srcTenantID uint
		dstTenantID uint
	)
	if srcTenant, _ := r.server.getTenantByNumber(srcNum); srcTenant != nil {
		fax.SrcTenantID = srcTenant.ID
		srcTenantID = srcTenant.ID

		if cid, _ := r.server.getNumber(srcNum); cid != nil {
			fax.CallerIdName = cid.Name
			fax.Header = cid.Header
		} else {
			fax.Header = fax.CallerIdName
		}
		fax.Identifier = fax.CallerIdNumber
	}
	if dstTenant, _ := r.server.getTenantByNumber(dstNum); dstTenant != nil {
		fax.DstTenantID = dstTenant.ID
		dstTenantID = dstTenant.ID
	}

	// Upstreams snapshot for logs
	upstreams := r.server.Upstreams()

	// High-level routing start log (INFO)
	r.server.LogManager.SendLog(
		r.server.LogManager.BuildLog(
			"Router",
			"fax routing start",
			logrus.InfoLevel,
			map[string]interface{}{
				"uuid":            fax.UUID.String(),
				"elapsed_ms":      0,
				"orig_src":        origSrc,
				"orig_dst":        origDst,
				"src_transformed": srcNum,
				"dst_transformed": dstNum,
				"src_tenant_id":   srcTenantID,
				"dst_tenant_id":   dstTenantID,
				"source_type":     fax.SourceInfo.SourceType,
				"source_id":       fax.SourceInfo.Source,
				"upstreams_count": len(upstreams),
				"upstreams":       upstreams,
				"caller_id_name":  fax.CallerIdName,
				"header":          fax.Header,
			},
		),
	)

	// Emit a lightweight progress tick to UI/consumers. Send a SNAPSHOT, not
	// the live pointer: this handler continues to mutate fax.Endpoints below,
	// and the async result persistence (storeQueueFaxResult) classifies the
	// row from Endpoints — the shared pointer races and can stamp an inbound
	// reception/bridge as "delivery"/"transmission".
	if !fax.Recovered { // its reception leg is already stored
		tick := *fax
		r.server.Queue.QueueFaxResult <- QueueFaxResult{Job: &tick}
	}

	// --- Source-type specific short-circuit (e.g., came from a trusted upstream gateway)
	switch fax.SourceInfo.SourceType {
	case "gateway":
		if contains(upstreams, fax.SourceInfo.Source) {
			endpoints, err := r.server.getEndpointsForNumber(dstNum)
			if err != nil {
				r.server.LogManager.SendLog(
					r.server.LogManager.BuildLog(
						"Router",
						"upstream->endpoint lookup failed",
						logrus.ErrorLevel,
						map[string]interface{}{
							"uuid":     fax.UUID.String(),
							"callee":   dstNum,
							"caller":   srcNum,
							"error":    err.Error(),
							"upstream": fax.SourceInfo.Source,
						},
					),
				)
				// Fall through to default routing below
			} else {
				// Success path: log endpoints then queue
				r.server.LogManager.SendLog(
					r.server.LogManager.BuildLog(
						"Router",
						"upstream->endpoint routing",
						logrus.InfoLevel,
						map[string]interface{}{
							"uuid":            fax.UUID.String(),
							"callee":          dstNum,
							"caller":          srcNum,
							"upstream":        fax.SourceInfo.Source,
							"endpoints_count": len(endpoints),
							"endpoints":       summarizeEndpoints(endpoints),
						},
					),
				)
				fax.Endpoints = endpoints
				r.server.Queue.Queue <- fax
				return
			}
		}
	}

	// --- Standard: try direct endpoints for the destination
	endpoints, err := r.server.getEndpointsForNumber(dstNum)
	if err == nil && len(endpoints) > 0 {
		r.server.LogManager.SendLog(
			r.server.LogManager.BuildLog(
				"Router",
				"direct endpoint routing",
				logrus.InfoLevel,
				map[string]interface{}{
					"uuid":            fax.UUID.String(),
					"callee":          dstNum,
					"caller":          srcNum,
					"endpoints_count": len(endpoints),
					"endpoints":       summarizeEndpoints(endpoints),
				},
			),
		)
		fax.Endpoints = endpoints
		r.server.Queue.Queue <- fax
		return
	}

	// --- Fallback: route to upstream FreeSWITCH gateways (priority 999 global batch)
	if len(upstreams) == 0 {
		if fax.NotifyOnly {
			// Notify-only jobs (failed receptions, bridged calls) attempt no
			// delivery, so missing endpoints/upstreams must not drop them:
			// the queue's notify tail still needs to dispatch notifications
			// and store the outcome.
			r.server.LogManager.SendLog(
				r.server.LogManager.BuildLog(
					"Router",
					"notify-only job with no endpoints/upstreams; enqueueing for notify dispatch",
					logrus.InfoLevel,
					map[string]interface{}{
						"uuid":   fax.UUID.String(),
						"callee": dstNum,
						"caller": srcNum,
					},
				),
			)
			fax.Endpoints = nil
			r.server.Queue.Queue <- fax
			return
		}
		// Nothing to fall back to—log and drop (or you could NACK/notify)
		r.server.LogManager.SendLog(
			r.server.LogManager.BuildLog(
				"Router",
				"no direct endpoints and no upstreams available",
				logrus.ErrorLevel,
				map[string]interface{}{
					"uuid":   fax.UUID.String(),
					"callee": dstNum,
					"caller": srcNum,
					"error":  fmt.Sprintf("getEndpointsForNumber failed or returned none: %v", err),
				},
			),
		)
		return
	}

	r.server.LogManager.SendLog(
		r.server.LogManager.BuildLog(
			"Router",
			"falling back to upstream gateways",
			logrus.WarnLevel,
			map[string]interface{}{
				"uuid":            fax.UUID.String(),
				"callee":          dstNum,
				"caller":          srcNum,
				"reason_error":    fmt.Sprintf("%v", err),
				"upstreams_count": len(upstreams),
				"upstreams":       upstreams,
			},
		),
	)

	eps := make([]*Endpoint, 0, len(upstreams))
	for _, up := range upstreams {
		eps = append(eps, &Endpoint{
			EndpointType: "gateway",
			Endpoint:     up,
			Priority:     999,
			Type:         "global",
			TypeID:       0,
		})
	}

	r.server.LogManager.SendLog(
		r.server.LogManager.BuildLog(
			"Router",
			"enqueued to upstreams",
			logrus.InfoLevel,
			map[string]interface{}{
				"uuid":            fax.UUID.String(),
				"callee":          dstNum,
				"caller":          srcNum,
				"endpoints_count": len(eps),
				"endpoints":       summarizeEndpoints(eps),
				"elapsed_ms":      time.Since(start).Milliseconds(),
			},
		),
	)

	// Send to the queue
	fax.Endpoints = eps
	// in routeFax, right before you queue:
	r.server.Queue.Queue <- fax
}

// summarizeEndpoints produces a compact, log-friendly view of endpoints.
func summarizeEndpoints(eps []*Endpoint) []map[string]interface{} {
	out := make([]map[string]interface{}, 0, len(eps))
	for _, e := range eps {
		out = append(out, map[string]interface{}{
			"type":          e.EndpointType, // e.g., "gateway", "webhook"
			"endpoint":      e.Endpoint,     // address/URL/gateway name
			"priority":      e.Priority,     // uint
			"strategy_type": e.Type,         // e.g., "global"
			"type_id":       e.TypeID,
		})
	}
	return out
}

// Updated detectAndRouteToBridge: first attempts to find a bridge-enabled endpoint
// for the destination number; if none found, attempts the same for the source number.
func (r *Router) detectAndRouteToBridge(dstNumber string, srcNumber string, srcGateway string) (string, bool) {
	// steps to detect and route to bridge
	// 1. if source gateway is in the upstream list, check the destination number, and then see if the corresponding
	// gateway for destination number has bridging enabled
	// 2. if outbound, from not an upstream gateway, check the source gateway to see if bridging is enabled
	// if it is, bridge to far end using upstream gateways

	// Helper function to check a given number’s endpoints for a single bridge-enabled gateway

	// Only attempt bridging if the call came in via an upstream Freeswitch gateway
	if contains(r.server.Upstreams(), srcGateway) {
		//logrus.Printf("upstreams: %v", r.server.Upstreams())
		// if the upstream gateways contains the src gateway, then we want to check if the destination number has an endpoint
		// if the destination has an endpoint, and it has bridge mode enabled, then continue

		bridgeGw, b, err := r.server.checkForBridge(dstNumber)
		if err != nil {
			// this will just continue with normal routing if that's the case
			return "", false
		}
		return bridgeGw, b
	}
	// if the src gateway is not an upstream
	// check the source number to see if it is to be bridged for outbound, also check if the destination is also on the fax server
	// if the destination is on the fax server, we will follow what the far end has enabled, so it will override the bridge "mode"

	ep, err := r.server.getEndpointByName(srcGateway)
	if err != nil || ep == nil {
		return "", false
	}

	if !ep.Bridge {
		return "", false
	}

	// if it is in bridge mode, then also double check to see if the destination number is on the gateway
	bridgeDst, bDst, err := r.server.checkForBridge(dstNumber)
	if bDst {
		return bridgeDst, bDst
	}

	if ep.Bridge {
		// todo make this support all the upstreams
		return "upstream", true
	}
	// todo print error?
	return "", false
}

func (s *Server) checkForBridge(numberToCheck string) (string, bool, error) {
	// Use getEndpointsForNumber which EXCLUDES priority 666 endpoints.
	// Priority 666 means the endpoint should NOT receive inbound faxes/bridge calls.
	// Source detection for outbound is handled separately via getEndpointByName.
	epList, err := s.getEndpointsForNumber(numberToCheck)
	if err != nil {
		return "", false, err
	}
	for _, endpoint := range epList {
		if endpoint.Bridge && endpoint.EndpointType == "gateway" {
			epParts := strings.Split(endpoint.Endpoint, ":")
			return epParts[0], true, nil
		}
	}
	return "", false, errors.New("unable to find matching endpoint for number")
}
