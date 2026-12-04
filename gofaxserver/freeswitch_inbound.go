// This file is part of gofaxserver - https://github.com/sagostin/gofaxserver
// Originally part of the GOfax.IP project - https://github.com/gonicus/gofaxip
// Copyright (C) 2014 GONICUS GmbH, Germany - http://www.gonicus.de
// Modifications Copyright (C) 2025-2026 Shaun Agostinho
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
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sirupsen/logrus"

	"gofaxserver/gofaxlib"

	"github.com/fiorix/go-eventsocket/eventsocket"
	"github.com/google/uuid"
)

const (
	tempFileFormat = "fax_%s.tiff"
	/*	recvqDir          = "recvq"
		defaultFaxrcvdCmd = "bin/faxrcvd"
		defaultDevice     = "freeswitch"*/
)

// rtpMediaVars returns the RTP media channel variables (jitter buffer
// hardening) to apply to a call leg that may carry G.711 audio, overlaid
// with per-route policy var overrides (which can retune values or disable
// the buffer per route, e.g. jitterbuffer_msec=disabled). Returns nil when
// the feature is globally disabled. Both variables are no-ops on legs that
// negotiate T.38/UDPTL.
func rtpMediaVars(overrides map[string]string) map[string]string {
	if !gofaxlib.RTPJitterBufferEnabled() {
		return nil
	}
	vars := map[string]string{
		"jitterbuffer_msec":               gofaxlib.RTPJitterBufferSpec(),
		"rtp_jitter_buffer_during_bridge": strconv.FormatBool(gofaxlib.RTPJitterBufferDuringBridgeEnabled()),
	}
	for _, name := range []string{"jitterbuffer_msec", "rtp_jitter_buffer_during_bridge"} {
		if v, ok := overrides[name]; ok {
			vars[name] = v
		}
	}
	return vars
}

// chanVarPairs renders vars as a sorted "k=v" slice for deterministic
// dialstrings and logs.
func chanVarPairs(vars map[string]string) []string {
	pairs := make([]string, 0, len(vars))
	for k, v := range vars {
		pairs = append(pairs, fmt.Sprintf("%s=%s", k, v))
	}
	sort.Strings(pairs)
	return pairs
}

// chanVarPrefix renders vars as a FreeSWITCH originate/bridge "{...}"
// dialstring prefix ("" when empty).
func chanVarPrefix(vars map[string]string) string {
	if len(vars) == 0 {
		return ""
	}
	return "{" + strings.Join(chanVarPairs(vars), ",") + "}"
}

// EventSocketServer is a server for handling outgoing event socket connections from FreeSWITCH
type EventSocketServer struct {
	errorChan chan error
	killChan  chan struct{}
	server    *Server
}

// NewEventSocketServer initializes a EventSocketServer
func NewEventSocketServer(server *Server) *EventSocketServer {
	e := new(EventSocketServer)
	e.errorChan = make(chan error)
	e.killChan = make(chan struct{})
	e.server = server // this is used to point back to the main server struct to access the other methods and shit
	return e
}

func getNumberFromSIPURI(uri string) (string, error) {
	re := regexp.MustCompile(`sip:(\d+)@`)

	matches := re.FindStringSubmatch(uri)

	if len(matches) < 2 {
		return "", fmt.Errorf("number could not be extracted from SIP URI")
	}

	number := matches[1]
	return number, nil
}

// Start starts a goroutine to listen for ESL connections and handle incoming calls
func (e *EventSocketServer) Start() {
	go func() {
		err := eventsocket.ListenAndServe(gofaxlib.Config.FreeSwitch.EventServerSocket, e.handler)
		if err != nil {
			e.errorChan <- err
		}
	}()
}

// Errors returns a channel of fatal errors that make the server stop
func (e *EventSocketServer) Errors() <-chan error {
	return e.errorChan
}

// Kill aborts all running connections and kills the
// corresponding FreeSWITCH channels.
// TODO: Right now we have not way implemented to wait until
// all connections have closed and signal to the caller,
// so we have to wait a few seconds after calling Kill()
func (e *EventSocketServer) Kill() {
	close(e.killChan)
}

// Handle incoming call
// Handle incoming call
func (e *EventSocketServer) handler(c *eventsocket.Connection) {
	const logNS = "FreeSwitch.EventServer"

	logf := func(level logrus.Level, msg string, fields map[string]interface{}, args ...interface{}) {
		if fields == nil {
			fields = map[string]interface{}{}
		}
		e.server.LogManager.SendLog(e.server.LogManager.BuildLog(logNS, msg, level, fields, args...))
	}

	send := func(cmd string) bool {
		if _, err := c.Send(cmd); err != nil {
			logf(logrus.ErrorLevel, "Send failed: %s", map[string]interface{}{"cmd": cmd}, err)
			return false
		}
		return true
	}

	exec := func(app, args string, sync bool) bool {
		if _, err := c.Execute(app, args, sync); err != nil {
			logf(logrus.ErrorLevel, "Execute failed: %s %s", map[string]interface{}{"app": app, "args": args}, err)
			return false
		}
		return true
	}

	// Bridge / transcoding tracking
	isBridge := false
	bridgeDirection := ""
	bridgeGateway := ""
	bridgeBLegUUID := "" // bridged b-leg's channel UUID, learned at CHANNEL_BRIDGE
	var bridgeAttempts []bridgeAttempt
	var bridgeStart time.Time
	var bridgeEnd time.Time

	// Track whether a policy rule forced T.38 off (softmodem fallback)
	fallbackHit := false

	// --- Connection / 'connect' handshake -----------------------------------
	logf(logrus.InfoLevel, "Incoming Event Socket connection from %s", map[string]interface{}{}, c.RemoteAddr())

	connectev, err := c.Send("connect")
	if err != nil {
		logf(logrus.ErrorLevel, "connect failed: %v", nil, err)
		_, _ = c.Send("exit")
		return
	}

	channelUUID, err := uuid.Parse(connectev.Get("Unique-Id"))
	if err != nil {
		logf(logrus.ErrorLevel, "invalid Unique-Id: %v", nil, err)
		_, _ = c.Send("exit")
		return
	}
	defer logf(logrus.InfoLevel, "Handler ending for %s", map[string]interface{}{"uuid": channelUUID.String()}, channelUUID.String())

	// --- Subscribe / filter events ------------------------------------------
	send("linger")
	send(fmt.Sprintf("filter Unique-ID %s", channelUUID.String()))
	// CHANNEL_CALLSTATE carries the hangup state; CHANNEL_BRIDGE/CHANNEL_HANGUP
	// carry the full channel-variable dump — required for upstream bridge
	// gateway attribution, since the winning b-leg's gateway tag
	// (gofax_bridge_gw, exported to the a-leg via export_vars on answer) only
	// surfaces on events that include channel variables. Bridged calls run no
	// fax app, so no spandsp custom events exist for them.
	send("event plain CHANNEL_CALLSTATE CHANNEL_BRIDGE CHANNEL_HANGUP CUSTOM spandsp::rxfaxnegociateresult spandsp::rxfaxpageresult spandsp::rxfaxresult")

	// --- Extract caller/callee and context -----------------------------------
	var (
		recipient string
		cidName   = connectev.Get("Channel-Caller-Id-Name")
		cidNum    = connectev.Get("Channel-Caller-Id-Number")
		sourceIP  = connectev.Get("Variable_sip_network_ip")
	)

	if gofaxlib.Config.Faxing.RecipientFromDiversionHeader {
		recipient, err = getNumberFromSIPURI(connectev.Get("Variable_sip_h_diversion"))
		if err != nil || recipient == "" {
			logf(logrus.ErrorLevel, "failed to parse Diversion header: %v", map[string]interface{}{"uuid": channelUUID.String()}, err)
			exec("respond", "404", true)
			_, _ = c.Send("exit")
			return
		}
	} else {
		recipient = connectev.Get("Variable_sip_to_user")
	}

	// Fast-path: source IP banned by the brute-force sentry. The firewall
	// normally drops these packets before they reach FreeSWITCH; this covers
	// log-only mode and the gap before the kernel rule lands. Logging is
	// sampled so a banned scanner cannot spam the logs/Loki.
	if e.server.IPSentry != nil && e.server.IPSentry.IsBanned(sourceIP) {
		if e.server.IPSentry.ShouldLogBlocked(sourceIP) {
			logf(
				logrus.WarnLevel,
				"rejected call from banned ip %s (to: %s from: %s <%s>)",
				map[string]interface{}{"uuid": channelUUID.String(), "ip": sourceIP},
				sourceIP, recipient, cidNum, cidName,
			)
		}
		exec("respond", "403", true)
		_, _ = c.Send("exit")
		return
	}

	// Validate against FS gateway ACLs
	ep1, err := e.server.fsGatewayACL(sourceIP)
	if err != nil {
		if e.server.IPSentry != nil {
			e.server.IPSentry.RecordFailure(sourceIP)
		}
		logf(
			logrus.ErrorLevel,
			"invalid call (to: %s from: %s <%s>) failed ACLs - ip: %s",
			map[string]interface{}{"uuid": channelUUID.String()},
			recipient, cidNum, cidName, sourceIP,
		)
		exec("respond", "401", true)
		_, _ = c.Send("exit")
		return
	}
	gateway := strings.Split(ep1, ":")[0]

	// --- Maintenance drain ---------------------------------------------------
	// Placed after the ACL check (so a drain does not mask brute-force
	// attempts, and so an unauthorised source never consumes a drain slot) but
	// before any media is negotiated — the call is rejected with SIP 503 and no
	// answer/bridge/rxfax is ever executed.
	//
	// Admit registers this call as in-flight and is atomic with respect to
	// Drain.Start, so a drain can never report "drained" while a call that
	// passed this gate is still setting up. Every return path below must reach
	// the deferred End().
	if e.server.Drain != nil {
		if !e.server.Drain.Admit() {
			logf(
				logrus.WarnLevel,
				"rejected call during maintenance drain (to: %s from: %s <%s>) - ip: %s",
				map[string]interface{}{"uuid": channelUUID.String(), "ip": sourceIP, "gateway": gateway},
				recipient, cidNum, cidName, sourceIP,
			)
			exec("respond", "503", true)
			_, _ = c.Send("exit")
			return
		}
		defer e.server.Drain.End()
	}

	logf(
		logrus.InfoLevel,
		"Incoming call to %s from %s <%s> via gateway %s",
		map[string]interface{}{"uuid": channelUUID.String(), "ip": sourceIP},
		recipient, cidName, cidNum, gateway,
	)

	// --- Routing transforms ---------------------------------------------------
	srcNum := e.server.Dialplan().ApplyTransformationRules(cidNum)
	dstNum := e.server.Dialplan().ApplyTransformationRules(recipient)

	// Optional: Log initial channel UUID right away
	logf(logrus.DebugLevel, "Inbound channel UUID: %s", map[string]interface{}{"uuid": channelUUID.String()}, channelUUID.String())

	// --- Bridge decision ------------------------------------------------------
	bridgeGw, enableBridge := e.server.Router.detectAndRouteToBridge(dstNum, srcNum, gateway)

	// --- Resolve fax policy (Postgres-backed rules) ---------------------------
	callType := CallTypeSoftmodem
	if enableBridge {
		callType = CallTypeBridge
	}
	policy := e.server.ResolveFaxPolicy(srcNum, dstNum, callType)
	enableT38 := policy.EnableT38
	requestT38 := policy.RequestT38
	fallbackHit = policy.T38ForcedOff

	if len(policy.AppliedRuleIDs) > 0 {
		logf(logrus.InfoLevel, "Fax policy applied: rules=%v enable_t38=%t request_t38=%t softmodem_only=%t",
			map[string]interface{}{
				"uuid":           channelUUID.String(),
				"src_num":        srcNum,
				"dst_num":        dstNum,
				"call_type":      callType,
				"rules":          policy.AppliedRuleIDs,
				"enable_t38":     enableT38,
				"request_t38":    requestT38,
				"softmodem_only": policy.SoftmodemOnly,
			},
			policy.AppliedRuleIDs, enableT38, requestT38, policy.SoftmodemOnly,
		)
	}

	logf(logrus.InfoLevel, "Bridge decision: enable=%t target=%s", map[string]interface{}{
		"uuid":       channelUUID.String(),
		"src_num":    srcNum,
		"dst_num":    dstNum,
		"gateway":    gateway,
		"requestT38": requestT38,
		"enableT38":  enableT38,
	}, enableBridge, bridgeGw)

	// RTP media hardening (jitter buffer) for legs that may carry G.711
	// audio. Applied to the inbound a-leg in all modes (both bridge
	// directions and rxfax); bridge b-legs get the variables via the
	// dialstring below. Must be set before answer/bridge so it is in place
	// at media activation. Per-route var_override policy rules can retune
	// or disable these.
	mediaVars := rtpMediaVars(policy.VarOverrides)
	for _, kv := range chanVarPairs(mediaVars) {
		exec("set", kv, true)
	}

	// --- Bridge mode path -----------------------------------------------------
	if enableBridge {
		// Flip-flop probing applies only when no rule decided T.38.
		if !policy.T38Decided {
			pairAllowT38 := e.server.ShouldAllowT38ForPair(srcNum, dstNum, CallTypeBridge, time.Now())
			if !pairAllowT38 {
				logf(logrus.InfoLevel,
					"Per-pair policy: disabling T.38 for %s → %s (flip-flop within TTL)",
					map[string]interface{}{
						"uuid":       channelUUID.String(),
						"src_num":    srcNum,
						"dst_num":    dstNum,
						"pair_ttl_s": PairStateTTL().Seconds(),
					},
					srcNum, dstNum,
				)
				enableT38 = false
				requestT38 = false
			} else {
				logf(logrus.InfoLevel,
					"Per-pair policy: allowing T.38 for %s → %s (first or flipped)",
					map[string]interface{}{
						"uuid":       channelUUID.String(),
						"src_num":    srcNum,
						"dst_num":    dstNum,
						"pair_ttl_s": PairStateTTL().Seconds(),
					},
					srcNum, dstNum,
				)
			}
		}

		isBridge = true
		bridgeGateway = bridgeGw

		logf(logrus.InfoLevel, "Bridge enabled for %s → %s via %s", map[string]interface{}{"uuid": channelUUID.String()}, srcNum, dstNum, gateway)
		exec("set", "origination_caller_id_number="+srcNum, true)

		if bridgeGw == "upstream" {
			bridgeDirection = "upstream"
			// Internal / PBX -> Upstream (t.38)

			// The b-leg carries G.711 if the upstream rejects T.38, so the
			// jitter buffer vars ride along (no-op on UDPTL legs).
			exportParts := []string{
				fmt.Sprintf("fax_enable_t38=%t", enableT38),
				fmt.Sprintf("fax_enable_t38_request=%t", requestT38),
				fmt.Sprintf("sip_execute_on_image='t38_gateway %s'", "self nocng"),
			}
			exportParts = append(exportParts, chanVarPairs(mediaVars)...)
			exportStr := "{" + strings.Join(exportParts, ",") + "}"

			// Snapshot the upstream list once: it drives both the dialstring
			// and the per-leg ESL filters, and a reload mid-call must not make
			// the two disagree.
			upstreams := e.server.Upstreams()
			dsGateways := endpointGatewayDialstringTagged(upstreams, dstNum)
			logf(logrus.InfoLevel, "FS_INBOUND → OUTBOUND BRIDGE %s", map[string]interface{}{"uuid": channelUUID.String()}, dsGateways)

			// Subscribe to the tagged upstream b-legs before dialing: the
			// gateway tag rides each attempted leg from channel creation, so
			// even failed attempts emit events (per-gateway hangup causes) —
			// the only attribution signal when no leg ever answers. ESL
			// filters are ORed, so the a-leg filter is unaffected.
			for _, gw := range upstreams {
				send(fmt.Sprintf("filter Variable_%s %s", bridgeGatewayTagVar, gw))
			}

			bridgeStart = time.Now()
			exec("bridge", exportStr+dsGateways, true)

		} else {
			bridgeDirection = "downstream"

			// External -> PBX / Internal (t.38)
			logf(logrus.InfoLevel, "FS_INBOUND → INBOUND BRIDGE gateway=%s", map[string]interface{}{"uuid": channelUUID.String()}, bridgeGw)
			exec("set", fmt.Sprintf("fax_enable_t38=%t", enableT38), true)
			exec("set", fmt.Sprintf("fax_enable_t38_request=%t", requestT38), true)
			exec("set", fmt.Sprintf("sip_execute_on_image=t38_gateway %s", "self nocng"), true)
			bridgeStart = time.Now()
			// The b-leg to the tenant PBX is the G.711 side of the transcoded
			// call: prefix the dialstring with the jitter buffer vars.
			exec("bridge", chanVarPrefix(mediaVars)+fmt.Sprintf("sofia/gateway/%s/%s", bridgeGw, dstNum), true)
		}
	}

	// Apply per-pair flip-flop policy for non-bridged calls, but only for upstream gateways.
	// Non-upstream (tenant/local) gateways use G.711 only (no T.38).
	if !enableBridge {
		// Check if this is an upstream gateway call
		isUpstreamGateway := false
		for _, upstream := range e.server.Upstreams() {
			if strings.EqualFold(gateway, upstream) {
				isUpstreamGateway = true
				break
			}
		}

		if !isUpstreamGateway {
			// Non-upstream calls: disable T.38 entirely (G.711 only)
			logf(logrus.InfoLevel,
				"T.38 disabled for non-upstream gateway %s (G.711 only)",
				map[string]interface{}{
					"uuid":    channelUUID.String(),
					"gateway": gateway,
					"src_num": srcNum,
					"dst_num": dstNum,
				},
				gateway,
			)
			enableT38 = false
			requestT38 = false
		} else if !policy.T38Decided {
			// Upstream gateway, no rule decided T.38: flip-flop probing
			pairAllowT38 := e.server.ShouldAllowT38ForPair(srcNum, dstNum, CallTypeSoftmodem, time.Now())
			if !pairAllowT38 {
				logf(logrus.InfoLevel,
					"Per-pair policy (non-bridge): disabling T.38 for %s → %s (flip-flop within TTL)",
					map[string]interface{}{
						"uuid":       channelUUID.String(),
						"src_num":    srcNum,
						"dst_num":    dstNum,
						"pair_ttl_s": PairStateTTL().Seconds(),
					},
					srcNum, dstNum,
				)
				enableT38 = false
				requestT38 = false
			} else {
				logf(logrus.InfoLevel,
					"Per-pair policy (non-bridge): allowing T.38 for %s → %s (first or flipped)",
					map[string]interface{}{
						"uuid":       channelUUID.String(),
						"src_num":    srcNum,
						"dst_num":    dstNum,
						"pair_ttl_s": PairStateTTL().Seconds(),
					},
					srcNum, dstNum,
				)
			}
		}
	}

	// --- Non-bridge (receive) path setup -------------------------------------
	filename := filepath.Join(gofaxlib.Config.Faxing.TempDir, fmt.Sprintf(tempFileFormat, channelUUID.String()))

	if !enableBridge {
		exec("set", fmt.Sprintf("fax_enable_t38=%t", enableT38), true)
		exec("set", fmt.Sprintf("fax_enable_t38_request=%t", requestT38), true)

		// Apply ECM / V.17 policy decisions for the receive path.
		if policy.UseECM != nil {
			exec("set", fmt.Sprintf("fax_use_ecm=%t", *policy.UseECM), true)
		}
		if policy.DisableV17 != nil && *policy.DisableV17 {
			exec("set", "fax_disable_v17=true", true)
		}

		logf(logrus.DebugLevel, "rxfax target file: %s", map[string]interface{}{"uuid": channelUUID.String()}, filename)

		if gofaxlib.Config.Faxing.AnswerAfter != 0 {
			exec("ring_ready", "", true)
			exec("sleep", strconv.FormatUint(gofaxlib.Config.Faxing.AnswerAfter, 10), true)
		}

		exec("answer", "", true)

		if gofaxlib.Config.Faxing.WaitTime != 0 {
			exec("playback", "silence_stream://"+strconv.FormatUint(gofaxlib.Config.Faxing.WaitTime, 10), true)
		}

		csi := gofaxlib.Config.FreeSwitch.Ident
		exec("set", fmt.Sprintf("fax_ident=%s", csi), true)
		exec("rxfax", filename, true)
		exec("hangup", "", true)
	}

	// --- Queue job routing / cleanup -----------------------------------------
	faxjob := &FaxJob{
		UUID:           channelUUID,
		CallUUID:       channelUUID, // the inbound leg's real session ID (== job UUID)
		CalleeNumber:   recipient,
		CallerIdNumber: cidNum,
		CallerIdName:   cidName,
		FileName:       filename,
		UseECM:         false, // default
		DisableV17:     false,
		SourceInfo: FaxSourceInfo{
			Timestamp:  time.Now(),
			SourceType: "gateway", // indicates FreeSWITCH source
			Source:     gateway,
			SourceID:   channelUUID.String(),
		},
		// T.38 decision tracking
		UsedT38:           enableT38,
		SoftmodemFallback: fallbackHit,
		AppliedPolicyIDs:  policy.AppliedRuleIDs,
	}

	if srcTenant, _ := e.server.getTenantByNumber(srcNum); srcTenant != nil {
		faxjob.SrcTenantID = srcTenant.ID
	} else if srcTenant, _ := e.server.getTenantByGateway(gateway); srcTenant != nil {
		// Caller number not registered to any tenant (e.g. an unregistered
		// caller ID on a per-tenant PBX trunk): the arrival gateway is the
		// tenant signal. Global upstream gateways match nothing here.
		faxjob.SrcTenantID = srcTenant.ID
	}
	if dstTenant, _ := e.server.getTenantByNumber(dstNum); dstTenant != nil {
		faxjob.DstTenantID = dstTenant.ID
	} else if enableBridge && bridgeGateway != "" && bridgeGateway != "upstream" {
		// Downstream bridge to a per-tenant PBX whose callee number isn't
		// registered: the bridge target gateway identifies the tenant.
		// (Upstream bridges keep the "upstream" placeholder here and have an
		// external destination by definition.)
		if dstTenant, _ := e.server.getTenantByGateway(bridgeGateway); dstTenant != nil {
			faxjob.DstTenantID = dstTenant.ID
		}
	}

	e.server.FaxTracker.Begin(faxjob)

	// Mark appropriate phase based on call type
	if enableBridge {
		e.server.FaxTracker.MarkBridging(faxjob.UUID, bridgeDirection, bridgeGateway)
	} else {
		e.server.FaxTracker.MarkReceiving(faxjob.UUID)
	}

	// --- Result tracking & event loop ----------------------------------------
	result := gofaxlib.NewFaxResult(channelUUID, e.server.LogManager, enableBridge)
	es := gofaxlib.NewEventStream(c)
	pages := result.TransferredPages

EventLoop:
	for {
		select {
		case ev := <-es.Events():
			if ev.Get("Content-Type") == "text/disconnect-notice" {
				logf(logrus.WarnLevel, "Received disconnect message", map[string]interface{}{"uuid": channelUUID.String(), "bridge": enableBridge})
				// keep loop; result handler may still need to finish/stamp
			} else if enableBridge && ev.Get("Unique-ID") != "" && ev.Get("Unique-ID") != channelUUID.String() {
				// Event for a bridge b-leg (upstream attempt legs are
				// subscribed pre-dial via their gateway tag; the answered
				// leg is also subscribed at CHANNEL_BRIDGE): feed the
				// per-leg T.38 harvester and record upstream gateway
				// attempts. B-leg events must never touch result or loop
				// control — the b-leg normally hangs up first, and its
				// CHANNEL_CALLSTATE HANGUP would otherwise end the loop
				// early with the wrong leg's hangup data.
				result.AddBridgeBLegEvent(ev)
				if ev.Get("Event-Name") == "CHANNEL_HANGUP" {
					if gw := ev.Get("Variable_" + bridgeGatewayTagVar); gw != "" {
						bridgeAttempts = append(bridgeAttempts, bridgeAttempt{Gateway: gw, HangupCause: ev.Get("Hangup-Cause")})
					}
				}
			} else {
				result.AddEvent(ev)

				// Once bridged, subscribe to the b-leg's events too so its
				// hangup variable dump (final SDP) reaches the per-leg T.38
				// harvester. ESL filters are ORed across filter commands,
				// so the a-leg filter stays intact.
				if enableBridge && bridgeBLegUUID == "" && ev.Get("Event-Name") == "CHANNEL_BRIDGE" {
					if bleg := ev.Get("Other-Leg-Unique-Id"); bleg != "" {
						bridgeBLegUUID = bleg
						send(fmt.Sprintf("filter Unique-ID %s", bleg))
					}
				}

				// Upstream-direction bridges dial ALL upstream gateways as a
				// failover list: learn which one actually answered. The gateway
				// tag (gofax_bridge_gw) is set on the b-leg(s), NOT on the a-leg
				// this connection is filtered to — so read it off the winning
				// b-leg directly: CHANNEL_BRIDGE carries Other-Leg-Unique-Id,
				// and the b-leg is alive and tagged at that moment (same
				// pattern as the outbound path, which reads the tag off the
				// originated gateway leg's own events). The exported a-leg
				// variable is kept as a zero-cost fast path.
				if bridgeDirection == "upstream" && bridgeGateway == "upstream" {
					gw := ev.Get("Variable_" + bridgeGatewayTagVar)
					if gw == "" && ev.Get("Event-Name") == "CHANNEL_BRIDGE" {
						if bLeg := ev.Get("Other-Leg-Unique-Id"); bLeg != "" {
							if resp, err := c.Send(fmt.Sprintf("api uuid_getvar %s %s", bLeg, bridgeGatewayTagVar)); err == nil {
								gw = strings.TrimSpace(resp.Body)
							}
						}
					}
					if gw != "" {
						logf(logrus.InfoLevel, "Upstream bridge answered via gateway %s",
							map[string]interface{}{"uuid": channelUUID.String(), "gateway": gw}, gw)
						bridgeGateway = gw
						e.server.FaxTracker.MarkBridging(faxjob.UUID, bridgeDirection, bridgeGateway)
					}
				}

				if result.HangupCause != "" {
					logf(logrus.DebugLevel, "Hangup cause observed: %s", map[string]interface{}{"uuid": channelUUID.String()}, result.HangupCause)
					c.Close()
					break EventLoop
				}

				// Page progress logging (throttled to change)
				if pages != result.TransferredPages {
					pages = result.TransferredPages
					logf(logrus.DebugLevel, "Transferred pages: %d", map[string]interface{}{"uuid": channelUUID.String()}, pages)
				}
			}

		case err := <-es.Errors():
			if err.Error() == "EOF" {
				logf(logrus.ErrorLevel, "Event socket client disconnected (EOF)", map[string]interface{}{"uuid": channelUUID.String(), "bridge": enableBridge})
			} else {
				logf(logrus.ErrorLevel, "Event stream error: %v", map[string]interface{}{"uuid": channelUUID.String(), "bridge": enableBridge}, err)
			}
			break EventLoop

		case <-e.killChan:
			logf(logrus.ErrorLevel, "Kill request received, destroying channel", map[string]interface{}{"uuid": channelUUID.String(), "bridge": enableBridge})
			_, _ = c.Send(fmt.Sprintf("api uuid_kill %v", channelUUID))
			c.Close()
			return
		}
	}

	bridgeEnd = time.Now()

	// Fallback gateway attribution for upstream bridges: if the winning b-leg's
	// gateway tag never surfaced on an event (e.g. CHANNEL_BRIDGE missed), ask
	// FreeSWITCH directly. Best effort — the channel may already be gone
	// (uuid_getvar answers -ERR, surfaced as an error), in which case the
	// "upstream" placeholder is kept.
	if enableBridge && bridgeDirection == "upstream" && bridgeGateway == "upstream" {
		if resp, err := c.Send(fmt.Sprintf("api uuid_getvar %s %s", channelUUID, bridgeGatewayTagVar)); err == nil {
			if gw := strings.TrimSpace(resp.Body); gw != "" {
				logf(logrus.InfoLevel, "Upstream bridge gateway resolved via uuid_getvar: %s",
					map[string]interface{}{"uuid": channelUUID.String(), "gateway": gw}, gw)
				bridgeGateway = gw
				e.server.FaxTracker.MarkBridging(faxjob.UUID, bridgeDirection, bridgeGateway)
			}
		}
	}

	// Failed upstream bridges never answered, so neither CHANNEL_BRIDGE nor
	// the export_vars/uuid_getvar fallbacks above ever fired. Attribute the
	// gateway whose response ended the call instead: the last attempted
	// tagged b-leg (its hangup cause is the call's final hangup cause).
	if enableBridge && bridgeDirection == "upstream" {
		if resolved := resolveUpstreamBridgeGateway(bridgeGateway, bridgeAttempts); resolved != bridgeGateway {
			bridgeGateway = resolved
			e.server.FaxTracker.MarkBridging(faxjob.UUID, bridgeDirection, bridgeGateway)
			logf(logrus.InfoLevel, "Upstream bridge gateway attributed from failed attempts: %s",
				map[string]interface{}{
					"uuid":     channelUUID.String(),
					"gateway":  bridgeGateway,
					"attempts": bridgeAttempts,
				}, bridgeGateway)
		}
	}

	// --- Feed the outcome into the fax policy engine -------------------------
	if !enableBridge {
		// Softmodem receive path: full telemetry is available, so the
		// auto-escalation ladder applies. The remote fax endpoint here is
		// the caller.
		if result.Success {
			e.server.LearnFaxPolicySuccess(srcNum)
		} else if qualifiesForLearning(result) {
			logf(logrus.WarnLevel,
				"Inbound fax failed with qualifying signature (negotiations=%d t38_status=%s), learning policy for %s",
				map[string]interface{}{
					"uuid":            channelUUID.String(),
					"negotiate_count": result.NegotiateCount,
					"t38_status":      result.T38Status,
					"hangup_cause":    result.HangupCause,
					"caller":          srcNum,
				},
				result.NegotiateCount, result.T38Status, srcNum,
			)
			e.server.LearnFaxPolicyFailure(srcNum, result)
		}
	} else if !result.Success && enableT38 && isT38NegotiationHangup(result.HangupCause) {
		// Bridged path: no fax telemetry, but a SIP-level negotiation failure
		// while T.38 was enabled is a strong signal for a bridge-scoped rule.
		remoteNum := dstNum
		if bridgeDirection == "downstream" {
			remoteNum = srcNum
		}
		e.server.LearnFaxPolicyBridgeFailure(remoteNum, result.HangupCause)
	}

	// --- Attach bridge metadata ----------------------------------------------
	if enableBridge && !bridgeStart.IsZero() && !bridgeEnd.IsZero() {
		faxjob.ConnTime = bridgeEnd.Sub(bridgeStart)
	}

	if enableBridge {
		faxjob.IsBridge = isBridge
		faxjob.BridgeDirection = bridgeDirection
		faxjob.BridgeGateway = bridgeGateway
		faxjob.BridgeStartTs = bridgeStart
		faxjob.BridgeEndTs = bridgeEnd
		faxjob.BridgeT38 = enableT38
	}

	faxjob.Result = result

	// --- Update per-pair T.38 flip-flop state --------------------------------
	if !enableBridge {
		now := time.Now()
		if !fallbackHit {
			e.server.UpdateT38PairState(srcNum, dstNum, CallTypeSoftmodem, enableT38, now)
		} else {
			logf(
				logrus.DebugLevel,
				"Skipping T.38 pair state update for non-bridge due to policy-forced T.38 off",
				map[string]interface{}{
					"uuid":    channelUUID.String(),
					"src_num": srcNum,
					"dst_num": dstNum,
				},
			)
		}
	}

	if enableBridge {
		now := time.Now()
		if !bridgeEnd.IsZero() {
			now = bridgeEnd
		}

		if !fallbackHit {
			// Only let non-fallback bridged calls influence flip-flop state.
			e.server.UpdateT38PairState(srcNum, dstNum, CallTypeBridge, faxjob.BridgeT38, now)
		} else {
			logf(
				logrus.DebugLevel,
				"Skipping T.38 pair state update due to policy-forced T.38 off",
				map[string]interface{}{
					"uuid":    channelUUID.String(),
					"src_num": srcNum,
					"dst_num": dstNum,
				},
			)
		}

		logf(logrus.InfoLevel, "Ended bridge", map[string]interface{}{"uuid": channelUUID.String(), "bridge": enableBridge})

		// Route bridged calls through the queue like any other job: the
		// router normalizes numbers/tenants, and processFax stores the
		// outcome and completes tracking. Bridged calls dispatch no
		// notifications (no fax file or real fax status exists), so
		// notify dispatch is fully suppressed downstream.
		faxjob.NotifyOnly = true
		e.server.FaxJobRouting <- faxjob
		return
	}

	// --- Non-bridge: route to the queue --------------------------------------
	level := logrus.InfoLevel

	if !result.Success {
		level = logrus.ErrorLevel
	}
	if !result.Success && result.TransferredPages == 0 {
		// Zero-page failed receptions (the losing leg of a
		// simultaneous-ring gateway pair, immediate hangups, non-fax
		// calls) go through the router + queue as notify-only jobs:
		// there is no usable content to deliver. The queue stores the
		// result, completes tracking, and removes the (empty) fax file.
		//
		// PARTIAL receptions (>=1 page transferred before the call
		// dropped or otherwise failed) are routed normally: endpoints
		// receive the partial content, while Result.Success stays false
		// so the job is tracked, stored and reported as failed.
		faxjob.NotifyOnly = true
	}
	e.server.FaxJobRouting <- faxjob

	logf(level, "Success: %v, Hangup Cause: %v, Result: %v",
		map[string]interface{}{"uuid": channelUUID.String(), "bridge": enableBridge},
		result.Success, result.HangupCause, result.ResultText)

	return
}
