<script lang="ts">
// FaxLeg is one call leg / attempt of a fax job — mirrors gofaxserver's
// fax_job_results row as returned by the portal's /admin/fax-results
// (grouped legs) and /admin/inbox/{id}/attempts endpoints.
export interface FaxLeg {
  id: number
  call_uuid: string
  result_type: string // reception | bridge | transmission | delivery | submission | notify
  attempt_number: number
  endpoint_type: string
  // Which configured endpoint produced this leg. Matters for failover ladders:
  // several endpoints of the same kind can sit at different priorities, and
  // the endpoint VALUE (an email address / webhook URL) is not exposed here.
  endpoint_id?: number
  gateway: string // actual FS gateway used (transmission: winning gw; reception/bridge: arrival gw)
  success: boolean
  transferred_pages: number
  total_pages: number
  hangup_cause: string
  result_text: string
  t38_status: string
  used_t38: boolean
  // Per-leg T.38 confirmation on bridged legs, harvested from each leg's
  // final SDP at hangup: '' = not confirmed, 'negotiated' = T.38 proven on
  // that leg. used_t38 alone is only the policy decision (T.38 armed).
  bridge_t38_a_leg?: string // arrival leg (the gateway side)
  bridge_t38_b_leg?: string // bridged/outbound leg (the bridge_gateway side)
  is_bridge: boolean
  bridge_direction: string
  bridge_gateway: string
  signal_rate: number
  transfer_rate: number
  remote_id: string
  status: string
  start_ts: string | null
  end_ts: string | null
  created_at: string
  ecm?: boolean
  ecm_requested?: boolean
  v17_disabled?: boolean
  local_id?: string
  // Session completion metadata (last-page stats + remote station info)
  bad_rows?: number
  longest_bad_row_run?: number
  encoding?: number
  encoding_name?: string
  image_size?: number
  image_resolution?: string
  file_image_resolution?: string
  image_pixel_size?: string
  file_image_pixel_size?: string
  remote_country?: string
  remote_vendor?: string
  remote_model?: string
  trace_file?: string
}
</script>

<script setup lang="ts">
import { ref } from 'vue'

defineProps<{ legs: FaxLeg[] }>()

// Expanded legs, keyed by row id.
const open = ref<Record<number, boolean>>({})
const copied = ref('')

function toggle(id: number) {
  open.value[id] = !open.value[id]
}

async function copyUuid(u: string) {
  if (!u) return
  try {
    await navigator.clipboard.writeText(u)
    copied.value = u
    setTimeout(() => { if (copied.value === u) copied.value = '' }, 1500)
  } catch { /* clipboard unavailable */ }
}

function fmtWhen(ts: string | null): string {
  return ts ? new Date(ts).toLocaleString() : '—'
}

function duration(start: string | null, end: string | null): string {
  if (!start || !end) return ''
  const ms = new Date(end).getTime() - new Date(start).getTime()
  if (isNaN(ms) || ms < 0) return ''
  if (ms < 1000) return `${ms} ms`
  const s = ms / 1000
  if (s < 60) return `${s.toFixed(s < 10 ? 1 : 0)} s`
  const m = Math.floor(s / 60)
  return `${m} m ${Math.round(s % 60)} s`
}

function fmtRate(l: FaxLeg): string {
  const r = l.transfer_rate || l.signal_rate
  return r ? `${r.toLocaleString()} bps` : ''
}

function fmtPages(l: FaxLeg): string {
  // Submission (intake) legs never transmit: total_pages is the converted
  // document's page count from intake — render it without a misleading
  // "0/N" transferred component.
  if (l.result_type === 'submission') {
    return l.total_pages ? `${l.total_pages} pages` : ''
  }
  if (!l.transferred_pages && !l.total_pages) return ''
  // The transferred/total ratio is only meaningful on transmission legs:
  // the total describes OUR document, so it answers "did every page cross
  // before the call terminated?". Inbound legs (reception/bridge/delivery)
  // can never know the sender's intended page count — SpanDSP's total there
  // is just the locally written pages — so a ratio would fake completeness
  // (a 3-of-10 partial receive would render "3/3"). Bare count only.
  if (l.result_type !== 'transmission') {
    return l.transferred_pages ? `${l.transferred_pages} pages` : ''
  }
  return `${l.transferred_pages}/${l.total_pages || '?'} pages`
}

// submissionMarker is the internal placeholder value gofaxserver stamps on
// submission (intake) legs — not a real hangup cause or outcome.
const submissionMarker = 'WEBHOOK'

// notifyBadge maps a notify leg's dispatch outcome (status: sent | failed |
// skipped) onto a badge class — a skipped receipt (e.g. email_full_failure
// with any successful attempt) is not a failure.
function notifyBadge(l: FaxLeg): string {
  if (l.status === 'skipped') return 'skipped'
  return l.success ? 'success' : 'failed'
}

// bridgePath renders both ends of a bridged call: arrival gateway → outbound
// gateway (direction). l.gateway is the arrival/source gateway (where the call
// came in), l.bridge_gateway the gateway the bridge dialed out on.
function bridgePath(l: FaxLeg): string {
  const arrival = l.gateway || '—'
  const outbound = l.bridge_gateway || '—'
  const dir = l.bridge_direction || 'bridge'
  return `${arrival} → ${outbound} (${dir})`
}

// isRescaled reports whether spandsp downscaled the page image to fit the
// receiver's negotiated capabilities (fax_enable_image_resizing): the file's
// resolution or pixel size differs from what was actually put on the wire.
function isRescaled(l: FaxLeg): boolean {
  if (l.file_image_resolution && l.image_resolution && l.file_image_resolution !== l.image_resolution) return true
  if (l.file_image_pixel_size && l.image_pixel_size && l.file_image_pixel_size !== l.image_pixel_size) return true
  return false
}

// rescaledDetail renders the file → negotiated transition for the badge/row.
function rescaledDetail(l: FaxLeg): string {
  if (l.file_image_resolution && l.image_resolution && l.file_image_resolution !== l.image_resolution) {
    return `file ${l.file_image_resolution} → sent ${l.image_resolution}`
  }
  return `file ${l.file_image_pixel_size} → sent ${l.image_pixel_size}`
}

// summary assembles the one-line fact list for a leg, skipping empty fields.
function summary(l: FaxLeg): string {
  const facts: string[] = []
  if (l.is_bridge) {
    facts.push(bridgePath(l))
  } else if (l.gateway) {
    facts.push(`via ${l.gateway}`)
  } else if (l.endpoint_type) {
    // Include the endpoint id so failover legs are distinguishable — with a
    // priority ladder, two endpoints of the same kind can both appear.
    facts.push(l.endpoint_id ? `endpoint ${l.endpoint_type} #${l.endpoint_id}` : `endpoint ${l.endpoint_type}`)
  }
  const pages = fmtPages(l)
  if (pages) facts.push(pages)
  const rate = fmtRate(l)
  if (rate) facts.push(rate)
  if (l.encoding_name) facts.push(l.encoding_name)
  if (l.bad_rows) facts.push(`${l.bad_rows} bad rows`)
  if (isRescaled(l)) facts.push('rescaled')
  // T.38: confirmed negotiation beats intent. t38_status comes from the
  // spandsp fax session (softmodem/transmission legs); bridged legs carry
  // per-leg SDP confirmation instead (bridge_t38_a_leg / bridge_t38_b_leg).
  // used_t38 alone only means T.38 was armed per policy, so it renders as
  // "enabled", never as proof of use.
  if (l.t38_status) {
    facts.push(`T.38 ${l.t38_status}`)
  } else {
    const negotiated: string[] = []
    if (l.bridge_t38_a_leg === 'negotiated') negotiated.push('arrival leg')
    if (l.bridge_t38_b_leg === 'negotiated') negotiated.push('bridge leg')
    if (negotiated.length) facts.push(`T.38 negotiated (${negotiated.join(' + ')})`)
    else if (l.used_t38) facts.push('T.38 enabled')
  }
  if (l.hangup_cause && l.hangup_cause !== submissionMarker) facts.push(l.hangup_cause)
  if (l.result_text && l.result_text !== l.hangup_cause) facts.push(l.result_text)
  if (l.status && l.status !== l.result_text && l.status !== submissionMarker) facts.push(l.status)
  return facts.join(' · ')
}

// detailRows builds the expanded key/value grid, omitting empty fields.
function detailRows(l: FaxLeg): { k: string; v: string; copy?: string }[] {
  const rows: { k: string; v: string; copy?: string }[] = []
  if (l.call_uuid) rows.push({ k: 'Call UUID', v: l.call_uuid, copy: l.call_uuid })
  if (l.is_bridge) {
    rows.push({ k: 'Bridge', v: bridgePath(l) })
    rows.push({ k: 'Outbound gateway', v: l.bridge_gateway || '—' })
  } else if (l.endpoint_type) {
    rows.push({ k: 'Endpoint', v: l.endpoint_type })
  }
  if (l.endpoint_id) rows.push({ k: 'Endpoint ID', v: `#${l.endpoint_id}` })
  if (l.gateway) {
    const label = l.result_type === 'reception' || l.result_type === 'bridge' ? 'Arrival gateway' : 'Gateway'
    rows.push({ k: label, v: l.gateway })
  }
  const pages = fmtPages(l)
  if (pages) rows.push({ k: 'Pages', v: pages })
  const rate = fmtRate(l)
  if (rate) rows.push({ k: 'Rate', v: rate })
  if (l.is_bridge) {
    // Per-leg T.38: 'negotiated' is confirmed from the leg's final SDP;
    // 'enabled' is the policy decision on the leg gofax armed (downstream
    // bridges arm the arrival leg, upstream bridges arm the bridge leg).
    if (l.used_t38 || l.bridge_t38_a_leg || l.bridge_t38_b_leg) {
      const armed = l.bridge_direction === 'upstream' ? 'b' : 'a'
      const legLabel = (leg: 'a' | 'b', v?: string): string =>
        v === 'negotiated' ? 'negotiated' : l.used_t38 && leg === armed ? 'enabled' : '—'
      rows.push({ k: 'T.38 arrival leg', v: legLabel('a', l.bridge_t38_a_leg) })
      rows.push({ k: 'T.38 bridge leg', v: legLabel('b', l.bridge_t38_b_leg) })
    }
  } else if (l.t38_status) rows.push({ k: 'T.38', v: l.t38_status })
  else if (l.used_t38) rows.push({ k: 'T.38', v: 'enabled' })
  if (l.ecm) rows.push({ k: 'ECM', v: 'used' })
  else if (l.ecm_requested) rows.push({ k: 'ECM', v: 'requested' })
  if (l.v17_disabled) rows.push({ k: 'V.17', v: 'disabled' })
  if (l.remote_id) rows.push({ k: 'Remote ID', v: l.remote_id })
  if (l.local_id) rows.push({ k: 'Local ID', v: l.local_id })
  // Session completion metadata (last-page stats + remote station info)
  if (l.encoding_name || l.encoding) rows.push({ k: 'Encoding', v: l.encoding_name || String(l.encoding) })
  if (l.bad_rows) rows.push({ k: 'Bad rows', v: l.longest_bad_row_run ? `${l.bad_rows} (longest run ${l.longest_bad_row_run})` : String(l.bad_rows) })
  if (l.image_size) rows.push({ k: 'Image size', v: `${l.image_size.toLocaleString()} bytes` })
  if (isRescaled(l)) rows.push({ k: 'Rescaled', v: rescaledDetail(l) })
  if (l.image_resolution) rows.push({ k: 'Resolution', v: l.file_image_resolution && l.file_image_resolution !== l.image_resolution ? `${l.image_resolution} (file ${l.file_image_resolution})` : l.image_resolution })
  if (l.image_pixel_size) rows.push({ k: 'Pixel size', v: l.file_image_pixel_size && l.file_image_pixel_size !== l.image_pixel_size ? `${l.image_pixel_size} (file ${l.file_image_pixel_size})` : l.image_pixel_size })
  const remoteInfo = [l.remote_vendor, l.remote_model, l.remote_country].filter(Boolean).join(' ')
  if (remoteInfo) rows.push({ k: 'Remote station', v: remoteInfo })
  if (l.trace_file) rows.push({ k: 'Trace file', v: l.trace_file })
  if (l.hangup_cause && l.hangup_cause !== submissionMarker) rows.push({ k: 'Hangup cause', v: l.hangup_cause })
  if (l.result_text) rows.push({ k: 'Result', v: l.result_text })
  if (l.status && l.status !== submissionMarker) rows.push({ k: 'Status', v: l.status })
  if (l.start_ts) rows.push({ k: 'Started', v: fmtWhen(l.start_ts) })
  if (l.end_ts) rows.push({ k: 'Ended', v: fmtWhen(l.end_ts) })
  const d = duration(l.start_ts, l.end_ts)
  if (d) rows.push({ k: 'Duration', v: d })
  rows.push({ k: 'Recorded', v: fmtWhen(l.created_at) })
  return rows
}
</script>

<template>
  <div class="legs">
    <div v-for="leg in legs" :key="leg.id" class="leg">
      <button type="button" class="leg-head" @click="toggle(leg.id)">
        <span class="chip">#{{ leg.attempt_number }}</span>
        <span class="badge" :class="leg.result_type">{{ leg.result_type }}</span>
        <span v-if="leg.result_type === 'submission'" class="badge" :class="leg.success ? 'processed' : 'queued'">{{ leg.success ? 'processed' : 'queued' }}</span>
        <span v-else-if="leg.result_type === 'notify'" class="badge" :class="notifyBadge(leg)">{{ leg.status || (leg.success ? 'sent' : 'failed') }}</span>
        <span v-else class="badge" :class="leg.success ? 'success' : 'failed'">{{ leg.success ? 'success' : 'failed' }}</span>
        <span class="leg-summary">{{ summary(leg) }}</span>
        <span class="leg-when muted">
          <template v-if="duration(leg.start_ts, leg.end_ts)">{{ duration(leg.start_ts, leg.end_ts) }} · </template>{{ fmtWhen(leg.created_at) }}
        </span>
        <span class="leg-caret">{{ open[leg.id] ? '▾' : '▸' }}</span>
      </button>
      <div v-if="open[leg.id]" class="leg-detail">
        <div class="kv-grid">
          <div v-for="r in detailRows(leg)" :key="r.k">
            <div class="k">{{ r.k }}</div>
            <div v-if="r.copy" class="v copyable" :title="copied === r.copy ? 'Copied!' : 'Click to copy'" @click="copyUuid(r.copy)">
              {{ copied === r.copy ? '✓ copied' : r.v }}
            </div>
            <div v-else class="v">{{ r.v }}</div>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>
