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
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/sirupsen/logrus"

	"gofaxserver/gofaxlib"
)

// Startup recovery of received faxes.
//
// The queue lives in memory, so stopping the server loses every fax that was
// received but not yet delivered. Two things survive: the TIFF in temp_dir,
// which processFax removes only once a job is finished, and the "reception"
// leg in the database. A file whose job has a reception and no successful
// delivery is therefore unfinished work, and is put back on the queue.
//
// Calls belong to FreeSWITCH and outlive gofaxserver, so a fax can go through
// with nobody listening. FreeSWITCH therefore notes each success itself, and
// recovery reads that note before sending again. Webhook,
// portal and email deliveries have no such note: one that completes in the
// instant before the server dies can be delivered twice (the portal ignores
// repeats). That is preferred over losing it.
//
// Only receptions are recovered. Outbound submissions are not re-sent.

// maxRecoveryAttempts bounds how many startups may retry one fax, so that a
// document that crashes the server cannot do so forever.
const maxRecoveryAttempts = 3

// recoveryPoll is how often to check whether FreeSWITCH is reachable and has
// finished the call. A variable so tests can shorten it.
var recoveryPoll = 15 * time.Second

// recoveryMarker is a sidecar file whose size counts recovery attempts. It
// shares the "fax_" prefix, so the janitor cleans up any left behind.
func recoveryMarker(faxFile string) string { return faxFile + ".recovery" }

// claimRecovery counts one attempt and reports whether it is allowed.
func claimRecovery(faxFile string) (bool, error) {
	f, err := os.OpenFile(recoveryMarker(faxFile), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return false, err
	}
	if info.Size() >= maxRecoveryAttempts {
		return false, nil
	}
	_, err = f.Write([]byte{'.'})
	return err == nil, err
}

// faxFileJobID extracts the job UUID from a fax_<uuid>.tiff file name.
func faxFileJobID(name string) (uuid.UUID, bool) {
	s, ok := strings.CutPrefix(name, "fax_")
	if !ok {
		return uuid.Nil, false
	}
	if s, ok = strings.CutSuffix(s, ".tiff"); !ok || len(s) != 36 {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(s)
	return id, err == nil
}

// jobFromLegs rebuilds the job for a stranded fax from its stored legs. It
// returns nil when there is nothing to recover: no reception, no pages, or
// some endpoint already has the fax.
func jobFromLegs(legs []FaxJobResult, faxFile string) (*FaxJob, error) {
	var rec *FaxJobResult
	for i := range legs {
		switch legs[i].ResultType {
		case "reception":
			if rec == nil {
				rec = &legs[i]
			}
		case "transmission", "delivery":
			if legs[i].Success {
				return nil, nil
			}
		}
	}
	if rec == nil || rec.TransferredPages == 0 {
		return nil, nil
	}

	job := &FaxJob{
		UUID:              rec.JobUUID,
		CallUUID:          rec.CallUUID,
		SrcTenantID:       rec.SrcTenantID,
		DstTenantID:       rec.DstTenantID,
		CalleeNumber:      rec.CalleeNumber,
		CallerIdNumber:    rec.CallerIdNumber,
		CallerIdName:      rec.CallerIdName,
		FileName:          faxFile,
		UseECM:            rec.UseECM,
		DisableV17:        rec.DisableV17,
		Identifier:        rec.Identifier,
		Header:            rec.Header,
		UsedT38:           rec.UsedT38,
		SoftmodemFallback: rec.SoftmodemFallback,
		Recovered:         true,
		Result: &gofaxlib.FaxResult{
			UUID:             rec.CallUUID,
			HangupCause:      rec.HangupCause,
			TotalPages:       rec.TotalPages,
			TransferredPages: rec.TransferredPages,
			Ecm:              rec.ECM,
			EcmRequested:     rec.EcmRequested,
			RemoteID:         rec.RemoteID,
			LocalID:          rec.LocalID,
			ResultCode:       rec.ResultCode,
			ResultText:       rec.ResultText,
			Success:          rec.Success,
			TransferRate:     rec.TransferRate,
			NegotiateCount:   rec.NegotiateCount,
			T38Status:        rec.T38Status,
			V17Disabled:      rec.V17Disabled,
		},
	}
	if rec.Ts != nil {
		job.Ts = *rec.Ts
	}
	if rec.StartTs != nil {
		job.Result.StartTs = *rec.StartTs
	}
	if rec.EndTs != nil {
		job.Result.EndTs = *rec.EndTs
	}
	// The source decides routing, so never guess it.
	if err := json.Unmarshal([]byte(rec.SourceInfo), &job.SourceInfo); err != nil {
		return nil, fmt.Errorf("unreadable source info: %w", err)
	}
	return job, nil
}

// findStrandedFaxes lists received faxes the previous run did not finish.
// It must run before the event socket starts, so that faxes arriving now
// can't be mistaken for stranded ones.
func (s *Server) findStrandedFaxes() []*FaxJob {
	dir := gofaxlib.Config.Faxing.TempDir
	if dir == "" || s.DB == nil {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			s.logRecovery(logrus.ErrorLevel, "cannot list temp_dir: "+err.Error(), nil)
		}
		return nil
	}
	var jobs []*FaxJob
	for _, e := range entries {
		id, ok := faxFileJobID(e.Name())
		if !ok || !e.Type().IsRegular() {
			continue
		}
		file := filepath.Join(dir, e.Name())
		fields := map[string]interface{}{"uuid": id.String(), "file": file}

		var legs []FaxJobResult
		if err := s.DB.Where("job_uuid = ?", id).Order("created_at ASC").Find(&legs).Error; err != nil {
			s.logRecovery(logrus.ErrorLevel, "cannot look up fax: "+err.Error(), fields)
			continue
		}
		job, err := jobFromLegs(legs, file)
		if err != nil {
			s.logRecovery(logrus.ErrorLevel, "cannot recover fax: "+err.Error(), fields)
			continue
		}
		if job != nil {
			jobs = append(jobs, job)
		}
	}
	return jobs
}

// isReceivedFax reports whether the job came in as a call, as opposed to
// being submitted through the portal or API.
func isReceivedFax(f *FaxJob) bool {
	return f.SourceInfo.SourceType == "gateway" && !f.IsBridge
}

// sentRealm is the FreeSWITCH mod_db realm that notes, by job, which gateway a
// received fax was successfully sent through ("sent:<gateway>").
const sentRealm = "gofax_sent"

// recordSentHook is run by FreeSWITCH when an outbound fax succeeds. It can't
// contain channel variables (FreeSWITCH rejects them in a dialstring), so the
// gateway is only named when there is a single candidate.
func recordSentHook(jobID uuid.UUID, gateways []string) string {
	gateway := ""
	if len(gateways) == 1 {
		gateway = gateways[0]
	}
	return fmt.Sprintf("db insert/%s/%s/sent:%s", sentRealm, jobID, gateway)
}

// lookupSent reads FreeSWITCH's note. Any problem counts as "not sent".
func lookupSent(jobID uuid.UUID, api func(string) (string, error)) (gateway string, sent bool) {
	out, err := api(fmt.Sprintf("db select/%s/%s", sentRealm, jobID))
	if err != nil {
		return "", false
	}
	return strings.CutPrefix(strings.TrimSpace(out), "sent:")
}

// forgetSent drops FreeSWITCH's note for a finished job, after leaving time
// for FreeSWITCH to write it. Best effort: a leftover note is harmless.
func forgetSent(jobID uuid.UUID) {
	time.Sleep(30 * time.Second)
	_, _ = fsAPI(fmt.Sprintf("db delete/%s/%s", sentRealm, jobID))
}

// sentLeg is the transmission leg for a call that succeeded unobserved.
func sentLeg(job *FaxJob, gateway string) *FaxJob {
	leg := *job
	leg.CallUUID = uuid.New()
	leg.Gateway = gateway
	leg.Endpoints = []*Endpoint{{EndpointType: "gateway", Endpoint: gateway}}
	leg.Status = "sent"
	leg.TotDials = 1
	leg.Result = &gofaxlib.FaxResult{
		UUID: leg.CallUUID, Success: true, EndTs: time.Now(),
		TransferredPages: job.Result.TransferredPages, TotalPages: job.Result.TransferredPages,
		ResultText: "OK (finished while gofaxserver was restarting)",
	}
	return &leg
}

// recoverFaxes puts stranded faxes back on the queue.
func (s *Server) recoverFaxes(jobs []*FaxJob) {
	for _, job := range jobs {
		go func() {
			fields := map[string]interface{}{
				"uuid": job.UUID.String(), "callee": job.CalleeNumber,
				"pages": job.Result.TransferredPages, "file": job.FileName,
			}
			// FreeSWITCH may still be starting, or may still be sending this
			// fax if only gofaxserver was restarted.
			waitForCall(job.UUID, fsAPI, func(reason string) {
				s.logRecovery(logrus.InfoLevel, "waiting to recover fax: "+reason, fields)
			})
			if gateway, sent := lookupSent(job.UUID, fsAPI); sent {
				s.logRecovery(logrus.InfoLevel, "fax was sent while gofaxserver was down; recording it", fields)
				s.Queue.QueueFaxResult <- QueueFaxResult{Job: sentLeg(job, gateway)}
				job.NotifyOnly = true // delivered: only notifications are left
				s.FaxJobRouting <- job
				return
			}
			ok, err := claimRecovery(job.FileName)
			if err != nil {
				s.logRecovery(logrus.ErrorLevel, "cannot record recovery attempt; not recovering fax: "+err.Error(), fields)
				return
			}
			if !ok {
				s.logRecovery(logrus.ErrorLevel, fmt.Sprintf("giving up on fax after %d recovery attempts", maxRecoveryAttempts), fields)
				return
			}
			s.logRecovery(logrus.WarnLevel, "recovering received fax that was never delivered", fields)
			s.FaxJobRouting <- job
		}()
	}
}

// waitForCall blocks until FreeSWITCH answers and has no call for the job
// (outbound calls use the job's UUID as their channel UUID). waiting is called
// when the reason for waiting changes.
func waitForCall(jobID uuid.UUID, api func(string) (string, error), waiting func(string)) {
	last := ""
	for {
		out, err := api("uuid_exists " + jobID.String())
		reason := ""
		switch {
		case err != nil:
			reason = "FreeSWITCH is not reachable"
		case strings.TrimSpace(out) == "true":
			reason = "FreeSWITCH is still sending it"
		default:
			return
		}
		if reason != last {
			waiting(reason)
			last = reason
		}
		time.Sleep(recoveryPoll)
	}
}

func (s *Server) logRecovery(level logrus.Level, msg string, fields map[string]interface{}) {
	s.LogManager.SendLog(s.LogManager.BuildLog("Recovery", msg, level, fields))
}
