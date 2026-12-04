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
	"net/http"
	"strconv"
	"time"

	"github.com/kataras/iris/v12"
	"github.com/sirupsen/logrus"
)

// Admin handlers for the maintenance drain. See drain.go for semantics.
//
// Typical maintenance window:
//
//	POST /admin/drain                 # refuse new calls
//	GET  /admin/drain?wait=300        # block until in-flight calls finish
//	... perform maintenance ...
//	POST /admin/drain/release         # resume
//
// Draining never drops a call. The only call-destroying operation remains
// POST /admin/freeswitch/profile/restart, which is gated behind confirm=true.

// handleStartDrain begins refusing new calls. In-flight calls continue.
func (s *Server) handleStartDrain(ctx iris.Context) {
	wasDraining := s.Drain.Draining()
	s.Drain.Start()
	if !wasDraining {
		s.LogManager.SendLog(s.LogManager.BuildLog(
			"Drain",
			"drain started: new inbound calls and outbound submissions are refused; in-flight calls continue",
			logrus.WarnLevel,
			map[string]interface{}{"in_flight": s.Drain.InFlight()},
		))
	}
	ctx.JSON(s.Drain.Status(s.FaxTracker.ActiveCount(), 0))
}

// handleReleaseDrain stops refusing new calls.
func (s *Server) handleReleaseDrain(ctx iris.Context) {
	wasDraining := s.Drain.Draining()
	s.Drain.Release()
	if wasDraining {
		s.LogManager.SendLog(s.LogManager.BuildLog(
			"Drain",
			"drain released: new calls are admitted again",
			logrus.InfoLevel,
			map[string]interface{}{"in_flight": s.Drain.InFlight()},
		))
	}
	ctx.JSON(s.Drain.Status(s.FaxTracker.ActiveCount(), 0))
}

// handleDrainStatus reports drain state.
//
// ?wait=<seconds> blocks until no call is in flight or the timeout elapses,
// reporting the outcome in "drained". Use it to sequence a maintenance window
// without polling. A wait of 0 (the default) returns immediately.
func (s *Server) handleDrainStatus(ctx iris.Context) {
	var wait time.Duration
	if raw := ctx.URLParam("wait"); raw != "" {
		secs, err := strconv.Atoi(raw)
		if err != nil || secs < 0 {
			ctx.StatusCode(http.StatusBadRequest)
			ctx.JSON(iris.Map{"error": "wait must be a non-negative number of seconds"})
			return
		}
		// Cap the block so a stuck call cannot hold an HTTP connection open
		// indefinitely; callers can re-issue to keep waiting.
		if secs > 3600 {
			secs = 3600
		}
		wait = time.Duration(secs) * time.Second
	}
	ctx.JSON(s.Drain.Status(s.FaxTracker.ActiveCount(), wait))
}
