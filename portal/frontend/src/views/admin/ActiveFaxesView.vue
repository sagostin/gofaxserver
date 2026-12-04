<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { api } from '../../api'

interface Run {
  job_uuid: string
  phase: string
  src_tenant_id: number
  dst_tenant_id: number
  src_tenant_name: string
  dst_tenant_name: string
  caller: string
  callee: string
  gateway: string
  attempt: number
  max_attempts: number
  endpoint_type: string
  endpoint_label: string
  endpoint_value: string
  last_result: string
  enqueued_at: string
  started_at: string
  updated_at: string
}

const items = ref<Run[]>([])
const active = ref(0)
const timer = ref<number | null>(null)
const error = ref('')
const loaded = ref(false)
const tenantFilter = ref('')
const phaseFilter = ref('')

// Maintenance drain state (mirrors gofaxserver's GET /admin/drain).
const drain = ref<{ draining: boolean; in_flight: number; active_jobs: number; since?: string } | null>(null)
const drainBusy = ref(false)
const drainError = ref('')

async function loadDrain() {
  try {
    drain.value = await api<{ draining: boolean; in_flight: number; active_jobs: number; since?: string }>('/admin/drain')
    drainError.value = ''
  } catch (e: any) { drainError.value = e.message }
}

async function startDrain() {
  if (!confirm('Drain for maintenance? New inbound calls and outbound submissions will be refused (SIP/HTTP 503). Calls already in flight will complete normally.')) return
  drainBusy.value = true
  drainError.value = ''
  try { await api('/admin/drain', { method: 'POST' }); await loadDrain() }
  catch (e: any) { drainError.value = e.message }
  finally { drainBusy.value = false }
}

async function releaseDrain() {
  drainBusy.value = true
  drainError.value = ''
  try { await api('/admin/drain/release', { method: 'POST' }); await loadDrain() }
  catch (e: any) { drainError.value = e.message }
  finally { drainBusy.value = false }
}

// waitForDrain blocks upstream until no call is in flight (or the timeout),
// so an operator can sequence a maintenance window without polling.
async function waitForDrain() {
  drainBusy.value = true
  drainError.value = ''
  try { drain.value = await api('/admin/drain?wait=120'); }
  catch (e: any) { drainError.value = e.message }
  finally { drainBusy.value = false }
}

async function load() {
  try {
    const d = await api<{ active: number; items: Run[] }>('/admin/faxes/active')
    items.value = d.items || []
    active.value = d.active || 0
    error.value = ''
  } catch (e: any) { error.value = e.message }
  finally { loaded.value = true }
  await loadDrain()
}
onMounted(() => { load(); timer.value = window.setInterval(load, 3000) })
onUnmounted(() => { if (timer.value) clearInterval(timer.value) })

const tenantNames = computed(() => {
  const s = new Set<string>()
  for (const r of items.value) {
    if (r.src_tenant_name) s.add(r.src_tenant_name)
    if (r.dst_tenant_name) s.add(r.dst_tenant_name)
  }
  return [...s].sort()
})

const phases = computed(() => [...new Set(items.value.map((r) => r.phase))].sort())

const filtered = computed(() => items.value.filter((r) => {
  if (phaseFilter.value && r.phase !== phaseFilter.value) return false
  if (tenantFilter.value && r.src_tenant_name !== tenantFilter.value && r.dst_tenant_name !== tenantFilter.value) return false
  return true
}))

function tenant(r: Run): string {
  const src = r.src_tenant_name || (r.src_tenant_id ? `#${r.src_tenant_id}` : '—')
  const dst = r.dst_tenant_name || (r.dst_tenant_id ? `#${r.dst_tenant_id}` : '—')
  return `${src} → ${dst}`
}

function endpoint(r: Run): string {
  // Bridged calls: show both ends — arrival gateway → outbound gateway
  // (direction). endpoint_label/value are stamped by MarkBridging.
  if (r.phase === 'BRIDGING') {
    const out = r.endpoint_value || '—'
    const dir = r.endpoint_label || 'bridge'
    return r.gateway ? `${r.gateway} → ${out} (${dir})` : `${out} (${dir})`
  }
  const label = r.endpoint_label || r.endpoint_type
  if (r.endpoint_value) return `${label} (${r.endpoint_value})`
  return label || r.gateway || '—'
}

function elapsed(r: Run): string {
  const start = r.started_at || r.enqueued_at
  if (!start) return '—'
  const s = Math.max(0, Math.floor((Date.now() - new Date(start).getTime()) / 1000))
  if (s < 60) return `${s}s`
  return `${Math.floor(s / 60)}m${s % 60}s`
}

function phaseBadge(phase: string): string {
  switch (phase) {
    case 'SENDING': case 'ATTEMPTING': return 'sending'
    case 'RECEIVING': case 'BRIDGING': return 'active'
    case 'WAITING': return 'queued'
    default: return 'inactive'
  }
}

function fmtWhen(iso: string): string {
  const d = new Date(iso)
  return isNaN(d.getTime()) ? iso : d.toLocaleString()
}
</script>

<template>
  <main class="page">
    <div class="panel">
      <h2>Maintenance drain</h2>
      <p class="muted" style="margin-top:0">
        Draining refuses <strong>new</strong> inbound calls (SIP 503) and outbound submissions (HTTP 503).
        Calls already in flight complete normally — nothing is dropped. Jobs already accepted keep retrying.
      </p>
      <div v-if="drain" class="inline" style="align-items:center">
        <span class="badge" :class="drain.draining ? 'failed' : 'success'">
          {{ drain.draining ? 'DRAINING' : 'accepting calls' }}
        </span>
        <span class="muted">{{ drain.in_flight }} call(s) in flight · {{ drain.active_jobs }} job(s) tracked</span>
        <span v-if="drain.draining && drain.since" class="muted">since {{ fmtWhen(drain.since) }}</span>
        <button v-if="!drain.draining" :disabled="drainBusy" @click="startDrain">Drain calls</button>
        <template v-else>
          <button class="secondary" :disabled="drainBusy" @click="waitForDrain">Wait until drained</button>
          <button :disabled="drainBusy" @click="releaseDrain">Release</button>
        </template>
      </div>
      <p v-if="drainError" class="error" role="alert">{{ drainError }}</p>
    </div>

    <div class="panel">
      <h2>Active faxes <span class="badge sending">{{ active }} in flight</span></h2>
      <div class="inline" style="margin-bottom:10px">
        <div>
          <label>Tenant</label>
          <select v-model="tenantFilter">
            <option value="">All</option>
            <option v-for="t in tenantNames" :key="t" :value="t">{{ t }}</option>
          </select>
        </div>
        <div>
          <label>Phase</label>
          <select v-model="phaseFilter">
            <option value="">All</option>
            <option v-for="p in phases" :key="p" :value="p">{{ p }}</option>
          </select>
        </div>
        <button class="secondary" @click="load">Refresh</button>
      </div>
      <table v-if="filtered.length">
        <thead>
          <tr><th>Job</th><th>Phase</th><th>Tenant (src → dst)</th><th>From → To</th><th>Endpoint / Gateway</th><th>Attempt</th><th>Elapsed</th><th>Last result</th></tr>
        </thead>
        <tbody>
          <tr v-for="r in filtered" :key="r.job_uuid">
            <td class="muted" :title="r.job_uuid">{{ r.job_uuid.slice(0, 8) }}…</td>
            <td><span class="badge" :class="phaseBadge(r.phase)">{{ r.phase }}</span></td>
            <td>{{ tenant(r) }}</td>
            <td>{{ r.caller }} → {{ r.callee }}</td>
            <td>{{ endpoint(r) }}</td>
            <td>{{ r.attempt }}<span v-if="r.max_attempts" class="muted">/{{ r.max_attempts }}</span></td>
            <td>{{ elapsed(r) }}</td>
            <td>{{ r.last_result || '—' }}</td>
          </tr>
        </tbody>
      </table>
      <p v-if="!filtered.length && !loaded" class="muted">Loading…</p>
      <p v-else-if="!filtered.length" class="muted">Nothing in flight right now.</p>
      <p v-if="error" class="error">{{ error }}</p>
    </div>
  </main>
</template>
