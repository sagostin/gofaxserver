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
	"gofaxserver/gofaxlib"
	"time"

	"github.com/google/uuid"
)

// FaxJob contains everything FreeSWITCH needs to send a fax.
type FaxJob struct {
	// FreeSWITCH Channel UUID (generated when the job is created, or when we receive it)
	UUID     uuid.UUID `json:"uuid,omitempty"`
	CallUUID uuid.UUID `json:"call_uuid"`

	// track src / dst tenant id for correlation / read access to logs and such
	SrcTenantID uint `json:"src_tenant_id"`
	DstTenantID uint `json:"dst_tenant_id"`

	/*File string	`json:"file,omitempty"` // PDF or TIFF to send - will need to be converted to TIFF if PDF*/
	// FreeSwitch-specific information
	CalleeNumber   string `json:"number,omitempty"`       // Destination number
	CallerIdNumber string `json:"cidnum,omitempty"`       // Caller ID number
	CallerIdName   string `json:"cidname,omitempty"`      // Caller ID name
	FileName       string `json:"filename,omitempty"`     // TIFF file to send
	UseECM         bool   `json:"use_ecm,omitempty"`      // Use ECM (Error Correction Mode)
	DisableV17     bool   `json:"disable_v_17,omitempty"` // Disable V.17 (for lower baud rate)
	Identifier     string `json:"ident,omitempty"`        // Faxing ident
	Header         string `json:"header,omitempty"`       // Header (e.g., sender company name)

	Endpoints  []*Endpoint         `json:"endpoints,omitempty"` // List of endpoints and such
	Result     *gofaxlib.FaxResult `json:"result,omitempty"`
	SourceInfo FaxSourceInfo       `json:"fax_source_info,omitempty"` // Routing information for the fax

	// Gateway is the FreeSWITCH gateway the call actually went out on. Set
	// explicitly for per-endpoint sends; captured from the winning leg's
	// channel variable for fan-out/failover dialstrings.
	Gateway string `json:"gateway,omitempty"`

	// These fields may be updated later in the process:
	NPages     int           `json:"npages,omitempty"`     // number of pages sent
	DataFormat string        `json:"dataformat,omitempty"` // encoding or data format for the fax
	SignalRate int           `json:"signalrate,omitempty"` // signal rate (transfer rate)
	CSI        string        `json:"csi,omitempty"`        // remote Caller Station Identification
	Status     string        `json:"status,omitempty"`     // current status (e.g., "Dialing", "Completed", etc.)
	Returned   string        `json:"returned,omitempty"`   // returned result code (e.g., SendDone, SendRetry, SendFailed)
	TotDials   int           `json:"totdials"`             // total attempted calls (as an int)
	NDials     int           `json:"ndials"`               // consecutive failed call attempts
	TotTries   int           `json:"tottries"`             // total answered or attempted calls
	JobTime    time.Duration `json:"jobtime,omitempty"`
	ConnTime   time.Duration `json:"conntime,omitempty"`
	Ts         time.Time     `json:"ts"` // timestamp of the job

	// bridge metadata
	IsBridge        bool
	BridgeDirection string
	BridgeGateway   string
	BridgeStartTs   time.Time
	BridgeEndTs     time.Time
	BridgeT38       bool
	SoftmodemSrc    bool
	SoftmodemDst    bool

	// T.38 decision tracking (for all call types)
	UsedT38           bool `json:"used_t38"`           // T.38 armed per policy decision (intent — observed negotiation is Result.T38Status, or Result.BridgeALegT38/BridgeBLegT38 for bridged calls)
	SoftmodemFallback bool `json:"softmodem_fallback"` // was softmodem fallback override active

	// Fax policy engine tracking
	ForceT38Off      bool   `json:"force_t38_off,omitempty"`      // retry-chain escalation: force T.38 off for this attempt
	AppliedPolicyIDs []uint `json:"applied_policy_ids,omitempty"` // fax policy rules applied to this call

	// NotifyOnly marks jobs routed through the queue purely for notification
	// dispatch (zero-page failed inbound receptions, bridged calls). The
	// router still performs its normal number transformation / tenant
	// resolution, but processFax skips endpoint delivery and only runs the
	// notify tail — keeping one notify path for all job types instead of
	// ad-hoc dispatch scattered across call sites. PARTIAL receptions
	// (failed with >=1 page transferred) are NOT notify-only: endpoints
	// receive the partial content while the job stays marked failed.
	NotifyOnly bool `json:"notify_only,omitempty"`

	// Recovered marks a received fax put back on the queue at startup (see
	// recovery.go). Its reception leg is already stored and its numbers are
	// already transformed.
	Recovered bool `json:"recovered,omitempty"`
}

type FaxSourceInfo struct {
	Timestamp  time.Time `json:"timestamp"`
	SourceType string    `json:"source_type,omitempty"` // the source of the message, could be a carrier, or a webhook, etc, or gateway
	Source     string    `json:"source,omitempty"`      // name of gateway, or webhook api key id or something
	SourceID   string    `json:"source_id,omitempty"`   // id of the source, could be the carrier id, or the webhook id, or uuid of channel id
}
