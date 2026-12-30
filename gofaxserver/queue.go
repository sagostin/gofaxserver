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
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"gofaxserver/gofaxlib"
	"io"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/sirupsen/logrus"
)

// QueueFaxResult holds the result of a fax send attempt for a specific endpoint group.
type QueueFaxResult struct {
	Job *FaxJob `json:"job"`
	Err error   `json:"error,omitempty"`
}

// Queue represents a fax job processing queue.
type Queue struct {
	Queue          chan *FaxJob
	server         *Server
	QueueFaxResult chan QueueFaxResult
}

// NewQueue creates a new Queue.
func NewQueue(s *Server) *Queue {
	return &Queue{
		Queue:          make(chan *FaxJob),
		QueueFaxResult: make(chan QueueFaxResult),
		server:         s,
	}
}

// Start pulls fax jobs from the Queue and processes each asynchronously.
func (q *Queue) Start() {
	go q.startQueueResults()
	for {
		fax := <-q.Queue
		go q.processFax(fax)
	}
}

type FaxJobWithFile struct {
	FaxJob
	FileData string `json:"file_data"`

	// Call-outcome metadata of the pre-queue leg (the inbound reception).
	// Delivery consumers (webhooks, portal inbox) use these to flag
	// PARTIAL receptions: the call failed (success=false) but produced
	// usable content (partial=true) that is being delivered anyway.
	// Blank for outbound (submission) jobs.
	CallSuccess     bool   `json:"call_success"`
	CallPartial     bool   `json:"call_partial,omitempty"`
	CallTotalPages  uint   `json:"call_total_pages,omitempty"`
	CallHangupCause string `json:"call_hangup_cause,omitempty"`
	CallResultText  string `json:"call_result_text,omitempty"`
}

// sortLadderPriorities returns the priorities in escalation order: ascending,
// with 999 always last.
//
// 999 is the router's synthetic "fall back to every upstream gateway" level
// (see router.go), so it must never preempt a real configured priority. It is
// kept last even though it is numerically smaller than priorities like 1000+.
//
// Pure function so the ladder ordering is unit-testable without a queue.
func sortLadderPriorities(byPriority map[uint][]*Endpoint) []uint {
	prios := make([]uint, 0, len(byPriority))
	for p := range byPriority {
		prios = append(prios, p)
	}
	sort.Slice(prios, func(i, j int) bool {
		a, b := prios[i], prios[j]
		switch {
		case a == 999 && b != 999:
			return false
		case b == 999 && a != 999:
			return true
		default:
			return a < b
		}
	})
	return prios
}

// helper: detect "global upstream gateway" group (keep list intact)
func isGlobalUpstreamGatewayGroup(group []*Endpoint) bool {
	if len(group) == 0 {
		return false
	}
	for _, ep := range group {
		if !(strings.EqualFold(ep.Type, "global") &&
			ep.TypeID == 0 &&
			strings.EqualFold(ep.EndpointType, "gateway")) {
			return false
		}
	}
	return true
}

func (q *Queue) processFax(f *FaxJob) {
	// Ensure fax is tracked in the FaxTracker (may already be tracked from inbound)
	q.server.FaxTracker.Begin(f)

	// The job has been dequeued: flip its submission (intake) leg from
	// "queued" to "processed". No-op for inbound/bridge jobs.
	q.markSubmissionProcessed(f.UUID)

	// Ensure the tracker is marked complete exactly once, on any exit path.
	var completeOnce sync.Once
	complete := func(reason string) {
		completeOnce.Do(func() {
			q.server.FaxTracker.Complete(f.UUID)
			q.server.LogManager.SendLog(q.server.LogManager.BuildLog(
				"Queue", "fax job marked complete",
				logrus.InfoLevel,
				map[string]interface{}{"uuid": f.UUID.String(), "reason": reason},
			))
		})
	}
	// Safety net in case we return anywhere without an explicit reason.
	defer complete("function-exit")

	// ----------------- Build the global priority ladder
	//
	// Endpoints are ordered by priority ACROSS endpoint types, so a lower
	// priority number always wins regardless of kind. Every endpoint at a
	// given priority is attempted (in parallel), and the ladder escalates to
	// the next priority only when EVERY endpoint at the current one failed.
	//
	// This is what makes an email endpoint usable as a failover step:
	//   gateway@0, gateway@1, email@2 -> email fires only after both gateways
	//                                    rejected
	//   email@0, email@1              -> primary, then secondary on failure
	//   email@0, email@0              -> both fire
	//
	// Previously endpoints were grouped by TYPE first and each type ran in its
	// own goroutine, so priorities only ordered endpoints within a type and no
	// type could ever act as a catch-all for another.
	byPriority := make(map[uint][]*Endpoint, 4)
	for _, ep := range f.Endpoints {
		byPriority[ep.Priority] = append(byPriority[ep.Priority], ep)
	}

	// ----------------- Thread-safe results snapshots for later notifications
	notifyFaxResults := NotifyFaxResults{
		Results: make(map[string]*FaxJob),
		FaxJob:  f,
	}
	var resultsMu sync.Mutex
	sendResult := func(ff *FaxJob) {
		// async fan-out (non-blocking channel assumed)
		q.QueueFaxResult <- QueueFaxResult{Job: ff}

		// snapshot with lock
		copyFax := *ff
		resultsMu.Lock()
		notifyFaxResults.Results[ff.CallUUID.String()] = &copyFax
		resultsMu.Unlock()
	}

	// snapshotCallOutcome records the job's PRE-QUEUE call outcome — the
	// inbound reception from a gateway, or a bridged call's result — into the
	// notify results, so reports and emails show the actual CALL result
	// (pages, hangup cause, result text) instead of only internal delivery
	// attempts (e.g. a portal POST returning "status 201"). Delivery and
	// transmission attempts are snapshotted separately via sendResult.
	// Synthetic enqueue placeholders (webhook/API submissions) are skipped.
	snapshotCallOutcome := func() {
		if f.Result == nil || isPlaceholderResult(f) {
			return
		}
		label := "reception"
		if f.IsBridge {
			label = "bridge"
		}
		copyFax := *f
		if copyFax.CallUUID == uuid.Nil {
			copyFax.CallUUID = f.UUID // report shows the real channel ID
		}
		// Synthetic endpoint purely for the report's type column
		// ("success (reception)" / "success (bridge)").
		copyFax.Endpoints = []*Endpoint{{EndpointType: label}}
		resultsMu.Lock()
		notifyFaxResults.Results[copyFax.CallUUID.String()] = &copyFax
		resultsMu.Unlock()
	}

	// ----------------- Retry config (safe defaults)
	maxAttempts := 3
	if s := gofaxlib.Config.Faxing.RetryAttempts; s != "" {
		if rMax, err := strconv.Atoi(s); err == nil && rMax > 0 {
			maxAttempts = rMax
		}
	}
	baseDelay := time.Minute
	if d, err := ParseDuration(gofaxlib.Config.Faxing.RetryDelay); err == nil && d > 0 {
		baseDelay = d
	}
	maxDelay := 60 * time.Second

	// ----------------- Small utilities (logging & stamping)
	logAttempt := func(level logrus.Level, msg string, fields map[string]interface{}) {
		q.server.LogManager.SendLog(q.server.LogManager.BuildLog("Queue", msg, level, fields))
	}

	// ----------------- Notify-only jobs skip endpoint delivery entirely
	// Zero-page failed inbound receptions and bridged calls are routed
	// through the queue purely for notification dispatch: no delivery is
	// attempted (there is no usable content). PARTIAL receptions (failed
	// with >=1 page) are NOT notify-only — they deliver the partial
	// content to endpoints while remaining marked failed.
	// The router's progress tick already queued this job's result for
	// storage, so this must NOT sendResult — that would store a duplicate
	// row. The outcome is recorded for the notify report by the
	// snapshotCallOutcome call below.
	if f.NotifyOnly {
		if f.IsBridge && f.Result != nil && !f.Result.Success && f.Result.HangupCause == "NORMAL_CLEARING" {
			// Mirror the storeQueueFaxResult inference so portal payloads and
			// failure-only notify types see the real bridge outcome.
			f.Result.Success = true
			if f.Result.ResultText == "" {
				f.Result.ResultText = "Bridge completed"
			}
		}
		f.Endpoints = nil
		byPriority = map[uint][]*Endpoint{}
		logAttempt(logrus.InfoLevel, "notify-only job: skipping endpoint delivery, dispatching notifications only", map[string]interface{}{
			"uuid": f.UUID.String(), "is_bridge": f.IsBridge,
		})
	}

	// Record the pre-queue call outcome (inbound reception / bridged call)
	// for the notify report. No-op for outbound jobs carrying the synthetic
	// enqueue placeholder.
	snapshotCallOutcome()

	stampAndSend := func(ff *FaxJob, start time.Time, success bool, humanStatus string) {
		if ff.Result == nil {
			ff.Result = &gofaxlib.FaxResult{}
		}
		ff.Result.UUID = ff.CallUUID
		ff.Result.Success = success
		ff.Result.StartTs = start
		ff.Result.EndTs = time.Now()

		// The per-attempt copy inherits the job's intake placeholder status
		// ("WEBHOOK"). Treat it as unset so this leg records a real status
		// instead of the enqueue marker.
		if ff.Status == placeholderHangupCause {
			ff.Status = ""
		}
		// Never clobber a more specific status the attempt already produced:
		// SendFax records the underlying event-client error there, and
		// overwriting it with the generic "send error" is what left failed
		// legs with no usable reason (surfacing as "FAILED (unknown error)"
		// in notify emails).
		if humanStatus != "" && ff.Status == "" {
			ff.Status = humanStatus
		}
		// Seed ResultText so the notify email, portal status push and report
		// PDF have a reason to show. A caller that set a specific ResultText
		// before calling keeps it.
		if ff.Result.ResultText == "" && humanStatus != "" {
			ff.Result.ResultText = humanStatus
		}
		sendResult(ff)
	}

	// retryWithBackoff runs fn up to maxAttempts with exponential backoff + jitter.
	retryWithBackoff := func(ctx context.Context, maxAttempts int, base, max time.Duration, fn func(attempt int) (ok bool, retriable bool)) (ok bool) {
		delay := base
		for attempt := 1; attempt <= maxAttempts; attempt++ {
			if ctx.Err() != nil {
				return false
			}
			ok, retriable := fn(attempt)
			if ok {
				return true
			}
			if !retriable || attempt == maxAttempts {
				return false
			}
			// ±10% jitter
			jit := time.Duration(rand.Int63n(int64(delay)/5)) - delay/10
			sleep := delay + jit
			if sleep > max {
				sleep = max
			}
			// Show "waiting" in tracker and sleep, respecting ctx
			q.server.FaxTracker.MarkWaiting(f.UUID)
			select {
			case <-time.After(sleep):
			case <-ctx.Done():
				return false
			}
			delay *= 2
			if delay > max {
				delay = max
			}
		}
		return false
	}

	// helpers to avoid nil derefs in logs
	safeResultText := func(ff *FaxJob) string {
		if ff != nil && ff.Result != nil {
			return ff.Result.ResultText
		}
		return ""
	}
	safeHangup := func(ff *FaxJob) string {
		if ff != nil && ff.Result != nil {
			return ff.Result.HangupCause
		}
		return ""
	}
	endpointBriefOr := func(ep *Endpoint, fallback string) (epType, epLabel, epVal string) {
		if ep == nil {
			return "unknown", "unknown", fallback
		}
		return endpointBrief(ep)
	}

	// ----------------- Delivery units: one closure per endpoint kind
	//
	// Each closure attempts ONE endpoint (or one collapsed gateway batch) and
	// reports whether it succeeded. They are independent so the ladder below
	// can run every endpoint at a priority level concurrently.

	// Normalize numbers and resolve the bridge decision once for the whole job
	// instead of once per priority group.
	srcNum := q.server.Dialplan().ApplyTransformationRules(f.CallerIdNumber)
	dstNum := q.server.Dialplan().ApplyTransformationRules(f.CalleeNumber)
	_, enableBridge := q.server.Router.detectAndRouteToBridge(dstNum, srcNum, f.SourceInfo.Source)

	// docTotal is the document's page count recorded at intake (see
	// handleDocumentUpload). It rides the job's result — including the
	// placeholder for outbound submissions — so it is available even when no
	// call ever connected.
	//
	// Delivery legs (webhook / portal / email) transport the document
	// atomically: there is no per-page fax negotiation, so a successful
	// delivery transfers every page and a failed one transfers none.
	var docTotal uint
	if f.Result != nil {
		docTotal = f.Result.TotalPages
	}

	// snapshotNotifyResults deep-copies the notify results collected so far so
	// a report can be generated without racing the concurrent sendResult
	// writers from sibling endpoints at the same priority level.
	snapshotNotifyResults := func() NotifyFaxResults {
		resultsMu.Lock()
		defer resultsMu.Unlock()
		snap := NotifyFaxResults{
			Results:           make(map[string]*FaxJob, len(notifyFaxResults.Results)),
			FaxJob:            f,
			AllAttemptsFailed: notifyFaxResults.AllAttemptsFailed,
		}
		for k, v := range notifyFaxResults.Results {
			cp := *v
			snap.Results[k] = &cp
		}
		return snap
	}

	// deliverGatewayBatch runs the global-upstream FreeSWITCH fan-out as a
	// SINGLE unit. FreeSWITCH dials every upstream as one comma-separated
	// failover dialstring, so this must never be split into per-gateway
	// attempts — doing so would lose FreeSWITCH's native failover ordering.
	deliverGatewayBatch := func(prio uint, group []*Endpoint) bool {
		gws := make([]string, 0, len(group))
		for _, e := range group {
			gws = append(gws, gatewayLabel(e))
		}
		logAttempt(logrus.InfoLevel, "processing gateway group", map[string]interface{}{
			"uuid":           f.UUID.String(),
			"priority":       prio,
			"group_size":     len(group),
			"gateways":       gws,
			"endpoint_type":  "gateway",
			"max_attempts":   maxAttempts,
			"base_delay_sec": int(baseDelay.Seconds()),
		})

		ff := *f
		ff.Result = &gofaxlib.FaxResult{}

		logAttempt(logrus.InfoLevel, "gateway strategy: global-batch (FS fan-out/failover)",
			map[string]interface{}{"uuid": f.UUID.String(), "priority": prio, "group_size": len(ff.Endpoints)})

		agg := &Endpoint{
			Type:         "global",
			EndpointType: "gateway",
			Endpoint:     strings.Join(q.server.Upstreams(), ","),
		}
		epTy, epLbl, epVal := endpointBrief(agg)

		// One-shot ONLY when bridge is ENABLED
		oneShot := enableBridge

		sendOnce := func(attempt int) (bool, bool) {
			escalateRetryChain(&ff, attempt)
			ff.Result = &gofaxlib.FaxResult{}
			ff.CallUUID = uuid.New()
			q.server.FaxTracker.SetCall(f.UUID, ff.CallUUID)
			q.server.FaxTracker.MarkAttempt(f.UUID, ff.CallUUID, attempt, maxAttempts, prio, epTy, epLbl, epVal)

			// Register the call as in-flight so a maintenance drain waits for
			// it. Track (not Admit): this job was accepted before any drain,
			// so its retries must still run.
			if q.server.Drain != nil {
				q.server.Drain.Track()
				defer q.server.Drain.End()
			}

			start := time.Now()
			returned, err := q.server.FsSocket.SendFax(&ff)
			elapsed := time.Since(start)

			if err != nil {
				retri := (returned == SendRetry)
				level := map[bool]logrus.Level{true: logrus.WarnLevel, false: logrus.ErrorLevel}[retri]
				logAttempt(level, "fax send error (gateway global-batch)", map[string]interface{}{
					"uuid":       f.UUID.String(),
					"call_uuid":  ff.CallUUID.String(),
					"priority":   prio,
					"attempt":    attempt,
					"elapsed_ms": int(elapsed.Milliseconds()),
					"error":      err.Error(),
					"returned":   fmt.Sprintf("%v", returned),
					"retriable":  retri,
				})
				if !retri && ff.Result != nil && ff.Result.HangupCause == "" {
					ff.Result.HangupCause = ff.Status
				}
				// Persist the real reason. err is otherwise only logged, which
				// left the leg — and the notify email built from it — with
				// nothing to show but "unknown error".
				if ff.Result != nil && ff.Result.ResultText == "" {
					ff.Result.ResultText = err.Error()
				}
				stampAndSend(&ff, start, false, "send error")
				return false, retri
			}

			if ff.Result != nil && ff.Result.Success {
				logAttempt(logrus.InfoLevel, "fax sent successfully (gateway global-batch)", map[string]interface{}{
					"uuid":       f.UUID.String(),
					"call_uuid":  ff.CallUUID.String(),
					"priority":   prio,
					"attempt":    attempt,
					"elapsed_ms": int(elapsed.Milliseconds()),
				})
				stampAndSend(&ff, start, true, "")
				return true, false
			}

			logAttempt(logrus.WarnLevel, "fax failed (gateway global-batch explicit failure)", map[string]interface{}{
				"uuid":         f.UUID.String(),
				"call_uuid":    ff.CallUUID.String(),
				"priority":     prio,
				"attempt":      attempt,
				"elapsed_ms":   int(elapsed.Milliseconds()),
				"result_text":  safeResultText(&ff),
				"hangup_cause": safeHangup(&ff),
			})
			stampAndSend(&ff, start, false, "gateway failure")
			return false, true
		}

		var ok bool
		if oneShot {
			ok, _ = sendOnce(-1) // single shot when bridge is enabled
		} else {
			ok = retryWithBackoff(context.Background(), maxAttempts, baseDelay, maxDelay, func(attempt int) (bool, bool) {
				return sendOnce(attempt)
			})
		}
		if !ok {
			logAttempt(logrus.ErrorLevel, "gateway global-batch group exhausted without success",
				map[string]interface{}{"uuid": f.UUID.String(), "priority": prio, "group_size": len(group)})
		}
		return ok
	}

	// deliverGateway transmits through one gateway endpoint, with retries.
	deliverGateway := func(prio uint, ep *Endpoint) bool {
		logAttempt(logrus.InfoLevel, "gateway strategy: per-endpoint (split & track individually)",
			map[string]interface{}{"uuid": f.UUID.String(), "priority": prio, "endpoint": endpointSummary(ep)})

		ff := *f
		ff.Endpoints = []*Endpoint{ep}
		ff.Result = &gofaxlib.FaxResult{}
		// Single-gateway dialstring: the gateway used is known up-front (no
		// fan-out ambiguity to resolve from events).
		ff.Gateway = gatewayLabel(ep)

		epTy, epLbl, epVal := endpointBrief(ep)
		logAttempt(logrus.InfoLevel, "processing single gateway endpoint", map[string]interface{}{
			"uuid":     f.UUID.String(),
			"priority": prio,
			"endpoint": endpointSummary(ep),
		})

		sendOne := func(attempt int) (bool, bool) {
			escalateRetryChain(&ff, attempt)
			ff.Result = &gofaxlib.FaxResult{}
			ff.CallUUID = uuid.New()
			q.server.FaxTracker.SetCall(f.UUID, ff.CallUUID)
			q.server.FaxTracker.MarkAttempt(f.UUID, ff.CallUUID, attempt, maxAttempts, prio, epTy, epLbl, epVal)

			// See deliverGatewayBatch: register the call so a drain waits.
			if q.server.Drain != nil {
				q.server.Drain.Track()
				defer q.server.Drain.End()
			}

			start := time.Now()
			returned, err := q.server.FsSocket.SendFax(&ff)
			elapsed := time.Since(start)

			if err != nil {
				retri := (returned == SendRetry)
				level := map[bool]logrus.Level{true: logrus.WarnLevel, false: logrus.ErrorLevel}[retri]
				logAttempt(level, "fax send error (gateway single)", map[string]interface{}{
					"uuid":       f.UUID.String(),
					"call_uuid":  ff.CallUUID.String(),
					"priority":   prio,
					"attempt":    attempt,
					"elapsed_ms": int(elapsed.Milliseconds()),
					"error":      err.Error(),
					"returned":   fmt.Sprintf("%v", returned),
					"retriable":  retri,
				})
				if !retri && ff.Result != nil && ff.Result.HangupCause == "" {
					ff.Result.HangupCause = ff.Status
				}
				// Persist the real reason — see deliverGatewayBatch.
				if ff.Result != nil && ff.Result.ResultText == "" {
					ff.Result.ResultText = err.Error()
				}
				stampAndSend(&ff, start, false, "send error")
				return false, retri
			}

			if ff.Result != nil && ff.Result.Success {
				logAttempt(logrus.InfoLevel, "fax sent successfully (gateway single)", map[string]interface{}{
					"uuid":       f.UUID.String(),
					"call_uuid":  ff.CallUUID.String(),
					"priority":   prio,
					"attempt":    attempt,
					"elapsed_ms": int(elapsed.Milliseconds()),
				})
				stampAndSend(&ff, start, true, "")
				return true, false
			}

			logAttempt(logrus.WarnLevel, "fax failed (gateway single explicit failure)", map[string]interface{}{
				"uuid":         f.UUID.String(),
				"call_uuid":    ff.CallUUID.String(),
				"priority":     prio,
				"attempt":      attempt,
				"elapsed_ms":   int(elapsed.Milliseconds()),
				"result_text":  safeResultText(&ff),
				"hangup_cause": safeHangup(&ff),
			})
			stampAndSend(&ff, start, false, "gateway failure")
			return false, true
		}

		ok := retryWithBackoff(context.Background(), maxAttempts, baseDelay, maxDelay, func(attempt int) (bool, bool) {
			return sendOne(attempt)
		})
		if !ok {
			logAttempt(logrus.ErrorLevel, "endpoint exhausted without success", map[string]interface{}{
				"uuid":     f.UUID.String(),
				"priority": prio,
				"endpoint": endpointSummary(ep),
			})
		}
		return ok
	}

	// deliverHTTP POSTs the fax to a webhook or portal endpoint, with retries.
	// "portal" endpoints use the exact same payload/retry semantics as
	// webhooks; only the URL (derived from portal.url + the endpoint's
	// service-account username) and an optional pre-shared X-API-Key differ.
	deliverHTTP := func(prio uint, ep *Endpoint, epType string) bool {
		portalBase := strings.TrimRight(gofaxlib.Config.Portal.URL, "/")
		if epType == "portal" && portalBase == "" {
			logAttempt(logrus.ErrorLevel, "portal endpoint encountered but portal.url is not configured", map[string]interface{}{
				"uuid": f.UUID.String(), "priority": prio, "endpoint": endpointSummary(ep),
			})
			// not retriable (configuration issue)
			return false
		}
		resolveURL := func() string {
			if epType == "portal" {
				return portalBase + "/portal/api/inbound/" + ep.Endpoint
			}
			return ep.Endpoint
		}

		// Prepare the payload for this endpoint. Previously this was done once
		// per priority group; each endpoint is now its own parallel unit, so
		// each gets its own conversion and its own uniquely-named temp file —
		// tiffToPdf derives its output path from the input, so concurrent
		// conversions of one TIFF would otherwise clobber each other.
		unitID := uuid.New().String()
		var (
			webhookPDFPath string
			webhookFileB64 string
			fileSHA256     string
			fileSize       int64
		)
		{
			start := time.Now()
			pdf, err := tiffToPdfTo(f.FileName, filepath.Join(gofaxlib.Config.Faxing.TempDir,
				fmt.Sprintf("endpoint_%s_%s.pdf", epType, unitID)))
			if err != nil {
				logAttempt(logrus.ErrorLevel, "failed to convert tiff to pdf", map[string]interface{}{
					"uuid": f.UUID.String(), "source_file": f.FileName, "error": err.Error(),
				})
			} else {
				webhookPDFPath = pdf
				if b, rErr := os.ReadFile(pdf); rErr != nil {
					logAttempt(logrus.ErrorLevel, "failed to read fax file for "+epType, map[string]interface{}{
						"uuid": f.UUID.String(), "pdf_path": pdf, "error": rErr.Error(),
					})
				} else {
					fileSize = int64(len(b))
					sum := sha256.Sum256(b)
					fileSHA256 = hex.EncodeToString(sum[:])
					webhookFileB64 = base64.StdEncoding.EncodeToString(b)
					logAttempt(logrus.InfoLevel, epType+" payload prepared", map[string]interface{}{
						"uuid":       f.UUID.String(),
						"pdf_path":   webhookPDFPath,
						"file_bytes": fileSize,
						"file_kb":    fileSize / 1024,
						"sha256":     fileSHA256,
						"elapsed_ms": int(time.Since(start).Milliseconds()),
					})
				}
			}
			if webhookPDFPath != "" {
				defer func(path string) { _ = os.Remove(path) }(webhookPDFPath)
			}
		}

		isRetriableStatus := func(code int) bool {
			switch {
			case code == http.StatusRequestTimeout, code == http.StatusTooManyRequests:
				return true
			case code >= 500 && code <= 599:
				return true
			default:
				return false
			}
		}

		ff := *f
		ff.Endpoints = []*Endpoint{ep}
		ff.Result = &gofaxlib.FaxResult{}
		// Carry the pre-queue call outcome's page count (the inbound reception)
		// in the delivery payload: consumers like the portal inbox need the
		// reception's pages, not the blank delivery-attempt result that
		// replaces ff.Result above.
		payload := FaxJobWithFile{FaxJob: ff, FileData: webhookFileB64}
		// The document's page count is known at intake even for outbound
		// submissions, where it rides the placeholder result — so always carry
		// it. Gating this on !isPlaceholderResult dropped it for every portal
		// submission, leaving the receiving inbox with zero pages.
		payload.CallTotalPages = docTotal
		ff.NPages = int(docTotal)
		payload.FaxJob = ff
		// The CALL outcome fields are meaningless for an outbound submission
		// (no pre-queue call), so they stay gated on a real call result.
		if f.Result != nil && !isPlaceholderResult(f) {
			ff.NPages = int(f.Result.TransferredPages)
			payload.FaxJob = ff
			payload.CallSuccess = f.Result.Success
			payload.CallPartial = !f.Result.Success && f.Result.TransferredPages > 0
			payload.CallTotalPages = f.Result.TotalPages
			payload.CallHangupCause = f.Result.HangupCause
			payload.CallResultText = f.Result.ResultText
		}

		epTy, epLbl, epVal := endpointBriefOr(ep, epType)

		sendWebhookOnce := func(attempt int) (bool, bool) {
			start := time.Now()

			if webhookPDFPath == "" || webhookFileB64 == "" {
				logAttempt(logrus.ErrorLevel, epType+" payload not prepared", map[string]interface{}{
					"uuid": f.UUID.String(), "endpoint": endpointSummary(ep), "attempt": attempt,
				})
				stampAndSend(&ff, start, false, epType+" payload not prepared")
				return false, false
			}

			// Build body. Refresh the embedded job copy each attempt (ff's
			// Result/CallUUID are re-stamped per attempt below); only the
			// call-outcome metadata is fixed at build time.
			payload.FaxJob = ff
			body, mErr := json.Marshal(payload)
			if mErr != nil {
				logAttempt(logrus.ErrorLevel, "failed to marshal "+epType+" payload", map[string]interface{}{
					"uuid": f.UUID.String(), "endpoint": endpointSummary(ep), "attempt": attempt, "error": mErr.Error(),
				})
				stampAndSend(&ff, start, false, "marshal error")
				return false, false
			}

			// Track attempt (updates tracker each try)
			ff.Result = &gofaxlib.FaxResult{}
			// The document total is known regardless of outcome, so a failed
			// delivery still reports how many pages were never delivered.
			ff.Result.TotalPages = docTotal
			ff.CallUUID = uuid.New()
			q.server.FaxTracker.SetCall(f.UUID, ff.CallUUID)
			q.server.FaxTracker.MarkAttempt(f.UUID, ff.CallUUID, attempt, maxAttempts, prio, epTy, epLbl, epVal)

			// Request w/ per-try timeout
			tryCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()

			req, rErr := http.NewRequestWithContext(tryCtx, http.MethodPost, resolveURL(), bytes.NewReader(body))
			if rErr != nil {
				logAttempt(logrus.ErrorLevel, "error creating "+epType+" request", map[string]interface{}{
					"uuid": f.UUID.String(), "endpoint": endpointSummary(ep), "attempt": attempt, "error": rErr.Error(),
				})
				stampAndSend(&ff, start, false, "request creation error")
				return false, false
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Fax-UUID", ff.UUID.String())
			req.Header.Set("X-Call-UUID", ff.CallUUID.String())
			req.Header.Set("X-Attempt", strconv.Itoa(attempt))
			req.Header.Set("X-File-Bytes", strconv.FormatInt(fileSize, 10))
			req.Header.Set("X-File-SHA256", fileSHA256)
			if epType == "portal" && gofaxlib.Config.Portal.APIKey != "" {
				req.Header.Set("X-API-Key", gofaxlib.Config.Portal.APIKey)
			}

			client := &http.Client{
				Timeout: 10 * time.Second,
				Transport: &http.Transport{
					Proxy:               http.ProxyFromEnvironment,
					MaxIdleConns:        100,
					MaxIdleConnsPerHost: 10,
					IdleConnTimeout:     90 * time.Second,
				},
				CheckRedirect: func(req *http.Request, via []*http.Request) error {
					return http.ErrUseLastResponse
				},
			}

			resp, sErr := client.Do(req)
			elapsed := time.Since(start)
			if sErr != nil {
				logAttempt(logrus.ErrorLevel, epType+" send error", map[string]interface{}{
					"uuid":       f.UUID.String(),
					"call_uuid":  ff.CallUUID.String(),
					"endpoint":   endpointSummary(ep),
					"attempt":    attempt,
					"elapsed_ms": int(elapsed.Milliseconds()),
					"error":      sErr.Error(),
					"file_kb":    fileSize / 1024,
					"payload_kb": len(body) / 1024,
				})
				// Persist the transport error so the leg carries a reason.
				ff.Result.ResultText = sErr.Error()
				stampAndSend(&ff, start, false, epType+" request error")
				return false, true // likely retriable network error
			}
			defer resp.Body.Close()

			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				logAttempt(logrus.InfoLevel, epType+" delivered", map[string]interface{}{
					"uuid":       f.UUID.String(),
					"call_uuid":  ff.CallUUID.String(),
					"endpoint":   endpointSummary(ep),
					"attempt":    attempt,
					"elapsed_ms": int(elapsed.Milliseconds()),
					"status":     resp.StatusCode,
					"file_kb":    fileSize / 1024,
					"payload_kb": len(body) / 1024,
				})
				// Document transport is atomic: a 2xx means every page of the
				// document was delivered.
				ff.Result.TransferredPages = docTotal
				stampAndSend(&ff, start, true, fmt.Sprintf("status %d", resp.StatusCode))
				return true, false
			}

			// non-2xx: capture small response
			const maxErrBody = 1024
			limited := io.LimitReader(resp.Body, maxErrBody)
			respSnippet, _ := io.ReadAll(limited)

			retri := isRetriableStatus(resp.StatusCode)
			level := map[bool]logrus.Level{true: logrus.WarnLevel, false: logrus.ErrorLevel}[retri]
			logAttempt(level, epType+" non-2xx response", map[string]interface{}{
				"uuid":       f.UUID.String(),
				"call_uuid":  ff.CallUUID.String(),
				"endpoint":   endpointSummary(ep),
				"attempt":    attempt,
				"elapsed_ms": int(elapsed.Milliseconds()),
				"status":     resp.StatusCode,
				"retriable":  retri,
				"resp_body":  string(respSnippet),
				"file_kb":    fileSize / 1024,
				"payload_kb": len(body) / 1024,
			})
			// Persist the real reason; the transport error text is otherwise
			// only logged and the leg renders as "unknown error".
			if snippet := strings.TrimSpace(string(respSnippet)); snippet != "" {
				ff.Result.ResultText = fmt.Sprintf("status %d: %s", resp.StatusCode, snippet)
			}
			stampAndSend(&ff, start, false, fmt.Sprintf("status %d", resp.StatusCode))
			return false, retri
		}

		ok := retryWithBackoff(context.Background(), maxAttempts, baseDelay, maxDelay, sendWebhookOnce)
		if !ok {
			logAttempt(logrus.ErrorLevel, epType+" endpoint exhausted without success", map[string]interface{}{
				"uuid":     f.UUID.String(),
				"endpoint": endpointSummary(ep),
				"attempts": maxAttempts,
			})
		}
		return ok
	}

	// deliverEmail emails the fax (report PDF + full fax PDF) to the
	// endpoint's recipients.
	//
	// Deliberately SINGLE-ATTEMPT: SendEmailWithAttachment cannot distinguish a
	// connection failure before DATA from a timeout after the server already
	// accepted the message, so retrying risks sending the customer a duplicate
	// fax. A failure is recorded as a delivery leg and the ladder escalates.
	deliverEmail := func(prio uint, ep *Endpoint) bool {
		recipients := splitEmailRecipients(ep.Endpoint)
		if len(recipients) == 0 {
			logAttempt(logrus.ErrorLevel, "email endpoint has no recipients", map[string]interface{}{
				"uuid": f.UUID.String(), "priority": prio, "endpoint": endpointSummary(ep),
			})
			return false
		}

		ff := *f
		ff.Endpoints = []*Endpoint{ep}
		ff.Result = &gofaxlib.FaxResult{}
		// The document total is known regardless of outcome.
		ff.Result.TotalPages = docTotal
		ff.CallUUID = uuid.New()

		epTy, epLbl, epVal := endpointBrief(ep)
		q.server.FaxTracker.SetCall(f.UUID, ff.CallUUID)
		q.server.FaxTracker.MarkAttempt(f.UUID, ff.CallUUID, 1, 1, prio, epTy, epLbl, epVal)

		start := time.Now()

		// Report PDF: generated from a snapshot of the legs recorded so far.
		// Because the ladder is sequential by level, an email at a higher
		// priority number sees every prior level's attempts. The path is
		// per-attempt so parallel email endpoints at the same priority cannot
		// clobber each other.
		snap := snapshotNotifyResults()
		reportPath := filepath.Join(gofaxlib.Config.Faxing.TempDir,
			fmt.Sprintf("endpoint_email_%s_%s.pdf", f.UUID.String(), ff.CallUUID.String()))
		report, err := snap.GenerateFaxResultsPDFTo(reportPath)
		if err != nil {
			logAttempt(logrus.ErrorLevel, "email endpoint: failed to build report pdf", map[string]interface{}{
				"uuid": f.UUID.String(), "endpoint": endpointSummary(ep), "error": err.Error(),
			})
			stampAndSend(&ff, start, false, "report generation error")
			return false
		}
		defer func(p string) { _ = os.Remove(p) }(report)

		attachments := []string{report}

		// Full fax PDF, to a unique path so parallel email endpoints at the
		// same priority do not share (and race on) one output file. A
		// conversion failure (partial TIFF from a failed reception, or no local
		// file at all) must not kill the delivery — fall back to report-only,
		// matching email_full notify behaviour.
		faxPDFPath := filepath.Join(gofaxlib.Config.Faxing.TempDir,
			fmt.Sprintf("endpoint_email_fax_%s.pdf", ff.CallUUID.String()))
		if pdf, convErr := tiffToPdfTo(f.FileName, faxPDFPath); convErr != nil {
			logAttempt(logrus.ErrorLevel, "email endpoint: failed to convert tiff to pdf; sending report-only", map[string]interface{}{
				"uuid": f.UUID.String(), "endpoint": endpointSummary(ep), "file": f.FileName, "error": convErr.Error(),
			})
		} else {
			attachments = append(attachments, pdf)
			defer func(p string) { _ = os.Remove(p) }(pdf)
		}

		subject, body := snap.emailSubjectBody("email_full")
		if err := SendEmailWithAttachment(subject, ep.Endpoint, body, attachments); err != nil {
			logAttempt(logrus.ErrorLevel, "email endpoint delivery failed", map[string]interface{}{
				"uuid":       f.UUID.String(),
				"call_uuid":  ff.CallUUID.String(),
				"endpoint":   endpointSummary(ep),
				"priority":   prio,
				"recipients": recipients,
				"elapsed_ms": int(time.Since(start).Milliseconds()),
				"error":      err.Error(),
			})
			// Persist the SMTP error so the leg carries a reason.
			ff.Result.ResultText = err.Error()
			stampAndSend(&ff, start, false, "email send error")
			return false
		}

		logAttempt(logrus.InfoLevel, "email endpoint delivered", map[string]interface{}{
			"uuid":       f.UUID.String(),
			"call_uuid":  ff.CallUUID.String(),
			"endpoint":   endpointSummary(ep),
			"priority":   prio,
			"recipients": recipients,
			"elapsed_ms": int(time.Since(start).Milliseconds()),
		})
		// Document transport is atomic: a successful send delivered every page.
		ff.Result.TransferredPages = docTotal
		stampAndSend(&ff, start, true, "email sent")
		return true
	}

	// ----------------- Walk the priority ladder
	//
	// Every endpoint at a level is attempted; escalation happens only when the
	// whole level failed.
	for _, prio := range sortLadderPriorities(byPriority) {
		group := byPriority[prio]
		if len(group) == 0 {
			continue
		}

		okFlags := make([]bool, len(group))

		if isGlobalUpstreamGatewayGroup(group) {
			// One unit: FreeSWITCH owns the per-gateway failover.
			okFlags[0] = deliverGatewayBatch(prio, group)
		} else {
			var levelWg sync.WaitGroup
			for i, ep := range group {
				i, ep := i, ep // capture for the goroutine
				levelWg.Add(1)
				go func() {
					defer levelWg.Done()
					switch ep.EndpointType {
					case "gateway":
						okFlags[i] = deliverGateway(prio, ep)
					case "webhook", "portal":
						okFlags[i] = deliverHTTP(prio, ep, ep.EndpointType)
					case "email":
						okFlags[i] = deliverEmail(prio, ep)
					default:
						logAttempt(logrus.WarnLevel, "unknown endpoint type (skipping endpoint)", map[string]interface{}{
							"uuid": f.UUID.String(), "endpoint_type": ep.EndpointType,
							"priority": prio, "endpoint": endpointSummary(ep),
						})
						okFlags[i] = false
					}
				}()
			}
			// Wait for the whole level before deciding: same-priority endpoints
			// all fire, so an early success must not abandon in-flight siblings.
			levelWg.Wait()
		}

		levelOK := false
		for _, ok := range okFlags {
			if ok {
				levelOK = true
				break
			}
		}

		if levelOK {
			logAttempt(logrus.InfoLevel, "priority level succeeded; stopping escalation", map[string]interface{}{
				"uuid": f.UUID.String(), "priority": prio, "endpoints": len(group),
			})
			break
		}

		// A failure while shutting down says nothing about the endpoint. Keep
		// the file, so the next start picks this fax up again.
		if q.server.stopping.Load() && isReceivedFax(f) {
			logAttempt(logrus.WarnLevel, "shutting down; leaving received fax for recovery at next start", map[string]interface{}{
				"uuid": f.UUID.String(), "priority": prio,
			})
			complete("shutdown")
			return
		}

		logAttempt(logrus.WarnLevel, "priority level exhausted; escalating", map[string]interface{}{
			"uuid": f.UUID.String(), "priority": prio, "endpoints": len(group),
		})
	}

	// Determine if all attempts failed for notify purposes
	// (email_full_failure gating).
	notifyFaxResults.AllAttemptsFailed = computeAllAttemptsFailed(f, notifyFaxResults.Results)

	// ----------------- Build first-page preview & notify destinations
	defer func(path string) {
		if f.Recovered {
			_ = os.Remove(recoveryMarker(path))
		}
		if isReceivedFax(f) && (!f.NotifyOnly || f.Recovered) {
			go forgetSent(f.UUID)
		}
		// IsNotExist is tolerated: bridged (notify-only) jobs never produced
		// a local fax file.
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			q.server.LogManager.SendLog(q.server.LogManager.BuildLog(
				"Queue", "failed to remove fax file", logrus.ErrorLevel,
				map[string]interface{}{"uuid": f.UUID.String(), "file": path},
			))
		}
	}(f.FileName)

	var fpTiff string
	if _, statErr := os.Stat(f.FileName); os.IsNotExist(statErr) {
		// No local fax file (failed reception with zero pages, bridged
		// call) — nothing to preview; this is expected, not an error.
		logAttempt(logrus.InfoLevel, "no fax file; dispatching notifications without first-page preview", map[string]interface{}{
			"uuid": f.UUID.String(), "file": f.FileName,
		})
	} else if tiff, tiffErr := firstPageTiff(f.UUID.String(), f.FileName); tiffErr != nil {
		// Preview generation must NEVER suppress notifications — only
		// webhook_form delivery uses the preview file. Historically this
		// early-returned and silently killed all notify dispatch (email,
		// portal push, webhooks) whenever ImageMagick was unavailable or
		// misconfigured.
		logAttempt(logrus.ErrorLevel, "failed to build first-page preview; dispatching notifications without it", map[string]interface{}{
			"uuid": f.UUID.String(), "file": f.FileName, "error": tiffErr.Error(),
		})
	} else {
		fpTiff = tiff
		defer func(path string) {
			if err := os.Remove(path); err != nil {
				q.server.LogManager.SendLog(q.server.LogManager.BuildLog(
					"Queue", "failed to remove first page fax file", logrus.ErrorLevel,
					map[string]interface{}{"uuid": f.UUID.String(), "file": path},
				))
			}
		}(fpTiff)
	}

	// Zero-page failed receptions (the losing leg of a simultaneous-ring
	// gateway pair, immediate hangups, non-fax calls) carry no usable content
	// and are pure noise as notifications — the outcome is still stored and
	// the temp files cleaned up, but nothing is dispatched. PARTIAL
	// receptions (≥1 page transferred before the failure) are not
	// notify-only: they deliver to endpoints above AND notify here.
	if f.NotifyOnly && !f.IsBridge && f.Result != nil && !f.Result.Success && f.Result.TransferredPages == 0 {
		logAttempt(logrus.InfoLevel, "zero-page failed reception; skipping notify dispatch", map[string]interface{}{
			"uuid": f.UUID.String(), "hangup_cause": f.Result.HangupCause,
		})
		complete("zero-page-failed-reception")
		return
	}

	notifyDestinations, err := q.processNotifyDestinations(f)
	if err != nil {
		complete("notify-destinations-error")
		fmt.Println("Error processing notify destinations:", err)
		return
	}

	q.processNotifyDestinationsAsync(notifyFaxResults, notifyDestinations, fpTiff)

	// Mark complete AFTER notifications are dispatched
	complete("notify-dispatched")
}

// computeAllAttemptsFailed reports whether the job's outcome is a total
// failure, for notify purposes (email_full_failure gating). For inbound
// receptions (gateway-sourced, non-bridge) the pre-queue CALL outcome is
// authoritative: a partial reception that delivered successfully to
// endpoints is still a failed call, so delivery-leg successes must not
// clear the flag. Outbound jobs have no call-outcome leg, so any
// successful attempt clears it (previous behavior for all job types).
// Pure function so it is unit-testable without a queue.
func computeAllAttemptsFailed(f *FaxJob, results map[string]*FaxJob) bool {
	if f != nil && f.Result != nil && !f.IsBridge &&
		f.SourceInfo.SourceType == "gateway" && !isPlaceholderResult(f) {
		return !f.Result.Success
	}
	for _, attempt := range results {
		if attempt.Result != nil && attempt.Result.Success {
			return false
		}
	}
	return true
}

// Summarize a single endpoint for logs.
func endpointSummary(ep *Endpoint) string {
	return fmt.Sprintf("id=%d type=%s type_id=%d ep_type=%s endpoint=%s prio=%d bridge=%t",
		ep.ID, ep.Type, ep.TypeID, ep.EndpointType, ep.Endpoint, ep.Priority, ep.Bridge)
}

// Extract a stable gateway label for log lists (strip :IP if present).
func gatewayLabel(ep *Endpoint) string {
	if ep == nil {
		return ""
	}
	parts := strings.SplitN(ep.Endpoint, ":", 2)
	return parts[0]
}

func endpointBrief(ep *Endpoint) (etype, label, value string) {
	if ep == nil {
		return "", "", ""
	}
	return ep.EndpointType, ep.Type, ep.Endpoint
}
