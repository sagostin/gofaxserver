# Email endpoints, call draining, routing cache bug

**Session ID:** ses_dbd214253ffeubU3hQt3btmAbB
**Created:** 12/4/2026, 2:03:43 PM
**Updated:** 12/4/2026, 2:18:59 PM

---

## User

regarding our endpoint routing, we should have the ability to do an "email" type endpoint, where it functions similar to notify email rule, but is dedicated failover points / catch all based on priority, etc. etc. and such, where it should also be appended to the fax log / trace breakdown in the portal portion as well? we also would like to be able to "drain calls" where it blocks any new calls while the current ones complete to be able to perform maintainance, also we are seeing a bug where if we need to "re-provision" a gateway with associated endpoint, deprovisioning, rescanning, editing the endpoint and reprovisioning does not refresh the routing / processing rule that seems to be stored in memory fully where i need to restart the profile, not sure if that's freeswitch related or something we can control better?

---

## Assistant (Plan · MiniMax-M4 · 4.1s)

I'll research the codebase to understand the endpoint routing, notify email rules, fax log/trace, gateway provisioning, and FreeSWITCH integration before proposing a plan.

**Tool: codegraph_codegraph_explore**

**Input:**
```json
{
  "query": "endpoint routing types notify email rule failover priority"
}
```

**Output:**
```
**Exploration: endpoint routing types notify email rule failover priority**

Found 54 symbols across 4 files.

**Blast radius — what depends on these (update/verify before editing)**

- `Router` (gofaxserver/router.go:29) — 1 caller in `gofaxserver/router.go`; no tests found within 3 caller hops
- `routeFax` (gofaxserver/router.go:48) — 1 caller in `gofaxserver/router.go`; no tests found within 3 caller hops

**Source Code**

> The code below is the **verbatim, current on-disk source** of these files — re-read from disk on this call and line-numbered, byte-for-byte identical to what the Read tool returns. It is NOT a summary, outline, or stale cache. Treat each block as a Read you have already performed: do not Read a file shown here.

**`gofaxserver/notify.go`** — NotifyDestination(references), NotifyDestination(instantiates), NotifyDestination(struct), processNotifyDestinations(method), FaxJob(references), +17 more

```go
589	// one bad segment silently discarded every destination, killing all
590	// notifications for the number/tenant with no log trail. The legacy "email"
591	// type (pre-email_report/email_full split) is normalized to "email_report".
592	func parseNotifyString(notify string) (destinations []NotifyDestination, skipped []string) {
593		segments := splitNotifySegments(notify)
594		for _, segment := range segments {
595			segment = strings.TrimSpace(segment)
596			if segment == "" {
597				continue
598			}
599			// Split each segment into type and destination using "->".
600			parts := strings.SplitN(segment, "->", 2)
601			if len(parts) != 2 {
602				skipped = append(skipped, segment)
603				continue
604			}
605			destType := strings.TrimSpace(parts[0])
606			destValue := strings.TrimSpace(parts[1])
607			if destType == "" || destValue == "" {
608				skipped = append(skipped, segment)
609				continue
610			}
611			// Legacy alias: "email->addr" predates the report/full split.
612			if destType == "email" {
613				destType = "email_report"
614			}
615			// Multiple destinations within one segment are separated by
616			// semicolons; the full string is kept in Destination (dispatchers
617			// split on ';'/',').
618			destinations = append(destinations, NotifyDestination{
619				Type:        destType,
620				Destination: destValue,
621			})
622		}
623	
624		return destinations, skipped
625	}
626	
627	// destinationTypeCounts summarizes destinations by type for compact logging.
628	func destinationTypeCounts(destinations []NotifyDestination) map[string]int {
629		counts := make(map[string]int, len(destinations))
630		for _, d := range destinations {
631			counts[d.Type]++
632		}
633		return counts
634	}
635	
636	// splitEmailRecipients splits a notify email destination on ';' or ',' (the
637	// same separators SendEmailWithAttachment accepts), trims spaces, and drops
638	// empty tokens.
639	func splitEmailRecipients(dest string) []string {
640		recipients := strings.FieldsFunc(dest, func(r rune) bool {
641			return r == ';' || r == ','
642		})
643		out := make([]string, 0, len(recipients))
644		for _, r := range recipients {
645			if r = strings.TrimSpace(r); r != "" {
646				out = append(out, r)
647			}
648		}
649		return out
650	}
651	
652	// SendEmailWithAttachment sends an email with a plain text body and a file attachment via SMTP.
653	// If the SMTP username is empty, it sends the email without authentication.
```

**`gofaxserver/router.go`** — getEndpointsForNumber(calls), summarizeEndpoints(calls), contains(calls), summarizeEndpoints(function), Endpoint(instantiates), +22 more

```go
26		"github.com/sirupsen/logrus"
27	)
28	
29	type Router struct {
30		server   *Server
31		numbers  []string // list of supported numbers, this will dynamically be reloaded when/if we add more numbers n garbage
32		dialplan []string // list of supported dialplans, this will dynamically be reloaded when/if we add more dialplans n garbage
33	}
34	
35	func NewRouter(server *Server) *Router {
36		return &Router{server: server}
37	}
38	
39	func (r *Router) Start() {
40		// we will have multiple channels to route messages to/from freeswitch, along with channels for the inbound webhook requests, etc.
41		for {
42			// these are inbound messages from freeswitch (carrier trunks, vs pbx trunks)
43			fax := <-r.server.FaxJobRouting
44			go r.routeFax(fax)
45		}
46	}
47	
48	func (r *Router) routeFax(fax *FaxJob) {
49		start := time.Now()
50	
51		// --- Pre-transform snapshot for logs

... (gap) ...

53		origDst := fax.CalleeNumber
54	
55		// Apply dialplan transforms
56		srcNum := r.server.Dialplan().ApplyTransformationRules(fax.CallerIdNumber)
57		dstNum := r.server.Dialplan().ApplyTransformationRules(fax.CalleeNumber)
58		fax.CalleeNumber = dstNum
59		fax.CallerIdNumber = srcNum
60		fax.Ts = time.Now()

... (gap) ...

64			srcTenantID uint
65			dstTenantID uint
66		)
67		if srcTenant, _ := r.server.getTenantByNumber(srcNum); srcTenant != nil {
68			fax.SrcTenantID = srcTenant.ID
69			srcTenantID = srcTenant.ID
70	
71			if cid, _ := r.server.getNumber(srcNum); cid != nil {
72				fax.CallerIdName = cid.Name
73				fax.Header = cid.Header
74			} else {

... (gap) ...

76			}
77			fax.Identifier = fax.CallerIdNumber
78		}
79		if dstTenant, _ := r.server.getTenantByNumber(dstNum); dstTenant != nil {
80			fax.DstTenantID = dstTenant.ID
81			dstTenantID = dstTenant.ID
82		}

... (gap) ...

85		upstreams := append([]string(nil), r.server.UpstreamFsGateways...)
86	
87		// High-level routing start log (INFO)
88		r.server.LogManager.SendLog(
89			r.server.LogManager.BuildLog(
90				"Router",
91				"fax routing start",
92				logrus.InfoLevel,
93				map[string]interface{}{
94					"uuid":            fax.UUID.String(),
95					"elapsed_ms":      0,
96					"orig_src":        origSrc,
97					"orig_dst":        origDst,

... (gap) ...

115		// row from Endpoints — the shared pointer races and can stamp an inbound
116		// reception/bridge as "delivery"/"transmission".
117		tick := *fax
118		r.server.Queue.QueueFaxResult <- QueueFaxResult{Job: &tick}
119	
120		// --- Source-type specific short-circuit (e.g., came from a trusted upstream gateway)
121		switch fax.SourceInfo.SourceType {

... (gap) ...

274	}
275	
276	// summarizeEndpoints produces a compact, log-friendly view of endpoints.
277	func summarizeEndpoints(eps []*Endpoint) []map[string]interface{} {
278		out := make([]map[string]interface{}, 0, len(eps))
279		for _, e := range eps {
280			out = append(out, map[string]interface{}{
281				"type":          e.EndpointType, // e.g., "gateway", "webhook"
282				"endpoint":      e.Endpoint,     // address/URL/gateway name
283				"priority":      e.Priority,     // uint
284				"strategy_type": e.Type,         // e.g., "global"
285				"type_id":       e.TypeID,
286			})
287		}
288		return out
289	}
290	
291	// Updated detectAndRouteToBridge: first attempts to find a bridge-enabled endpoint
292	// for the destination number; if none found, attempts the same for the source number.
293	func (r *Router) detectAndRouteToBridge(dstNumber string, srcNumber string, srcGateway string) (string, bool) {
294		// steps to detect and route to bridge
295		// 1. if source gateway is in the upstream list, check the destination number, and then see if the corresponding
296		// gateway for destination number has bridging enabled
297		// 2. if outbound, from not an upstream gateway, check the source gateway to see if bridging is enabled
298		// if it is, bridge to far end using upstream gateways
299	
300		// Helper function to check a given number’s endpoints for a single bridge-enabled gateway
301	
302		// Only attempt bridging if the call came in via an upstream Freeswitch gateway
303		if contains(r.server.UpstreamFsGateways, srcGateway) {
304			//logrus.Printf("upstreams: %v", r.server.UpstreamFsGateways)
305			// if the upstream gateways contains the src gateway, then we want to check if the destination number has an endpoint
306			// if the destination has an endpoint, and it has bridge mode enabled, then continue
307	
308			bridgeGw, b, err := r.server.checkForBridge(dstNumber)
309			if err != nil {
310				// this will just continue with normal routing if that's the case
311				return "", false
312			}
313			return bridgeGw, b
314		}
315		// if the src gateway is not an upstream
316		// check the source number to see if it is to be bridged for outbound, also check if the destination is also on the fax server
317		// if the destination is on the fax server, we will follow what the far end has enabled, so it will override the bridge "mode"
318	
319		ep, err := r.server.getEndpointByName(srcGateway)
320		if err != nil || ep == nil {
321			return "", false
322		}
323	
324		if !ep.Bridge {
325			return "", false
326		}
327	
328		// if it is in bridge mode, then also double check to see if the destination number is on the gateway
329		bridgeDst, bDst, err := r.server.checkForBridge(dstNumber)
330		if bDst {
331			return bridgeDst, bDst
332		}
333	
334		if ep.Bridge {
335			// todo make this support all the upstreams
336			return "upstream", true
337		}
338		// todo print error?
339		return "", false
340	}
341	
342	func (s *Server) checkForBridge(numberToCheck string) (string, bool, error) {
343		// Use getEndpointsForNumber which EXCLUDES priority 666 endpoints.
```

**`portal/frontend/src/views/admin/TenantDetailView.vue`** — load(calls), calls(calls), saveNumber(calls), saveNumber(function), createUser(calls), +30 more

```vue
29	  api_key: string
30	}
31	
32	const route = useRoute()
33	const tenantId = computed(() => Number(route.params.id))
34	
35	const tenant = ref<Tenant | null>(null)

... (gap) ...

56	    notFound.value = !tenant.value
57	    const orgs = (await api<{ gofax_tenant_id: number }[]>('/admin/orgs')) || []
58	    orgTenantIDs.value = new Set(orgs.map((o) => o.gofax_tenant_id))
59	    if (tenant.value) await loadUsers()
60	  } catch (e: any) { error.value = e.message }
61	}
62	

... (gap) ...

76	      `/admin/tenants/${tenantId.value}/users`, { json: uForm.value })
77	    newCreds.value = { username: res.user.username, password: res.password, api_key: res.api_key }
78	    uForm.value = { username: '', password: '', api_key: '' }
79	    await loadUsers()
80	  } catch (e: any) { error.value = e.message } finally { busy.value = false }
81	}
82	
83	async function resetUserPassword(u: TenantUser) {
84	  const p = prompt(`New password for ${u.username} (leave empty to cancel)`)
85	  if (!p) return
86	  error.value = ''
87	  try {
88	    await api(`/admin/tenant-users/${u.id}`, {
89	      method: 'PUT',
90	      json: { tenant_id: u.tenant_id, username: u.username, password: p, api_key: u.api_key },
91	    })
92	    await loadUsers()
93	  } catch (e: any) { error.value = e.message }
94	}
95	
96	async function removeUser(u: TenantUser) {
97	  if (!confirm(`Delete user ${u.username}?`)) return
98	  error.value = ''
99	  try {
100	    await api(`/admin/tenant-users/${u.id}`, { method: 'DELETE' })
101	    await loadUsers()
102	  } catch (e: any) { error.value = e.message }
103	}
104	

... (gap: addNumber (portal/frontend/src/views/admin/TenantDetailView.vue:105)) ...

106	  error.value = ''
107	  busy.value = true
108	  try {
109	    await api(`/admin/tenants/${tenantId.value}/numbers`, { json: nForm.value })
110	    nForm.value = { number: '', name: '', header: '', notify: '' }
111	    await load()
112	  } catch (e: any) { error.value = e.message } finally { busy.value = false }
113	}
114	
```

**`portal/frontend/src/App.vue`** — route(constant), App(component), isAdmin(constant), auth(constant), configOpen(constant), +8 more

```vue
1	<script setup lang="ts">
2	import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
3	import { useRoute } from 'vue-router'
4	import { useAuthStore } from './auth'
5	import { useBrandingStore } from './branding'
6	
7	const auth = useAuthStore()
8	const branding = useBrandingStore()
9	const route = useRoute()
10	
11	interface NavLink { to: string; label: string }
12	
13	const configLinks: NavLink[] = [
14	  { to: '/admin/endpoints', label: 'Endpoints' },
15	  { to: '/admin/gateways', label: 'Gateways' },
16	  { to: '/admin/templates', label: 'Templates' },
17	  { to: '/admin/dialplan', label: 'Dialplan' },
18	  { to: '/admin/fax-policies', label: 'Fax Policies' },
19	  { to: '/admin/branding', label: 'Branding' },
20	]
21	
22	const links = computed<NavLink[]>(() => {
23	  if (!auth.me) return []
24	  if (auth.me.role === 'admin') {
25	    return [
26	      { to: '/admin', label: 'Orgs' },
27	      { to: '/admin/tenants', label: 'Tenants' },
28	      { to: '/admin/active', label: 'Active Faxes' },
29	      { to: '/admin/jobs', label: 'All Jobs' },
30	      { to: '/admin/inbound', label: 'Inbound Faxes' },
31	      { to: '/admin/security', label: 'Security' },
32	      { to: '/admin/audit', label: 'Audit' },
33	    ]
34	  }
35	  return [
36	    { to: '/app', label: 'Send Fax' },
37	    { to: '/app/faxes', label: 'My Faxes' },
38	    { to: '/app/inbox', label: 'Inbox' },
39	  ]
40	})
41	
42	const isAdmin = computed(() => auth.me?.role === 'admin')
43	const configActive = computed(() => configLinks.some((l) => route.path.startsWith(l.to)))
44	
45	const configOpen = ref(false)
46	const configRoot = ref<HTMLElement | null>(null)
47	
48	function onDocClick(e: MouseEvent) {
49	  if (configRoot.value && !configRoot.value.contains(e.target as Node)) configOpen.value = false
50	}
51	function onKey(e: KeyboardEvent) {
52	  if (e.key === 'Escape') configOpen.value = false
53	}
54	watch(() => route.fullPath, () => { configOpen.value = false })
55	onMounted(() => {
56	  document.addEventListener('mousedown', onDocClick)
57	  document.addEventListener('keydown', onKey)
58	})
59	onBeforeUnmount(() => {
60	  document.removeEventListener('mousedown', onDocClick)
61	  document.removeEventListener('keydown', onKey)
62	})
63	</script>
64	
65	<template>
66	  <div v-if="auth.me" class="topbar">
67	    <span class="brand">
68	      <img v-if="branding.logoUrl" :src="branding.logoUrl" :alt="branding.name" class="brand-logo" />
69	      <span v-else>{{ branding.name }}</span>
70	    </span>
71	    <nav>
72	      <RouterLink v-for="l in links" :key="l.to" :to="l.to">{{ l.label }}</RouterLink>
73	      <div v-if="isAdmin" ref="configRoot" class="nav-dropdown">
74	        <button type="button" class="nav-dropdown-btn" :class="{ active: configActive }" @click="configOpen = !configOpen">
75	          Configure ▾
76	        </button>
77	        <div v-if="configOpen" class="menu">
78	          <RouterLink v-for="l in configLinks" :key="l.to" :to="l.to" class="menu-item">{{ l.label }}</RouterLink>
79	        </div>
80	      </div>
81	    </nav>
82	    <span class="spacer"></span>
83	    <span class="muted">{{ auth.me.username }} · {{ auth.me.org_name || auth.me.role }}</span>
84	    <button class="secondary" @click="auth.logout()">Log out</button>
85	  </div>
86	  <RouterView :key="route.fullPath" />
87	</template>
```

**Not shown above — explore these names for their source**

- gofaxlib/log.go: SendLog:191, BuildLog:163, NewLokiClient:90, NewLogManager:146
- gofaxserver/tenants.go: getNumber:186, getTenantByNumber:198, getEndpointsForNumber:215
- portal/frontend/src/views/admin/OrgDetailView.vue: route:19, OrgDetailView:1, org:21, orgId:20, error:22, Org:6
- gofaxserver/server.go: Dialplan:78, Start:95, Server:36
- gofaxserver/queue.go: QueueFaxResult:45, processFax:106, Queue:51
- portal/frontend/src/router.ts: router:4, /admin:13, /admin/orgs/:id/users:21, /admin/orgs/:id/numbers:27, /admin/orgs/:id/settings:33
- gofaxserver/dialplan.go: ApplyTransformationRules:202, DialplanManager:173
- gofaxserver/endpoints.go: Endpoint:92, getEndpointByName:415
- gofaxserver/utils.go: contains:27
- gofaxserver/freeswitch_outbound.go: String:311
- ... and 13 more files

> Some file sections were trimmed for size. Elided symbols are named inside gap markers as `name (file:line)` and preferred in the file header — run another `codegraph_explore` (or `codegraph_node`) with those exact names for their source.
```

**Tool: bash**

**Input:**
```json
{
  "command": "ls -la /Users/shaunagostinho/Antigravity/gofaxserver"
}
```

**Output:**
```
total 400
drwxr-xr-x@ 41 shaunagostinho  staff   1312 Nov  6 13:40 .
drwxr-xr-x  35 shaunagostinho  staff   1120 Apr 29  2026 ..
drwxr-xr-x@ 10 shaunagostinho  staff    320 Dec  4 14:01 .codegraph
-rw-r--r--@  1 shaunagostinho  staff    371 Aug 24 13:15 .dockerignore
drwxr-xr-x  16 shaunagostinho  staff    512 Dec  4 14:01 .git
-rw-r--r--@  1 shaunagostinho  staff    759 Oct 29 09:05 .gitignore
drwx------@  5 shaunagostinho  staff    160 Oct 15 22:03 .gstack
drwxr-xr-x@  8 shaunagostinho  staff    256 Dec  4 14:01 .idea
drwxr-xr-x@  3 shaunagostinho  staff     96 Sep 15 08:34 .junie
drwxr-xr-x@  5 shaunagostinho  staff    160 Apr 10  2026 .ruff_cache
-rw-r--r--   1 shaunagostinho  staff    412 Jan 29  2026 AUTHORS
-rw-r--r--@  1 shaunagostinho  staff  11457 Oct 26 15:56 BACKUP.md
-rw-r--r--@  1 shaunagostinho  staff   3269 Sep 25 08:57 Caddyfile
-rw-r--r--@  1 shaunagostinho  staff   3269 Sep 25 08:57 Caddyfile.sample
-rw-r--r--@  1 shaunagostinho  staff   3246 Oct 14 13:42 Dockerfile
-rw-r--r--   1 shaunagostinho  staff  18092 Jan 29  2026 LICENSE
-rw-r--r--@  1 shaunagostinho  staff   9140 Sep 23 18:04 Makefile
-rw-r--r--@  1 shaunagostinho  staff  24743 Nov  9 11:37 README.md
drwxr-xr-x@  3 shaunagostinho  staff     96 Sep 23 12:48 backups
drwxr-xr-x@  3 shaunagostinho  staff     96 Sep 23 12:43 bin
-rw-r--r--@  1 shaunagostinho  staff   2383 Oct 16 15:25 config.json.sample
drwxr-xr-x  13 shaunagostinho  staff    416 Jun 12 10:05 debian
-rw-r--r--@  1 shaunagostinho  staff   6157 Oct 14 13:42 docker-compose.full.yml
-rw-r--r--@  1 shaunagostinho  staff   2464 Oct 14 13:42 docker-compose.yml
drwxr-xr-x@ 14 shaunagostinho  staff    448 Nov  9 11:36 docs
drwxr-xr-x   5 shaunagostinho  staff    160 Jun 12 10:06 examples
-rw-r--r--   1 shaunagostinho  staff   2881 Jan 29  2026 go.mod
-rw-r--r--@  1 shaunagostinho  staff  14816 Sep 15 08:35 go.sum
drwxr-xr-x  11 shaunagostinho  staff    352 Oct 16 10:37 gofaxlib
drwxr-xr-x  45 shaunagostinho  staff   1440 Oct 20 09:06 gofaxserver
-rw-r--r--   1 shaunagostinho  staff  58392 Jan 29  2026 gofaxserver.excalidraw
-rw-r--r--@  1 shaunagostinho  staff   2233 Sep 23 11:02 main.go
drwxr-xr-x   6 shaunagostinho  staff    192 Jan 29  2026 packaging
drwxr-xr-x@ 13 shaunagostinho  staff    416 Sep 23 15:50 portal
drwxr-xr-x@  4 shaunagostinho  staff    128 Oct 19 14:02 sample-data
-rw-r--r--@  1 shaunagostinho  staff    899 Sep 23 15:14 sample.env
drwxr-xr-x@ 13 shaunagostinho  staff    416 Oct 26 15:49 scripts
drwxr-xr-x@  4 shaunagostinho  staff    128 Nov  6 13:41 sms
drwxr-xr-x   3 shaunagostinho  staff     96 Jan 29  2026 testdata
drwxr-xr-x   8 shaunagostinho  staff    256 Jan 29  2026 vendor
drwxr-xr-x@  3 shaunagostinho  staff     96 Sep 23 12:34 volumes

```

---

## Assistant (Plan · MiniMax-M4 · 4.8s)

_Thinking:_

Let me explore more deeply. I need to understand:
1. Endpoint model & types (endpoints.go)
2. Router routing logic (router.go full)
3. Notify email rule processing (notify.go)
4. Fax log / trace breakdown in portal
5. Gateway provisioning / deprovisioning / rescan (freeswitch related)
6. Any existing drain/maintenance mechanism

Let me launch parallel explorations.

Let me dig deeper into the endpoint model, router, notify processing, and gateway provisioning in parallel.

**Tool: codegraph_codegraph_explore**

**Input:**
```json
{
  "query": "Endpoint struct EndpointType getEndpointsForNumber endpoints.go",
  "maxFiles": 6
}
```

**Output:**
```
**Exploration: Endpoint struct EndpointType getEndpointsForNumber endpoints.go**

Found 39 symbols across 5 files. 1 file pinned from the query.

**Blast radius — what depends on these (update/verify before editing)**

- `getEndpointsForNumber` (gofaxserver/tenants.go:215) — 2 callers in `gofaxserver/router.go`; no tests found within 3 caller hops
- `loadEndpoints` (gofaxserver/endpoints.go:105) — 8 callers in `gofaxserver/gateway_provision.go`, `gofaxserver/web.go`, `gofaxserver/server.go`; no tests found within 3 caller hops
- `updateEndpoint` (gofaxserver/endpoints.go:249) — 2 callers in `gofaxserver/web.go`, `gofaxserver/gateway_provision.go`; no tests found within 3 caller hops
- `removeEndpoint` (gofaxserver/endpoints.go:325) — 2 callers in `gofaxserver/endpoints.go`; no tests found within 3 caller hops

**Source Code**

> The code below is the **verbatim, current on-disk source** of these files — re-read from disk on this call and line-numbered, byte-for-byte identical to what the Read tool returns. It is NOT a summary, outline, or stale cache. Treat each block as a Read you have already performed: do not Read a file shown here.

**`gofaxserver/endpoints.go`** — Endpoint(references), SendLog(calls), BuildLog(calls), aclResolver(variable), aclResolveTimeout(constant), +25 more

```go
196	}
197	
198	// addEndpointToDB persists a new endpoint to the database and then adds it to the in-memory map.
199	func (s *Server) addEndpointToDB(endpoint *Endpoint) error {
200		// Persist the endpoint to the database.
201		if err := s.DB.Create(endpoint).Error; err != nil {
202			return fmt.Errorf("failed to add endpoint to database: %w", err)
203		}
204	
205		// Add the endpoint to the in-memory map.
206		s.mu.Lock()
207		defer s.mu.Unlock()
208		switch endpoint.Type {
209		case "tenant":
210			s.TenantEndpoints[endpoint.TypeID] = append(s.TenantEndpoints[endpoint.TypeID], endpoint)
211		case "number":
212			// Find the tenant number's phone string.
213			var numberStr string
214			for _, tn := range s.TenantNumbers {
215				if tn.ID == endpoint.TypeID {
216					numberStr = tn.Number
217					break
218				}
219			}
220			if numberStr == "" {
221				return fmt.Errorf("tenant number with id %d not found", endpoint.TypeID)
222			}
223			s.NumberEndpoints[numberStr] = append(s.NumberEndpoints[numberStr], endpoint)
224		case "global":
225			// Global endpoints represent upstream carrier gateways shared across all tenants.
226			// type_id is unused (0); only the gateway name (Endpoint) matters for routing.
227			if endpoint.EndpointType == "gateway" {
228				gwName := strings.Split(endpoint.Endpoint, ":")[0]
229				s.UpstreamFsGateways = append(s.UpstreamFsGateways, gwName)
230			}
231			s.Endpoints[endpoint.Type+"/"+endpoint.Endpoint] = endpoint
232		default:
233			return fmt.Errorf("unknown endpoint type: %s", endpoint.Type)
234		}
235		return nil
236	}
237	
238	// removeEndpointFromDB deletes an endpoint from the database and removes it from the in-memory maps.
239	func (s *Server) removeEndpointFromDB(endpointID uint) error {
240		// Delete the endpoint from the database.
241		if err := s.DB.Delete(&Endpoint{}, endpointID).Error; err != nil {
242			return fmt.Errorf("failed to delete endpoint from database: %w", err)
243		}
244		// Remove it from the in-memory maps.
245		return s.removeEndpoint(endpointID)
246	}
247	
248	// updateEndpoint updates an existing endpoint in the database and then refreshes it in the in-memory maps.
249	func (s *Server) updateEndpoint(endpoint *Endpoint) error {

... (gap) ...

288	}
289	
290	// addEndpoint adds a new endpoint. Depending on endpoint.Type, it is stored under the tenant or the number.
291	func (s *Server) addEndpoint(endpoint *Endpoint) error {
292		s.mu.Lock()
293		defer s.mu.Unlock()
294	
295		switch endpoint.Type {
296		case "tenant":
297			// For tenant endpoints, TypeID is the tenant's ID.
298			s.TenantEndpoints[endpoint.TypeID] = append(s.TenantEndpoints[endpoint.TypeID], endpoint)
299		case "number":
300			// For number endpoints, we must first find the tenant number using the TenantNumber ID.
301			var numberStr string
302			for _, tn := range s.TenantNumbers {
303				if tn.ID == endpoint.TypeID {
304					numberStr = tn.Number
305					break
306				}
307			}
308			if numberStr == "" {
309				return fmt.Errorf("tenant number with id %d not found", endpoint.TypeID)
310			}
311			s.NumberEndpoints[numberStr] = append(s.NumberEndpoints[numberStr], endpoint)
312		case "global":
313			if endpoint.EndpointType == "gateway" {
314				gwName := strings.Split(endpoint.Endpoint, ":")[0]
315				s.UpstreamFsGateways = append(s.UpstreamFsGateways, gwName)
316			}
317			s.Endpoints[endpoint.Type+"/"+endpoint.Endpoint] = endpoint
318		default:
319			return fmt.Errorf("unknown endpoint type: %s", endpoint.Type)
320		}
321		return nil
322	}
323	
324	// removeEndpoint removes an endpoint by its ID. This function scans both maps.
325	func (s *Server) removeEndpoint(endpointID uint) error {

... (gap: fsGatewayACL (gofaxserver/endpoints.go:374)) ...

412	// fallback for callers passing partial names. With several exact matches the
413	// choice is arbitrary — aliases of one gateway are dialstring-identical, and
414	// per-number bridge decisions use checkForBridge, not this function.
415	func (s *Server) getEndpointByName(name string) (*Endpoint, error) {
416		var substringHit *Endpoint
417		for epName, ep := range s.Endpoints {
418			gwName, _, _ := strings.Cut(ep.Endpoint, ":")
419			if gwName == name {
420				return ep, nil
421			}
422			if substringHit == nil && strings.Contains(epName, name) {
423				substringHit = ep
424			}
425		}
426		if substringHit != nil {
427			return substringHit, nil
428		}
429	
430		return nil, errors.New("unable to find endpoint by name")
431	}
432	
433	// getTenantByGateway resolves the tenant that owns a gateway endpoint:
434	// tenant-scoped gateway endpoints map directly; number-scoped ones map
```

**`portal/internal/api/handlers_admin.go`** — validEndpointTypes(variable)

```go
1220	
1221	// ---------- Endpoints ----------
1222	
1223	var validEndpointTypes = map[string]bool{"tenant": true, "number": true, "global": true}
1224	var validEndpointKinds = map[string]bool{"gateway": true, "webhook": true, "email": true, "portal": true}
1225	
1226	// endpointReq / gatewaySpecReq wrap the upstream payloads with the portal-only
```

**`gofaxserver/tenants.go`** — BuildLog(calls), Endpoint(references), getEndpointsForNumber(method), instantiates(instantiates), loadTenantNumbers(method), +2 more

```go
87	}
88	
89	// loadTenantNumbers loads tenant numbers from the database.
90	func (s *Server) loadTenantNumbers() error {
91		var numbers []TenantNumber
92		if err := s.DB.Find(&numbers).Error; err != nil {
93			return err
94		}
95	
96		numberMap := make(map[string]*TenantNumber)
97		for _, number := range numbers {
98			n := number // create a copy
99			numberMap[n.Number] = &n
100		}
101	
102		s.mu.Lock()
103		s.TenantNumbers = numberMap
104		s.mu.Unlock()
105		return nil
106	}
107	
108	// reloadTenantsAndNumbers reloads Tenants and tenant numbers.
109	func (s *Server) reloadTenantsAndNumbers() error {

... (gap: addTenantNumber (gofaxserver/tenants.go:120)) ...

154	}
155	
156	// removeTenantNumber removes a tenant number based on tenant id and number string.
157	func (s *Server) removeTenantNumber(tenantID uint, numberStr string) error {
158		s.mu.RLock()
159		number, exists := s.TenantNumbers[numberStr]
160		s.mu.RUnlock()
161		if !exists || number.TenantID != tenantID {
162			return fmt.Errorf("number %s not found for tenant id %d", numberStr, tenantID)
163		}
164	
165		if err := s.DB.Delete(&TenantNumber{}, number.ID).Error; err != nil {
166			return fmt.Errorf("failed to remove number from database: %w", err)
167		}
168	
169		s.mu.Lock()
170		delete(s.TenantNumbers, numberStr)
171		s.mu.Unlock()
172	
173		s.LogManager.SendLog(s.LogManager.BuildLog(
174			"TenantNumber.Remove",
175			fmt.Sprintf("Removed number %s from tenant %d", numberStr, tenantID),
176			logrus.InfoLevel,
177			map[string]interface{}{
178				"tenant_id": tenantID,
179				"number":    numberStr,
180			},
181		))
182		return nil
183	}
184	
185	// getTenantByNumber returns the Tenant associated with a given phone number.
186	func (s *Server) getNumber(number string) (*TenantNumber, error) {

... (gap: getTenantByNumber (gofaxserver/tenants.go:198)) ...

212	}
213	
214	// getEndpointsForNumber returns endpoints for a given phone number. If number-specific endpoints exist, they take priority.
215	func (s *Server) getEndpointsForNumber(number string) ([]*Endpoint, error) {
216		s.mu.RLock()
217		defer s.mu.RUnlock()
218	
219		filterValid := func(endpoints []*Endpoint) []*Endpoint {
220			var valid []*Endpoint
221			for _, ep := range endpoints {
222				if ep.Priority != 666 {
223					valid = append(valid, ep)
224				}
225			}
226			return valid
227		}
228	
229		// First check for endpoints tied to the specific number.
230		if eps, exists := s.NumberEndpoints[number]; exists && len(eps) > 0 {
231			filtered := filterValid(eps)
232			if len(filtered) > 0 {
233				return filtered, nil
234			}
235		}
236	
237		// If no number-specific endpoints, get the tenant endpoints.
238		tn, exists := s.TenantNumbers[number]
239		if !exists {
240			return nil, fmt.Errorf("number %s not found", number)
241		}
242		if eps, exists := s.TenantEndpoints[tn.TenantID]; exists {
243			filtered := filterValid(eps)
244			if len(filtered) > 0 {
245				return filtered, nil
246			}
247		}
248	
249		return nil, fmt.Errorf("no valid endpoints found for number %s", number)
250	}
251	
252	// getEndpointsForBridge returns endpoints for bridge detection, INCLUDING priority 666 endpoints.
253	// Priority 666 means "don't deliver inbound faxes here" but the endpoint should still be usable
```

**`gofaxserver/gateway_provision.go`** — calls(calls), references(references), loadEndpoints(calls), SendLog(calls), BuildLog(calls), +10 more

```go
709	
710	// ProvisionGateway renders the template, writes the gateway XML, reloads
711	// FreeSWITCH, and creates the linked endpoint — all in one call.
712	func (s *Server) ProvisionGateway(spec GatewayProvisionSpec) (*GatewayStatus, error) {
713		if err := validateSpec(spec); err != nil {
714			return nil, err
715		}
716		dir, err := gatewayDir()
717		if err != nil {
718			return nil, err
719		}
720	
721		var existing int64
722		s.DB.Model(&GatewayConfig{}).Where("name = ?", spec.Name).Count(&existing)
723		if existing > 0 {
724			return nil, fmt.Errorf("gateway %q is already provisioned (use PUT to update)", spec.Name)
725		}
726	
727		var tpl GatewayTemplate
728		if err := s.DB.First(&tpl, spec.TemplateID).Error; err != nil {
729			return nil, fmt.Errorf("template %d: %w", spec.TemplateID, err)
730		}
731	
732		params := provisionDefaults(spec.Params)
733		params["name"] = spec.Name
734		rendered, err := renderGatewayTemplate(tpl.Body, params)
735		if err != nil {
736			return nil, err
737		}
738	
739		ep, err := endpointFromSpec(spec)
740		if err != nil {
741			return nil, err
742		}
743	
744		// Write the XML first so a FreeSWITCH failure never leaves a DB-only row.
745		path, err := writeGatewayFile(dir, spec.Name, rendered)
746		if err != nil {
747			return nil, err
748		}
749		applyGatewayFileOwner(s.LogManager, path)
750		if err := fsReloadGateways(); err != nil {
751			os.Remove(path)
752			return nil, fmt.Errorf("wrote %s but FreeSWITCH reload failed (rolled back): %w", path, err)
753		}
754	
755		paramsJSON, err := encodeParams(params)
756		if err != nil {
757			os.Remove(path)
758			_ = fsKillGateway(spec.Name)
759			return nil, fmt.Errorf("encode gateway params: %w", err)
760		}
761		gw := GatewayConfig{
762			Name:       spec.Name,
763			TemplateID: tpl.ID,
764			Params:     paramsJSON,
765		}
766		if err := s.addEndpointToDB(ep); err != nil {
767			os.Remove(path)
768			_ = fsKillGateway(spec.Name)
769			return nil, fmt.Errorf("FreeSWITCH gateway loaded but endpoint creation failed (rolled back): %w", err)
770		}
771		gw.EndpointID = ep.ID
772		if err := s.DB.Create(&gw).Error; err != nil {
773			_ = s.removeEndpointFromDB(ep.ID)
774			os.Remove(path)
775			_ = fsKillGateway(spec.Name)
776			return nil, fmt.Errorf("persist gateway config: %w", err)
777		}
778		if err := s.loadEndpoints(); err != nil {
779			return nil, fmt.Errorf("gateway provisioned but endpoint reload failed: %w", err)
780		}
781	
782		s.LogManager.SendLog(s.LogManager.BuildLog(
783			"Gateway.Provision",
784			fmt.Sprintf("provisioned gateway %s from template %s", spec.Name, tpl.Name),
785			logrus.InfoLevel,
786			map[string]interface{}{"gateway": spec.Name, "template": tpl.Name, "file": path, "endpoint_id": ep.ID},
787		))
788		gw.Template = tpl
789		gw.Params = maskedParamsJSON(gw.Params)
790		return &GatewayStatus{Gateway: gw, File: path, State: fsGatewayState(spec.Name), Exists: true}, nil
791	}
792	
793	// UpdateGateway re-renders and rewrites an existing gateway and its endpoint.
794	func (s *Server) UpdateGateway(name string, spec GatewayProvisionSpec) (*GatewayStatus, error) {
```

**`gofaxserver/web.go`** — calls(calls), loadWebPaths(method), references(references), handleFallbackNumber(references), handleCreateFaxPolicyRule(references), +21 more

```go
485	// -------------------------
486	
487	// handleAddEndpoint reads a JSON payload and persists a new endpoint.
488	func (s *Server) handleAddEndpoint(ctx iris.Context) {
489		var ep Endpoint
490		if err := ctx.ReadJSON(&ep); err != nil {
491			ctx.StatusCode(http.StatusBadRequest)
492			ctx.JSON(iris.Map{"error": "invalid payload: " + err.Error()})
493			return
494		}
495		if err := s.addEndpointToDB(&ep); err != nil {
496			ctx.StatusCode(http.StatusInternalServerError)
497			ctx.JSON(iris.Map{"error": "failed to add endpoint: " + err.Error()})
498			return
499		}
500	
501		err := s.loadEndpoints()
502		if err != nil {
503			ctx.StatusCode(http.StatusInternalServerError)
504			ctx.JSON(iris.Map{"error": "added endpoint but failed to reload: " + err.Error()})
505			return
506		}
507	
508		ctx.JSON(ep)
509	}
510	
511	// handleUpdateEndpoint updates an existing endpoint using the ID from the URL.
512	func (s *Server) handleUpdateEndpoint(ctx iris.Context) {
513		idStr := ctx.Params().Get("id")
514		id, err := strconv.Atoi(idStr)
515		if err != nil {
516			ctx.StatusCode(http.StatusBadRequest)

... (gap) ...

524			return
525		}
526		ep.ID = uint(id)
527		if gwName, managed := s.gatewayManagingEndpoint(ep.ID); managed {
528			ctx.StatusCode(http.StatusConflict)
529			ctx.JSON(iris.Map{"error": fmt.Sprintf("endpoint is managed by gateway %q; update it via PUT /admin/gateway/%s", gwName, gwName)})
530			return

... (gap) ...

547		if existing.EndpointType == "gateway" && ep.Endpoint != existing.Endpoint {
548			gwName, _, _ := strings.Cut(existing.Endpoint, ":")
549			var cnt int64
550			s.DB.Model(&GatewayConfig{}).Where("name = ?", gwName).Count(&cnt)
551			if cnt > 0 {
552				ctx.StatusCode(http.StatusConflict)
553				ctx.JSON(iris.Map{"error": fmt.Sprintf("endpoint value is derived from provisioned gateway %q; update it via PUT /admin/gateway/%s", gwName, gwName)})
554				return
555			}
556		}
557		if err := s.updateEndpoint(&ep); err != nil {
558			ctx.StatusCode(http.StatusInternalServerError)
```


> Some file sections were trimmed for size. Elided symbols are named inside gap markers as `name (file:line)` and preferred in the file header — run another `codegraph_explore` (or `codegraph_node`) with those exact names for their source.
```

**Tool: codegraph_codegraph_explore**

**Input:**
```json
{
  "query": "routeFax full routing flow endpoint selection dispatch webhook gateway",
  "maxFiles": 6
}
```

**Output:**
```
**Exploration: routeFax full routing flow endpoint selection dispatch webhook gateway**

Found 67 symbols across 6 files.

**Blast radius — what depends on these (update/verify before editing)**

- `gatewayEndpointValue` (gofaxserver/gateway_provision.go:516) — 1 caller in `gofaxserver/gateway_provision.go`; no tests found within 3 caller hops
- `gatewayManagingEndpoint` (gofaxserver/gateway_provision.go:464) — 3 callers in `gofaxserver/web.go`, `gofaxserver/gateway_provision.go`; no tests found within 3 caller hops
- `ProvisionGatewayFromEndpoint` (gofaxserver/gateway_provision.go:974) — 1 caller in `gofaxserver/web_gateways.go`; no tests found within 3 caller hops
- `ProvisionGatewayFromEndpointSpec` (gofaxserver/gateway_provision.go:966) — 1 caller in `gofaxserver/gateway_provision.go`; no tests found within 3 caller hops
- `routeFax` (gofaxserver/router.go:48) — 1 caller in `gofaxserver/router.go`; no tests found within 3 caller hops

**Source Code**

> The code below is the **verbatim, current on-disk source** of these files — re-read from disk on this call and line-numbered, byte-for-byte identical to what the Read tool returns. It is NOT a summary, outline, or stale cache. Treat each block as a Read you have already performed: do not Read a file shown here.

**`gofaxserver/router.go`** — summarizeEndpoints(calls), calls(calls), Router(instantiates), Router(references), Router(struct), +20 more

```go
45		}
46	}
47	
48	func (r *Router) routeFax(fax *FaxJob) {
49		start := time.Now()
50	
51		// --- Pre-transform snapshot for logs
52		origSrc := fax.CallerIdNumber
53		origDst := fax.CalleeNumber
54	
55		// Apply dialplan transforms
56		srcNum := r.server.Dialplan().ApplyTransformationRules(fax.CallerIdNumber)
57		dstNum := r.server.Dialplan().ApplyTransformationRules(fax.CalleeNumber)
58		fax.CalleeNumber = dstNum
59		fax.CallerIdNumber = srcNum
60		fax.Ts = time.Now()
61	
62		// Resolve tenants / caller ID meta
63		var (
64			srcTenantID uint
65			dstTenantID uint
66		)
67		if srcTenant, _ := r.server.getTenantByNumber(srcNum); srcTenant != nil {
68			fax.SrcTenantID = srcTenant.ID
69			srcTenantID = srcTenant.ID
70	
71			if cid, _ := r.server.getNumber(srcNum); cid != nil {
72				fax.CallerIdName = cid.Name
73				fax.Header = cid.Header
74			} else {
75				fax.Header = fax.CallerIdName
76			}
77			fax.Identifier = fax.CallerIdNumber
78		}
79		if dstTenant, _ := r.server.getTenantByNumber(dstNum); dstTenant != nil {
80			fax.DstTenantID = dstTenant.ID
81			dstTenantID = dstTenant.ID
82		}
83	
84		// Upstreams snapshot for logs
85		upstreams := append([]string(nil), r.server.UpstreamFsGateways...)
86	
87		// High-level routing start log (INFO)
88		r.server.LogManager.SendLog(
89			r.server.LogManager.BuildLog(
90				"Router",
91				"fax routing start",
92				logrus.InfoLevel,
93				map[string]interface{}{
94					"uuid":            fax.UUID.String(),
95					"elapsed_ms":      0,
96					"orig_src":        origSrc,
97					"orig_dst":        origDst,
98					"src_transformed": srcNum,
99					"dst_transformed": dstNum,
100					"src_tenant_id":   srcTenantID,
101					"dst_tenant_id":   dstTenantID,
102					"source_type":     fax.SourceInfo.SourceType,
103					"source_id":       fax.SourceInfo.Source,
104					"upstreams_count": len(upstreams),
105					"upstreams":       upstreams,
106					"caller_id_name":  fax.CallerIdName,
107					"header":          fax.Header,
108				},
109			),
110		)
111	
112		// Emit a lightweight progress tick to UI/consumers. Send a SNAPSHOT, not
113		// the live pointer: this handler continues to mutate fax.Endpoints below,
114		// and the async result persistence (storeQueueFaxResult) classifies the
115		// row from Endpoints — the shared pointer races and can stamp an inbound
116		// reception/bridge as "delivery"/"transmission".
117		tick := *fax
118		r.server.Queue.QueueFaxResult <- QueueFaxResult{Job: &tick}
119	
120		// --- Source-type specific short-circuit (e.g., came from a trusted upstream gateway)
121		switch fax.SourceInfo.SourceType {
122		case "gateway":
123			if contains(r.server.UpstreamFsGateways, fax.SourceInfo.Source) {
124				endpoints, err := r.server.getEndpointsForNumber(dstNum)
125				if err != nil {
126					r.server.LogManager.SendLog(
127						r.server.LogManager.BuildLog(
128							"Router",
129							"upstream->endpoint lookup failed",
130							logrus.ErrorLevel,
131							map[string]interface{}{
132								"uuid":     fax.UUID.String(),
133								"callee":   dstNum,
134								"caller":   srcNum,
135								"error":    err.Error(),
136								"upstream": fax.SourceInfo.Source,
137							},
138						),
139					)
140					// Fall through to default routing below
141				} else {
142					// Success path: log endpoints then queue
143					r.server.LogManager.SendLog(
144						r.server.LogManager.BuildLog(
145							"Router",
146							"upstream->endpoint routing",
147							logrus.InfoLevel,
148							map[string]interface{}{
149								"uuid":            fax.UUID.String(),
150								"callee":          dstNum,
```

**`portal/internal/models/models.go`** — FaxJob(struct)

```go
105		NumberID uint `gorm:"uniqueIndex:idx_user_number;not null" json:"number_id"`
106	}
107	
108	type FaxJob struct {
109		ID               uint       `gorm:"primaryKey" json:"id"`
110		JobUUID          string     `gorm:"index;not null" json:"job_uuid"`
111		OrgID            uint       `gorm:"index;not null" json:"org_id"`
112		UserID           uint       `gorm:"index;not null" json:"user_id"`
113		CallerNumber     string     `gorm:"not null" json:"caller_number"`
114		CalleeNumber     string     `gorm:"not null" json:"callee_number"`
115		OriginalFilename string     `json:"original_filename"`
116		Status           string     `gorm:"index;not null;default:'queued'" json:"status"`
117		Pages            int        `json:"pages"`
118		TotalPages       int        `json:"total_pages"` // document page count when known (0 = unknown)
119		Attempts         int        `json:"attempts"`
120		ResultText       string     `json:"result_text"`
121		LastError        string     `json:"last_error"`
122		SeenActive       bool       `json:"-"` // poller: job observed in /admin/faxes
123		SubmittedAt      time.Time  `json:"submitted_at"`
124		CompletedAt      *time.Time `json:"completed_at"`
125		CreatedAt        time.Time  `json:"created_at"`
126		UpdatedAt        time.Time  `json:"updated_at"`
127	}
128	
129	// InboundFax is a fax received on one of an org's numbers, delivered by
130	// gofaxserver to the portal's inbound endpoint. The PDF is encrypted at
```

**`gofaxserver/gateway_provision.go`** — fsKillGateway(calls), SendLog(calls), BuildLog(calls), GatewayConfig(instantiates), gatewayDir(calls), +43 more

```go
461	// gatewayManagingEndpoint returns the name of the provisioned gateway that
462	// owns the given endpoint, if any. Such endpoints must be managed through the
463	// gateway provisioning API, not edited directly.
464	func (s *Server) gatewayManagingEndpoint(endpointID uint) (string, bool) {
465		var gw GatewayConfig
466		if err := s.DB.Where("endpoint_id = ?", endpointID).First(&gw).Error; err != nil {
467			return "", false
468		}
469		return gw.Name, true
470	}
471	
472	// ---------------------------------------------------------------------------
473	// Gateway alias endpoints

... (gap) ...

963	// ("name:ip") supplies the gateway name and default realm, the chosen
964	// template is rendered and written, and a GatewayConfig row is linked to the
965	// existing endpoint (no new endpoint is created).
966	type ProvisionGatewayFromEndpointSpec struct {
967		EndpointID uint                   `json:"endpoint_id"`
968		TemplateID uint                   `json:"template_id"`
969		Params     map[string]interface{} `json:"params"`
970	}
971	
972	// ProvisionGatewayFromEndpoint renders a gateway XML for an existing
973	// unmanaged endpoint and records the GatewayConfig linkage.
974	func (s *Server) ProvisionGatewayFromEndpoint(spec ProvisionGatewayFromEndpointSpec) (*GatewayStatus, error) {
975		dir, err := gatewayDir()
976		if err != nil {
977			return nil, err
978		}
979	
980		var ep Endpoint
981		if err := s.DB.First(&ep, spec.EndpointID).Error; err != nil {
982			return nil, fmt.Errorf("endpoint %d: %w", spec.EndpointID, err)
983		}
984		if ep.EndpointType != "gateway" {
985			return nil, fmt.Errorf("endpoint %d is type %q, not gateway", ep.ID, ep.EndpointType)
986		}
987		if gwName, managed := s.gatewayManagingEndpoint(ep.ID); managed {
988			return nil, fmt.Errorf("endpoint %d is already managed by gateway %q", ep.ID, gwName)
989		}
990	
991		// Endpoint value is "name" or "name:ip" (see endpointValue).
992		name, ip, _ := strings.Cut(ep.Endpoint, ":")
993		if err := validateGatewayName(name); err != nil {
994			return nil, fmt.Errorf("endpoint %d value %q does not start with a usable gateway name: %w", ep.ID, ep.Endpoint, err)
995		}
996		var existing int64
997		s.DB.Model(&GatewayConfig{}).Where("name = ?", name).Count(&existing)
998		if existing > 0 {
999			return nil, fmt.Errorf("gateway %q is already provisioned", name)
1000		}
1001	
1002		var tpl GatewayTemplate
1003		if err := s.DB.First(&tpl, spec.TemplateID).Error; err != nil {
1004			return nil, fmt.Errorf("template %d: %w", spec.TemplateID, err)
1005		}
1006	
1007		params := provisionDefaults(spec.Params)
1008		if realm, _ := params["realm"].(string); strings.TrimSpace(realm) == "" {
1009			if ip == "" {
1010				return nil, fmt.Errorf("endpoint %d value %q has no IP; params.realm is required", ep.ID, ep.Endpoint)
1011			}
1012			params["realm"] = ip
1013		}
1014		params["name"] = name
1015		rendered, err := renderGatewayTemplate(tpl.Body, params)
1016		if err != nil {
1017			return nil, err
1018		}
1019	
1020		// Write the XML first so a FreeSWITCH failure never leaves a DB-only row.
1021		path, err := writeGatewayFile(dir, name, rendered)
1022		if err != nil {
1023			return nil, err
1024		}
1025		applyGatewayFileOwner(s.LogManager, path)
1026		if err := fsReloadGateways(); err != nil {
1027			os.Remove(path)
1028			return nil, fmt.Errorf("wrote %s but FreeSWITCH reload failed (rolled back): %w", path, err)
1029		}
1030	
1031		paramsJSON, err := encodeParams(params)
1032		if err != nil {
1033			os.Remove(path)
1034			_ = fsKillGateway(name)
1035			return nil, fmt.Errorf("encode gateway params: %w", err)
1036		}
1037		gw := GatewayConfig{
1038			Name:       name,
1039			TemplateID: tpl.ID,
1040			Params:     paramsJSON,
1041			EndpointID: ep.ID,
1042		}
```

**`portal/internal/fsclient/client.go`** — doAdmin(calls), GatewayStatus(instantiates), GatewayStatus(references), Client(struct), doAdmin(method), +26 more

```go
551		return c.doAdmin(http.MethodDelete, fmt.Sprintf("/admin/gateway/templates/%d", id), nil, nil)
552	}
553	
554	func (c *Client) ListGateways() (*GatewayOverview, error) {
555		out := &GatewayOverview{}
556		err := c.doAdmin(http.MethodGet, "/admin/gateways", nil, out)
557		return out, err
558	}
559	
560	func (c *Client) AdoptGateway(file string) (*GatewayStatus, error) {
561		out := &GatewayStatus{}
562		err := c.doAdmin(http.MethodPost, "/admin/gateways/adopt", map[string]string{"file": file}, out)
563		return out, err
564	}
565	
566	func (c *Client) DeleteUnmanagedGateway(name string) error {
567		return c.doAdmin(http.MethodDelete, "/admin/gateways/unmanaged/"+name+"?confirm=true", nil, nil)
568	}
569	
570	func (c *Client) RepairGateway(name string) (*GatewayStatus, error) {
571		out := &GatewayStatus{}
572		err := c.doAdmin(http.MethodPost, "/admin/gateway/"+name+"/repair", nil, out)
573		return out, err
574	}
575	
576	func (c *Client) ProvisionGatewayFromEndpoint(spec ProvisionGatewayFromEndpointSpec) (*GatewayStatus, error) {
577		out := &GatewayStatus{}
578		err := c.doAdmin(http.MethodPost, "/admin/gateways/from-endpoint", spec, out)
579		return out, err
580	}
581	
582	func (c *Client) ProvisionGateway(spec GatewayProvisionSpec) (*GatewayStatus, error) {
583		out := &GatewayStatus{}
```

**`gofaxserver/endpoints.go`** — Endpoint(struct), fsGatewayACL(method), endpointGatewayDialstring(function)

```go
467		return nil, fmt.Errorf("no tenant found for gateway %s", gateway)
468	}
469	
470	func endpointGatewayDialstring(endpoints []string, dstNum string) string {
471		var dsGateways string
472	
473		for n, gw := range endpoints {
474			if n > 0 {
475				dsGateways += "," // prepend comma before all but the first
476			}
477			dsGateways += fmt.Sprintf("sofia/gateway/%v/%v", gw, dstNum)
478		}
479	
480		return dsGateways
481	}
482	
483	// bridgeGatewayTagVar is the per-leg channel variable that records which
484	// upstream gateway an upstream-direction bridge leg was dialed through. Each
```

**`gofaxserver/web.go`** — calls(calls), gatewayManagingEndpoint(calls), loadWebPaths(method), references(references), handleFallbackNumber(references), +16 more

```go
510	
511	// handleUpdateEndpoint updates an existing endpoint using the ID from the URL.
512	func (s *Server) handleUpdateEndpoint(ctx iris.Context) {
513		idStr := ctx.Params().Get("id")
514		id, err := strconv.Atoi(idStr)
515		if err != nil {
516			ctx.StatusCode(http.StatusBadRequest)

... (gap) ...

571	}
572	
573	// handleDeleteEndpoint deletes an endpoint based on the ID provided in the URL.
574	func (s *Server) handleDeleteEndpoint(ctx iris.Context) {
575		idStr := ctx.Params().Get("id")
576		id, err := strconv.Atoi(idStr)
577		if err != nil {
578			ctx.StatusCode(http.StatusBadRequest)
579			ctx.JSON(iris.Map{"error": "invalid endpoint id"})
580			return
581		}
582		if gwName, managed := s.gatewayManagingEndpoint(uint(id)); managed {
583			ctx.StatusCode(http.StatusConflict)
584			ctx.JSON(iris.Map{"error": fmt.Sprintf("endpoint is managed by gateway %q; deprovision via DELETE /admin/gateway/%s", gwName, gwName)})
585			return
586		}
587		if err := s.removeEndpointFromDB(uint(id)); err != nil {
588			ctx.StatusCode(http.StatusInternalServerError)
589			ctx.JSON(iris.Map{"error": "failed to delete endpoint: " + err.Error()})
590			return
591		}
592	
593		err = s.loadEndpoints()
594		if err != nil {
595			ctx.StatusCode(http.StatusInternalServerError)
596			ctx.JSON(iris.Map{"error": "added endpoint but failed to reload: " + err.Error()})
597			return
598		}
599	
600		ctx.JSON(iris.Map{"message": "endpoint deleted successfully"})
601	}
602	
```


> Some file sections were trimmed for size. Elided symbols are named inside gap markers as `name (file:line)` and preferred in the file header — run another `codegraph_explore` (or `codegraph_node`) with those exact names for their source.
```

---

## Assistant (Plan · MiniMax-M4 · 4.9s)

_Thinking:_

Let me look at the actual files directly for full context. Key files:
- gofaxserver/endpoints.go (full)
- gofaxserver/router.go (full)
- gofaxserver/notify.go
- gofaxserver/gateway_provision.go
- gofaxserver/queue.go
- portal/internal/api/handlers_admin.go (endpoints part)
- portal frontend endpoints view
- fax log / trace breakdown in portal

Let me use explore agents in parallel for thoroughness, plus read key files.

Let me first read the core files.

**Tool: read**

**Input:**
```json
{
  "filePath": "/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/endpoints.go"
}
```

**Output:**
```
<path>/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/endpoints.go</path>
<type>file</type>
<content>
1: // This file is part of gofaxserver - https://github.com/sagostin/gofaxserver
2: // Copyright (C) 2025-2026 Shaun Agostinho
3: //
4: // This program is free software; you can redistribute it and/or
5: // modify it under the terms of the GNU General Public License
6: // as published by the Free Software Foundation; version 2
7: // of the License.
8: //
9: // This program is distributed in the hope that it will be useful,
10: // but WITHOUT ANY WARRANTY; without even the implied warranty of
11: // MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
12: // GNU General Public License for more details.
13: //
14: // You should have received a copy of the GNU General Public License
15: // along with this program; if not, write to the Free Software
16: // Foundation, Inc., 51 Franklin Street, Fifth Floor, Boston, MA  02110-1301, USA.
17: 
18: package gofaxserver
19: 
20: import (
21: 	"context"
22: 	"errors"
23: 	"fmt"
24: 	"net"
25: 	"strings"
26: 	"time"
27: 
28: 	"github.com/sirupsen/logrus"
29: )
30: 
31: // aclResolver resolves hostname-valued gateway ACL entries to IPs.
32: // Package-level var so tests can stub DNS.
33: var aclResolver interface {
34: 	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
35: } = net.DefaultResolver
36: 
37: // aclResolveTimeout bounds a single DNS lookup during ACL resolution.
38: const aclResolveTimeout = 5 * time.Second
39: 
40: // splitGatewayACLHost returns the host portion of a "name:host" gateway ACL
41: // entry. Gateway names never contain ':' (see gatewayNameRe), so splitting
42: // on the first colon is unambiguous.
43: func splitGatewayACLHost(entry string) (host string, ok bool) {
44: 	idx := strings.Index(entry, ":")
45: 	if idx < 0 || idx+1 >= len(entry) {
46: 		return "", false
47: 	}
48: 	return entry[idx+1:], true
49: }
50: 
51: // resolveGatewayACLs resolves hostname-valued gateway ACL entries to their
52: // IP addresses. Literal-IP and legacy IP-only entries are skipped (they match
53: // directly in fsGatewayACL). Returns the resolved map plus the entries whose
54: // lookup failed. Performs DNS lookups — call without holding s.mu.
55: func resolveGatewayACLs(entries []string) (resolved map[string][]string, failures map[string]error) {
56: 	resolved = make(map[string][]string)
57: 	failures = make(map[string]error)
58: 	for _, entry := range entries {
59: 		host, ok := splitGatewayACLHost(entry)
60: 		if !ok || net.ParseIP(host) != nil {
61: 			continue
62: 		}
63: 		ctx, cancel := context.WithTimeout(context.Background(), aclResolveTimeout)
64: 		addrs, err := aclResolver.LookupIPAddr(ctx, host)
65: 		cancel()
66: 		if err != nil {
67: 			failures[entry] = err
68: 			continue
69: 		}
70: 		ips := make([]string, 0, len(addrs))
71: 		for _, a := range addrs {
72: 			ips = append(ips, a.IP.String())
73: 		}
74: 		resolved[entry] = ips
75: 	}
76: 	return resolved, failures
77: }
78: 
79: // this will control the endpoints, endpoints are the gateways/sip trunks,
80: // or webhooks that will be used to deliver faxes and such
81: 
82: /*
83: 
84: - we will support adding endpoints to tenants dynamically via the api and the web interface (eventually)
85: - will need to figure out how to be able to add new xml to freeswitch to configure new FS gateways / endpoints
86: 
87: */
88: 
89: // endpoints are assigned to either a tenant or a tenant's number, so we can have multiple numbers with different endpoints
90: // when an endpoint has a tenant endpoint and a tenant endpoint, the number endpoint will take priority
91: 
92: type Endpoint struct {
93: 	ID           uint   `gorm:"primaryKey" json:"id"`
94: 	Type         string `json:"type"`          // tenant, or number, or "global"
95: 	TypeID       uint   `json:"type_id"`       // id of type, either tenant or number id
96: 	EndpointType string `json:"endpoint_type"` // webhook, gateway (gateway is for freeswitch), or email, or freeswitch (which would be in the format of say /external/sofia/gateway/gatewayname or something else for TDM routing)
97: 	Endpoint     string `json:"endpoint"`      // if type=gateway then this is the freeswitch gateway name, otherwise, it's the webhook url, or email address (or multiple email addresses separated by semi-colons), gateways will have gatewayname:publicIP for acl rules / matching
98: 	Priority     uint   `json:"priority"`      // priority from 0 to any? 0 being the highest priority - if priority is 666 then we will ignore it as an option for sending out? or should we handle based on general var in
99: 	Bridge       bool   `json:"bridge"`        // if gateway for fax is set to bridge / from a bridge enabled gateway, it will use bridge mode instead of rxfax and txfax
100: }
101: 
102: // todo
103: 
104: // loadEndpoints loads all Endpoint records from the database into the in-memory maps.
105: func (s *Server) loadEndpoints() error {
106: 	var endpoints []Endpoint
107: 	if err := s.DB.Find(&endpoints).Error; err != nil {
108: 		return fmt.Errorf("failed to load endpoints: %w", err)
109: 	}
110: 
111: 	s.mu.Lock()
112: 
113: 	// Reset the endpoint maps.
114: 	s.TenantEndpoints = make(map[uint][]*Endpoint)
115: 	s.NumberEndpoints = make(map[string][]*Endpoint)
116: 	s.Endpoints = make(map[string]*Endpoint)
117: 	s.UpstreamFsGateways = make([]string, 0)
118: 	s.GatewayEndpointsACL = []string{}
119: 
120: 	// Process each endpoint and place it in the proper map.
121: 	for _, ep := range endpoints {
122: 		// add to general endpoint map with TYPE/ENDPOINT
123: 		s.Endpoints[ep.Type+"/"+ep.Endpoint] = &ep
124: 
125: 		epCopy := ep // create a copy for taking a pointer
126: 		switch epCopy.EndpointType {
127: 		case "gateway":
128: 			// add any endpoints with type of gateway to the ACL list for allowed FS calls
129: 			s.GatewayEndpointsACL = append(s.GatewayEndpointsACL, ep.Endpoint)
130: 		}
131: 
132: 		switch epCopy.Type {
133: 		case "global":
134: 			switch epCopy.EndpointType {
135: 			case "gateway":
136: 				s.UpstreamFsGateways = append(s.UpstreamFsGateways, strings.Split(ep.Endpoint, ":")[0])
137: 			}
138: 		case "tenant":
139: 			s.TenantEndpoints[epCopy.TypeID] = append(s.TenantEndpoints[epCopy.TypeID], &epCopy)
140: 		case "number":
141: 			// Find the phone number corresponding to this tenant number ID.
142: 			var numberStr string
143: 			for _, tn := range s.TenantNumbers {
144: 				if tn.ID == epCopy.TypeID {
145: 					numberStr = tn.Number
146: 					break
147: 				}
148: 			}
149: 			if numberStr == "" {
150: 				// Optionally log a warning if a tenant number isn’t found.
151: 				s.LogManager.SendLog(s.LogManager.BuildLog(
152: 					"Endpoint.Load",
153: 					fmt.Sprintf("tenant number with id %d not found for endpoint id %d", epCopy.TypeID, epCopy.ID),
154: 					logrus.WarnLevel,
155: 					nil,
156: 				))
157: 				continue
158: 			}
159: 			s.NumberEndpoints[numberStr] = append(s.NumberEndpoints[numberStr], &epCopy)
160: 		default:
161: 			// Optionally handle other endpoint types (e.g. "global") if needed.
162: 		}
163: 	}
164: 	aclEntries := append([]string(nil), s.GatewayEndpointsACL...)
165: 	s.mu.Unlock()
166: 
167: 	// Resolve hostname-valued ACL entries outside the lock — DNS lookups may
168: 	// block and must not stall inbound call handling. Entries that fail to
169: 	// resolve here fail closed (no IPs) until the gateway monitor re-resolves.
170: 	resolved, failures := resolveGatewayACLs(aclEntries)
171: 	for entry, err := range failures {
172: 		s.LogManager.SendLog(s.LogManager.BuildLog(
173: 			"Endpoint.Load",
174: 			fmt.Sprintf("gateway ACL entry %q failed DNS resolution: %v (inbound calls will fail ACL until resolved)", entry, err),
175: 			logrus.WarnLevel,
176: 			map[string]interface{}{"endpoint": entry},
177: 		))
178: 	}
179: 	s.mu.Lock()
180: 	s.GatewayACLResolved = resolved
181: 	s.mu.Unlock()
182: 
183: 	// Endpoint changes may legitimize a previously banned source IP (e.g. a
184: 	// customer's PBX was added after it tripped the brute-force sentry).
185: 	s.reconcileBans()
186: 	return nil
187: }
188: 
189: // reconcileBans releases sentry bans whose IP now matches a gateway ACL.
190: // Nil-safe: a no-op while the sentry is disabled or not yet started
191: // (loadEndpoints runs before sentry init during Server.Start).
192: func (s *Server) reconcileBans() {
193: 	if s.IPSentry != nil {
194: 		s.IPSentry.Reconcile()
195: 	}
196: }
197: 
198: // addEndpointToDB persists a new endpoint to the database and then adds it to the in-memory map.
199: func (s *Server) addEndpointToDB(endpoint *Endpoint) error {
200: 	// Persist the endpoint to the database.
201: 	if err := s.DB.Create(endpoint).Error; err != nil {
202: 		return fmt.Errorf("failed to add endpoint to database: %w", err)
203: 	}
204: 
205: 	// Add the endpoint to the in-memory map.
206: 	s.mu.Lock()
207: 	defer s.mu.Unlock()
208: 	switch endpoint.Type {
209: 	case "tenant":
210: 		s.TenantEndpoints[endpoint.TypeID] = append(s.TenantEndpoints[endpoint.TypeID], endpoint)
211: 	case "number":
212: 		// Find the tenant number's phone string.
213: 		var numberStr string
214: 		for _, tn := range s.TenantNumbers {
215: 			if tn.ID == endpoint.TypeID {
216: 				numberStr = tn.Number
217: 				break
218: 			}
219: 		}
220: 		if numberStr == "" {
221: 			return fmt.Errorf("tenant number with id %d not found", endpoint.TypeID)
222: 		}
223: 		s.NumberEndpoints[numberStr] = append(s.NumberEndpoints[numberStr], endpoint)
224: 	case "global":
225: 		// Global endpoints represent upstream carrier gateways shared across all tenants.
226: 		// type_id is unused (0); only the gateway name (Endpoint) matters for routing.
227: 		if endpoint.EndpointType == "gateway" {
228: 			gwName := strings.Split(endpoint.Endpoint, ":")[0]
229: 			s.UpstreamFsGateways = append(s.UpstreamFsGateways, gwName)
230: 		}
231: 		s.Endpoints[endpoint.Type+"/"+endpoint.Endpoint] = endpoint
232: 	default:
233: 		return fmt.Errorf("unknown endpoint type: %s", endpoint.Type)
234: 	}
235: 	return nil
236: }
237: 
238: // removeEndpointFromDB deletes an endpoint from the database and removes it from the in-memory maps.
239: func (s *Server) removeEndpointFromDB(endpointID uint) error {
240: 	// Delete the endpoint from the database.
241: 	if err := s.DB.Delete(&Endpoint{}, endpointID).Error; err != nil {
242: 		return fmt.Errorf("failed to delete endpoint from database: %w", err)
243: 	}
244: 	// Remove it from the in-memory maps.
245: 	return s.removeEndpoint(endpointID)
246: }
247: 
248: // updateEndpoint updates an existing endpoint in the database and then refreshes it in the in-memory maps.
249: func (s *Server) updateEndpoint(endpoint *Endpoint) error {
250: 	// Save the updated endpoint to the database.
251: 	if err := s.DB.Save(endpoint).Error; err != nil {
252: 		return fmt.Errorf("failed to update endpoint in database: %w", err)
253: 	}
254: 
255: 	// Remove the existing endpoint from the in-memory maps.
256: 	if err := s.removeEndpoint(endpoint.ID); err != nil {
257: 		return fmt.Errorf("failed to remove old endpoint from memory: %w", err)
258: 	}
259: 
260: 	// Add the updated endpoint back into the in-memory maps.
261: 	s.mu.Lock()
262: 	defer s.mu.Unlock()
263: 	switch endpoint.Type {
264: 	case "tenant":
265: 		s.TenantEndpoints[endpoint.TypeID] = append(s.TenantEndpoints[endpoint.TypeID], endpoint)
266: 	case "number":
267: 		var numberStr string
268: 		for _, tn := range s.TenantNumbers {
269: 			if tn.ID == endpoint.TypeID {
270: 				numberStr = tn.Number
271: 				break
272: 			}
273: 		}
274: 		if numberStr == "" {
275: 			return fmt.Errorf("tenant number with id %d not found", endpoint.TypeID)
276: 		}
277: 		s.NumberEndpoints[numberStr] = append(s.NumberEndpoints[numberStr], endpoint)
278: 	case "global":
279: 		if endpoint.EndpointType == "gateway" {
280: 			gwName := strings.Split(endpoint.Endpoint, ":")[0]
281: 			s.UpstreamFsGateways = append(s.UpstreamFsGateways, gwName)
282: 		}
283: 		s.Endpoints[endpoint.Type+"/"+endpoint.Endpoint] = endpoint
284: 	default:
285: 		return fmt.Errorf("unknown endpoint type: %s", endpoint.Type)
286: 	}
287: 	return nil
288: }
289: 
290: // addEndpoint adds a new endpoint. Depending on endpoint.Type, it is stored under the tenant or the number.
291: func (s *Server) addEndpoint(endpoint *Endpoint) error {
292: 	s.mu.Lock()
293: 	defer s.mu.Unlock()
294: 
295: 	switch endpoint.Type {
296: 	case "tenant":
297: 		// For tenant endpoints, TypeID is the tenant's ID.
298: 		s.TenantEndpoints[endpoint.TypeID] = append(s.TenantEndpoints[endpoint.TypeID], endpoint)
299: 	case "number":
300: 		// For number endpoints, we must first find the tenant number using the TenantNumber ID.
301: 		var numberStr string
302: 		for _, tn := range s.TenantNumbers {
303: 			if tn.ID == endpoint.TypeID {
304: 				numberStr = tn.Number
305: 				break
306: 			}
307: 		}
308: 		if numberStr == "" {
309: 			return fmt.Errorf("tenant number with id %d not found", endpoint.TypeID)
310: 		}
311: 		s.NumberEndpoints[numberStr] = append(s.NumberEndpoints[numberStr], endpoint)
312: 	case "global":
313: 		if endpoint.EndpointType == "gateway" {
314: 			gwName := strings.Split(endpoint.Endpoint, ":")[0]
315: 			s.UpstreamFsGateways = append(s.UpstreamFsGateways, gwName)
316: 		}
317: 		s.Endpoints[endpoint.Type+"/"+endpoint.Endpoint] = endpoint
318: 	default:
319: 		return fmt.Errorf("unknown endpoint type: %s", endpoint.Type)
320: 	}
321: 	return nil
322: }
323: 
324: // removeEndpoint removes an endpoint by its ID. This function scans both maps.
325: func (s *Server) removeEndpoint(endpointID uint) error {
326: 	s.mu.Lock()
327: 	defer s.mu.Unlock()
328: 
329: 	// Remove from tenant endpoints.
330: 	for tenantID, endpoints := range s.TenantEndpoints {
331: 		for i, ep := range endpoints {
332: 			if ep.ID == endpointID {
333: 				s.TenantEndpoints[tenantID] = append(endpoints[:i], endpoints[i+1:]...)
334: 				return nil
335: 			}
336: 		}
337: 	}
338: 
339: 	// Remove from number endpoints.
340: 	for numberStr, endpoints := range s.NumberEndpoints {
341: 		for i, ep := range endpoints {
342: 			if ep.ID == endpointID {
343: 				s.NumberEndpoints[numberStr] = append(endpoints[:i], endpoints[i+1:]...)
344: 				return nil
345: 			}
346: 		}
347: 	}
348: 
349: 	// Remove from global endpoints (UpstreamFsGateways + Endpoints map).
350: 	for i, gwName := range s.UpstreamFsGateways {
351: 		// Find the matching endpoint by its gateway-name prefix.
352: 		matched := false
353: 		for _, ep := range s.Endpoints {
354: 			if ep.ID == endpointID && ep.Type == "global" && strings.HasPrefix(ep.Endpoint, gwName+":") || (ep.ID == endpointID && ep.Type == "global" && ep.Endpoint == gwName) {
355: 				matched = true
356: 				break
357: 			}
358: 		}
359: 		if matched {
360: 			s.UpstreamFsGateways = append(s.UpstreamFsGateways[:i], s.UpstreamFsGateways[i+1:]...)
361: 			break
362: 		}
363: 	}
364: 	for k, ep := range s.Endpoints {
365: 		if ep.ID == endpointID {
366: 			delete(s.Endpoints, k)
367: 			return nil
368: 		}
369: 	}
370: 
371: 	return fmt.Errorf("endpoint with id %d not found", endpointID)
372: }
373: 
374: func (s *Server) fsGatewayACL(ip string) (string, error) {
375: 	s.mu.RLock()
376: 	defer s.mu.RUnlock()
377: 	for _, k := range s.GatewayEndpointsACL {
378: 		// Gateway endpoints are stored as "name:publicIP". Compare the IP
379: 		// portion exactly — substring matching would let e.g. source IP
380: 		// "92.168.1.1" match an ACL entry for "192.168.1.10".
381: 		if idx := strings.Index(k, ":"); idx >= 0 {
382: 			if k[idx+1:] == ip {
383: 				return k, nil
384: 			}
385: 			continue
386: 		}
387: 		// Legacy entries without an IP suffix match only on exact equality
388: 		// (e.g. an entry that is just an IP address).
389: 		if k == ip {
390: 			return k, nil
391: 		}
392: 	}
393: 
394: 	// Hostname-valued entries match against their last successful DNS
395: 	// resolution (see resolveGatewayACLs / gateway monitor refresh).
396: 	for _, k := range s.GatewayEndpointsACL {
397: 		for _, resolvedIP := range s.GatewayACLResolved[k] {
398: 			if resolvedIP == ip {
399: 				return k, nil
400: 			}
401: 		}
402: 	}
403: 
404: 	return "", errors.New("unable to find matching gateway from sending IP")
405: }
406: 
407: // getEndpointByName gets the endpoint by given endpoint name - eg. pbx_test
408: //
409: // Multiple endpoints can route onto the same gateway (gateway alias
410: // endpoints), so exact gateway-name matches (the part before ":") are
411: // preferred over the legacy substring match; the substring pass remains as a
412: // fallback for callers passing partial names. With several exact matches the
413: // choice is arbitrary — aliases of one gateway are dialstring-identical, and
414: // per-number bridge decisions use checkForBridge, not this function.
415: func (s *Server) getEndpointByName(name string) (*Endpoint, error) {
416: 	var substringHit *Endpoint
417: 	for epName, ep := range s.Endpoints {
418: 		gwName, _, _ := strings.Cut(ep.Endpoint, ":")
419: 		if gwName == name {
420: 			return ep, nil
421: 		}
422: 		if substringHit == nil && strings.Contains(epName, name) {
423: 			substringHit = ep
424: 		}
425: 	}
426: 	if substringHit != nil {
427: 		return substringHit, nil
428: 	}
429: 
430: 	return nil, errors.New("unable to find endpoint by name")
431: }
432: 
433: // getTenantByGateway resolves the tenant that owns a gateway endpoint:
434: // tenant-scoped gateway endpoints map directly; number-scoped ones map
435: // through their tenant number. Global (upstream) gateways match nothing, so
436: // carrier trunks never resolve to a tenant. Used as a fallback when
437: // number-based tenant lookup fails — e.g. an unregistered caller ID
438: // arriving on a per-tenant PBX trunk, where the arrival gateway is the only
439: // reliable tenant signal.
440: func (s *Server) getTenantByGateway(gateway string) (*Tenant, error) {
441: 	s.mu.RLock()
442: 	defer s.mu.RUnlock()
443: 
444: 	matches := func(ep *Endpoint) bool {
445: 		return ep.EndpointType == "gateway" && strings.Split(ep.Endpoint, ":")[0] == gateway
446: 	}
447: 	for tenantID, eps := range s.TenantEndpoints {
448: 		for _, ep := range eps {
449: 			if matches(ep) {
450: 				if t, ok := s.Tenants[tenantID]; ok {
451: 					return t, nil
452: 				}
453: 			}
454: 		}
455: 	}
456: 	for number, eps := range s.NumberEndpoints {
457: 		for _, ep := range eps {
458: 			if matches(ep) {
459: 				if tn, ok := s.TenantNumbers[number]; ok {
460: 					if t, ok := s.Tenants[tn.TenantID]; ok {
461: 						return t, nil
462: 					}
463: 				}
464: 			}
465: 		}
466: 	}
467: 	return nil, fmt.Errorf("no tenant found for gateway %s", gateway)
468: }
469: 
470: func endpointGatewayDialstring(endpoints []string, dstNum string) string {
471: 	var dsGateways string
472: 
473: 	for n, gw := range endpoints {
474: 		if n > 0 {
475: 			dsGateways += "," // prepend comma before all but the first
476: 		}
477: 		dsGateways += fmt.Sprintf("sofia/gateway/%v/%v", gw, dstNum)
478: 	}
479: 
480: 	return dsGateways
481: }
482: 
483: // bridgeGatewayTagVar is the per-leg channel variable that records which
484: // upstream gateway an upstream-direction bridge leg was dialed through. Each
485: // b-leg exports it to the a-leg on answer (export_vars), so the winning
486: // gateway shows up as variable_gofax_bridge_gw on the a-leg's events.
487: const bridgeGatewayTagVar = "gofax_bridge_gw"
488: 
489: // bridgeAttempt records one dialed upstream b-leg of a bridged call: the
490: // gateway it went out on (from the leg's gofax_bridge_gw tag, set at channel
491: // creation so even failed attempts carry it) and the hangup cause that leg
492: // produced. Failed bridges never answer, so CHANNEL_BRIDGE-based attribution
493: // never fires — the attempts list is how the responding gateway is
494: // identified in that case.
495: type bridgeAttempt struct {
496: 	Gateway     string
497: 	HangupCause string
498: }
499: 
500: // resolveUpstreamBridgeGateway returns the gateway to attribute an upstream
501: // bridge to. An answered bridge has already resolved its winning gateway
502: // (current != "upstream") and is left alone; a failed bridge attributes to
503: // the last attempted gateway — the one whose response became the call's
504: // final hangup cause. No attempts recorded → the placeholder is kept.
505: func resolveUpstreamBridgeGateway(current string, attempts []bridgeAttempt) string {
506: 	if current != "upstream" || len(attempts) == 0 {
507: 		return current
508: 	}
509: 	return attempts[len(attempts)-1].Gateway
510: }
511: 
512: // outboundGatewayTagVar is the per-leg channel variable that records which
513: // gateway an outbound (txfax) call leg was dialed through. Unlike the bridge
514: // case there is no b-leg: the originated channel IS the gateway leg, so the
515: // winning leg's variable rides the channel directly and shows up as
516: // variable_gofax_gw on its events (spandsp custom events carry channel
517: // variables).
518: const outboundGatewayTagVar = "gofax_gw"
519: 
520: // endpointGatewayDialstringTagged builds the same comma-separated failover
521: // dialstring as endpointGatewayDialstring, but tags every leg with
522: // bridgeGatewayTagVar=<gw> and export_vars so the a-leg learns which gateway
523: // actually answered once bridged. Gateway attribution only — the failover
524: // order and call flow are unchanged.
525: func endpointGatewayDialstringTagged(endpoints []string, dstNum string) string {
526: 	var dsGateways string
527: 
528: 	for n, gw := range endpoints {
529: 		if n > 0 {
530: 			dsGateways += ","
531: 		}
532: 		dsGateways += fmt.Sprintf("[%s=%v,export_vars=%s]sofia/gateway/%v/%v",
533: 			bridgeGatewayTagVar, gw, bridgeGatewayTagVar, gw, dstNum)
534: 	}
535: 
536: 	return dsGateways
537: }
538: 
539: // endpointGatewayDialstringOutboundTagged builds the same comma-separated
540: // failover dialstring as endpointGatewayDialstring, but tags every leg with
541: // outboundGatewayTagVar=<gw> so the winning channel (the txfax leg itself)
542: // carries variable_gofax_gw on its events and the actual gateway used can be
543: // recorded on the job result. Gateway attribution only — the failover order
544: // and call flow are unchanged.
545: func endpointGatewayDialstringOutboundTagged(endpoints []string, dstNum string) string {
546: 	var dsGateways string
547: 
548: 	for n, gw := range endpoints {
549: 		if n > 0 {
550: 			dsGateways += ","
551: 		}
552: 		dsGateways += fmt.Sprintf("[%s=%v]sofia/gateway/%v/%v",
553: 			outboundGatewayTagVar, gw, gw, dstNum)
554: 	}
555: 
556: 	return dsGateways
557: }

(End of file - total 557 lines)
</content>
```

**Tool: read**

**Input:**
```json
{
  "filePath": "/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/router.go"
}
```

**Output:**
```
<path>/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/router.go</path>
<type>file</type>
<content>
1: // This file is part of gofaxserver - https://github.com/sagostin/gofaxserver
2: // Copyright (C) 2025-2026 Shaun Agostinho
3: //
4: // This program is free software; you can redistribute it and/or
5: // modify it under the terms of the GNU General Public License
6: // as published by the Free Software Foundation; version 2
7: // of the License.
8: //
9: // This program is distributed in the hope that it will be useful,
10: // but WITHOUT ANY WARRANTY; without even the implied warranty of
11: // MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
12: // GNU General Public License for more details.
13: //
14: // You should have received a copy of the GNU General Public License
15: // along with this program; if not, write to the Free Software
16: // Foundation, Inc., 51 Franklin Street, Fifth Floor, Boston, MA  02110-1301, USA.
17: 
18: package gofaxserver
19: 
20: import (
21: 	"errors"
22: 	"fmt"
23: 	"strings"
24: 	"time"
25: 
26: 	"github.com/sirupsen/logrus"
27: )
28: 
29: type Router struct {
30: 	server   *Server
31: 	numbers  []string // list of supported numbers, this will dynamically be reloaded when/if we add more numbers n garbage
32: 	dialplan []string // list of supported dialplans, this will dynamically be reloaded when/if we add more dialplans n garbage
33: }
34: 
35: func NewRouter(server *Server) *Router {
36: 	return &Router{server: server}
37: }
38: 
39: func (r *Router) Start() {
40: 	// we will have multiple channels to route messages to/from freeswitch, along with channels for the inbound webhook requests, etc.
41: 	for {
42: 		// these are inbound messages from freeswitch (carrier trunks, vs pbx trunks)
43: 		fax := <-r.server.FaxJobRouting
44: 		go r.routeFax(fax)
45: 	}
46: }
47: 
48: func (r *Router) routeFax(fax *FaxJob) {
49: 	start := time.Now()
50: 
51: 	// --- Pre-transform snapshot for logs
52: 	origSrc := fax.CallerIdNumber
53: 	origDst := fax.CalleeNumber
54: 
55: 	// Apply dialplan transforms
56: 	srcNum := r.server.Dialplan().ApplyTransformationRules(fax.CallerIdNumber)
57: 	dstNum := r.server.Dialplan().ApplyTransformationRules(fax.CalleeNumber)
58: 	fax.CalleeNumber = dstNum
59: 	fax.CallerIdNumber = srcNum
60: 	fax.Ts = time.Now()
61: 
62: 	// Resolve tenants / caller ID meta
63: 	var (
64: 		srcTenantID uint
65: 		dstTenantID uint
66: 	)
67: 	if srcTenant, _ := r.server.getTenantByNumber(srcNum); srcTenant != nil {
68: 		fax.SrcTenantID = srcTenant.ID
69: 		srcTenantID = srcTenant.ID
70: 
71: 		if cid, _ := r.server.getNumber(srcNum); cid != nil {
72: 			fax.CallerIdName = cid.Name
73: 			fax.Header = cid.Header
74: 		} else {
75: 			fax.Header = fax.CallerIdName
76: 		}
77: 		fax.Identifier = fax.CallerIdNumber
78: 	}
79: 	if dstTenant, _ := r.server.getTenantByNumber(dstNum); dstTenant != nil {
80: 		fax.DstTenantID = dstTenant.ID
81: 		dstTenantID = dstTenant.ID
82: 	}
83: 
84: 	// Upstreams snapshot for logs
85: 	upstreams := append([]string(nil), r.server.UpstreamFsGateways...)
86: 
87: 	// High-level routing start log (INFO)
88: 	r.server.LogManager.SendLog(
89: 		r.server.LogManager.BuildLog(
90: 			"Router",
91: 			"fax routing start",
92: 			logrus.InfoLevel,
93: 			map[string]interface{}{
94: 				"uuid":            fax.UUID.String(),
95: 				"elapsed_ms":      0,
96: 				"orig_src":        origSrc,
97: 				"orig_dst":        origDst,
98: 				"src_transformed": srcNum,
99: 				"dst_transformed": dstNum,
100: 				"src_tenant_id":   srcTenantID,
101: 				"dst_tenant_id":   dstTenantID,
102: 				"source_type":     fax.SourceInfo.SourceType,
103: 				"source_id":       fax.SourceInfo.Source,
104: 				"upstreams_count": len(upstreams),
105: 				"upstreams":       upstreams,
106: 				"caller_id_name":  fax.CallerIdName,
107: 				"header":          fax.Header,
108: 			},
109: 		),
110: 	)
111: 
112: 	// Emit a lightweight progress tick to UI/consumers. Send a SNAPSHOT, not
113: 	// the live pointer: this handler continues to mutate fax.Endpoints below,
114: 	// and the async result persistence (storeQueueFaxResult) classifies the
115: 	// row from Endpoints — the shared pointer races and can stamp an inbound
116: 	// reception/bridge as "delivery"/"transmission".
117: 	tick := *fax
118: 	r.server.Queue.QueueFaxResult <- QueueFaxResult{Job: &tick}
119: 
120: 	// --- Source-type specific short-circuit (e.g., came from a trusted upstream gateway)
121: 	switch fax.SourceInfo.SourceType {
122: 	case "gateway":
123: 		if contains(r.server.UpstreamFsGateways, fax.SourceInfo.Source) {
124: 			endpoints, err := r.server.getEndpointsForNumber(dstNum)
125: 			if err != nil {
126: 				r.server.LogManager.SendLog(
127: 					r.server.LogManager.BuildLog(
128: 						"Router",
129: 						"upstream->endpoint lookup failed",
130: 						logrus.ErrorLevel,
131: 						map[string]interface{}{
132: 							"uuid":     fax.UUID.String(),
133: 							"callee":   dstNum,
134: 							"caller":   srcNum,
135: 							"error":    err.Error(),
136: 							"upstream": fax.SourceInfo.Source,
137: 						},
138: 					),
139: 				)
140: 				// Fall through to default routing below
141: 			} else {
142: 				// Success path: log endpoints then queue
143: 				r.server.LogManager.SendLog(
144: 					r.server.LogManager.BuildLog(
145: 						"Router",
146: 						"upstream->endpoint routing",
147: 						logrus.InfoLevel,
148: 						map[string]interface{}{
149: 							"uuid":            fax.UUID.String(),
150: 							"callee":          dstNum,
151: 							"caller":          srcNum,
152: 							"upstream":        fax.SourceInfo.Source,
153: 							"endpoints_count": len(endpoints),
154: 							"endpoints":       summarizeEndpoints(endpoints),
155: 						},
156: 					),
157: 				)
158: 				fax.Endpoints = endpoints
159: 				r.server.Queue.Queue <- fax
160: 				return
161: 			}
162: 		}
163: 	}
164: 
165: 	// --- Standard: try direct endpoints for the destination
166: 	endpoints, err := r.server.getEndpointsForNumber(dstNum)
167: 	if err == nil && len(endpoints) > 0 {
168: 		r.server.LogManager.SendLog(
169: 			r.server.LogManager.BuildLog(
170: 				"Router",
171: 				"direct endpoint routing",
172: 				logrus.InfoLevel,
173: 				map[string]interface{}{
174: 					"uuid":            fax.UUID.String(),
175: 					"callee":          dstNum,
176: 					"caller":          srcNum,
177: 					"endpoints_count": len(endpoints),
178: 					"endpoints":       summarizeEndpoints(endpoints),
179: 				},
180: 			),
181: 		)
182: 		fax.Endpoints = endpoints
183: 		r.server.Queue.Queue <- fax
184: 		return
185: 	}
186: 
187: 	// --- Fallback: route to upstream FreeSWITCH gateways (priority 999 global batch)
188: 	if len(upstreams) == 0 {
189: 		if fax.NotifyOnly {
190: 			// Notify-only jobs (failed receptions, bridged calls) attempt no
191: 			// delivery, so missing endpoints/upstreams must not drop them:
192: 			// the queue's notify tail still needs to dispatch notifications
193: 			// and store the outcome.
194: 			r.server.LogManager.SendLog(
195: 				r.server.LogManager.BuildLog(
196: 					"Router",
197: 					"notify-only job with no endpoints/upstreams; enqueueing for notify dispatch",
198: 					logrus.InfoLevel,
199: 					map[string]interface{}{
200: 						"uuid":   fax.UUID.String(),
201: 						"callee": dstNum,
202: 						"caller": srcNum,
203: 					},
204: 				),
205: 			)
206: 			fax.Endpoints = nil
207: 			r.server.Queue.Queue <- fax
208: 			return
209: 		}
210: 		// Nothing to fall back to—log and drop (or you could NACK/notify)
211: 		r.server.LogManager.SendLog(
212: 			r.server.LogManager.BuildLog(
213: 				"Router",
214: 				"no direct endpoints and no upstreams available",
215: 				logrus.ErrorLevel,
216: 				map[string]interface{}{
217: 					"uuid":   fax.UUID.String(),
218: 					"callee": dstNum,
219: 					"caller": srcNum,
220: 					"error":  fmt.Sprintf("getEndpointsForNumber failed or returned none: %v", err),
221: 				},
222: 			),
223: 		)
224: 		return
225: 	}
226: 
227: 	r.server.LogManager.SendLog(
228: 		r.server.LogManager.BuildLog(
229: 			"Router",
230: 			"falling back to upstream gateways",
231: 			logrus.WarnLevel,
232: 			map[string]interface{}{
233: 				"uuid":            fax.UUID.String(),
234: 				"callee":          dstNum,
235: 				"caller":          srcNum,
236: 				"reason_error":    fmt.Sprintf("%v", err),
237: 				"upstreams_count": len(upstreams),
238: 				"upstreams":       upstreams,
239: 			},
240: 		),
241: 	)
242: 
243: 	eps := make([]*Endpoint, 0, len(upstreams))
244: 	for _, up := range upstreams {
245: 		eps = append(eps, &Endpoint{
246: 			EndpointType: "gateway",
247: 			Endpoint:     up,
248: 			Priority:     999,
249: 			Type:         "global",
250: 			TypeID:       0,
251: 		})
252: 	}
253: 
254: 	r.server.LogManager.SendLog(
255: 		r.server.LogManager.BuildLog(
256: 			"Router",
257: 			"enqueued to upstreams",
258: 			logrus.InfoLevel,
259: 			map[string]interface{}{
260: 				"uuid":            fax.UUID.String(),
261: 				"callee":          dstNum,
262: 				"caller":          srcNum,
263: 				"endpoints_count": len(eps),
264: 				"endpoints":       summarizeEndpoints(eps),
265: 				"elapsed_ms":      time.Since(start).Milliseconds(),
266: 			},
267: 		),
268: 	)
269: 
270: 	// Send to the queue
271: 	fax.Endpoints = eps
272: 	// in routeFax, right before you queue:
273: 	r.server.Queue.Queue <- fax
274: }
275: 
276: // summarizeEndpoints produces a compact, log-friendly view of endpoints.
277: func summarizeEndpoints(eps []*Endpoint) []map[string]interface{} {
278: 	out := make([]map[string]interface{}, 0, len(eps))
279: 	for _, e := range eps {
280: 		out = append(out, map[string]interface{}{
281: 			"type":          e.EndpointType, // e.g., "gateway", "webhook"
282: 			"endpoint":      e.Endpoint,     // address/URL/gateway name
283: 			"priority":      e.Priority,     // uint
284: 			"strategy_type": e.Type,         // e.g., "global"
285: 			"type_id":       e.TypeID,
286: 		})
287: 	}
288: 	return out
289: }
290: 
291: // Updated detectAndRouteToBridge: first attempts to find a bridge-enabled endpoint
292: // for the destination number; if none found, attempts the same for the source number.
293: func (r *Router) detectAndRouteToBridge(dstNumber string, srcNumber string, srcGateway string) (string, bool) {
294: 	// steps to detect and route to bridge
295: 	// 1. if source gateway is in the upstream list, check the destination number, and then see if the corresponding
296: 	// gateway for destination number has bridging enabled
297: 	// 2. if outbound, from not an upstream gateway, check the source gateway to see if bridging is enabled
298: 	// if it is, bridge to far end using upstream gateways
299: 
300: 	// Helper function to check a given number’s endpoints for a single bridge-enabled gateway
301: 
302: 	// Only attempt bridging if the call came in via an upstream Freeswitch gateway
303: 	if contains(r.server.UpstreamFsGateways, srcGateway) {
304: 		//logrus.Printf("upstreams: %v", r.server.UpstreamFsGateways)
305: 		// if the upstream gateways contains the src gateway, then we want to check if the destination number has an endpoint
306: 		// if the destination has an endpoint, and it has bridge mode enabled, then continue
307: 
308: 		bridgeGw, b, err := r.server.checkForBridge(dstNumber)
309: 		if err != nil {
310: 			// this will just continue with normal routing if that's the case
311: 			return "", false
312: 		}
313: 		return bridgeGw, b
314: 	}
315: 	// if the src gateway is not an upstream
316: 	// check the source number to see if it is to be bridged for outbound, also check if the destination is also on the fax server
317: 	// if the destination is on the fax server, we will follow what the far end has enabled, so it will override the bridge "mode"
318: 
319: 	ep, err := r.server.getEndpointByName(srcGateway)
320: 	if err != nil || ep == nil {
321: 		return "", false
322: 	}
323: 
324: 	if !ep.Bridge {
325: 		return "", false
326: 	}
327: 
328: 	// if it is in bridge mode, then also double check to see if the destination number is on the gateway
329: 	bridgeDst, bDst, err := r.server.checkForBridge(dstNumber)
330: 	if bDst {
331: 		return bridgeDst, bDst
332: 	}
333: 
334: 	if ep.Bridge {
335: 		// todo make this support all the upstreams
336: 		return "upstream", true
337: 	}
338: 	// todo print error?
339: 	return "", false
340: }
341: 
342: func (s *Server) checkForBridge(numberToCheck string) (string, bool, error) {
343: 	// Use getEndpointsForNumber which EXCLUDES priority 666 endpoints.
344: 	// Priority 666 means the endpoint should NOT receive inbound faxes/bridge calls.
345: 	// Source detection for outbound is handled separately via getEndpointByName.
346: 	epList, err := s.getEndpointsForNumber(numberToCheck)
347: 	if err != nil {
348: 		return "", false, err
349: 	}
350: 	for _, endpoint := range epList {
351: 		if endpoint.Bridge && endpoint.EndpointType == "gateway" {
352: 			epParts := strings.Split(endpoint.Endpoint, ":")
353: 			return epParts[0], true, nil
354: 		}
355: 	}
356: 	return "", false, errors.New("unable to find matching endpoint for number")
357: }

(End of file - total 357 lines)
</content>
```

---

## Assistant (Plan · MiniMax-M4 · 256.2s)

_Thinking:_

Now let me look at queue.go (processFax, how endpoints are used for delivery), notify.go (processNotifyDestinations), and the gateway provisioning + freeswitch integration. Also the portal trace/log breakdown.

Let me launch parallel explore agents for the big areas, and read queue.go + notify.go directly.

Now let me examine the queue/delivery pipeline, notify processing, and the FreeSWITCH gateway lifecycle in parallel.

**Tool: read**

**Input:**
```json
{
  "filePath": "/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/queue.go"
}
```

**Output:**
```
<path>/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/queue.go</path>
<type>file</type>
<content>
1: // This file is part of gofaxserver - https://github.com/sagostin/gofaxserver
2: // Copyright (C) 2025-2026 Shaun Agostinho
3: //
4: // This program is free software; you can redistribute it and/or
5: // modify it under the terms of the GNU General Public License
6: // as published by the Free Software Foundation; version 2
7: // of the License.
8: //
9: // This program is distributed in the hope that it will be useful,
10: // but WITHOUT ANY WARRANTY; without even the implied warranty of
11: // MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
12: // GNU General Public License for more details.
13: //
14: // You should have received a copy of the GNU General Public License
15: // along with this program; if not, write to the Free Software
16: // Foundation, Inc., 51 Franklin Street, Fifth Floor, Boston, MA  02110-1301, USA.
17: 
18: package gofaxserver
19: 
20: import (
21: 	"bytes"
22: 	"context"
23: 	"crypto/sha256"
24: 	"encoding/base64"
25: 	"encoding/hex"
26: 	"encoding/json"
27: 	"fmt"
28: 	"gofaxserver/gofaxlib"
29: 	"io"
30: 	"math/rand"
31: 	"net/http"
32: 	"os"
33: 	"sort"
34: 	"strconv"
35: 	"strings"
36: 	"sync"
37: 	"time"
38: 
39: 	"github.com/google/uuid"
40: 
41: 	"github.com/sirupsen/logrus"
42: )
43: 
44: // QueueFaxResult holds the result of a fax send attempt for a specific endpoint group.
45: type QueueFaxResult struct {
46: 	Job *FaxJob `json:"job"`
47: 	Err error   `json:"error,omitempty"`
48: }
49: 
50: // Queue represents a fax job processing queue.
51: type Queue struct {
52: 	Queue          chan *FaxJob
53: 	server         *Server
54: 	QueueFaxResult chan QueueFaxResult
55: }
56: 
57: // NewQueue creates a new Queue.
58: func NewQueue(s *Server) *Queue {
59: 	return &Queue{
60: 		Queue:          make(chan *FaxJob),
61: 		QueueFaxResult: make(chan QueueFaxResult),
62: 		server:         s,
63: 	}
64: }
65: 
66: // Start pulls fax jobs from the Queue and processes each asynchronously.
67: func (q *Queue) Start() {
68: 	go q.startQueueResults()
69: 	for {
70: 		fax := <-q.Queue
71: 		go q.processFax(fax)
72: 	}
73: }
74: 
75: type FaxJobWithFile struct {
76: 	FaxJob
77: 	FileData string `json:"file_data"`
78: 
79: 	// Call-outcome metadata of the pre-queue leg (the inbound reception).
80: 	// Delivery consumers (webhooks, portal inbox) use these to flag
81: 	// PARTIAL receptions: the call failed (success=false) but produced
82: 	// usable content (partial=true) that is being delivered anyway.
83: 	// Blank for outbound (submission) jobs.
84: 	CallSuccess     bool   `json:"call_success"`
85: 	CallPartial     bool   `json:"call_partial,omitempty"`
86: 	CallTotalPages  uint   `json:"call_total_pages,omitempty"`
87: 	CallHangupCause string `json:"call_hangup_cause,omitempty"`
88: 	CallResultText  string `json:"call_result_text,omitempty"`
89: }
90: 
91: // helper: detect "global upstream gateway" group (keep list intact)
92: func isGlobalUpstreamGatewayGroup(group []*Endpoint) bool {
93: 	if len(group) == 0 {
94: 		return false
95: 	}
96: 	for _, ep := range group {
97: 		if !(strings.EqualFold(ep.Type, "global") &&
98: 			ep.TypeID == 0 &&
99: 			strings.EqualFold(ep.EndpointType, "gateway")) {
100: 			return false
101: 		}
102: 	}
103: 	return true
104: }
105: 
106: func (q *Queue) processFax(f *FaxJob) {
107: 	// Ensure fax is tracked in the FaxTracker (may already be tracked from inbound)
108: 	q.server.FaxTracker.Begin(f)
109: 
110: 	// The job has been dequeued: flip its submission (intake) leg from
111: 	// "queued" to "processed". No-op for inbound/bridge jobs.
112: 	q.markSubmissionProcessed(f.UUID)
113: 
114: 	// Ensure the tracker is marked complete exactly once, on any exit path.
115: 	var completeOnce sync.Once
116: 	complete := func(reason string) {
117: 		completeOnce.Do(func() {
118: 			q.server.FaxTracker.Complete(f.UUID)
119: 			q.server.LogManager.SendLog(q.server.LogManager.BuildLog(
120: 				"Queue", "fax job marked complete",
121: 				logrus.InfoLevel,
122: 				map[string]interface{}{"uuid": f.UUID.String(), "reason": reason},
123: 			))
124: 		})
125: 	}
126: 	// Safety net in case we return anywhere without an explicit reason.
127: 	defer complete("function-exit")
128: 
129: 	// ----------------- Build endpoint groups: type -> priority -> endpoints
130: 	groupMap := make(map[string]map[uint][]*Endpoint, 4)
131: 	for _, ep := range f.Endpoints {
132: 		if groupMap[ep.EndpointType] == nil {
133: 			groupMap[ep.EndpointType] = make(map[uint][]*Endpoint)
134: 		}
135: 		groupMap[ep.EndpointType][ep.Priority] = append(groupMap[ep.EndpointType][ep.Priority], ep)
136: 	}
137: 
138: 	// ----------------- Thread-safe results snapshots for later notifications
139: 	notifyFaxResults := NotifyFaxResults{
140: 		Results: make(map[string]*FaxJob),
141: 		FaxJob:  f,
142: 	}
143: 	var resultsMu sync.Mutex
144: 	sendResult := func(ff *FaxJob) {
145: 		// async fan-out (non-blocking channel assumed)
146: 		q.QueueFaxResult <- QueueFaxResult{Job: ff}
147: 
148: 		// snapshot with lock
149: 		copyFax := *ff
150: 		resultsMu.Lock()
151: 		notifyFaxResults.Results[ff.CallUUID.String()] = &copyFax
152: 		resultsMu.Unlock()
153: 	}
154: 
155: 	// snapshotCallOutcome records the job's PRE-QUEUE call outcome — the
156: 	// inbound reception from a gateway, or a bridged call's result — into the
157: 	// notify results, so reports and emails show the actual CALL result
158: 	// (pages, hangup cause, result text) instead of only internal delivery
159: 	// attempts (e.g. a portal POST returning "status 201"). Delivery and
160: 	// transmission attempts are snapshotted separately via sendResult.
161: 	// Synthetic enqueue placeholders (webhook/API submissions) are skipped.
162: 	snapshotCallOutcome := func() {
163: 		if f.Result == nil || isPlaceholderResult(f) {
164: 			return
165: 		}
166: 		label := "reception"
167: 		if f.IsBridge {
168: 			label = "bridge"
169: 		}
170: 		copyFax := *f
171: 		if copyFax.CallUUID == uuid.Nil {
172: 			copyFax.CallUUID = f.UUID // report shows the real channel ID
173: 		}
174: 		// Synthetic endpoint purely for the report's type column
175: 		// ("success (reception)" / "success (bridge)").
176: 		copyFax.Endpoints = []*Endpoint{{EndpointType: label}}
177: 		resultsMu.Lock()
178: 		notifyFaxResults.Results[copyFax.CallUUID.String()] = &copyFax
179: 		resultsMu.Unlock()
180: 	}
181: 
182: 	// ----------------- Retry config (safe defaults)
183: 	maxAttempts := 3
184: 	if s := gofaxlib.Config.Faxing.RetryAttempts; s != "" {
185: 		if rMax, err := strconv.Atoi(s); err == nil && rMax > 0 {
186: 			maxAttempts = rMax
187: 		}
188: 	}
189: 	baseDelay := time.Minute
190: 	if d, err := ParseDuration(gofaxlib.Config.Faxing.RetryDelay); err == nil && d > 0 {
191: 		baseDelay = d
192: 	}
193: 	maxDelay := 60 * time.Second
194: 
195: 	// ----------------- Small utilities (logging & stamping)
196: 	logAttempt := func(level logrus.Level, msg string, fields map[string]interface{}) {
197: 		q.server.LogManager.SendLog(q.server.LogManager.BuildLog("Queue", msg, level, fields))
198: 	}
199: 
200: 	// ----------------- Notify-only jobs skip endpoint delivery entirely
201: 	// Zero-page failed inbound receptions and bridged calls are routed
202: 	// through the queue purely for notification dispatch: no delivery is
203: 	// attempted (there is no usable content). PARTIAL receptions (failed
204: 	// with >=1 page) are NOT notify-only — they deliver the partial
205: 	// content to endpoints while remaining marked failed.
206: 	// The router's progress tick already queued this job's result for
207: 	// storage, so this must NOT sendResult — that would store a duplicate
208: 	// row. The outcome is recorded for the notify report by the
209: 	// snapshotCallOutcome call below.
210: 	if f.NotifyOnly {
211: 		if f.IsBridge && f.Result != nil && !f.Result.Success && f.Result.HangupCause == "NORMAL_CLEARING" {
212: 			// Mirror the storeQueueFaxResult inference so portal payloads and
213: 			// failure-only notify types see the real bridge outcome.
214: 			f.Result.Success = true
215: 			if f.Result.ResultText == "" {
216: 				f.Result.ResultText = "Bridge completed"
217: 			}
218: 		}
219: 		f.Endpoints = nil
220: 		groupMap = map[string]map[uint][]*Endpoint{}
221: 		logAttempt(logrus.InfoLevel, "notify-only job: skipping endpoint delivery, dispatching notifications only", map[string]interface{}{
222: 			"uuid": f.UUID.String(), "is_bridge": f.IsBridge,
223: 		})
224: 	}
225: 
226: 	// Record the pre-queue call outcome (inbound reception / bridged call)
227: 	// for the notify report. No-op for outbound jobs carrying the synthetic
228: 	// enqueue placeholder.
229: 	snapshotCallOutcome()
230: 
231: 	stampAndSend := func(ff *FaxJob, start time.Time, success bool, humanStatus string) {
232: 		if ff.Result == nil {
233: 			ff.Result = &gofaxlib.FaxResult{}
234: 		}
235: 		ff.Result.UUID = ff.CallUUID
236: 		ff.Result.Success = success
237: 		ff.Result.StartTs = start
238: 		ff.Result.EndTs = time.Now()
239: 		if !success {
240: 			if ff.Result.HangupCause == "" && humanStatus != "" {
241: 				ff.Status = humanStatus
242: 			}
243: 		} else if humanStatus != "" {
244: 			ff.Status = humanStatus
245: 		}
246: 		sendResult(ff)
247: 	}
248: 
249: 	// retryWithBackoff runs fn up to maxAttempts with exponential backoff + jitter.
250: 	retryWithBackoff := func(ctx context.Context, maxAttempts int, base, max time.Duration, fn func(attempt int) (ok bool, retriable bool)) (ok bool) {
251: 		delay := base
252: 		for attempt := 1; attempt <= maxAttempts; attempt++ {
253: 			if ctx.Err() != nil {
254: 				return false
255: 			}
256: 			ok, retriable := fn(attempt)
257: 			if ok {
258: 				return true
259: 			}
260: 			if !retriable || attempt == maxAttempts {
261: 				return false
262: 			}
263: 			// ±10% jitter
264: 			jit := time.Duration(rand.Int63n(int64(delay)/5)) - delay/10
265: 			sleep := delay + jit
266: 			if sleep > max {
267: 				sleep = max
268: 			}
269: 			// Show "waiting" in tracker and sleep, respecting ctx
270: 			q.server.FaxTracker.MarkWaiting(f.UUID)
271: 			select {
272: 			case <-time.After(sleep):
273: 			case <-ctx.Done():
274: 				return false
275: 			}
276: 			delay *= 2
277: 			if delay > max {
278: 				delay = max
279: 			}
280: 		}
281: 		return false
282: 	}
283: 
284: 	// helpers to avoid nil derefs in logs
285: 	safeResultText := func(ff *FaxJob) string {
286: 		if ff != nil && ff.Result != nil {
287: 			return ff.Result.ResultText
288: 		}
289: 		return ""
290: 	}
291: 	safeHangup := func(ff *FaxJob) string {
292: 		if ff != nil && ff.Result != nil {
293: 			return ff.Result.HangupCause
294: 		}
295: 		return ""
296: 	}
297: 	endpointBriefOr := func(ep *Endpoint, fallback string) (epType, epLabel, epVal string) {
298: 		if ep == nil {
299: 			return "unknown", "unknown", fallback
300: 		}
301: 		return endpointBrief(ep)
302: 	}
303: 
304: 	// ----------------- Run workers per endpoint type
305: 	var wg sync.WaitGroup
306: 	for endpointType, prioMap := range groupMap {
307: 		epType := endpointType
308: 		typeMap := prioMap
309: 
310: 		wg.Add(1)
311: 		go func() {
312: 			defer wg.Done()
313: 
314: 			// sort priorities (999 always last)
315: 			prios := make([]uint, 0, len(typeMap))
316: 			for p := range typeMap {
317: 				prios = append(prios, p)
318: 			}
319: 			sort.Slice(prios, func(i, j int) bool {
320: 				a, b := prios[i], prios[j]
321: 				switch {
322: 				case a == 999 && b != 999:
323: 					return false
324: 				case b == 999 && a != 999:
325: 					return true
326: 				default:
327: 					return a < b
328: 				}
329: 			})
330: 
331: 		prioLoop: // ← label so we can break out of ALL priorities on success
332: 			for _, prio := range prios {
333: 				group := typeMap[prio]
334: 				if len(group) == 0 {
335: 					continue
336: 				}
337: 
338: 				switch epType {
339: 				case "gateway":
340: 					// banner
341: 					{
342: 						gws := make([]string, 0, len(group))
343: 						for _, e := range group {
344: 							gws = append(gws, gatewayLabel(e))
345: 						}
346: 						logAttempt(logrus.InfoLevel, "processing gateway group", map[string]interface{}{
347: 							"uuid":           f.UUID.String(),
348: 							"priority":       prio,
349: 							"group_size":     len(group),
350: 							"gateways":       gws,
351: 							"endpoint_type":  "gateway",
352: 							"max_attempts":   maxAttempts,
353: 							"base_delay_sec": int(baseDelay.Seconds()),
354: 						})
355: 					}
356: 
357: 					// Normalize numbers once
358: 					srcNum := q.server.Dialplan().ApplyTransformationRules(f.CallerIdNumber)
359: 					dstNum := q.server.Dialplan().ApplyTransformationRules(f.CalleeNumber)
360: 
361: 					// Bridge routing check
362: 					_, enableBridge := q.server.Router.detectAndRouteToBridge(dstNum, srcNum, f.SourceInfo.Source)
363: 
364: 					// --- Strategy A: FS global fan-out (single aggregated “endpoint”)
365: 					if isGlobalUpstreamGatewayGroup(group) {
366: 						ff := *f
367: 						ff.Result = &gofaxlib.FaxResult{}
368: 
369: 						logAttempt(logrus.InfoLevel, "gateway strategy: global-batch (FS fan-out/failover)",
370: 							map[string]interface{}{"uuid": f.UUID.String(), "priority": prio, "group_size": len(ff.Endpoints)})
371: 
372: 						agg := &Endpoint{
373: 							Type:         "global",
374: 							EndpointType: "gateway",
375: 							Endpoint:     strings.Join(q.server.UpstreamFsGateways, ","),
376: 						}
377: 						epTy, epLbl, epVal := endpointBrief(agg)
378: 
379: 						// ✅ One-shot ONLY when bridge is ENABLED
380: 						oneShot := enableBridge
381: 
382: 						sendOnce := func(attempt int) (bool, bool) {
383: 							escalateRetryChain(&ff, attempt)
384: 							ff.Result = &gofaxlib.FaxResult{}
385: 							ff.CallUUID = uuid.New()
386: 							q.server.FaxTracker.SetCall(f.UUID, ff.CallUUID)
387: 							q.server.FaxTracker.MarkAttempt(f.UUID, ff.CallUUID, attempt, maxAttempts, prio, epTy, epLbl, epVal)
388: 
389: 							start := time.Now()
390: 							returned, err := q.server.FsSocket.SendFax(&ff)
391: 							elapsed := time.Since(start)
392: 
393: 							if err != nil {
394: 								retri := (returned == SendRetry)
395: 								level := map[bool]logrus.Level{true: logrus.WarnLevel, false: logrus.ErrorLevel}[retri]
396: 								logAttempt(level, "fax send error (gateway global-batch)", map[string]interface{}{
397: 									"uuid":       f.UUID.String(),
398: 									"call_uuid":  ff.CallUUID.String(),
399: 									"priority":   prio,
400: 									"attempt":    attempt,
401: 									"elapsed_ms": int(elapsed.Milliseconds()),
402: 									"error":      err.Error(),
403: 									"returned":   fmt.Sprintf("%v", returned),
404: 									"retriable":  retri,
405: 								})
406: 								if !retri && ff.Result != nil && ff.Result.HangupCause == "" {
407: 									ff.Result.HangupCause = ff.Status
408: 								}
409: 								stampAndSend(&ff, start, false, "send error")
410: 								return false, retri
411: 							}
412: 
413: 							if ff.Result != nil && ff.Result.Success {
414: 								logAttempt(logrus.InfoLevel, "fax sent successfully (gateway global-batch)", map[string]interface{}{
415: 									"uuid":       f.UUID.String(),
416: 									"call_uuid":  ff.CallUUID.String(),
417: 									"priority":   prio,
418: 									"attempt":    attempt,
419: 									"elapsed_ms": int(elapsed.Milliseconds()),
420: 								})
421: 								stampAndSend(&ff, start, true, "")
422: 								return true, false
423: 							}
424: 
425: 							logAttempt(logrus.WarnLevel, "fax failed (gateway global-batch explicit failure)", map[string]interface{}{
426: 								"uuid":         f.UUID.String(),
427: 								"call_uuid":    ff.CallUUID.String(),
428: 								"priority":     prio,
429: 								"attempt":      attempt,
430: 								"elapsed_ms":   int(elapsed.Milliseconds()),
431: 								"result_text":  safeResultText(&ff),
432: 								"hangup_cause": safeHangup(&ff),
433: 							})
434: 							stampAndSend(&ff, start, false, "gateway failure")
435: 							return false, true
436: 						}
437: 
438: 						var ok bool
439: 						if oneShot {
440: 							ok, _ = sendOnce(-1) // single shot when bridge is enabled
441: 						} else {
442: 							ok = retryWithBackoff(context.Background(), maxAttempts, baseDelay, maxDelay, func(attempt int) (bool, bool) {
443: 								return sendOnce(attempt)
444: 							})
445: 						}
446: 
447: 						if !ok {
448: 							logAttempt(logrus.ErrorLevel, "gateway global-batch group exhausted without success",
449: 								map[string]interface{}{"uuid": f.UUID.String(), "priority": prio, "group_size": len(group)})
450: 							// escalate to next priority
451: 							continue
452: 						}
453: 						// success → stop escalating
454: 						break
455: 					}
456: 
457: 					// --- Strategy B: Per-endpoint sequential with retries
458: 					logAttempt(logrus.InfoLevel, "gateway strategy: per-endpoint (split & track individually)",
459: 						map[string]interface{}{"uuid": f.UUID.String(), "priority": prio, "group_size": len(group)})
460: 
461: 					allFailed := true
462: 					for _, ep := range group {
463: 						ff := *f
464: 						ff.Endpoints = []*Endpoint{ep}
465: 						ff.Result = &gofaxlib.FaxResult{}
466: 						// Single-gateway dialstring: the gateway used is known
467: 						// up-front (no fan-out ambiguity to resolve from events).
468: 						ff.Gateway = gatewayLabel(ep)
469: 
470: 						epTy, epLbl, epVal := endpointBrief(ep)
471: 						logAttempt(logrus.InfoLevel, "processing single gateway endpoint", map[string]interface{}{
472: 							"uuid":     f.UUID.String(),
473: 							"priority": prio,
474: 							"endpoint": endpointSummary(ep),
475: 						})
476: 
477: 						sendOne := func(attempt int) (bool, bool) {
478: 							escalateRetryChain(&ff, attempt)
479: 							ff.Result = &gofaxlib.FaxResult{}
480: 							ff.CallUUID = uuid.New()
481: 							q.server.FaxTracker.SetCall(f.UUID, ff.CallUUID)
482: 							q.server.FaxTracker.MarkAttempt(f.UUID, ff.CallUUID, attempt, maxAttempts, prio, epTy, epLbl, epVal)
483: 
484: 							start := time.Now()
485: 							returned, err := q.server.FsSocket.SendFax(&ff)
486: 							elapsed := time.Since(start)
487: 
488: 							if err != nil {
489: 								retri := (returned == SendRetry)
490: 								level := map[bool]logrus.Level{true: logrus.WarnLevel, false: logrus.ErrorLevel}[retri]
491: 								logAttempt(level, "fax send error (gateway single)", map[string]interface{}{
492: 									"uuid":       f.UUID.String(),
493: 									"call_uuid":  ff.CallUUID.String(),
494: 									"priority":   prio,
495: 									"attempt":    attempt,
496: 									"elapsed_ms": int(elapsed.Milliseconds()),
497: 									"error":      err.Error(),
498: 									"returned":   fmt.Sprintf("%v", returned),
499: 									"retriable":  retri,
500: 								})
501: 								if !retri && ff.Result != nil && ff.Result.HangupCause == "" {
502: 									ff.Result.HangupCause = ff.Status
503: 								}
504: 								stampAndSend(&ff, start, false, "send error")
505: 								return false, retri
506: 							}
507: 
508: 							if ff.Result != nil && ff.Result.Success {
509: 								logAttempt(logrus.InfoLevel, "fax sent successfully (gateway single)", map[string]interface{}{
510: 									"uuid":       f.UUID.String(),
511: 									"call_uuid":  ff.CallUUID.String(),
512: 									"priority":   prio,
513: 									"attempt":    attempt,
514: 									"elapsed_ms": int(elapsed.Milliseconds()),
515: 								})
516: 								stampAndSend(&ff, start, true, "")
517: 								return true, false
518: 							}
519: 
520: 							logAttempt(logrus.WarnLevel, "fax failed (gateway single explicit failure)", map[string]interface{}{
521: 								"uuid":         f.UUID.String(),
522: 								"call_uuid":    ff.CallUUID.String(),
523: 								"priority":     prio,
524: 								"attempt":      attempt,
525: 								"elapsed_ms":   int(elapsed.Milliseconds()),
526: 								"result_text":  safeResultText(&ff),
527: 								"hangup_cause": safeHangup(&ff),
528: 							})
529: 							stampAndSend(&ff, start, false, "gateway failure")
530: 							return false, true
531: 						}
532: 
533: 						ok := retryWithBackoff(context.Background(), maxAttempts, baseDelay, maxDelay, func(attempt int) (bool, bool) {
534: 							return sendOne(attempt)
535: 						})
536: 						if ok {
537: 							allFailed = false
538: 							// Continue processing other endpoints at same priority if you want
539: 							// parallel delivery; here we short-circuit on first success.
540: 							break
541: 						}
542: 						logAttempt(logrus.ErrorLevel, "endpoint exhausted without success", map[string]interface{}{
543: 							"uuid":     f.UUID.String(),
544: 							"priority": prio,
545: 							"endpoint": endpointSummary(ep),
546: 						})
547: 					}
548: 
549: 					if allFailed {
550: 						// escalate to next priority
551: 						continue
552: 					}
553: 					// success → stop escalating further priorities
554: 					break
555: 
556: 				case "webhook", "portal":
557: 					// "portal" endpoints deliver to a gofaxportal instance using the
558: 					// exact same payload/retry semantics as webhooks; only the URL
559: 					// (derived from portal.url + the endpoint's service-account
560: 					// username) and an optional pre-shared X-API-Key header differ.
561: 					portalBase := strings.TrimRight(gofaxlib.Config.Portal.URL, "/")
562: 					if epType == "portal" && portalBase == "" {
563: 						logAttempt(logrus.ErrorLevel, "portal endpoint encountered but portal.url is not configured", map[string]interface{}{
564: 							"uuid": f.UUID.String(), "priority": prio, "count": len(group),
565: 						})
566: 						// not retriable (configuration issue) — escalate
567: 						continue
568: 					}
569: 					resolveURL := func(ep *Endpoint) string {
570: 						if epType == "portal" {
571: 							return portalBase + "/portal/api/inbound/" + ep.Endpoint
572: 						}
573: 						return ep.Endpoint
574: 					}
575: 
576: 					// Prepare payload once per priority group
577: 					var (
578: 						webhookPDFPath string
579: 						webhookFileB64 string
580: 						fileSHA256     string
581: 						fileSize       int64
582: 					)
583: 					{
584: 						start := time.Now()
585: 						pdf, err := tiffToPdf(f.FileName)
586: 						if err != nil {
587: 							logAttempt(logrus.ErrorLevel, "failed to convert tiff to pdf", map[string]interface{}{
588: 								"uuid": f.UUID.String(), "source_file": f.FileName, "error": err.Error(),
589: 							})
590: 						} else {
591: 							webhookPDFPath = pdf
592: 							if b, rErr := os.ReadFile(pdf); rErr != nil {
593: 								logAttempt(logrus.ErrorLevel, "failed to read fax file for "+epType, map[string]interface{}{
594: 									"uuid": f.UUID.String(), "pdf_path": pdf, "error": rErr.Error(),
595: 								})
596: 							} else {
597: 								fileSize = int64(len(b))
598: 								sum := sha256.Sum256(b)
599: 								fileSHA256 = hex.EncodeToString(sum[:])
600: 								webhookFileB64 = base64.StdEncoding.EncodeToString(b)
601: 								logAttempt(logrus.InfoLevel, epType+" payload prepared", map[string]interface{}{
602: 									"uuid":         f.UUID.String(),
603: 									"pdf_path":     webhookPDFPath,
604: 									"file_bytes":   fileSize,
605: 									"file_kb":      fileSize / 1024,
606: 									"sha256":       fileSHA256,
607: 									"elapsed_ms":   int(time.Since(start).Milliseconds()),
608: 									"endpoint_cnt": len(group),
609: 								})
610: 							}
611: 						}
612: 						if webhookPDFPath != "" {
613: 							defer func(path string) { _ = os.Remove(path) }(webhookPDFPath)
614: 						}
615: 					}
616: 
617: 					isRetriableStatus := func(code int) bool {
618: 						switch {
619: 						case code == http.StatusRequestTimeout, code == http.StatusTooManyRequests:
620: 							return true
621: 						case code >= 500 && code <= 599:
622: 							return true
623: 						default:
624: 							return false
625: 						}
626: 					}
627: 
628: 					allFailed := true
629: 					for _, ep := range group {
630: 						ff := *f
631: 						ff.Endpoints = []*Endpoint{ep}
632: 						ff.Result = &gofaxlib.FaxResult{}
633: 						// Carry the pre-queue call outcome's page count (the
634: 						// inbound reception) in the delivery payload: consumers
635: 						// like the portal inbox need the reception's pages, not
636: 						// the blank delivery-attempt result that replaces
637: 						// ff.Result above.
638: 						payload := FaxJobWithFile{FaxJob: ff, FileData: webhookFileB64}
639: 						if f.Result != nil && !isPlaceholderResult(f) {
640: 							ff.NPages = int(f.Result.TransferredPages)
641: 							payload.FaxJob = ff
642: 							payload.CallSuccess = f.Result.Success
643: 							payload.CallPartial = !f.Result.Success && f.Result.TransferredPages > 0
644: 							payload.CallTotalPages = f.Result.TotalPages
645: 							payload.CallHangupCause = f.Result.HangupCause
646: 							payload.CallResultText = f.Result.ResultText
647: 						}
648: 
649: 						epTy, epLbl, epVal := endpointBriefOr(ep, epType)
650: 
651: 						sendWebhookOnce := func(attempt int) (bool, bool) {
652: 							start := time.Now()
653: 
654: 							if webhookPDFPath == "" || webhookFileB64 == "" {
655: 								logAttempt(logrus.ErrorLevel, epType+" payload not prepared", map[string]interface{}{
656: 									"uuid": f.UUID.String(), "endpoint": endpointSummary(ep), "attempt": attempt,
657: 								})
658: 								stampAndSend(&ff, start, false, epType+" payload not prepared")
659: 								return false, false
660: 							}
661: 
662: 							// Build body. Refresh the embedded job copy each
663: 							// attempt (ff's Result/CallUUID are re-stamped per
664: 							// attempt below); only the call-outcome metadata is
665: 							// fixed at build time.
666: 							payload.FaxJob = ff
667: 							body, mErr := json.Marshal(payload)
668: 							if mErr != nil {
669: 								logAttempt(logrus.ErrorLevel, "failed to marshal "+epType+" payload", map[string]interface{}{
670: 									"uuid": f.UUID.String(), "endpoint": endpointSummary(ep), "attempt": attempt, "error": mErr.Error(),
671: 								})
672: 								stampAndSend(&ff, start, false, "marshal error")
673: 								return false, false
674: 							}
675: 
676: 							// Track attempt (updates tracker each try)
677: 							ff.Result = &gofaxlib.FaxResult{}
678: 							ff.CallUUID = uuid.New()
679: 							q.server.FaxTracker.SetCall(f.UUID, ff.CallUUID)
680: 							q.server.FaxTracker.MarkAttempt(f.UUID, ff.CallUUID, attempt, maxAttempts, prio, epTy, epLbl, epVal)
681: 
682: 							// Request w/ per-try timeout
683: 							tryCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
684: 							defer cancel()
685: 
686: 							req, rErr := http.NewRequestWithContext(tryCtx, http.MethodPost, resolveURL(ep), bytes.NewReader(body))
687: 							if rErr != nil {
688: 								logAttempt(logrus.ErrorLevel, "error creating "+epType+" request", map[string]interface{}{
689: 									"uuid": f.UUID.String(), "endpoint": endpointSummary(ep), "attempt": attempt, "error": rErr.Error(),
690: 								})
691: 								stampAndSend(&ff, start, false, "request creation error")
692: 								return false, false
693: 							}
694: 							req.Header.Set("Content-Type", "application/json")
695: 							req.Header.Set("X-Fax-UUID", ff.UUID.String())
696: 							req.Header.Set("X-Call-UUID", ff.CallUUID.String())
697: 							req.Header.Set("X-Attempt", strconv.Itoa(attempt))
698: 							req.Header.Set("X-File-Bytes", strconv.FormatInt(fileSize, 10))
699: 							req.Header.Set("X-File-SHA256", fileSHA256)
700: 							if epType == "portal" && gofaxlib.Config.Portal.APIKey != "" {
701: 								req.Header.Set("X-API-Key", gofaxlib.Config.Portal.APIKey)
702: 							}
703: 
704: 							client := &http.Client{
705: 								Timeout: 10 * time.Second,
706: 								Transport: &http.Transport{
707: 									Proxy:               http.ProxyFromEnvironment,
708: 									MaxIdleConns:        100,
709: 									MaxIdleConnsPerHost: 10,
710: 									IdleConnTimeout:     90 * time.Second,
711: 								},
712: 								CheckRedirect: func(req *http.Request, via []*http.Request) error {
713: 									return http.ErrUseLastResponse
714: 								},
715: 							}
716: 
717: 							resp, sErr := client.Do(req)
718: 							elapsed := time.Since(start)
719: 							if sErr != nil {
720: 								logAttempt(logrus.ErrorLevel, epType+" send error", map[string]interface{}{
721: 									"uuid":       f.UUID.String(),
722: 									"call_uuid":  ff.CallUUID.String(),
723: 									"endpoint":   endpointSummary(ep),
724: 									"attempt":    attempt,
725: 									"elapsed_ms": int(elapsed.Milliseconds()),
726: 									"error":      sErr.Error(),
727: 									"file_kb":    fileSize / 1024,
728: 									"payload_kb": len(body) / 1024,
729: 								})
730: 								stampAndSend(&ff, start, false, epType+" request error")
731: 								return false, true // likely retriable network error
732: 							}
733: 							defer resp.Body.Close()
734: 
735: 							if resp.StatusCode >= 200 && resp.StatusCode < 300 {
736: 								logAttempt(logrus.InfoLevel, epType+" delivered", map[string]interface{}{
737: 									"uuid":       f.UUID.String(),
738: 									"call_uuid":  ff.CallUUID.String(),
739: 									"endpoint":   endpointSummary(ep),
740: 									"attempt":    attempt,
741: 									"elapsed_ms": int(elapsed.Milliseconds()),
742: 									"status":     resp.StatusCode,
743: 									"file_kb":    fileSize / 1024,
744: 									"payload_kb": len(body) / 1024,
745: 								})
746: 								stampAndSend(&ff, start, true, fmt.Sprintf("status %d", resp.StatusCode))
747: 								return true, false
748: 							}
749: 
750: 							// non-2xx: capture small response
751: 							const maxErrBody = 1024
752: 							limited := io.LimitReader(resp.Body, maxErrBody)
753: 							respSnippet, _ := io.ReadAll(limited)
754: 
755: 							retri := isRetriableStatus(resp.StatusCode)
756: 							level := map[bool]logrus.Level{true: logrus.WarnLevel, false: logrus.ErrorLevel}[retri]
757: 							logAttempt(level, epType+" non-2xx response", map[string]interface{}{
758: 								"uuid":       f.UUID.String(),
759: 								"call_uuid":  ff.CallUUID.String(),
760: 								"endpoint":   endpointSummary(ep),
761: 								"attempt":    attempt,
762: 								"elapsed_ms": int(elapsed.Milliseconds()),
763: 								"status":     resp.StatusCode,
764: 								"retriable":  retri,
765: 								"resp_body":  string(respSnippet),
766: 								"file_kb":    fileSize / 1024,
767: 								"payload_kb": len(body) / 1024,
768: 							})
769: 							stampAndSend(&ff, start, false, fmt.Sprintf("status %d", resp.StatusCode))
770: 							return false, retri
771: 						}
772: 
773: 						ok := retryWithBackoff(context.Background(), maxAttempts, baseDelay, maxDelay, sendWebhookOnce)
774: 						if ok {
775: 							allFailed = false
776: 							// stop escalating this priority set on first success (within this priority)
777: 							break
778: 						}
779: 						logAttempt(logrus.ErrorLevel, epType+" endpoint exhausted without success", map[string]interface{}{
780: 							"uuid":     f.UUID.String(),
781: 							"endpoint": endpointSummary(ep),
782: 							"attempts": maxAttempts,
783: 						})
784: 					}
785: 
786: 					if allFailed {
787: 						// escalate to next priority
788: 						continue
789: 					}
790: 					// ✅ success → stop escalating ALL further priorities for this endpoint type
791: 					break prioLoop
792: 
793: 				default:
794: 					logAttempt(logrus.WarnLevel, "unknown endpoint type (skipping priority group)", map[string]interface{}{
795: 						"uuid": f.UUID.String(), "endpoint_type": epType, "priority": prio, "count": len(group),
796: 					})
797: 					// escalate (treat as failed)
798: 					continue
799: 				}
800: 			}
801: 		}()
802: 	}
803: 	wg.Wait()
804: 
805: 	// Determine if all attempts failed for notify purposes
806: 	// (email_full_failure gating).
807: 	notifyFaxResults.AllAttemptsFailed = computeAllAttemptsFailed(f, notifyFaxResults.Results)
808: 
809: 	// ----------------- Build first-page preview & notify destinations
810: 	defer func(path string) {
811: 		// IsNotExist is tolerated: bridged (notify-only) jobs never produced
812: 		// a local fax file.
813: 		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
814: 			q.server.LogManager.SendLog(q.server.LogManager.BuildLog(
815: 				"Queue", "failed to remove fax file", logrus.ErrorLevel,
816: 				map[string]interface{}{"uuid": f.UUID.String(), "file": path},
817: 			))
818: 		}
819: 	}(f.FileName)
820: 
821: 	var fpTiff string
822: 	if _, statErr := os.Stat(f.FileName); os.IsNotExist(statErr) {
823: 		// No local fax file (failed reception with zero pages, bridged
824: 		// call) — nothing to preview; this is expected, not an error.
825: 		logAttempt(logrus.InfoLevel, "no fax file; dispatching notifications without first-page preview", map[string]interface{}{
826: 			"uuid": f.UUID.String(), "file": f.FileName,
827: 		})
828: 	} else if tiff, tiffErr := firstPageTiff(f.UUID.String(), f.FileName); tiffErr != nil {
829: 		// Preview generation must NEVER suppress notifications — only
830: 		// webhook_form delivery uses the preview file. Historically this
831: 		// early-returned and silently killed all notify dispatch (email,
832: 		// portal push, webhooks) whenever ImageMagick was unavailable or
833: 		// misconfigured.
834: 		logAttempt(logrus.ErrorLevel, "failed to build first-page preview; dispatching notifications without it", map[string]interface{}{
835: 			"uuid": f.UUID.String(), "file": f.FileName, "error": tiffErr.Error(),
836: 		})
837: 	} else {
838: 		fpTiff = tiff
839: 		defer func(path string) {
840: 			if err := os.Remove(path); err != nil {
841: 				q.server.LogManager.SendLog(q.server.LogManager.BuildLog(
842: 					"Queue", "failed to remove first page fax file", logrus.ErrorLevel,
843: 					map[string]interface{}{"uuid": f.UUID.String(), "file": path},
844: 				))
845: 			}
846: 		}(fpTiff)
847: 	}
848: 
849: 	// Zero-page failed receptions (the losing leg of a simultaneous-ring
850: 	// gateway pair, immediate hangups, non-fax calls) carry no usable content
851: 	// and are pure noise as notifications — the outcome is still stored and
852: 	// the temp files cleaned up, but nothing is dispatched. PARTIAL
853: 	// receptions (≥1 page transferred before the failure) are not
854: 	// notify-only: they deliver to endpoints above AND notify here.
855: 	if f.NotifyOnly && !f.IsBridge && f.Result != nil && !f.Result.Success && f.Result.TransferredPages == 0 {
856: 		logAttempt(logrus.InfoLevel, "zero-page failed reception; skipping notify dispatch", map[string]interface{}{
857: 			"uuid": f.UUID.String(), "hangup_cause": f.Result.HangupCause,
858: 		})
859: 		complete("zero-page-failed-reception")
860: 		return
861: 	}
862: 
863: 	notifyDestinations, err := q.processNotifyDestinations(f)
864: 	if err != nil {
865: 		complete("notify-destinations-error")
866: 		fmt.Println("Error processing notify destinations:", err)
867: 		return
868: 	}
869: 
870: 	q.processNotifyDestinationsAsync(notifyFaxResults, notifyDestinations, fpTiff)
871: 
872: 	// Mark complete AFTER notifications are dispatched
873: 	complete("notify-dispatched")
874: }
875: 
876: // computeAllAttemptsFailed reports whether the job's outcome is a total
877: // failure, for notify purposes (email_full_failure gating). For inbound
878: // receptions (gateway-sourced, non-bridge) the pre-queue CALL outcome is
879: // authoritative: a partial reception that delivered successfully to
880: // endpoints is still a failed call, so delivery-leg successes must not
881: // clear the flag. Outbound jobs have no call-outcome leg, so any
882: // successful attempt clears it (previous behavior for all job types).
883: // Pure function so it is unit-testable without a queue.
884: func computeAllAttemptsFailed(f *FaxJob, results map[string]*FaxJob) bool {
885: 	if f != nil && f.Result != nil && !f.IsBridge &&
886: 		f.SourceInfo.SourceType == "gateway" && !isPlaceholderResult(f) {
887: 		return !f.Result.Success
888: 	}
889: 	for _, attempt := range results {
890: 		if attempt.Result != nil && attempt.Result.Success {
891: 			return false
892: 		}
893: 	}
894: 	return true
895: }
896: 
897: // Summarize a single endpoint for logs.
898: func endpointSummary(ep *Endpoint) string {
899: 	return fmt.Sprintf("id=%d type=%s type_id=%d ep_type=%s endpoint=%s prio=%d bridge=%t",
900: 		ep.ID, ep.Type, ep.TypeID, ep.EndpointType, ep.Endpoint, ep.Priority, ep.Bridge)
901: }
902: 
903: // Extract a stable gateway label for log lists (strip :IP if present).
904: func gatewayLabel(ep *Endpoint) string {
905: 	if ep == nil {
906: 		return ""
907: 	}
908: 	parts := strings.SplitN(ep.Endpoint, ":", 2)
909: 	return parts[0]
910: }
911: 
912: func endpointBrief(ep *Endpoint) (etype, label, value string) {
913: 	if ep == nil {
914: 		return "", "", ""
915: 	}
916: 	return ep.EndpointType, ep.Type, ep.Endpoint
917: }

(End of file - total 917 lines)
</content>
```

**Tool: task**

**Input:**
```json
{
  "description": "Explore notify email rules",
  "prompt": "In the repo /Users/shaunagostinho/Antigravity/gofaxserver, thoroughly research the \"notify\" / email notification subsystem in gofaxserver (Go backend) and the portal (Go + Vue frontend).\n\nI need to know, in detail:\n1. The `NotifyDestination` struct and all notify destination types supported (email_report, email_full, etc.) — file paths + line numbers.\n2. How notify destinations are parsed and dispatched: `parseNotifyString`, `processNotifyDestinations`, `SendEmailWithAttachment`, SMTP config, templates used for email bodies/attachments.\n3. Where notify strings come from: TenantNumber.Notify? Tenant? FaxJob? Which DB models/columns store them, and how the router/queue picks them up.\n4. When notifications fire in the fax lifecycle (success, failure, notify-only jobs) — the queue tail, `NotifyOnly` flag semantics.\n5. Whether notify emails attach the fax PDF, and how the PDF is obtained at notify time.\n6. Any existing notion of an \"email\" ENDPOINT type (Endpoint.EndpointType == \"email\") — is it implemented anywhere, or just an allowed enum value? Search for `EndpointType`, `\"email\"`, `validEndpointKinds`, and any dispatch path in the queue that handles endpoint types (gateway / webhook / portal / email).\n7. How the portal surfaces notify configuration (Vue views, admin handlers) and any portal API handlers for notify.\n\nReport exact file paths with line numbers, verbatim key code snippets (structs, switch statements, dispatch functions), and a clear statement of what exists vs. what is stubbed/unimplemented. Do NOT modify any files. Be thorough.",
  "subagent_type": "explore"
}
```

**Output:**
```
<task id="ses_dbd20d1f4ffeMfd2U8bb4tsg6L" state="completed">
<task_result>
I have a complete picture. Here is the full report.

---

# Notify / Email Notification Subsystem — gofaxserver + portal

## Executive summary

| Concern | Status |
|---|---|
| Notify **destination** types (email_report, email_full, email_full_failure, webhook, webhook_form, portal, gateway) | **Fully implemented** in `gofaxserver/notify.go` |
| Notify string parsing, merging, dedup, email_full override | **Fully implemented** |
| SMTP send w/ attachments | **Fully implemented** (raw MIME, no HTML, no templates) |
| `Endpoint.EndpointType == "email"` (an **endpoint**, not a notify destination) | **NOT IMPLEMENTED — allowed enum value only, no dispatch worker** |
| `gateway->` notify destination | **Explicitly stubbed** (logs a warning, records "skipped") |
| Portal notify surface (Vue + admin handlers) | **Fully implemented** |

---

## 1. `NotifyDestination` struct and all destination types

### Struct definition
`/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/notify.go:50-53`

```go
type NotifyDestination struct {
	Type        string `json:"type"`
	Destination string `json:"destination"`
}
```

Two fields only. `Destination` holds the **raw, unsplit** value — multiple email recipients stay in one string separated by `;` (or `,`), and dispatchers split them later.

### Companion struct — `NotifyFaxResults`
`notify.go:44-48`

```go
type NotifyFaxResults struct {
	Results           map[string]*FaxJob `json:"results,omitempty"`
	FaxJob            *FaxJob            `json:"fax_job,omitempty"`
	AllAttemptsFailed bool               `json:"all_attempts_failed,omitempty"`
}
```

`AllAttemptsFailed` is the only field that gates a destination type (`email_full_failure`).

### The complete destination-type table

Canonical source of truth is the dispatch `switch` at **`notify.go:880-1334`**. Every `case` verbatim:

| Type | notify.go line | Behavior | Attachments |
|---|---|---|---|
| `email` | 881 | Legacy alias for `email_report` (normally normalized at parse time) | PDF report |
| `email_report` | 881 | Subject+body via `emailSubjectBody("email_report")` | PDF report only |
| `email_full` | 908 | Subject+body via `emailSubjectBody(dest.Type)` | PDF report **+ full fax PDF** |
| `email_full_failure` | 908 | Same as `email_full`, but gated on `nFR.AllAttemptsFailed` | PDF report + full fax PDF |
| `webhook` | 974 | JSON POST, base64 report in `file_data` | report read from disk, base64 in JSON |
| `webhook_form` | 1068 | multipart/form-data POST; field `firstpage_pdf` + `fax_job_results` | **first-page** PDF only |
| `portal` | 1220 | POST `PortalStatusPayload` to `portal.url + /portal/api/notify/<dest>` | **none** (status only) |
| `gateway` | 1309 | **STUBBED** — warn log, no dispatch | — |
| *default* | 1322 | Unknown type — warn log, no dispatch | — |

### The `gateway` stub, verbatim (`notify.go:1309-1321`)

```go
			case "gateway":
				// Gateway notifications are not implemented; log loudly
				// instead of silently "processing" nothing.
				detail = fmt.Sprintf("gateway -> %s: skipped, not implemented", dest.Destination)
				q.server.LogManager.SendLog(q.server.LogManager.BuildLog(
					"Notify",
					"gateway notify destination type is not implemented, skipping",
					logrus.WarnLevel,
					map[string]interface{}{
						"uuid":        nFR.FaxJob.UUID.String(),
						"destination": dest.Destination,
					},
				))
```

### The `default` (unknown type) branch, verbatim (`notify.go:1322-1333`)

```go
			default:
				detail = fmt.Sprintf("%s -> %s: skipped, unknown notify destination type", dest.Type, dest.Destination)
				q.server.LogManager.SendLog(q.server.LogManager.BuildLog(
					"Notify",
					"unknown notify destination type, skipping",
					logrus.WarnLevel,
					map[string]interface{}{
						"uuid":        nFR.FaxJob.UUID.String(),
						"type":        dest.Type,
						"destination": dest.Destination,
					},
				))
```

Note: the Vue editor (`NotifyRulesEditor.vue:16-24`) offers `gateway` in its dropdown even though it is a no-op — a UI/dispatch mismatch worth knowing.

### Related types
- `PortalStatusPayload` — `notify.go:60-73` (12 fields; the `portal` destination payload)
- `buildPortalStatusPayload()` — `notify.go:83-137`
- `WebhookPayload` — declared **inline** at `notify.go:994-997`:
  ```go
  type WebhookPayload struct {
      NotifyFaxResults NotifyFaxResults `json:"fax_job_results"`
      FileData         string           `json:"file_data"`
  }
  ```

---

## 2. Parsing and dispatch

### `splitNotifySegments` — `notify.go:567-584`

Comma-aware splitter that only breaks on commas that begin a new `type->` segment, so commas inside webhook URLs survive.

```go
// notifySegmentStart matches the beginning of a "type->" segment.
var notifySegmentStart = regexp.MustCompile(`^\s*[a-zA-Z_]+\s*->`)

func splitNotifySegments(notify string) []string {
	var segments []string
	start := 0
	for i := 0; i < len(notify); i++ {
		if notify[i] == ',' && notifySegmentStart.MatchString(notify[i+1:]) {
			segments = append(segments, notify[start:i])
			start = i + 1
		}
	}
	return append(segments, notify[start:])
}
```

### `parseNotifyString` — `notify.go:586-625` (verbatim)

```go
// parseNotifyString parses a notify string into destinations. It is tolerant
// by design: malformed segments (no "->" separator, empty type/destination)
// are returned in skipped instead of failing the whole string — historically
// one bad segment silently discarded every destination, killing all
// notifications for the number/tenant with no log trail. The legacy "email"
// type (pre-email_report/email_full split) is normalized to "email_report".
func parseNotifyString(notify string) (destinations []NotifyDestination, skipped []string) {
	segments := splitNotifySegments(notify)
	for _, segment := range segments {
		segment = strings.TrimSpace(segment)
		if segment == "" {
			continue
		}
		// Split each segment into type and destination using "->".
		parts := strings.SplitN(segment, "->", 2)
		if len(parts) != 2 {
			skipped = append(skipped, segment)
			continue
		}
		destType := strings.TrimSpace(parts[0])
		destValue := strings.TrimSpace(parts[1])
		if destType == "" || destValue == "" {
			skipped = append(skipped, segment)
			continue
		}
		// Legacy alias: "email->addr" predates the report/full split.
		if destType == "email" {
			destType = "email_report"
		}
		// Multiple destinations within one segment are separated by
		// semicolons; the full string is kept in Destination (dispatchers
		// split on ';'/',').
		destinations = append(destinations, NotifyDestination{
			Type:        destType,
			Destination: destValue,
		})
	}

	return destinations, skipped
}
```

**Key facts:** no type whitelist at parse time (any `foo->bar` parses; unknown types die at dispatch). `email` → `email_report` normalization happens **here only**; the dispatch switch keeps a defensive `case "email"` at line 881.

### Helpers
- `destinationTypeCounts` — `notify.go:628-634`
- `splitEmailRecipients` — `notify.go:639-650` (splits on `;` **and** `,` via `strings.FieldsFunc`)

### `processNotifyDestinations` — `notify.go:395-563`

The resolver. Pipeline:

1. **`appendNotify` closure** (`427-444`) — parses one notify string, logs malformed segments at Warn.
2. **`resolveSide` closure** (`448-476`) — for one side ("src"/"dst"): looks up `q.server.getNumber(number)` → `tn.Notify`; then `q.server.Tenants[tenantID]` → `tenant.Notify`. **Number lookup is attempted even when the tenant is unresolved** (lines 450-464) so a tenant-map miss can't suppress a number's notify.
3. **Both sides fire** (`480-481`):
   ```go
   resolveSide("src", f.SrcTenantID, f.CallerIdNumber)
   resolveSide("dst", f.DstTenantID, f.CalleeNumber)
   ```
4. **Dedup by `Type + "->" + Destination`** (`485-499`) — on-net jobs resolve the same string from both sides.
5. **`email_full` override** (`501-541`) — recipients covered by an `email_full` destination are stripped from `email_report`/`email` destinations. `email_full_failure` deliberately does **not** suppress.
6. **Bridge suppression** (`543-557`) — `if f.IsBridge { return nil, nil }`. Returns **zero** destinations so `processNotifyDestinationsAsync` short-circuits before generating the report PDF or writing any notify rows.

Verbatim, the email_full override core (`notify.go:507-541`):

```go
	fullRecipients := map[string]bool{}
	for _, d := range deduped {
		if d.Type == "email_full" {
			for _, r := range splitEmailRecipients(d.Destination) {
				fullRecipients[strings.ToLower(r)] = true
			}
		}
	}
	if len(fullRecipients) > 0 {
		filtered := make([]NotifyDestination, 0, len(deduped))
		for _, d := range deduped {
			if d.Type != "email_report" && d.Type != "email" {
				filtered = append(filtered, d)
				continue
			}
			var kept, suppressed []string
			for _, r := range splitEmailRecipients(d.Destination) {
				if fullRecipients[strings.ToLower(r)] {
					suppressed = append(suppressed, r)
				} else {
					kept = append(kept, r)
				}
			}
			...
			if len(kept) > 0 {
				d.Destination = strings.Join(kept, ";")
				filtered = append(filtered, d)
			}
		}
		deduped = filtered
	}
```

### `processNotifyDestinationsAsync` — `notify.go:822-1350`

The dispatcher. Structure:
- `notify.go:824` — `var notifyWg sync.WaitGroup`; **one goroutine per destination** (`863-867`), all joined at `1337`.
- `notify.go:842-850` — early return if zero destinations (Debug log).
- `notify.go:852-861` — **generates the report PDF once, up front** via `nFR.GenerateFaxResultsPDF()`. On error it **returns entirely** — no destination is dispatched.
- `notify.go:873-877` — every goroutine defers `q.recordNotifyDelivery(...)` so **every** dispatch (including skips) persists a `notify` leg.
- `notify.go:1338` — `os.Remove(faxReport)` after `notifyWg.Wait()`.

The `email_report` dispatch arm, verbatim (`notify.go:881-907`):

```go
			case "email", "email_report":
				// "email" is the legacy alias for email_report (normally
				// normalized at parse time; kept here for robustness).
				subject, body := nFR.emailSubjectBody("email_report")
				if err := SendEmailWithAttachment(subject, dest.Destination, body, []string{faxReport}); err != nil {
					outcome = "failed"
					detail = fmt.Sprintf("email_report -> %s: %v", dest.Destination, err)
					...
				} else {
					outcome = "sent"
					detail = fmt.Sprintf("email_report -> %s: sent", dest.Destination)
					...
				}
```

The `email_full` gate, verbatim (`notify.go:908-920`):

```go
			case "email_full", "email_full_failure":
				if dest.Type == "email_full_failure" {
					if !nFR.AllAttemptsFailed {
						detail = fmt.Sprintf("email_full_failure -> %s: skipped, not all attempts failed", dest.Destination)
						q.server.LogManager.SendLog(q.server.LogManager.BuildLog(
							"Notify",
							"skipping email_full_failure: not all attempts failed",
							logrus.InfoLevel,
							map[string]interface{}{"uuid": nFR.FaxJob.UUID.String()},
						))
						break
					}
				}
```

### `recordNotifyDelivery` — `notify.go:781-820`

Persists each dispatch as a `fax_job_results` row with `ResultType: "notify"` and `EndpointType: dest.Type` (so the notify type lands in the endpoint_type column), `Status: outcome`, `Success: outcome == "sent"`. Outcomes: `"sent"`, `"failed"`, `"skipped"`.

```go
	record := FaxJobResult{
		SrcTenantID:    f.SrcTenantID,
		DstTenantID:    f.DstTenantID,
		JobUUID:        f.UUID,
		CallUUID:       f.UUID, // no call of its own; correlate by job
		...
		ResultType:     "notify",
		EndpointType:   dest.Type,
		Status:         outcome,
		Success:        outcome == "sent",
		ResultText:     detail,
		StartTs:        &start,
		EndTs:          &end,
		CreatedAt:      end,
	}
```

Notify legs never decide job outcome — excluded in `web_faxresults.go:251` and `web_faxresults.go:322` (`Where("result_type NOT IN ?", []string{"submission", "notify"})`).

### `SendEmailWithAttachment` — `notify.go:652-779`

Signature (`notify.go:658`):
```go
func SendEmailWithAttachment(subject, to, body string, attachmentPaths []string) error
```

**There are no templates.** The MIME message is hand-built in a `strings.Builder`:
- `notify.go:660` — hardcoded boundary `"myBoundary123456789"`
- `notify.go:663-670` — headers: `From` (`FromName <FromAddress>`), `To`, `Subject`, `MIME-Version: 1.0`, `Content-Type: multipart/mixed`
- `notify.go:679-683` — plain-text part only, `charset="utf-8"`, `7bit`. **No HTML part.**
- `notify.go:686-712` — per attachment: `os.ReadFile` → base64 → 76-char line wrapping. `Content-Type: application/octet-stream` (never `application/pdf`), `Content-Disposition: attachment; filename="<base name>"`
- `notify.go:720-725` — recipients split on `;` **or** `,`
- `notify.go:727-731` — addr `host:port`; `smtp.PlainAuth` **only if `Username != ""`**
- `notify.go:733-777` — two paths: explicit TLS (`tls.Dial` + `smtp.NewClient` + `Mail`/`Rcpt`/`Data`) when `Encryption` is `tls` or `ssl`; otherwise `smtp.SendMail` (which does opportunistic STARTTLS)

### SMTP config — `gofaxlib/config.go:137-145`

```go
	SMTP struct {
		Host        string `json:"host,omitempty"`
		Port        int    `json:"port,omitempty"`
		Username    string `json:"username,omitempty"`
		Password    string `json:"password,omitempty"`
		Encryption  string `json:"encryption,omitempty"`
		FromAddress string `json:"from_address,omitempty"`
		FromName    string `json:"from_name,omitempty"`
	} `json:"smtp"`
```

Sample: `/Users/shaunagostinho/Antigravity/gofaxserver/config.json.sample:84-92`. No env-var overrides, no per-tenant SMTP.

### Email body/subject generation — `emailSubjectBody`, `notify.go:179-255`

Plain text only, built with `fmt.Fprintf` into a `strings.Builder`. No `html/template` or `text/template` anywhere in the email path (the only `text/template` in the repo is `gateway_provision.go:33`, for FreeSWITCH XML).

Direction phrasing (`notify.go:191-201`):
```go
	switch {
	case j.IsBridge:
		direction = "Bridged"
		phrase = fmt.Sprintf("Bridged fax %s → %s", j.CallerIdNumber, j.CalleeNumber)
	case j.SourceInfo.SourceType == "gateway":
		direction = "Received"
		phrase = fmt.Sprintf("Fax from %s", j.CallerIdNumber)
	default:
		direction = "Sent"
		phrase = fmt.Sprintf("Fax to %s", j.CalleeNumber)
	}
```

Subject (`notify.go:205-216`): `"<phrase> succeeded (<pages>)"` or `"<phrase> FAILED (<cause>)"`.

Body fields (`notify.go:229-253`): Status, Direction, From, To, Pages, Attempts, Result, Cause, Started, Completed, Job UUID, plus a trailing attachment note that varies by `kind`:
```go
	if kind == "email_full" || kind == "email_full_failure" {
		b.WriteString("\nThe detailed fax report and the original fax are attached.\n")
	} else {
		b.WriteString("\nThe detailed fax report is attached.\n")
	}
```

Page-count helpers: `pagesSummary` (`notify.go:156-167`), `pagesSummaryPlain` (`notify.go:172-177`), `jobIsOutboundSend` (`notify.go:142-144`). Inbound receptions deliberately show a bare count, not a ratio.

### Report PDF — `GenerateFaxResultsPDF`, `notify.go:257-380`

Built with `github.com/go-pdf/fpdf`. Output path: `notify.go:259`
```go
	outputPath := filepath.Join(gofaxlib.Config.Faxing.TempDir, fmt.Sprintf("notify_%s.pdf", nfr.FaxJob.UUID.String()))
```
A4 portrait table with columns `Call ID | Timestamp | Status | Pages | Message` (`notify.go:277-285`). `Status` cell is `success|failed (<endpointType>)` (`notify.go:363`), where `endpointType` defaults to `"fax"` for endpoint-less notify-only jobs (`notify.go:353-357`). `fitText` (`notify.go:384-393`) truncates with an ellipsis.

---

## 3. Where notify strings come from

**Only two DB columns store notify strings. `FaxJob` does NOT carry a notify string.**

### `Tenant.Notify` — `gofaxserver/tenants.go:28-33`
```go
type Tenant struct {
	ID      uint           `gorm:"primaryKey" json:"id"`
	Name    string         `json:"name"`
	Notify  string         `json:"notify"` // notify list, seperated by commas, eg. email->shaun.agostinho@topsoffice.ca;shaun@dec0de.xyz,webhook->https://webhook.com/endpoint,portal->svc_username
	Numbers []TenantNumber `gorm:"foreignKey:TenantID" json:"numbers"`
}
```

### `TenantNumber.Notify` — `gofaxserver/tenants.go:44-51`
```go
type TenantNumber struct {
	ID       uint   `gorm:"primaryKey" json:"id"`
	TenantID uint   `gorm:"index;not null" json:"tenant_id"`
	Number   string `gorm:"unique;not null" json:"number"` // 10 digit or what ever format matches the transformation rules
	Name     string `json:"name"`                          // caller id name that is displayed on the fax? eg. +1 555-555-5555
	Header   string `json:"header"`                        // this is the name displayed at the top of the fax eg. "Company Faxing Relay"
	Notify   string `json:"notify"`                        // notify list, seperated by commas, eg. email->shaun.agostinho@topsoffice.ca;shaun@dec0de.xyz,webhook->https://webhook.com/endpoint,portal->svc_username
}
```

Both are plain `string` GORM columns → Postgres `tenants.notify` and `tenant_numbers.notify`. Migrated at `gofaxserver/db.go:36`.

### `FaxJob` has no Notify field
`gofaxserver/faxjob.go:28-98` — the only notify-adjacent field is `NotifyOnly bool` (line 97), a routing flag, not a destination list.

### How the queue picks them up

The job carries **tenant IDs and numbers**, not notify strings. Resolution happens at notify time:

1. **Router stamps tenant IDs** — `router.go:67-82`:
   ```go
   if srcTenant, _ := r.server.getTenantByNumber(srcNum); srcTenant != nil {
       fax.SrcTenantID = srcTenant.ID
       srcTenantID = srcTenant.ID
       ...
   }
   if dstTenant, _ := r.server.getTenantByNumber(dstNum); dstTenant != nil {
       fax.DstTenantID = dstTenant.ID
       dstTenantID = dstTenant.ID
   }
   ```
   `SrcTenantID` ← **caller** number; `DstTenantID` ← **callee** number.
2. **Queue reads in-memory maps** — `notify.go:449` (`q.server.Tenants[tenantID]`) and `notify.go:457` (`q.server.getNumber(number)`).
3. **Maps loaded from DB** — `tenants.go:54-71` (`loadTenants`, with `Preload("Numbers")`) and `tenants.go:90-106` (`loadTenantNumbers`, keyed by number string). `reloadTenantsAndNumbers` at `tenants.go:109-117`.
4. **`getNumber`** — `tenants.go:186-195`, RLock-guarded map lookup.

**Direction semantics** (confirmed in `notify.go:480-481` + docs/TENANTS.md:292-294):
- **Outbound** (`POST /fax/send`, portal send) → **source side**: caller number's notify **merged with** source tenant's notify.
- **Inbound reception** → **destination side**: callee number's notify **merged with** destination tenant's notify.
- **Both sides fire** when both resolve; deduped by `type->destination`.

### Write paths
- gofaxserver admin API: `web.go:53-55` (`/admin/tenant`, `/admin/tenant/{id}`), `web.go:71-73` (`/admin/number`, `/admin/number/{id}`, `/admin/number`). Handlers bind the whole struct, so `notify` rides along: `handleAddTenant`/`handleUpdateTenant` (`web.go:365-389`), `handleAddTenantNumber` (`web.go:416-429`), `handleUpdateTenantNumber` (`web.go:432-457`).
- Portal proxies via `fsclient`: `portal/internal/fsclient/client.go:425-433` (`CreateTenant`/`UpdateTenant`), `client.go:451-472` (`AddNumber`/`UpdateNumber`).

---

## 4. When notifications fire in the fax lifecycle

### The single notify tail — `queue.go:805-873`

Notifications fire **once, at the very end of `processFax`**, after `wg.Wait()` (all endpoint workers, all retries, all priorities exhausted):

```go
	// Determine if all attempts failed for notify purposes
	// (email_full_failure gating).
	notifyFaxResults.AllAttemptsFailed = computeAllAttemptsFailed(f, notifyFaxResults.Results)
	...
	notifyDestinations, err := q.processNotifyDestinations(f)
	if err != nil {
		complete("notify-destinations-error")
		fmt.Println("Error processing notify destinations:", err)
		return
	}

	q.processNotifyDestinationsAsync(notifyFaxResults, notifyDestinations, fpTiff)

	// Mark complete AFTER notifications are dispatched
	complete("notify-dispatched")
```

So: **success AND failure both notify.** `email_report` fires either way; only `email_full_failure` gates on failure.

### `NotifyOnly` flag semantics

**Definition** — `faxjob.go:89-97`:
```go
	// NotifyOnly marks jobs routed through the queue purely for notification
	// dispatch (zero-page failed inbound receptions, bridged calls). The
	// router still performs its normal number transformation / tenant
	// resolution, but processFax skips endpoint delivery and only runs the
	// notify tail — keeping one notify path for all job types instead of
	// ad-hoc dispatch scattered across call sites. PARTIAL receptions
	// (failed with >=1 page transferred) are NOT notify-only: endpoints
	// receive the partial content while the job stays marked failed.
	NotifyOnly bool `json:"notify_only,omitempty"`
```

**Set in two places** (both in `freeswitch_inbound.go`):
- `freeswitch_inbound.go:777` — every **bridged** call (`faxjob.NotifyOnly = true`)
- `freeswitch_inbound.go:788-800` — **zero-page failed reception**:
  ```go
  	if !result.Success && result.TransferredPages == 0 {
  		// Zero-page failed receptions (the losing leg of a
  		// simultaneous-ring gateway pair, immediate hangups, non-fax
  		// calls) go through the router + queue as notify-only jobs:
  		// there is no usable content to deliver. ...
  		faxjob.NotifyOnly = true
  	}
  ```

**Consumed in three places:**

1. **Router** — `router.go:189-209`: a notify-only job with no endpoints *and* no upstreams is still enqueued (rather than dropped) so the notify tail can run.
2. **Queue head** — `queue.go:210-224`: strips endpoints, empties `groupMap`, mirrors the bridge success inference:
   ```go
   if f.NotifyOnly {
       if f.IsBridge && f.Result != nil && !f.Result.Success && f.Result.HangupCause == "NORMAL_CLEARING" {
           f.Result.Success = true
           if f.Result.ResultText == "" {
               f.Result.ResultText = "Bridge completed"
           }
       }
       f.Endpoints = nil
       groupMap = map[string]map[uint][]*Endpoint{}
       logAttempt(logrus.InfoLevel, "notify-only job: skipping endpoint delivery, dispatching notifications only", ...)
   }
   ```
3. **Queue tail** — `queue.go:855-861`: zero-page failed receptions bail **before** dispatch:
   ```go
   if f.NotifyOnly && !f.IsBridge && f.Result != nil && !f.Result.Success && f.Result.TransferredPages == 0 {
       logAttempt(logrus.InfoLevel, "zero-page failed reception; skipping notify dispatch", ...)
       complete("zero-page-failed-reception")
       return
   }
   ```

### Effective notification matrix

| Job shape | Endpoint delivery | Notify dispatch |
|---|---|---|
| Outbound success | yes | **yes** (src side) |
| Outbound failure (all retries) | yes | **yes** (`email_full_failure` fires) |
| Inbound success | yes | **yes** (dst side) |
| Inbound **partial** (failed, ≥1 page) | **yes** (partial content) | **yes**; job stays failed, `email_full_failure` fires |
| Inbound **zero-page failure** | no (notify-only) | **NO** — `queue.go:855` bails |
| **Bridged** call | no (notify-only) | **NO** — `notify.go:552` returns nil |

### `computeAllAttemptsFailed` — `queue.go:876-895`

```go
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
```

For inbound receptions the **pre-queue call outcome is authoritative** — a partial reception that delivered fine to endpoints is still a failed call, so `email_full_failure` fires.

### Supporting result-snapshot machinery (`queue.go`)
- `notifyFaxResults` initialized `queue.go:139-142`
- `sendResult` (`144-153`) — mutex-guarded snapshot per delivery/transmission attempt
- `snapshotCallOutcome` (`162-180`) — records the **pre-queue** leg (reception/bridge) with a synthetic endpoint `&Endpoint{{EndpointType: label}}` so the report's Status column reads `success (reception)` / `success (bridge)`
- `stampAndSend` (`231-247`)
- First-page preview (`821-847`) — `firstPageTiff` (`notify.go:1352-1381`, ImageMagick `magick`); failure is logged but **never** suppresses notify

---

## 5. Do notify emails attach the fax PDF?

**Yes — but only for `email_full` / `email_full_failure`.**

| Type | Report PDF | Original fax PDF |
|---|---|---|
| `email` / `email_report` | ✅ | ❌ |
| `email_full` | ✅ | ✅ |
| `email_full_failure` | ✅ (on failure only) | ✅ |

### How the report PDF is obtained
Generated **once per job**, up front, before the destination loop — `notify.go:852`:
```go
	faxReport, err := nFR.GenerateFaxResultsPDF()
```
Path: `<TempDir>/notify_<jobUUID>.pdf` (`notify.go:259`). Removed at `notify.go:1338` after `notifyWg.Wait()`. If generation fails, `notify.go:853-861` returns and **no destination is dispatched at all**.

### How the fax PDF is obtained at notify time
Converted from the job's on-disk TIFF **at dispatch time**, inside the `email_full` goroutine — `notify.go:925`:
```go
				attachments := []string{faxReport}
				pdf, err := tiffToPdf(nFR.FaxJob.FileName)
```

`nFR.FaxJob.FileName` is the local TIFF path (`faxjob.go:42`). `tiffToPdf` — `gofaxserver/tiff.go:35-47`:
```go
func tiffToPdf(inputTiff string) (pdfPath string, err error) {
	// Derive the output PDF file name by replacing the TIFF extension with .pdf.
	baseName := strings.TrimSuffix(inputTiff, filepath.Ext(inputTiff))
	pdfPath = baseName + ".pdf"

	cmd := exec.Command("magick", inputTiff, pdfPath)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("failed to convert TIFF to PDF: %v, output: %s", err, string(output))
	}

	return pdfPath, nil
}
```

**Report-only fallback** — `notify.go:926-949`. A conversion failure (partial TIFF, missing file for a bridged call) does **not** kill the notification; it logs at Error and sends report-only:
```go
				if err != nil {
					// Report-only fallback: a conversion failure (e.g. a
					// partial TIFF from a failed reception, or a missing
					// file for a bridged call) must not kill the
					// notification entirely.
					q.server.LogManager.SendLog(...)
				} else {
					attachments = append(attachments, pdf)
					defer func(name string) {
						if err := os.Remove(name); err != nil { ... }
					}(pdf)
				}
```

**Race note:** the full-fax PDF is deleted via `defer` inside the goroutine (`notify.go:939-948`), and the source TIFF is deleted by a `defer` registered at `queue.go:810-819` — but that outer defer runs *after* `processNotifyDestinationsAsync` returns (which itself joins all goroutines at `notify.go:1337`), so ordering is safe.

### Other attachment sources
- `webhook` (`notify.go:976`) — reads `faxReport` (the **report**, not the fax) and base64s it into `file_data`
- `webhook_form` (`notify.go:1112-1127`) — opens `firstPageTiffPDF` (the preview from `queue.go:828`) as form field `firstpage_pdf`. Skips gracefully when `firstPageTiffPDF == ""` (`notify.go:1079-1088`).
- `portal` (`notify.go:1237`) — **no file data at all**

---

## 6. The `email` ENDPOINT type — allowed enum value, NOT implemented

This is the sharpest finding. **`Endpoint.EndpointType == "email"` is accepted everywhere and dispatched nowhere.**

### Where it is *declared* as legal

**Struct comment** — `gofaxserver/endpoints.go:92-100`:
```go
type Endpoint struct {
	ID           uint   `gorm:"primaryKey" json:"id"`
	Type         string `json:"type"`          // tenant, or number, or "global"
	TypeID       uint   `json:"type_id"`       // id of type, either tenant or number id
	EndpointType string `json:"endpoint_type"` // webhook, gateway (gateway is for freeswitch), or email, or freeswitch (which would be in the format of say /external/sofia/gateway/gatewayname or something else for TDM routing)
	Endpoint     string `json:"endpoint"`      // if type=gateway then this is the freeswitch gateway name, otherwise, it's the webhook url, or email address (or multiple email addresses separated by semi-colons), gateways will have gatewayname:publicIP for acl rules / matching
	Priority     uint   `json:"priority"`      // priority from 0 to any? 0 being the highest priority - if priority is 666 then we will ignore it as an option for sending out? or should we handle based on general var in
	Bridge       bool   `json:"bridge"`        // if gateway for fax is set to bridge / from a bridge enabled gateway, it will use bridge mode instead of rxfax and txfax
}
```

**Portal validation whitelist** — `portal/internal/api/handlers_admin.go:1223-1224`:
```go
var validEndpointTypes = map[string]bool{"tenant": true, "number": true, "global": true}
var validEndpointKinds = map[string]bool{"gateway": true, "webhook": true, "email": true, "portal": true}
```
Enforced at `handlers_admin.go:1296-1299`:
```go
func (s *Server) validateEndpoint(ep *fsclient.Endpoint, scopeSource string) string {
	if !validEndpointKinds[ep.EndpointType] {
		return "endpoint_type must be gateway, webhook, email or portal"
	}
	...
```

**Portal UI offers it** — `portal/frontend/src/views/admin/EndpointsView.vue:153`:
```html
<select v-model="form.endpoint_type"><option>gateway</option><option>webhook</option><option>email</option><option>portal</option></select>
```

**gofaxserver has NO endpoint-kind validation on write.** `web.go:488+` (`handleAddEndpoint`) binds the struct and persists; `endpoints.go:199-236` (`addEndpointToDB`) switches only on `endpoint.Type` (tenant/number/global), never on `EndpointType`.

### Where dispatch happens — and `email` is absent

The **only** endpoint-type dispatch switch is `queue.go:338-799`. Its complete set of cases:

```go
				switch epType {
				case "gateway":
					// ... queue.go:339-554 (Strategy A global-batch / Strategy B per-endpoint)
				case "webhook", "portal":
					// ... queue.go:556-791
				default:
					logAttempt(logrus.WarnLevel, "unknown endpoint type (skipping priority group)", map[string]interface{}{
						"uuid": f.UUID.String(), "endpoint_type": epType, "priority": prio, "count": len(group),
					})
					// escalate (treat as failed)
					continue
				}
```

**An `email` endpoint falls into `default` (`queue.go:793-798`) → Warn log → treated as failed → escalate to next priority → never delivered.** It receives no retry, no notify leg, no error surfaced to the operator beyond a log line.

### Endpoint loading has no email branch
`endpoints.go:126-130` switches on `EndpointType` with only `case "gateway"` (ACL list); `endpoints.go:134-137` (global scope) likewise only `case "gateway"`. Email endpoints load fine into the maps — they're just inert.

### Exhaustive negative search
```
rg -n 'case "email"|EndpointType == "email"|EndpointType: "email"' \
   gofaxserver/ portal/ --glob '!*_test.go'
```
Only hits:
- `gofaxserver/notify.go:881` — `case "email", "email_report":` — **notify destination** type, not endpoint type
- `portal/internal/api/handlers_admin.go:1224` — the whitelist
- `portal/internal/api/handlers_auth.go:139` — a JSON key `"email": user.Email`
- `portal/config.json.sample:38` — bootstrap admin email

### The docs admit it
`/Users/shaunagostinho/Antigravity/gofaxserver/docs/DIRECT_TENANTS.md:221-224`:
> The routing model and endpoint form also accept `endpoint_type=email`, but the current queue has no email delivery worker. **Do not rely on an `email` endpoint for delivery.** Use `email_report`, `email_full`, or `email_full_failure` notify rules for email instead.

Contradicting docs that present it as usable: `docs/SETUP.md:303-316` ("### Email Endpoint" with a full curl example), `docs/API_REFERENCE.md:343-344`, `docs/ARCHITECTURE.md:276-277`, `docs/TENANTS.md:47-48,56`, `README.md:341-342`, `docs/PORTAL_API_REFERENCE.md:202`.

### Queue endpoint-type dispatch summary

| EndpointType | queue.go | Status |
|---|---|---|
| `gateway` | 339-554 | ✅ Implemented (FS `SendFax`, global-batch + per-endpoint, retry/backoff) |
| `webhook` | 556-791 | ✅ Implemented (JSON POST + base64 PDF, SHA256 headers, retry) |
| `portal` | 556-791 | ✅ Implemented (same path; URL = `portal.url + /portal/api/inbound/<ep.Endpoint>`, `X-API-Key`) |
| **`email`** | — | ❌ **Falls to `default` at 793; Warn log; silently skipped** |
| anything else | 793-798 | ❌ Warn + skip |

Also note `queue.go:92-104` `isGlobalUpstreamGatewayGroup` and `router.go:243-252` (upstream fallback endpoints) both only ever produce `EndpointType: "gateway"`.

---

## 7. How the portal surfaces notify configuration

### Vue components

**`NotifyRulesEditor.vue`** — `/Users/shaunagostinho/Antigravity/gofaxserver/portal/frontend/src/components/NotifyRulesEditor.vue` (129 lines). Reusable structured editor for a notify string; `v-model` is the serialized `type->dest,type->dest` string.

Type list (`NotifyRulesEditor.vue:16-24`):
```ts
const TYPES = [
  { value: 'email_report', hint: 'Delivery report email (PDF report attached)', placeholder: 'ops@acme.tld' },
  { value: 'email_full', hint: 'Full fax PDF by email — replaces report-only emails for the same address', placeholder: 'ops@acme.tld' },
  { value: 'email_full_failure', hint: 'Full fax PDF by email on failures', placeholder: 'ops@acme.tld' },
  { value: 'webhook', hint: 'JSON webhook POST', placeholder: 'https://example.com/hook' },
  { value: 'webhook_form', hint: 'Form-encoded webhook POST', placeholder: 'https://example.com/hook' },
  { value: 'portal', hint: 'Push status to a gofaxserver user inbox', placeholder: 'username' },
  { value: 'gateway', hint: 'Route via a configured gateway', placeholder: 'gateway name' },
]
```
Note: `email` (legacy) is **not** offered, but `parse()` normalizes it on read (line 39: `type === 'email' ? 'email_report' : type`). `gateway` **is** offered despite being a no-op server-side. Unparseable segments are preserved verbatim with `raw: true` (lines 34-37, rendered as an "unparsed" badge at 96-99). `addRule()` (66-84) rejects destinations containing `,` or `->`.

**Used in 4 places:**
| File | Line | Bound field |
|---|---|---|
| `components/admin/NumberManager.vue` | 194 | `editForm.custom_notify` (per-number custom rules) |
| `views/admin/TenantsView.vue` | 135 | `tEditForm.notify` (direct tenant) |
| `views/admin/TenantDetailView.vue` | 246 | `nEditForm.notify` (direct number) |
| `views/admin/OrgsView.vue` | 168 | `tnValue` (org `tenant_notify` modal) |

**Other notify UI:**
- `NumberManager.vue:129` — raw text input for `custom_notify` on create; `:145` shows a `+custom notify` badge
- `TenantDetailView.vue:174, 208, 219, 229, 248-249` — shows tenant/number notify, warns that portal-org tenants have notify re-synced (direct edits overwritten)
- `TenantsView.vue:98, 116, 137` — tenant notify + portal-managed warning
- `OrgsView.vue:84, 100, 111-112, 148, 163-168` — "Re-sync notify" action, "Tenant notify" modal
- `components/admin/UserManager.vue:14, 24, 49, 81, 99, 116` — per-user `email_notify` toggle ("Fax receipt emails")
- `components/FaxLegList.vue:8, 121-124, 258` — renders `result_type === 'notify'` legs with a `notifyBadge()` (sent/failed/skipped)
- `views/admin/JobsView.vue:185` — `<option value="notify">notify</option>` result-type filter
- `style.css:76, 162-174` — `.badge.notify`, `.notify-rules`, `.notify-rule`, `.notify-add`

### Portal API handlers

**Routes** — `portal/internal/api/server.go`:
- `server.go:122` — `apiParty.Post("/notify/{svc_username}", s.handleStatusNotify)` — **public** (no session/CSRF); auth = path svc_username + optional `X-API-Key`
- `server.go:158` — `orgs.Post("/{id:uint}/notify/resync", s.adminResyncOrgNotify)` — admin realm

**`handleStatusNotify`** — `portal/internal/api/handlers_notify.go:59-151`. Receives `PortalStatusPayload` (mirrored as `statusNotifyPayload`, lines 34-47). Flow: `X-API-Key` check (60-64) → org lookup by `svc_username` (67-83, 404 if unknown/inactive) → payload decode (85-90, 422 if bad/empty UUID) → job lookup by `org_id` + `job_uuid` (92-104; **200 `{"ok":true,"ignored":true}`** if not a portal job) → never regress terminal state (107-110) → status update (112-144):
```go
	switch {
	case p.Success:
		updates["status"] = models.JobSuccess
		...
	case p.AllAttemptsFailed:
		...
		updates["status"] = models.JobFailed
		...
	default:
		// Neither success nor all-attempts-failed: nothing terminal to
		// record (defensive — gofaxserver only notifies at completion).
		updates["status"] = models.JobSending
	}
```
Audit `FAX_STATUS` (146-149).

**`computeNotify`** — `portal/internal/api/handlers_admin.go:696-711` (the derived-notify builder):
```go
func (s *Server) computeNotify(db *gorm.DB, numberID uint, svcUsername, customNotify string) string {
	dests := []string{}
	emails := []string{}
	db.Table("portal_users").
		Joins("JOIN user_numbers ON user_numbers.user_id = portal_users.id").
		Where("user_numbers.number_id = ? AND portal_users.active = ? AND portal_users.email_notify = ? AND portal_users.email <> ''", numberID, true, true).
		Distinct().Order("portal_users.email ASC").Pluck("portal_users.email", &emails)
	emails = filterDerivedReportEmails(emails, customNotify)
	if len(emails) > 0 {
		dests = append(dests, "email_report->"+strings.Join(emails, ";"))
	}
	if svcUsername != "" {
		dests = append(dests, "portal->"+svcUsername)
	}
	return mergeNotifySegments(dests, customNotify)
}
```
Output shape: `email_report->a@x;b@y,portal->svc_acme,<custom segments…>`

**Supporting portal functions:**
| Function | File:line | Purpose |
|---|---|---|
| `emailFullRecipients` | `handlers_admin.go:717-735` | lowercase recipient set of every `email_full` segment |
| `filterDerivedReportEmails` | `handlers_admin.go:740-752` | drops derived `email_report` recipients also in custom `email_full` (mirrors gofaxserver's override) |
| `mergeNotifySegments` | `handlers_admin.go:757-772` | appends custom segments, dedups |
| `normalizeCustomNotify` | `handlers_admin.go:780-802` | **syntactic only** — `type->dest` shape + dedup; explicitly delegates real parsing to gofaxserver |
| `resyncUserNotify` | `handlers_admin.go:808-812` | re-push for all numbers of a user |
| `resyncNotifyForNumberIDs` | `handlers_admin.go:817-831` | re-push for number IDs; returns per-number failures |
| `adminResyncOrgNotify` | `handlers_admin.go:836-874` | manual recovery; 200/502 with per-number results |

**Write paths:**
- Org `tenant_notify` — `handlers_admin.go:132-205` (`updateOrgReq.TenantNotify *string` at 139; `normalizeCustomNotify` at 165; pushed via `s.FX.UpdateTenant` at 191/200; preserves live upstream notify when unset, 180-190)
- Number `custom_notify` — create `handlers_admin.go:537-546`; update `handlers_admin.go:622-644`
- Direct tenants/numbers (non-portal-managed) — `handlers_admin_direct.go:92-130` (tenant), `handlers_admin_direct.go:245-298` (number); raw `notify` passthrough, **no normalization**
- User `email_notify` toggle drives `resyncUserNotify` — `handlers_admin.go:1203` (on delete), and on create/update

**Portal DB models** — `portal/internal/models/models.go`:
- `Org.TenantNotify string` — line 44 (`json:"tenant_notify"`)
- `User.Email` — line 61; `User.EmailNotify bool` — line 69 (`gorm:"not null;default:true"`, `json:"email_notify"`)
- `Number.CustomNotify string` — line 97 (`json:"custom_notify"`)

**Drift detection** — `handlers_admin.go:371-383` (`tenant_notify_drift`) and `handlers_admin.go:422-425` (per-number notify drift) in `adminReconcileOrg`.

**fsclient passthrough** — `portal/internal/fsclient/client.go:113-127` (`TenantNumber.Notify` at 119, `Tenant.Notify` at 125); `client.go:425-472` for the CRUD calls.

---

## What exists vs. what is stubbed/unimplemented

### Fully implemented
1. `NotifyDestination` (2 fields) and all 6 working destination types.
2. Tolerant notify-string parsing with legacy `email` → `email_report` alias, comma-in-URL safety, malformed-segment isolation.
3. Source-side + destination-side resolution, number+tenant merge, `type->dest` dedup, `email_full` supersedes `email_report`, bridge suppression.
4. Concurrent per-destination dispatch with a `notify` leg persisted for every outcome (sent/failed/skipped).
5. Raw-MIME SMTP with multiple attachments, optional auth, TLS/plain paths.
6. `email_full`/`email_full_failure` TIFF→PDF conversion with report-only fallback.
7. `fpdf` results report; ImageMagick first-page preview for `webhook_form`.
8. Full portal surface: `NotifyRulesEditor.vue`, derived-notify computation, resync/reconcile, inbound status push.

### Stubbed / unimplemented
1. **`Endpoint.EndpointType == "email"` — no delivery worker.** Whitelisted in `portal/internal/api/handlers_admin.go:1224`, offered in `EndpointsView.vue:153`, documented in `SETUP.md:303-316` / `API_REFERENCE.md:343` / `ARCHITECTURE.md:276` / `TENANTS.md:47` / `README.md:341` — but `queue.go:793-798` `default` branch logs a Warn and skips. `docs/DIRECT_TENANTS.md:221-224` is the only doc that admits this. **A portal admin can create an `email` endpoint today and it will silently never deliver.**
2. **`gateway->` notify destination** — `notify.go:1309-1321`: explicit warn-log stub, no dispatch. Yet `NotifyRulesEditor.vue:23` offers it as a selectable type.
3. **No email templating.** No `html/template`/`text/template` in the email path; no HTML part; no branding; hardcoded boundary `"myBoundary123456789"` (`notify.go:660`); attachments always `application/octet-stream` (`notify.go:699`), never `application/pdf`.
4. **No per-tenant SMTP** — single global `gofaxlib.Config.SMTP` block.
5. **No notify retry** — a single attempt per destination; failures are recorded, never retried (unlike endpoint delivery, which has `retryWithBackoff`, `queue.go:250-282`).
6. **No notify rate limiting / batching / digest.**
7. **`parseNotifyString` has no type whitelist** — unknown types parse successfully and only fail at dispatch (Warn + skipped leg).
8. `notify.go:1338` ignores the `os.Remove(faxReport)` error; `notify.go:866` passes `smtp.SendMail` a message with a `To:` header listing all recipients (no per-recipient personalization or BCC).

### Test coverage
`gofaxserver/notify_test.go` (845 lines) covers parsing (164-234), resolution/merge/dedup/override/bridge-suppression (264-523), `GenerateFaxResultsPDF` endpoint-less safety (527-559), and `emailSubjectBody` (576+). `portal/internal/api/handlers_notify_test.go` covers payload decoding and the API-key gate; `portal/internal/api/handlers_test.go:87-178` covers `normalizeCustomNotify` and `mergeNotifySegments`. **`SendEmailWithAttachment` has no tests** (confirmed by CodeGraph blast-radius: "no tests found within 3 caller hops").
</task_result>
</task>
```

**Tool: task**

**Input:**
```json
{
  "description": "Explore gateway provisioning lifecycle",
  "prompt": "In the repo /Users/shaunagostinho/Antigravity/gofaxserver, thoroughly research the FreeSWITCH gateway provisioning lifecycle and how in-memory routing state is refreshed.\n\nI need to know, in detail (exact file paths + line numbers, verbatim key snippets):\n1. `gofaxserver/gateway_provision.go` — full lifecycle: ProvisionGateway, UpdateGateway, DeprovisionGateway (or Delete), AdoptGateway, RepairGateway, ProvisionGatewayFromEndpoint, fsReloadGateways, fsKillGateway, fsGatewayState, gatewayDir, writeGatewayFile, endpointFromSpec, gatewayEndpointValue, gatewayManagingEndpoint. What each does to: the XML file on disk, FreeSWITCH (reloadxml / sofia profile rescan / killgw), the DB (GatewayConfig, Endpoint rows), and the in-memory maps (s.Endpoints, s.TenantEndpoints, s.NumberEndpoints, s.UpstreamFsGateways, s.GatewayEndpointsACL, s.GatewayACLResolved).\n2. `loadEndpoints` and how/when it is called (all call sites). Is there any caching layer beyond these maps? Any other in-memory routing caches (e.g. dialplan manager, number->endpoint caches, ACL caches, gateway monitor)?\n3. The \"gateway monitor\" / gateway state watcher — where it lives, what it refreshes and on what interval.\n4. How FreeSWITCH is driven: what commands are issued (fs_cli? ESL? mod_sofia?), specifically whether `sofia profile <name> rescan` or `reloadxml` is used, and what the \"profile\" concept is here (is there a single sofia profile? which one?). Look for any config/env for the profile name.\n5. Anything in the FreeSWITCH dialplan/XML (search for .xml files, dialplan templates, `freeswitch` dirs, sample configs) that references gateways or endpoints and would need a rescan/reload to pick up changes.\n6. Where inbound calls are ACL-checked against gateway endpoints (fsGatewayACL) and where the \"processing rule stored in memory\" could live — e.g. any per-call dialplan/rule caches, the freeswitch inbound handler (freeswitch_inbound.go / freeswitch*.go), and how the source gateway is resolved.\n7. Whether there is any existing \"restart profile\" or rescan admin endpoint exposed in web.go / web_gateways.go / portal handlers.\n\nReport a precise picture of the deprovision -> rescan -> edit endpoint -> reprovision flow and exactly which in-memory or FreeSWITCH-side state could go stale. Do NOT modify any files. Be thorough.",
  "subagent_type": "explore"
}
```

**Output:**
```
<task id="ses_dbd20d1e3ffeJ3gMr9Fh9PN7Ux" state="completed">
<task_result>
I have a complete picture. Here is the detailed report.

---

# FreeSWITCH Gateway Provisioning Lifecycle & In-Memory Routing State — gofaxserver

## 0. Architecture map (files involved)

| Concern | File | Lines |
|---|---|---|
| Gateway lifecycle (render/write/reload/DB) | `gofaxserver/gateway_provision.go` | 1–1245 |
| In-memory routing maps + `loadEndpoints` + `fsGatewayACL` | `gofaxserver/endpoints.go` | 1–557 |
| Gateway registration monitor + ACL DNS refresh | `gofaxserver/gateway_monitor.go` | 1–185 |
| Server struct (all maps), startup order, `ReloadData` | `gofaxserver/server.go` | 36–401 |
| Admin HTTP routes | `gofaxserver/web.go` | 39–127 |
| Gateway admin handlers | `gofaxserver/web_gateways.go` | 1–322 |
| Endpoint CRUD handlers (the "edit endpoint" step) | `gofaxserver/web.go` | 487–601 |
| Inbound ESL handler (ACL check, gateway resolution) | `gofaxserver/freeswitch_inbound.go` | 143–808 |
| Outbound originate (dialstring build) | `gofaxserver/freeswitch_outbound.go` | 620–740 |
| Routing consumer of the maps | `gofaxserver/router.go` | 48–357 |
| Scope-map readers | `gofaxserver/tenants.go` | 214–274 |
| Config (profile/dir/monitor interval) | `gofaxlib/config.go` | 36–63 |
| Sofia profile + gateway include | `examples/freeswitch/autoload_configs/sofia.conf.xml`, `volumes/freeswitch/autoload_configs/sofia.conf.xml` | 1–74 (identical) |
| Seed templates | `gofaxserver/templates/gateways/{sbc,pbx}.xml`, `gofaxserver/gateway_templates.go` | — |

---

## 1. `gofaxserver/gateway_provision.go` — full lifecycle

### 1.1 The FreeSWITCH control primitives (lines 398–459)

```go
// gateway_provision.go:404-418
func fsAPI(cmd string) (string, error) {
	conn, err := eventsocket.Dial(
		gofaxlib.Config.FreeSwitch.EventClientSocket,
		gofaxlib.Config.FreeSwitch.EventClientSocketPassword,
	)
	if err != nil {
		return "", fmt.Errorf("connect to freeswitch: %w", err)
	}
	defer conn.Close()
	ev, err := conn.Send("api " + cmd)
	if err != nil {
		return "", fmt.Errorf("%q: %w", cmd, err)
	}
	return strings.TrimSpace(ev.Body), nil
}
```

```go
// gateway_provision.go:420-441
// fsReloadGateways makes FreeSWITCH pick up gateway file changes on the configured profile.
func fsReloadGateways() error {
	if _, err := fsAPI("reloadxml"); err != nil {
		return err
	}
	_, err := fsAPI("sofia profile " + gatewayProfile() + " rescan")
	return err
}

// fsKillGateway tears down a single gateway and rescans the profile.
func fsKillGateway(name string) error {
	// killgw fails when the gateway was never loaded; that is fine.
	_, _ = fsAPI("sofia killgw " + gatewayProfile() + " " + name)
	return fsReloadGateways()
}

// fsRestartProfile restarts the configured sofia profile. This drops all
// active calls on the profile — callers must require explicit confirmation.
func fsRestartProfile() error {
	_, err := fsAPI("sofia profile " + gatewayProfile() + " restart")
	return err
}
```

```go
// gateway_provision.go:443-459
// fsGatewayState best-effort parses `sofia status gateway <name>` output.
func fsGatewayState(name string) string {
	out, err := fsAPI("sofia status gateway " + name)
	if err != nil {
		return "unknown"
	}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && strings.EqualFold(fields[0], "State") {
			return fields[1]
		}
	}
	if strings.Contains(out, "Invalid Gateway") || strings.Contains(out, "-ERR") {
		return "not-loaded"
	}
	return "unknown"
}
```

**Commands issued (exact strings, with `gateway_profile` default `fax`):**
- `reloadxml`
- `sofia profile fax rescan`
- `sofia killgw fax <name>`
- `sofia profile fax restart`
- `sofia status gateway <name>`

All via a **short-lived ESL connection** (`fsAPI` dials `event_client_socket` = `127.0.0.1:8021` per `config.json.sample:3`) — **not** `fs_cli`.

### 1.2 Path/dir/profile helpers

```go
// gateway_provision.go:195-212
// gatewayDir returns the configured gateway directory or an error when
// provisioning is not enabled.
func gatewayDir() (string, error) {
	dir := strings.TrimSpace(gofaxlib.Config.FreeSwitch.GatewayConfigDir)
	if dir == "" {
		return "", errors.New("gateway provisioning is disabled: set freeswitch.gateway_config_dir in config.json")
	}
	return dir, nil
}

// gatewayProfile returns the configured sofia profile hosting the gateways
// (default "fax").
func gatewayProfile() string {
	if p := strings.TrimSpace(gofaxlib.Config.FreeSwitch.GatewayProfile); p != "" {
		return p
	}
	return "fax"
}
```

```go
// gateway_provision.go:649-672
// writeGatewayFile atomically writes the rendered XML to the gateway directory.
func writeGatewayFile(dir, name, content string) (string, error) {
	path := filepath.Join(dir, name+".xml")
	tmp, err := os.CreateTemp(dir, "."+name+"-*.xml.tmp")
	...
	if err := os.Chmod(tmpName, 0o640); err != nil { ... }
	if err := os.Rename(tmpName, path); err != nil { ... }
	return path, nil
}
```

Note: temp files are named `.<name>-*.xml.tmp` — hidden + `.tmp` suffix, so they are excluded from FreeSWITCH's `../gateways/*.xml` glob and from `ListGateways`' unmanaged scan (`gateway_provision.go:1121` skips dotfiles).

### 1.3 Endpoint value derivation

```go
// gateway_provision.go:674-708
// endpointValue builds the endpoint string for a gateway ("name:ip", or just
// "name" when no IP is known).
func endpointValue(name, endpointIP string, params map[string]interface{}) string {
	ip := endpointIP
	if ip == "" {
		if realm, ok := params["realm"].(string); ok {
			ip = realm
		}
	}
	if ip != "" {
		return name + ":" + ip
	}
	return name
}

// endpointFromSpec builds the linked Endpoint row for a gateway.
func endpointFromSpec(spec GatewayProvisionSpec) (*Endpoint, error) {
	switch spec.Scope {
	case "tenant", "number", "global":
	default:
		return nil, fmt.Errorf("type must be tenant, number or global, got %q", spec.Scope)
	}
	ep := &Endpoint{
		Type:         spec.Scope,
		TypeID:       spec.TypeID,
		EndpointType: "gateway",
		Endpoint:     endpointValue(spec.Name, spec.EndpointIP, spec.Params),
		Priority:     spec.Priority,
		Bridge:       spec.Bridge,
	}
	if spec.Scope == "global" {
		ep.TypeID = 0
	}
	return ep, nil
}
```

```go
// gateway_provision.go:513-528
// gatewayEndpointValue derives the current "name:ip" value for a gateway —
// from the linked endpoint when present (it tracks realm/endpoint_ip changes
// via UpdateGateway), otherwise from the stored params' realm.
func (s *Server) gatewayEndpointValue(gw *GatewayConfig) (string, error) {
	if gw.EndpointID != 0 {
		var ep Endpoint
		if err := s.DB.First(&ep, gw.EndpointID).Error; err == nil && ep.Endpoint != "" {
			return ep.Endpoint, nil
		}
	}
	params, err := decodeParams(gw.Params)
	if err != nil {
		return "", fmt.Errorf("decode gateway params: %w", err)
	}
	return endpointValue(gw.Name, "", params), nil
}
```

```go
// gateway_provision.go:461-470
// gatewayManagingEndpoint returns the name of the provisioned gateway that
// owns the given endpoint, if any. Such endpoints must be managed through the
// gateway provisioning API, not edited directly.
func (s *Server) gatewayManagingEndpoint(endpointID uint) (string, bool) {
	var gw GatewayConfig
	if err := s.DB.Where("endpoint_id = ?", endpointID).First(&gw).Error; err != nil {
		return "", false
	}
	return gw.Name, true
}
```

### 1.4 Per-operation effect matrix

| Operation | Lines | XML on disk | FreeSWITCH | DB: `GatewayConfig` | DB: `Endpoint` | In-memory maps |
|---|---|---|---|---|---|---|
| **`ProvisionGateway`** | 712–791 | `writeGatewayFile` → `<dir>/<name>.xml`; `applyGatewayFileOwner` | `fsReloadGateways()` (`reloadxml` + `sofia profile fax rescan`); rollback = `os.Remove` + `fsKillGateway` | `DB.Create(&gw)` w/ `EndpointID = ep.ID` | **creates new** via `endpointFromSpec` + `addEndpointToDB` | **`loadEndpoints()` at 778** (full rebuild incl. ACL + DNS) |
| **`UpdateGateway`** | 794–900 | re-render + `writeGatewayFile` (overwrite) | `fsReloadGateways()` at 840 | `DB.Save(&gw)` (params re-encrypted, mask-sentinel secrets preserved 818–826) | updates linked endpoint value via `s.updateEndpoint` (855); **also rewrites alias endpoint values** via `DB.Save(&al)` (867–875) | **`loadEndpoints()` at 887** |
| **`DeprovisionGateway`** | 910–959 | `os.Remove(<dir>/<name>.xml)` at 937 | `fsKillGateway(name)` at 938 = `sofia killgw fax <name>` + `reloadxml` + `rescan` | `DB.Delete(&gw)` at 949 | **RETAINED — no endpoint delete** (explicit, see doc comment 902–909) | **NO `loadEndpoints()` — maps untouched** |
| **`AdoptGateway`** | 1139–1176 | **none** (reads file, `gatewayNameFromFile`) | **none** (only `fsGatewayState` read at 1175) | `DB.Create` with `TemplateID: 0`, `EndpointID: 0` | none | **none** |
| **`RepairGateway`** | 1205–1245 | re-render from stored template+params, `writeGatewayFile` | `fsReloadGateways()` at 1234 | none (read only) | none | **none** |
| **`ProvisionGatewayFromEndpoint`** | 974–1058 | `writeGatewayFile` (1021) | `fsReloadGateways()` at 1026; rollback `os.Remove`+`fsKillGateway` | `DB.Create` with `EndpointID: ep.ID` (1041) | **none — reuses existing row**, no value rewrite | **NO `loadEndpoints()`** |
| **`DeleteUnmanagedGateway`** | 1180–1201 | `os.Remove` at 1197 | `fsKillGateway(name)` at 1200 | refuses if tracked (1188–1192) | none | **none** |
| **`CreateGatewayAlias`** | 533–601 | none | none ("No FreeSWITCH interaction is needed", 531–532) | none (read) | **creates new number-scoped endpoint** via `addEndpointToDB` | **`loadEndpoints()` at 584** |
| **`ListGateways`** | 1094–1134 | read-only (`os.Stat`, `os.ReadDir`, `gatewayNameFromFile`) | `fsGatewayState` per gateway (1105) — read-only | read | read (`gatewayAliasEndpoints`) | **none** |

### 1.5 `DeprovisionGateway` verbatim (the critical one)

```go
// gateway_provision.go:902-959
// DeprovisionGateway removes the gateway XML and tears it down in FreeSWITCH.
// It refuses (ErrGatewayHasAliases) while alias endpoints reference the
// gateway. The linked endpoint row is RETAINED (decoupled, becomes
// unmanaged): routing config survives deprovisioning so the gateway can later
// be reprovisioned onto the same endpoint via ProvisionGatewayFromEndpoint.
// Until then the endpoint dangles — deliveries routed to it fail and its
// "name:ip" ACL entry stays. Delete it manually if the gateway is gone for
// good.
func (s *Server) DeprovisionGateway(name string) error {
	if err := validateGatewayName(name); err != nil {
		return err
	}
	dir, err := gatewayDir()
	if err != nil {
		return err
	}

	var gw GatewayConfig
	if err := s.DB.Where("name = ?", name).First(&gw).Error; err != nil {
		return fmt.Errorf("gateway %q: %w", name, err)
	}

	aliases, err := s.gatewayAliasEndpoints(&gw)
	if err != nil {
		return fmt.Errorf("alias lookup for gateway %q: %w", name, err)
	}
	if len(aliases) > 0 {
		ids := make([]uint, 0, len(aliases))
		for _, al := range aliases {
			ids = append(ids, al.ID)
		}
		return fmt.Errorf("%w: gateway %q has %d alias endpoint(s) (ids %v); remove them before deprovisioning",
			ErrGatewayHasAliases, name, len(aliases), ids)
	}

	_ = os.Remove(filepath.Join(dir, name+".xml"))
	if err := fsKillGateway(name); err != nil {
		return fmt.Errorf("file removed but FreeSWITCH reload failed: %w", err)
	}
	if gw.EndpointID != 0 {
		s.LogManager.SendLog(s.LogManager.BuildLog(
			"Gateway.Provision",
			fmt.Sprintf("gateway %s deprovisioned; linked endpoint %d retained (now unmanaged, routes will fail until reprovisioned or deleted)", name, gw.EndpointID),
			logrus.WarnLevel,
			map[string]interface{}{"gateway": name, "endpoint_id": gw.EndpointID},
		))
	}
	if err := s.DB.Delete(&gw).Error; err != nil {
		return fmt.Errorf("delete gateway config: %w", err)
	}
	...
	return nil
}
```

**Key consequences:** the endpoint row survives → `GatewayEndpointsACL` still contains `name:ip` → inbound calls from that IP **still pass ACL** even though FreeSWITCH has no such gateway. Also: **no `loadEndpoints()`** (nothing changed in `endpoints`, so this is intentional, not a bug).

### 1.6 `ProvisionGatewayFromEndpoint` verbatim (the reprovision path)

```go
// gateway_provision.go:974-1058  (abridged to the decision points)
func (s *Server) ProvisionGatewayFromEndpoint(spec ProvisionGatewayFromEndpointSpec) (*GatewayStatus, error) {
	dir, err := gatewayDir()
	...
	var ep Endpoint
	if err := s.DB.First(&ep, spec.EndpointID).Error; err != nil { ... }
	if ep.EndpointType != "gateway" {
		return nil, fmt.Errorf("endpoint %d is type %q, not gateway", ep.ID, ep.EndpointType)
	}
	if gwName, managed := s.gatewayManagingEndpoint(ep.ID); managed {
		return nil, fmt.Errorf("endpoint %d is already managed by gateway %q", ep.ID, gwName)
	}

	// Endpoint value is "name" or "name:ip" (see endpointValue).
	name, ip, _ := strings.Cut(ep.Endpoint, ":")
	if err := validateGatewayName(name); err != nil { ... }
	var existing int64
	s.DB.Model(&GatewayConfig{}).Where("name = ?", name).Count(&existing)
	if existing > 0 {
		return nil, fmt.Errorf("gateway %q is already provisioned", name)
	}
	...
	params := provisionDefaults(spec.Params)
	if realm, _ := params["realm"].(string); strings.TrimSpace(realm) == "" {
		if ip == "" {
			return nil, fmt.Errorf("endpoint %d value %q has no IP; params.realm is required", ep.ID, ep.Endpoint)
		}
		params["realm"] = ip
	}
	params["name"] = name
	rendered, err := renderGatewayTemplate(tpl.Body, params)
	...
	path, err := writeGatewayFile(dir, name, rendered)
	...
	applyGatewayFileOwner(s.LogManager, path)
	if err := fsReloadGateways(); err != nil {
		os.Remove(path)
		return nil, fmt.Errorf("wrote %s but FreeSWITCH reload failed (rolled back): %w", path, err)
	}
	...
	gw := GatewayConfig{ Name: name, TemplateID: tpl.ID, Params: paramsJSON, EndpointID: ep.ID }
	if err := s.DB.Create(&gw).Error; err != nil { ... }
	// NOTE: no loadEndpoints() — no endpoint row changed
	return &GatewayStatus{...}, nil
}
```

**Important:** it **never rewrites `ep.Endpoint`**. The XML `realm` and the endpoint's ACL value can therefore diverge if you pass an explicit `params.realm` that differs from the `ip` part of the endpoint value.

---

## 2. `loadEndpoints` — what it does, all call sites, and other caches

### 2.1 The function (verbatim, `gofaxserver/endpoints.go:104-187`)

```go
// loadEndpoints loads all Endpoint records from the database into the in-memory maps.
func (s *Server) loadEndpoints() error {
	var endpoints []Endpoint
	if err := s.DB.Find(&endpoints).Error; err != nil {
		return fmt.Errorf("failed to load endpoints: %w", err)
	}

	s.mu.Lock()

	// Reset the endpoint maps.
	s.TenantEndpoints = make(map[uint][]*Endpoint)
	s.NumberEndpoints = make(map[string][]*Endpoint)
	s.Endpoints = make(map[string]*Endpoint)
	s.UpstreamFsGateways = make([]string, 0)
	s.GatewayEndpointsACL = []string{}

	// Process each endpoint and place it in the proper map.
	for _, ep := range endpoints {
		// add to general endpoint map with TYPE/ENDPOINT
		s.Endpoints[ep.Type+"/"+ep.Endpoint] = &ep

		epCopy := ep // create a copy for taking a pointer
		switch epCopy.EndpointType {
		case "gateway":
			// add any endpoints with type of gateway to the ACL list for allowed FS calls
			s.GatewayEndpointsACL = append(s.GatewayEndpointsACL, ep.Endpoint)
		}

		switch epCopy.Type {
		case "global":
			switch epCopy.EndpointType {
			case "gateway":
				s.UpstreamFsGateways = append(s.UpstreamFsGateways, strings.Split(ep.Endpoint, ":")[0])
			}
		case "tenant":
			s.TenantEndpoints[epCopy.TypeID] = append(s.TenantEndpoints[epCopy.TypeID], &epCopy)
		case "number":
			// Find the phone number corresponding to this tenant number ID.
			var numberStr string
			for _, tn := range s.TenantNumbers {
				if tn.ID == epCopy.TypeID {
					numberStr = tn.Number
					break
				}
			}
			if numberStr == "" {
				// Optionally log a warning if a tenant number isn’t found.
				s.LogManager.SendLog(s.LogManager.BuildLog(
					"Endpoint.Load",
					fmt.Sprintf("tenant number with id %d not found for endpoint id %d", epCopy.TypeID, epCopy.ID),
					logrus.WarnLevel,
					nil,
				))
				continue
			}
			s.NumberEndpoints[numberStr] = append(s.NumberEndpoints[numberStr], &epCopy)
		default:
			// Optionally handle other endpoint types (e.g. "global") if needed.
		}
	}
	aclEntries := append([]string(nil), s.GatewayEndpointsACL...)
	s.mu.Unlock()

	// Resolve hostname-valued ACL entries outside the lock — DNS lookups may
	// block and must not stall inbound call handling. Entries that fail to
	// resolve here fail closed (no IPs) until the gateway monitor re-resolves.
	resolved, failures := resolveGatewayACLs(aclEntries)
	for entry, err := range failures {
		s.LogManager.SendLog(s.LogManager.BuildLog(
			"Endpoint.Load",
			fmt.Sprintf("gateway ACL entry %q failed DNS resolution: %v (inbound calls will fail ACL until resolved)", entry, err),
			logrus.WarnLevel,
			map[string]interface{}{"endpoint": entry},
		))
	}
	s.mu.Lock()
	s.GatewayACLResolved = resolved
	s.mu.Unlock()

	// Endpoint changes may legitimize a previously banned source IP (e.g. a
	// customer's PBX was added after it tripped the brute-force sentry).
	s.reconcileBans()
	return nil
}
```

It is a **full DB reload + full map rebuild** (no TTL, no incremental diff, no HTTP/response caching layer anywhere).

### 2.2 All 8 call sites

| # | Call site | Trigger |
|---|---|---|
| 1 | `gofaxserver/server.go:240` | `Server.Start()` — startup, after `loadTenantNumbers` (213) and `loadTenants` (226), **before** router/queue/monitor/sentry |
| 2 | `gofaxserver/server.go:388` | `ReloadData()` → `GET /admin/reload` (`web.go:42`, handler `web.go:927-934`) |
| 3 | `gofaxserver/web.go:501` | `handleAddEndpoint` (`POST /admin/endpoint`) |
| 4 | `gofaxserver/web.go:563` | `handleUpdateEndpoint` (`PUT /admin/endpoint/{id}`) |
| 5 | `gofaxserver/web.go:593` | `handleDeleteEndpoint` (`DELETE /admin/endpoint/{id}`) |
| 6 | `gofaxserver/gateway_provision.go:584` | `CreateGatewayAlias` |
| 7 | `gofaxserver/gateway_provision.go:778` | `ProvisionGateway` |
| 8 | `gofaxserver/gateway_provision.go:887` | `UpdateGateway` |

**Notably absent from:** `DeprovisionGateway`, `AdoptGateway`, `RepairGateway`, `ProvisionGatewayFromEndpoint`, `DeleteUnmanagedGateway`, `handleRescanFSProfile`, `handleRestartFSProfile`, `monitorTick`.

### 2.3 `ReloadData` (`server.go:384-401`) — ordering hazard

```go
func (s *Server) ReloadData() error {
	if err := s.loadEndpoints(); err != nil { ... }
	if err := s.reloadTenantsAndNumbers(); err != nil { ... }
	if err := s.reloadDialplan(); err != nil { ... }
	if err := s.reloadFaxPolicies(); err != nil { ... }
	return nil
}
```

`loadEndpoints()` runs **before** `reloadTenantsAndNumbers()`. Number-scoped endpoints resolve their number string from `s.TenantNumbers` (endpoints.go:143-148). So a number added since the last tenant reload will make its endpoints hit the `continue` at endpoints.go:157 — **silently dropped from `s.NumberEndpoints` until the next `loadEndpoints()`**.

### 2.4 The incremental mutators do NOT maintain the ACL

`addEndpointToDB` (199–236), `updateEndpoint` (249–288), `addEndpoint` (291–322) all mutate only `TenantEndpoints` / `NumberEndpoints` / `UpstreamFsGateways` / `Endpoints`. **None of them touch `GatewayEndpointsACL` or `GatewayACLResolved`.** This is documented in-code:

```go
// gateway_provision.go:582-583
	// Reload so the in-memory ACL and endpoint maps pick up the new row
	// (addEndpointToDB updates the scope maps but not GatewayEndpointsACL).
```

Also, `removeEndpoint` (325–372) returns early after removing from `TenantEndpoints` (line 334) or `NumberEndpoints` (line 346) — so the **`s.Endpoints[Type+"/"+Endpoint]` entry is left behind stale** for tenant/number endpoints; only the `global` path reaches the `s.Endpoints` cleanup loop at 364–369. `getEndpointByName` reads `s.Endpoints` — so a stale entry can survive if the follow-up `loadEndpoints()` fails.

### 2.5 Other in-memory caches (complete inventory)

`gofaxserver/server.go:36-73`:

```go
type Server struct {
	FsSocket      *EventSocketServer   `json:"fs_socket,omitempty"`
	Router        *Router              `json:"router,omitempty"`
	Queue         *Queue               `json:"queue,omitempty"`
	LogManager    *gofaxlib.LogManager `json:"log_manager,omitempty"`
	FaxJobRouting chan *FaxJob         `json:"fax_job_routing,omitempty"`
	DB            *gorm.DB             `json:"d_b,omitempty"`
	// dialplan holds the active DialplanManager; swapped atomically on reload
	// in "db" source mode. Access via Dialplan().
	dialplan atomic.Pointer[DialplanManager]
	// In-memory maps for Tenants and TenantNumbers.
	mu            sync.RWMutex
	Tenants       map[uint]*Tenant         `json:"tenants,omitempty"`
	TenantNumbers map[string]*TenantNumber `json:"tenant_numbers,omitempty"`
	// Endpoints assigned directly to a tenant (keyed by tenant ID).
	TenantEndpoints map[uint][]*Endpoint `json:"tenant_endpoints,omitempty"`
	// Endpoints assigned to a specific number (keyed by the phone number string).
	NumberEndpoints     map[string][]*Endpoint `json:"number_endpoints,omitempty"`
	Endpoints           map[string]*Endpoint
	GatewayEndpointsACL []string `json:"gateway_endpoint_acl,omitempty"`
	// GatewayACLResolved maps hostname-valued GatewayEndpointsACL entries to
	// their last successfully resolved IPs. Populated by loadEndpoints and
	// refreshed by the gateway monitor so far-end IP changes are picked up
	// automatically. Guarded by mu.
	GatewayACLResolved map[string][]string `json:"gateway_acl_resolved,omitempty"`
	UpstreamFsGateways []string            `json:"upstream_fs_gateways"`
	FaxTracker         *FaxTracker         `json:"fax_tracker,omitempty"`
	IPSentry *IPSentry `json:"ip_sentry,omitempty"`
	// faxPolicies holds the active fax policy rules; swapped atomically on
	// reload. Access via ResolveFaxPolicy().
	faxPolicies atomic.Pointer[[]FaxPolicyRule]
	// pairStates is the write-through cache of persisted flip-flop pair
	// state (fax_pair_states table), guarded by pairStateMu.
	pairStateMu sync.Mutex
	pairStates  map[string]*FaxPairState
}
```

| Cache | Refreshed by | Notes |
|---|---|---|
| `Tenants`, `TenantNumbers` | `loadTenants` / `loadTenantNumbers` (`tenants.go:108-117`) | only via `/admin/reload` or specific handlers |
| `TenantEndpoints`, `NumberEndpoints`, `Endpoints`, `UpstreamFsGateways`, `GatewayEndpointsACL`, `GatewayACLResolved` | `loadEndpoints()` | see §2.2 |
| `dialplan atomic.Pointer[DialplanManager]` | `reloadDialplan()` (`dialplan.go:137-147`) — **no-op unless `dialplan.source == "db"`** | `Dialplan()` (`server.go:78-83`) never returns nil |
| `faxPolicies atomic.Pointer[[]FaxPolicyRule]` | `reloadFaxPolicies()` (`faxpolicy.go:323-343`) — prunes expired auto rules, atomic swap | read by `ResolveFaxPolicy` (230–319) |
| `pairStates map[string]*FaxPairState` | `loadPairStates()` (`faxpolicy.go:~634`), mutated write-through (645–663) | T.38 flip-flop probing state |
| `IPSentry` bans | `reconcileBans()` (`endpoints.go:192-196`) called at end of `loadEndpoints` + every monitor tick; plus sentry janitor (`ipsentry.go:491-519`) | |
| `FaxTracker` | per-call | not routing |

**No caching layer beyond these maps.** `ListGateways` (`gateway_provision.go:1094`) and `handleListEndpoints` (`web_list.go:94-115`, reads DB directly) hit DB/disk/FreeSWITCH on every request.

---

## 3. The gateway monitor / state watcher

**Location:** `gofaxserver/gateway_monitor.go` (185 lines). **Started:** `gofaxserver/server.go:273` — `go s.startGatewayMonitor()`, after router/queue, before the sentry.

```go
// gateway_monitor.go:35-47
// monitorInterval returns the configured poll interval (default 60s; a
// negative value disables the monitor).
func monitorInterval() time.Duration {
	sec := gofaxlib.Config.FreeSwitch.GatewayMonitorSeconds
	switch {
	case sec < 0:
		return 0
	case sec == 0:
		return 60 * time.Second
	default:
		return time.Duration(sec) * time.Second
	}
}
```

```go
// gateway_monitor.go:63-83
func (s *Server) startGatewayMonitor() {
	interval := monitorInterval()
	if interval == 0 {
		s.LogManager.SendLog(... "registration monitor disabled (gateway_monitor_seconds < 0)" ...)
		return
	}
	...
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for range ticker.C {
		s.monitorTick()
	}
}
```

```go
// gateway_monitor.go:85-123
func (s *Server) monitorTick() {
	// DNS refresh runs first and independently of the GatewayConfig rows:
	// hostname ACL entries also come from manually managed endpoints.
	s.refreshGatewayACLResolution()

	var gws []GatewayConfig
	if err := s.DB.Find(&gws).Error; err != nil { ...; return }
	for _, gw := range gws {
		params, err := decodeParams(gw.Params)
		if err != nil { continue }
		if reg, _ := params["register"].(bool); !reg {
			continue // IP-auth gateways have no registration to track
		}
		state := fsGatewayState(gw.Name)
		changed, level := monitorTransition(gw.LastState, state)
		if !changed { continue }
		now := time.Now().UTC()
		s.DB.Model(&gw).Updates(map[string]interface{}{
			"last_state":            state,
			"last_state_checked_at": now,
		})
		...
	}
}
```

```go
// gateway_monitor.go:135-185
func (s *Server) refreshGatewayACLResolution() {
	s.mu.RLock()
	entries := slices.Clone(s.GatewayEndpointsACL)
	previous := make(map[string][]string, len(s.GatewayACLResolved))
	for k, v := range s.GatewayACLResolved { previous[k] = slices.Clone(v) }
	s.mu.RUnlock()

	if len(entries) == 0 { return }

	resolved, failures := resolveGatewayACLs(entries)

	for entry, err := range failures {
		if old, ok := previous[entry]; ok {
			resolved[entry] = old // keep last-good IPs
		}
		... warn log ...
	}
	// A changed IP set means the far end moved — worth surfacing.
	for entry, ips := range resolved {
		if old, ok := previous[entry]; !ok || !equalIPs(old, ips) { ... info log ... }
	}

	s.mu.Lock()
	s.GatewayACLResolved = resolved
	s.mu.Unlock()

	// A hostname-valued ACL entry may have re-resolved onto an IP the
	// brute-force sentry banned earlier — release such bans.
	s.reconcileBans()
}
```

**What it refreshes:** (a) `s.GatewayACLResolved` (DNS re-resolution of hostname ACL entries, last-good kept on failure, pruned when the entry disappears from `GatewayEndpointsACL`); (b) `GatewayConfig.LastState` / `LastStateCheckedAt` for `register=true` gateways via `sofia status gateway <name>`; (c) sentry ban reconciliation.

**What it does NOT do:** no `loadEndpoints()`, no `fsReloadGateways()`, no `reloadDialplan()`, no `reloadFaxPolicies()`, no tenant/number reload. It **cannot** pick up a new or edited `endpoints` row.

**Interval:** `freeswitch.gateway_monitor_seconds` — `0` → 60s, negative → disabled (both registration polling **and** DNS refresh).

---

## 4. How FreeSWITCH is driven

- **Transport:** ESL (event socket), `github.com/fiorix/go-eventsocket/eventsocket`. `fsAPI` dials `freeswitch.event_client_socket` (default `127.0.0.1:8021`) with `event_client_socket_password` (default `ClueCon`), sends `api <cmd>`, closes. **No `fs_cli` subprocess is ever spawned by Go code.**
- **Inbound direction:** `EventSocketServer.Start()` (`freeswitch_inbound.go:118-125`) listens on `freeswitch.event_server_socket` (default `127.0.0.1:8022`).
- **Rescan:** `reloadxml` **then** `sofia profile <profile> rescan` — both, always, in that order (`gateway_provision.go:422-426`).
- **Kill:** `sofia killgw <profile> <name>` (errors ignored) followed by `fsReloadGateways()`.
- **Restart:** `sofia profile <profile> restart` — drops all calls on the profile; gated behind `confirm=true`.
- **State read:** `sofia status gateway <name>`, parsed for a `State <X>` line; `Invalid Gateway`/`-ERR` → `"not-loaded"`.

### The "profile" concept — single profile named `fax`

```go
// gatewayProfile() — gateway_provision.go:207-212  → default "fax"
```

Config: `gofaxlib/config.go:57-58`

```go
		// GatewayProfile is the sofia profile that hosts the gateways.
		GatewayProfile string `json:"gateway_profile"`
```

`config.json.sample:13-16`:

```json
    "gateway_config_dir": "/etc/freeswitch/gateways",
    "gateway_config_chown": "freeswitch:freeswitch",
    "gateway_profile": "fax",
    "gateway_monitor_seconds": 60
```

There is **exactly one** sofia profile in the shipped config — `fax` (`examples/freeswitch/autoload_configs/sofia.conf.xml:10` and the identical `volumes/freeswitch/autoload_configs/sofia.conf.xml:10`):

```xml
  <profiles>
	<profile name="fax">
	  <gateways>
	  <X-PRE-PROCESS cmd="include" data="../gateways/*.xml"/>
	  </gateways>

	  <domains>
	    <domain name="all" alias="false" parse="false"/>
	  </domains>

	  <settings>
	    ...
	    <param name="dialplan" value="inline:socket:127.0.0.1:8022 async full"/>
	    <param name="context" value="incoming"/>
	    ...
	    <param name="auth-calls" value="false"/>
	    <param name="disable-register" value="true"/>
	    <param name="sip-port" value="5060"/>
```

`switch.conf.xml:8-14` also hardcodes `fax` in the CLI hotkeys:

```xml
    <key name="5" value="sofia status"/>
    <key name="6" value="reloadxml"/>
    <key name="9" value="sofia status profile fax"/>
    <key name="10" value="sofia profile fax siptrace on"/>
    <key name="11" value="sofia profile fax siptrace off"/>
```

Note: `disable-register=true` on the profile means inbound SIP REGISTER to the profile is disabled; `register=true` **gateways** (outbound registration) still work.

---

## 5. FreeSWITCH XML / dialplan that references gateways

**All XML in the repo** (excluding `vendor/`, `.git/`, `.idea/`):

```
examples/freeswitch/autoload_configs/{sofia,event_socket,switch,modules,spandsp,db,logfile,syslog}.conf.xml
examples/freeswitch/freeswitch.xml
examples/freeswitch/vars.xml
examples/freeswitch/gateways/{sbc_example,pbx_example}.xml
volumes/freeswitch/...            (byte-identical mirror, seeded by `make fs-config`)
gofaxserver/templates/gateways/{sbc,pbx}.xml   (Go text/template seeds)
```

**There is NO XML dialplan directory and no dialplan template anywhere.** The `fax` profile routes every inbound call to the ESL socket:

```xml
<!-- sofia.conf.xml:27 -->
	    <param name="dialplan" value="inline:socket:127.0.0.1:8022 async full"/>
```

So **all call routing is in Go, not in FreeSWITCH XML.** The only XML that must be reloaded for a gateway change is the gateway file itself, pulled in by:

```xml
<!-- sofia.conf.xml:11-13 -->
	  <gateways>
	  <X-PRE-PROCESS cmd="include" data="../gateways/*.xml"/>
	  </gateways>
```

Include chain: `freeswitch.xml:3,6` → `vars.xml` + `autoload_configs/*.xml` → `sofia.conf.xml` → `../gateways/*.xml`.

`examples/freeswitch/gateways/pbx_example.xml` (the shape `writeGatewayFile` produces):

```xml
<include>
    <gateway name="pbx_example">
        <param name="realm" value="pbx.example.com"/>
        <param name="extension" value="auto_to_user"/>
        <param name="caller-id-in-from" value="true"/>
        <param name="extension-in-contact" value="false"/>
        <param name="register" value="false"/>
    </gateway>
</include>
```

The `<X-PRE-PROCESS include>` glob is expanded at **`reloadxml` time** — which is exactly why `fsReloadGateways()` always issues `reloadxml` before `rescan`.

**Shared-filesystem requirement** (`docker-compose.full.yml:83-86, 108-110`):

```yaml
      - ./volumes/freeswitch:/etc/freeswitch
      # Shared with gofaxserver: API-driven gateway provisioning writes
      - ./volumes/gateways:/etc/freeswitch/gateways
```

`gateway_config_dir` must be the **same path** FreeSWITCH reads; otherwise no rescan will ever help.

---

## 6. Inbound ACL check, source-gateway resolution, and "processing rule stored in memory"

### 6.1 `fsGatewayACL` (`gofaxserver/endpoints.go:374-405`) — verbatim

```go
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
```

### 6.2 The inbound handler — ACL + gateway resolution (`freeswitch_inbound.go`)

```go
// freeswitch_inbound.go:210-216
	var (
		recipient string
		cidName   = connectev.Get("Channel-Caller-Id-Name")
		cidNum    = connectev.Get("Channel-Caller-Id-Number")
		sourceIP  = connectev.Get("Variable_sip_network_ip")
	)
```

```go
// freeswitch_inbound.go:248-271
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

	logf(
		logrus.InfoLevel,
		"Incoming call to %s from %s <%s> via gateway %s",
		map[string]interface{}{"uuid": channelUUID.String(), "ip": sourceIP},
		recipient, cidName, cidNum, gateway,
	)
```

**The source gateway name is derived solely from the ACL entry** (`strings.Split(ep1, ":")[0]`), **not** from any FreeSWITCH channel variable (e.g. `Variable_sip_gateway_name` / `sofia_profile_name` are never read). Downstream consumers of that `gateway` string:

- `freeswitch_inbound.go:281` — `e.server.Router.detectAndRouteToBridge(dstNum, srcNum, gateway)`
- `freeswitch_inbound.go:413-421` — upstream detection (`isUpstreamGateway`) which gates T.38
- `freeswitch_inbound.go:515` — `SourceInfo{SourceType: "gateway", Source: gateway}`
- `freeswitch_inbound.go:526` — `getTenantByGateway(gateway)` fallback tenant resolution
- `freeswitch_inbound.go:539` — `getTenantByGateway(bridgeGateway)` for downstream bridges
- `router.go:123` — `contains(r.server.UpstreamFsGateways, fax.SourceInfo.Source)`
- `router.go:303, 319` — bridge detection / `getEndpointByName(srcGateway)`

### 6.3 Where a "processing rule stored in memory" could live

There is **no per-call dialplan/rule cache**. The candidates, in order of relevance to gateway routing:

1. **`s.GatewayEndpointsACL` + `s.GatewayACLResolved`** (`endpoints.go:55,60`) — the inbound ACL "rule set", read under `s.mu.RLock()` on every inbound INVITE. **This is the memory-resident rule that decides whether a call is processed at all and which gateway name it gets.**
2. **`s.Endpoints` / `s.TenantEndpoints` / `s.NumberEndpoints` / `s.UpstreamFsGateways`** (`endpoints.go:51-61`) — the routing rules.
3. **`s.dialplan` atomic pointer** (`server.go:45`, `dialplan.go:173-210`) — number transformation rules, applied at `freeswitch_inbound.go:274-275` and `router.go:56-57`.
4. **`s.faxPolicies` atomic pointer** (`server.go:68`, `faxpolicy.go:230-343`) — T.38/ECM/V.17 rules, resolved per call at `freeswitch_inbound.go:288`.
5. **`s.pairStates`** (`server.go:72`) — per-pair flip-flop state.
6. **FreeSWITCH-side:** the sofia gateway registry on profile `fax` (populated by `reloadxml` + `rescan`) — the only FS-side "rule" that must be reloaded.

### 6.4 Locking/race hazards found (relevant to staleness)

| Reader | Lock held? |
|---|---|
| `fsGatewayACL` (endpoints.go:374) | ✅ `s.mu.RLock()` |
| `getEndpointsForNumber` (tenants.go:215) | ✅ `RLock` |
| `getEndpointsForBridge` (tenants.go:255) | ✅ `RLock` |
| `getTenantByGateway` (endpoints.go:440) | ✅ `RLock` |
| **`getEndpointByName` (endpoints.go:415-431)** | ❌ **no lock** — iterates `s.Endpoints` |
| **`router.go:85, 123, 303`** (`UpstreamFsGateways`) | ❌ **no lock** |
| **`freeswitch_inbound.go:381, 389, 416`** (`UpstreamFsGateways`) | ❌ **no lock** |
| **`queue.go:375`**, **`freeswitch_outbound.go:545`** | ❌ **no lock** |

Meanwhile `loadEndpoints` **replaces** those maps/slices under `s.mu.Lock()` (endpoints.go:111-165). Additionally, `loadEndpoints` drops the lock for DNS (165) and re-acquires it at 179 — so there is a window where `GatewayEndpointsACL` is new but `GatewayACLResolved` is still the **old** map (hostname entries fail closed for inbound calls during that window).

---

## 7. Existing rescan / restart admin endpoints

### gofaxserver (`gofaxserver/web.go:95-97`)

```go
		// FreeSWITCH profile control (rescan is safe; restart drops calls).
		admin.Post("/freeswitch/rescan", s.handleRescanFSProfile)
		admin.Post("/freeswitch/profile/restart", s.handleRestartFSProfile)
```

```go
// web_gateways.go:297-322
// handleRescanFSProfile reloads the XML config and rescans the gateway
// profile — safe, no impact on active calls.
func (s *Server) handleRescanFSProfile(ctx iris.Context) {
	if err := fsReloadGateways(); err != nil {
		ctx.StatusCode(http.StatusBadGateway)
		ctx.JSON(iris.Map{"error": "freeswitch rescan failed: " + err.Error()})
		return
	}
	ctx.JSON(iris.Map{"ok": true, "profile": gatewayProfile()})
}

// handleRestartFSProfile restarts the sofia profile, dropping active calls
// on it — requires confirm=true.
func (s *Server) handleRestartFSProfile(ctx iris.Context) {
	if ctx.URLParam("confirm") != "true" {
		ctx.StatusCode(http.StatusBadRequest)
		ctx.JSON(iris.Map{"error": "refusing to restart the sofia profile (drops active calls) without confirm=true query param"})
		return
	}
	if err := fsRestartProfile(); err != nil {
		ctx.StatusCode(http.StatusBadGateway)
		ctx.JSON(iris.Map{"error": "freeswitch profile restart failed: " + err.Error()})
		return
	}
	ctx.JSON(iris.Map{"ok": true, "profile": gatewayProfile()})
}
```

**Critical:** `handleRescanFSProfile` calls **only** `fsReloadGateways()`. It does **not** call `loadEndpoints()`. There is **no** endpoint that combines a FreeSWITCH rescan with an in-memory reload. The complementary one is `GET /admin/reload` → `ReloadData()` (`web.go:42`, `web.go:927-934`, `server.go:387-401`) which reloads in-memory state but performs **no** FreeSWITCH rescan.

### Portal proxy (`portal/internal/api/server.go:192-193`)

```go
	admin.Post("/freeswitch/rescan", s.adminRescanFSProfile)
	admin.Post("/freeswitch/profile/restart", s.adminRestartFSProfile)
```

`portal/internal/api/handlers_admin_direct.go:38-61` (`adminRescanFSProfile` / `adminRestartFSProfile`, both audit-logged `FS_PROFILE_RESCAN` / `FS_PROFILE_RESTART`), proxying through `portal/internal/fsclient/client.go:616-622`:

```go
func (c *Client) RescanFSProfile() error {
	return c.doAdmin(http.MethodPost, "/admin/freeswitch/rescan", nil, nil)
}

func (c *Client) RestartFSProfile() error {
	return c.doAdmin(http.MethodPost, "/admin/freeswitch/profile/restart?confirm=true", nil, nil)
}
```

Portal UI: `portal/frontend/src/views/admin/GatewaysView.vue:309` (`rescanProfile`), `:327` (restart).

Portal gateway routes (`portal/internal/api/server.go:174-189`) mirror the gofaxserver set including `POST /gateways/from-endpoint` and `DELETE /gateways/{name}` (portal requires `confirm=true`, `handlers_admin.go:1590-1602`).

---

## 8. The `deprovision → rescan → edit endpoint → reprovision` flow, precisely

### Step 1 — `DELETE /admin/gateway/{name}` → `DeprovisionGateway` (gateway_provision.go:910-959)

**FreeSWITCH:** `os.Remove(<dir>/<name>.xml)` (937) → `sofia killgw fax <name>` → `reloadxml` → `sofia profile fax rescan` (938). Gateway is gone from the profile registry.

**DB:** `GatewayConfig` row **deleted** (949). `Endpoint` row **retained** (documented at 902-909, warned at 942-947).

**In-memory:** **nothing changes** (no `loadEndpoints`). `GatewayEndpointsACL` still holds `name:ip`; `s.Endpoints`, `s.TenantEndpoints`/`s.NumberEndpoints`, `s.UpstreamFsGateways` all still reference the endpoint.

**Resulting state:** inbound calls from that IP still pass ACL and are labelled with `gateway = name`; outbound/bridge to `sofia/gateway/name/...` fails in FreeSWITCH because the gateway is not loaded. Alias endpoints block deprovision entirely (924-935, 409).

### Step 2 — `POST /admin/freeswitch/rescan` → `handleRescanFSProfile` → `fsReloadGateways()`

`reloadxml` + `sofia profile fax rescan` **only**. **Zero gofaxserver in-memory effect.** If anything changed in the `endpoints` table out-of-band (direct SQL, portal, another process), `s.Endpoints` / `s.GatewayEndpointsACL` / `s.GatewayACLResolved` / `s.TenantEndpoints` / `s.NumberEndpoints` / `s.UpstreamFsGateways` remain **stale** — and no monitor will fix them (the monitor only re-resolves DNS for entries already in `GatewayEndpointsACL`).

### Step 3 — `PUT /admin/endpoint/{id}` → `handleUpdateEndpoint` (web.go:512-571)

The two gateway guards now pass, because `GatewayConfig` no longer exists:

```go
// web.go:527-531  — now a no-op (gatewayManagingEndpoint returns false)
	if gwName, managed := s.gatewayManagingEndpoint(ep.ID); managed {
		ctx.StatusCode(http.StatusConflict)
		ctx.JSON(iris.Map{"error": fmt.Sprintf("endpoint is managed by gateway %q; update it via PUT /admin/gateway/%s", gwName, gwName)})
		return
	}
```

```go
// web.go:547-556  — now a no-op (no GatewayConfig row with that name)
	if existing.EndpointType == "gateway" && ep.Endpoint != existing.Endpoint {
		gwName, _, _ := strings.Cut(existing.Endpoint, ":")
		var cnt int64
		s.DB.Model(&GatewayConfig{}).Where("name = ?", gwName).Count(&cnt)
		if cnt > 0 { ... 409 ... }
	}
```

Then:

```go
// web.go:557-568
	if err := s.updateEndpoint(&ep); err != nil { ...500... }

	err = s.loadEndpoints()
	if err != nil {
		ctx.StatusCode(http.StatusInternalServerError)
		ctx.JSON(iris.Map{"error": "added endpoint but failed to reload: " + err.Error()})
		return
	}
```

**Ordering hazards inside this step:**
- `s.updateEndpoint(&ep)` (endpoints.go:249-288) does `DB.Save` → `removeEndpoint(id)` → re-add to the **scope maps only**. It **never** updates `GatewayEndpointsACL` / `GatewayACLResolved`.
- `removeEndpoint` (325-372) **returns early** for tenant/number endpoints (lines 334 / 346) — the `s.Endpoints[Type+"/"+OLD_VALUE"]` key is **left behind stale**.
- So between line 557 and line 563, `getEndpointByName` can resolve the **old** value, and `fsGatewayACL` still uses the **old** ACL entry.
- If `loadEndpoints()` at 563 **fails** (e.g. DB error, DNS timeout is non-fatal but a DB error is not), the handler returns 500 with the DB already committed and the maps **partially/incorrectly updated** — including a permanently stale `s.Endpoints` key and a stale `GatewayEndpointsACL`.
- `loadEndpoints` also rebuilds `GatewayACLResolved` from scratch: a **hostname**-valued entry that fails DNS gets **no IPs** (fail-closed, endpoints.go:167-181) — inbound calls from it 401 until the next monitor tick (≤ `gateway_monitor_seconds`, and **never** if the monitor is disabled with a negative value).

### Step 4 — reprovision

**Path A — `POST /admin/gateways/from-endpoint` (recommended; `gateway_provision.go:974-1058`):**
- Name + default realm derived from the **current** endpoint value (`strings.Cut(ep.Endpoint, ":")`, line 992).
- Writes `<dir>/<name>.xml`, `reloadxml` + `sofia profile fax rescan`.
- Creates `GatewayConfig{EndpointID: ep.ID}` — **reuses** the retained endpoint, creates no new row.
- **Does NOT rewrite `ep.Endpoint`** → if you pass an explicit `params.realm` different from the endpoint value's IP/host, the FreeSWITCH `realm` and the gofaxserver ACL value **diverge**.
- **Does NOT call `loadEndpoints()`** — correct here, since no `endpoints` row changed. But: it does **not** re-resolve DNS for a hostname-valued endpoint value, so if the endpoint value is `name:hostname` the ACL resolution stays whatever step 3 left.

**Path B — `POST /admin/gateway` (`ProvisionGateway`, 712-791):**
- Requires no existing `GatewayConfig` (721-725).
- **Creates a brand-new `Endpoint` row** (`endpointFromSpec` → `addEndpointToDB`, 739-770). The retained dangling endpoint from step 1 is **not** reused → you end up with **two** endpoint rows for the same gateway (duplicate `GatewayEndpointsACL` entries, duplicate routing entries).
- Calls `loadEndpoints()` at 778.

### 8.1 State that can go stale — complete inventory

**FreeSWITCH side** (only `reloadxml` + `sofia profile <p> rescan` / `killgw` / `restart` refresh these):

| State | Refreshed by | Stale if… |
|---|---|---|
| Sofia gateway registry on profile `fax` | `reloadxml` + `sofia profile fax rescan` | file written but rescan failed (`ProvisionGateway`/`UpdateGateway`/`RepairGateway` roll back the file; **`UpdateGateway` does not** — it returns an error at 840-842 leaving the new file on disk with the old gateway loaded) |
| `../gateways/*.xml` include glob expansion | `reloadxml` only (`rescan` alone is insufficient for a **new** file) | someone runs `sofia profile fax rescan` by hand without `reloadxml` |
| Gateway registration state (`register=true`) | SIP REGISTER / `sofia killgw` | — |
| Profile-level settings (ports, codecs, `dialplan=inline:socket`) | `sofia profile fax restart` or FS restart | `rescan` does not re-read `<settings>` |

**gofaxserver in-memory side** (only `loadEndpoints()` / `ReloadData()` / monitor tick refresh these):

| State | Refreshed by | Stale if… |
|---|---|---|
| `s.GatewayEndpointsACL` | `loadEndpoints()` only | DB edited out-of-band; `DeprovisionGateway` (endpoint retained → entry intentionally stays); any `addEndpointToDB`/`updateEndpoint` path that skips its `loadEndpoints()` |
| `s.GatewayACLResolved` | `loadEndpoints()` + every monitor tick | monitor disabled (`gateway_monitor_seconds < 0`) **and** no `loadEndpoints()`; DNS failure at load time (fail-closed) |
| `s.Endpoints` (`Type+"/"+Endpoint`) | `loadEndpoints()` only | `removeEndpoint` early-return for tenant/number leaves stale keys until next full load |
| `s.TenantEndpoints`, `s.NumberEndpoints` | `loadEndpoints()` | new tenant number not yet in `s.TenantNumbers` when `loadEndpoints` runs (`ReloadData` ordering, §2.3) → endpoint silently dropped |
| `s.UpstreamFsGateways` | `loadEndpoints()` only | global gateway endpoint edited out-of-band |
| `s.Tenants`, `s.TenantNumbers` | `loadTenants`/`loadTenantNumbers` (via `/admin/reload` or specific handlers) | not part of any gateway operation |
| `s.dialplan` | `reloadDialplan()` — **no-op unless `dialplan.source == "db"`** | config-mode rules are read once at startup and never reloaded |
| `s.faxPolicies` | `reloadFaxPolicies()` (`/admin/reload`) | never refreshed by gateway ops or the monitor |
| `s.pairStates` | `loadPairStates()` / write-through | — |
| `IPSentry` bans | `reconcileBans()` (end of `loadEndpoints`, end of `refreshGatewayACLResolution`, sentry janitor) | a newly-legitimate IP stays banned until one of those runs |
| `GatewayConfig.LastState` | monitor tick | monitor disabled; gateway deprovisioned (row deleted, so no longer polled) |

**Disk side:** `gateway_config_dir` must be the same path FreeSWITCH reads (docker mount) and readable by the FS user — `gateway_config_chown` (`gofaxlib/config.go:53-56`, applied by `applyGatewayFileOwner`, 217-240) mitigates; failures are **logged and non-fatal**, so a chown failure silently produces a file FreeSWITCH may not read.

### 8.2 Net effect of the canonical flow

`deprovision → rescan → edit endpoint → reprovision (from-endpoint)` is **internally consistent** for the gofaxserver side, because step 3's `handleUpdateEndpoint` calls `loadEndpoints()` itself. The genuine staleness windows are:

1. **A bare rescan (step 2) never refreshes gofaxserver's maps** — it is a FreeSWITCH-only operation. Any expectation that "rescan picks up my endpoint edit" is wrong; only `PUT /admin/endpoint/{id}`, `POST /admin/gateway`, `PUT /admin/gateway/{name}`, `POST /admin/gateway/{name}/endpoints`, or `GET /admin/reload` do.
2. **Between deprovision and reprovision, the retained endpoint keeps the inbound ACL open** for that source IP while FreeSWITCH has no such gateway — inbound calls are accepted (401 does not fire) and then fail downstream. This is documented behaviour, not a bug, but it is the largest "stale" surface in the flow.
3. **`UpdateGateway` does not roll back the XML file when `fsReloadGateways()` fails** (840-842), unlike `ProvisionGateway` (750-753) and `ProvisionGatewayFromEndpoint` (1026-1029) — leaving disk and FreeSWITCH out of sync until a manual `POST /admin/freeswitch/rescan` or `POST /admin/gateway/{name}/repair`.
4. **If `loadEndpoints()` at web.go:563 fails**, the DB is committed but `s.Endpoints` keeps a stale key and `GatewayEndpointsACL` keeps the old value — recover with `GET /admin/reload`.
5. **`ProvisionGatewayFromEndpoint` can leave the XML `realm` and the endpoint ACL value divergent**, since it never rewrites `ep.Endpoint`.
6. **Race windows** (§6.4): unlocked reads of `s.Endpoints` (`getEndpointByName`) and `s.UpstreamFsGateways` (router/inbound/queue/outbound) concurrent with `loadEndpoints`' map replacement, plus the DNS gap between endpoints.go:165 and :179.

No files were modified.
</task_result>
</task>
```

---

## Assistant (Plan · MiniMax-M4 · 316.3s)

_Thinking:_

Excellent. Now I need to research:
1. The portal fax log / trace breakdown (FaxLegList.vue, fax job results, trace)
2. Active faxes / drain calls concept — FaxTracker, active calls tracking
3. How endpoints get created/managed in portal (EndpointsView.vue), and the endpoint validation.

Let me launch parallel explorations.

Now let me research the portal fax log/trace breakdown, active call tracking (for drain), and endpoint UI.

**Tool: task**

**Input:**
```json
{
  "description": "Explore portal fax log and trace",
  "prompt": "In the repo /Users/shaunagostinho/Antigravity/gofaxserver, thoroughly research how fax job results / legs / trace breakdowns are stored and displayed in the portal (Go backend + Vue frontend), and the gofaxserver side that produces them.\n\nI need in detail (exact file paths + line numbers, verbatim key snippets):\n1. `gofaxserver` side: the `FaxJobResult` model (all fields), `storeQueueFaxResult` / how rows are persisted, `ResultType` values used (submission, notify, delivery, transmission, reception, bridge...), `EndpointType` column usage, and `web_faxresults.go` endpoints that expose them. How is `result_type` classified (the classification logic mentioned in router.go comments)?\n2. Portal side: `portal/internal/models` FaxJobResult equivalent, the API handlers that list legs/results/trace for a job, and the Vue components: `FaxLegList.vue`, `JobsView.vue`, `ActiveFaxesView.vue`, `InboundFaxesView.vue`, and anything showing a per-job \"trace\" or breakdown. What columns/badges are rendered per leg? How are notify legs shown? Is endpoint_type displayed?\n3. Is there any notion of a \"trace\" or timeline view? Search for \"trace\", \"legs\", \"breakdown\", \"timeline\", \"attempt\" in portal frontend and backend.\n4. gofaxserver `FaxTracker` — full API: Begin, Complete, MarkAttempt, MarkWaiting, SetCall, and any \"active faxes\" listing endpoint. Where is it defined, what does it track, and what HTTP endpoint exposes active/in-flight faxes? Also look for `web_list.go` / active faxes handlers.\n5. Any existing concept of draining, maintenance mode, pausing, or blocking new calls: search for \"drain\", \"maintenance\", \"pause\", \"block\", \"reject\", \"503\", \"shutdown\", \"graceful\" across gofaxserver and portal.\n6. How inbound calls are accepted/rejected in `freeswitch_inbound.go` (the ACL path, the `respond`/`exec` calls) — what would be needed to reject a NEW inbound call early while letting in-flight calls complete.\n7. Outbound submission path: how `POST /fax/send` (or portal send) enqueues jobs, and where a drain gate would need to sit.\n8. Portal admin EndpointsView.vue — the full endpoint create/edit form, fields, validation, and how gateway provisioning is linked (GatewaysView.vue) including the deprovision/rescan/reprovision UI actions.\n\nReport a precise picture. Do NOT modify any files. Be thorough.",
  "subagent_type": "explore"
}
```

**Output:**
```
<task id="ses_dbd1cde0dffeYxoZmySAGnVWok" state="completed">
<task_result>
I have a complete picture. Here is the detailed report.

---

# 1. gofaxserver side — `FaxJobResult`, persistence, classification, endpoints

## 1.1 The `FaxJobResult` GORM model — all fields

**`/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/faxjobresult.go:29-136`**

```go
// FaxJobResult is a GORM model representing a stored fax job result.
// It flattens the primary FaxJob fields (call UUID, callee/caller info) and summary FaxResult info
// into dedicated columns, while nesting the full FaxJob and FaxResult JSON.
// FaxJobResult combines key fields from a FaxJob and its FaxResult.
type FaxJobResult struct {
	ID             uint      `gorm:"primaryKey" json:"id"`
	SrcTenantID    uint      `json:"src_tenant_id"`
	DstTenantID    uint      `json:"dst_tenant_id"`
	JobUUID        uuid.UUID `json:"job_uuid"`
	CallUUID       uuid.UUID `json:"call_uuid"`
	CalleeNumber   string    `json:"callee_number"`
	CallerIdNumber string    `json:"caller_id_number"`
	CallerIdName   string    `json:"caller_id_name"`
	FileName       string    `json:"file_name"`
	UseECM         bool      `json:"use_ecm"`
	DisableV17     bool      `json:"disable_v17"`
	Identifier     string    `json:"identifier"`
	Header         string    `json:"header"`
	Endpoints      string    `json:"endpoints"` // JSON-encoded endpoints slice
	SourceInfo     string    `json:"source_info"`

	// Result classification
	ResultType    string `json:"result_type"`    // "reception", "bridge", "transmission", "delivery", "submission"
	AttemptNumber int    `json:"attempt_number"` // retry attempt number (1 = first try)
	EndpointID    uint   `json:"endpoint_id"`    // ID of the endpoint used
	EndpointType  string `json:"endpoint_type"`  // Type: "gateway", "webhook", etc.
	Gateway       string `json:"gateway"`        // Actual FreeSWITCH gateway used (transmission: winning gateway; reception/bridge: arrival gateway)
```

Note the inline comment at line 51 is **stale** — it omits `notify` (which is written by a separate code path, see §1.5).

Remaining fields (same struct, lines 57-136):

| Lines | Fields |
|---|---|
| 57-69 | `NPages`, `DataFormat`, `SignalRate`, `CSI`, `Status`, `Returned`, `TotDials`, `NDials`, `TotTries`, `JobTime`, `ConnTime`, `Ts *time.Time` |
| 71-88 | `StartTs`, `EndTs`, `HangupCause`, `TotalPages`, `TransferredPages`, `ECM`, `EcmRequested`, `RemoteID`, `LocalID`, `ResultCode`, `ResultText`, `Success`, `TransferRate`, `NegotiateCount`, `T38Status`, `V17Disabled`, `PageResults` |
| 90-108 | `BadRows`, `LongestBadRowRun`, `Encoding`, `EncodingName`, `ImageSize`, `ImageResolution`, `FileImageResolution`, `ImagePixelSize`, `FileImagePixelSize`, `RemoteCountry`, `RemoteVendor`, `RemoteModel`, **`TraceFile`**, `ResultMetadata` |
| 110-125 | `IsBridge`, `BridgeDirection`, `BridgeGateway`, `BridgeStartTs`, `BridgeEndTs`, `BridgeDuration`, `BridgeT38`, `BridgeT38ALeg`, `BridgeT38BLeg`, `SoftmodemSrc`, `SoftmodemDst` |
| 127-133 | `UsedT38`, `SoftmodemFallback`, `AppliedPolicies` (JSON array of policy rule IDs) |
| 135 | `CreatedAt` |

Schema migration: **`gofaxserver/db.go:36`** — `AutoMigrate(&Tenant{}, &TenantNumber{}, &Endpoint{}, &FaxJobResult{}, ...)`. Table name is `fax_job_results` (referenced in raw SQL at `web_faxresults.go:159`).

## 1.2 `storeQueueFaxResult` — how rows are persisted

**`gofaxserver/faxjobresult.go:220-416`**. Signature: `func (q *Queue) storeQueueFaxResult(qFR QueueFaxResult) error`.

Key sequence:

```go
220: func (q *Queue) storeQueueFaxResult(qFR QueueFaxResult) error {
221: 	job := qFR.Job
222: 	if job == nil {
223: 		return fmt.Errorf("fax job is nil")
224: 	}
...
234: 	resultType, endpointID, endpointType, attemptNumber, gateway := classifyFaxResult(job)
...
244: 	record := FaxJobResult{
...
260: 		ResultType:    resultType,
261: 		AttemptNumber: attemptNumber,
262: 		EndpointID:    endpointID,
263: 		EndpointType:  endpointType,
264: 		Gateway:       gateway,
```

Correlation fallback (**lines 298-303**):

```go
	// Inbound receptions/bridges correlate by session: the job UUID IS the
	// a-leg channel UUID, so fall back to it when no call ID was set. Only
	// per-attempt legs (transmissions, deliveries) carry their own UUIDs.
	if record.CallUUID == uuid.Nil {
		record.CallUUID = job.UUID
	}
```

Submission-leg special handling (**lines 305-325**) — race safety net:

```go
	if resultType == "submission" {
		record.Status = "queued"
		var legs int64
		if err := q.server.DB.Model(&FaxJobResult{}).
			Where("job_uuid = ? AND result_type <> ?", job.UUID, "submission").
			Count(&legs).Error; err == nil && legs > 0 {
			now := time.Now()
			record.Status = "processed"
			record.ResultText = "processed"
			record.Success = true
			record.EndTs = &now
		}
	}
```

Insert + submission transition (**lines 404-415**):

```go
	if err := q.server.DB.Create(&record).Error; err != nil {
		return err
	}
	// The submission leg is persisted asynchronously (router tick), so the
	// pickup-time UPDATE in processFax can run before the row exists. The
	// first real leg lands strictly after intake, making this the reliable
	// transition point: once any real leg is stored, the job is processed.
	if resultType != "submission" {
		q.markSubmissionProcessed(job.UUID)
	}
	return nil
```

`markSubmissionProcessed` (**lines 425-444**) — idempotent UPDATE flipping `queued` → `processed`:

```go
	res := q.server.DB.Model(&FaxJobResult{}).
		Where("job_uuid = ? AND result_type = ? AND result_text = ?", jobID, "submission", "queued").
		Updates(map[string]interface{}{
			"success":     true,
			"status":      "processed",
			"result_text": "processed",
			"end_ts":      now,
		})
```

Async driver — **`faxjobresult.go:448-501`** `startQueueResults()` reads `q.QueueFaxResult` and spawns a goroutine per result calling `storeQueueFaxResult`. Started from `queue.go:68` (`go q.startQueueResults()`).

Bridge success inference (**lines 389-402**): if `job.IsBridge && !record.Success` and hangup cause is `NORMAL_CLEARING`, `Success = true` and `ResultText = "Bridge completed"`.

## 1.3 `ResultType` values in use

Authoritative validation set — **`gofaxserver/web_faxresults.go:48-55`**:

```go
var faxResultTypes = map[string]bool{
	"reception":    true,
	"bridge":       true,
	"transmission": true,
	"delivery":     true,
	"submission":   true,
	"notify":       true,
}
```

| Value | Written by | Notes |
|---|---|---|
| `submission` | `classifyFaxResult` (`faxjobresult.go:172`) | attempt_number **0**, no endpoint/gateway. Intake lifecycle: `queued` → `processed`. Hangup cause stays `WEBHOOK` (placeholder) |
| `reception` | `classifyFaxResult` default (`faxjobresult.go:165`) | no endpoints, non-bridge |
| `bridge` | `faxjobresult.go:175-176` | `job.IsBridge` |
| `transmission` | `faxjobresult.go:183-185` | `Endpoints[0].EndpointType == "gateway"` |
| `delivery` | `faxjobresult.go:186-191` | `webhook` **and** the `default:` branch (so `portal`, `email` all land here) |
| `notify` | **NOT** `classifyFaxResult` — written directly by `recordNotifyDelivery` (`notify.go:803`) | See §1.5 |

Docs: `docs/ARCHITECTURE.md:296`, `docs/API_REFERENCE.md:100`, `docs/PORTAL_API_REFERENCE.md:321-322`.

## 1.4 `EndpointType` column usage

- Set in `storeQueueFaxResult` from `classifyFaxResult` → `ep.EndpointType` of `job.Endpoints[0]` (**`faxjobresult.go:178-180`**), i.e. one of `gateway` / `webhook` / `email` / `portal` (valid kinds — `portal/internal/api/handlers_admin.go:1224`).
- For **notify** legs it is set to the notify destination type instead (**`notify.go:804`**): `EndpointType: dest.Type` → `email_report`, `email_full`, `email_full_failure`, `webhook`, `webhook_form`, `portal`.
- Submission legs get `""` (`faxjobresult.go:172`).
- `Endpoint` model source: **`gofaxserver/endpoints.go:92-100`**.

## 1.5 Classification logic + the `router.go` comment

The comment you referenced is **`gofaxserver/router.go:112-118`** — it explains *why the router sends a snapshot rather than the live pointer*, because classification reads `Endpoints`:

```go
	// Emit a lightweight progress tick to UI/consumers. Send a SNAPSHOT, not
	// the live pointer: this handler continues to mutate fax.Endpoints below,
	// and the async result persistence (storeQueueFaxResult) classifies the
	// row from Endpoints — the shared pointer races and can stamp an inbound
	// reception/bridge as "delivery"/"transmission".
	tick := *fax
	r.server.Queue.QueueFaxResult <- QueueFaxResult{Job: &tick}
```

This tick is what produces the **submission** leg (the job has no endpoints yet at that point).

The classifier itself — **`gofaxserver/faxjobresult.go:160-218`** (pure function, unit-tested):

```go
160: // classifyFaxResult infers the persisted leg classification (result type,
161: // endpoint metadata, attempt number, gateway attribution) from a job. Pure
162: // function so it is unit-testable without a database.
163: func classifyFaxResult(job *FaxJob) (resultType string, endpointID uint, endpointType string, attemptNumber int, gateway string) {
164: 	// Infer result type and extract endpoint metadata
165: 	resultType = "reception" // default: receiving a fax
166: 	attemptNumber = 1
167:
168: 	if isPlaceholderResult(job) {
169: 		// Synthetic enqueue placeholder (webhook/API submission): record the
170: 		// job's intake as a "submission" leg. It is emitted exactly once per
171: 		// job, by the router's progress tick, before endpoints are resolved.
172: 		return "submission", 0, "", 0, ""
173: 	}
174:
175: 	if job.IsBridge {
176: 		resultType = "bridge"
177: 	} else if len(job.Endpoints) > 0 {
178: 		ep := job.Endpoints[0]
179: 		endpointID = ep.ID
180: 		endpointType = ep.EndpointType
181:
182: 		switch ep.EndpointType {
183: 		case "gateway":
184: 			// Outbound transmission to a gateway (e.g., sending to PBX or upstream)
185: 			resultType = "transmission"
186: 		case "webhook":
187: 			// Delivery attempt (webhook notification)
188: 			resultType = "delivery"
189: 		default:
190: 			resultType = "delivery"
191: 		}
192:
193: 		// For delivery attempts, track attempt number via TotDials or TotTries
194: 		if job.TotDials > 0 {
195: 			attemptNumber = job.TotDials
196: 		} else if job.TotTries > 0 {
197: 			attemptNumber = job.TotTries
198: 		}
199: 	}
200:
201: 	// Gateway attribution: receptions/bridges record the arrival gateway
202: 	// (SourceInfo.Source); transmissions record the gateway the call
203: 	// actually went out on (captured from channel events, see
204: 	// freeswitch_outbound.go), falling back to the attempted endpoint's
205: 	// gateway name.
206: 	gateway = job.Gateway
207: 	if gateway == "" {
208: 		switch resultType {
209: 		case "reception", "bridge":
210: 			gateway = job.SourceInfo.Source
211: 		case "transmission":
212: 			if len(job.Endpoints) > 0 {
213: 				gateway = gatewayLabel(job.Endpoints[0])
214: 			}
215: 		}
216: 	}
217: 	return resultType, endpointID, endpointType, attemptNumber, gateway
218: }
```

Placeholder detection — **`faxjobresult.go:146-158`**:

```go
146: // placeholderHangupCause marks the synthetic result attached to a FaxJob at
147: // enqueue time (see web.go). It is not a real call outcome; it is persisted
148: // as a "submission" leg (attempt_number 0) so portal/API-originated jobs show
149: // their intake in the job chain, but consumers must keep ignoring it for
150: // terminal-state decisions (the portal poller skips rows with this hangup
151: // cause).
152: const placeholderHangupCause = "WEBHOOK"
153:
154: // isPlaceholderResult reports whether the job carries the synthetic enqueue
155: // placeholder result rather than a real attempt/reception outcome.
156: func isPlaceholderResult(job *FaxJob) bool {
157: 	return job != nil && job.Result != nil && job.Result.HangupCause == placeholderHangupCause
158: }
```

Unit tests: `gofaxserver/faxjobresult_test.go:26-122` (6 tests covering submission/reception/bridge/transmission/delivery + gateway attribution precedence).

## 1.6 `notify` legs — written outside `storeQueueFaxResult`

**`gofaxserver/notify.go:781-820`**:

```go
781: // recordNotifyDelivery persists one notify dispatch outcome as a "notify" leg
782: // in fax_job_results, so notification deliveries (email, webhook, portal push)
783: // are visible alongside the job's call legs in the all-jobs view. Notify legs
784: // never decide the job's outcome: deriveGroup and the /admin/fax-results
785: // success filter exclude them, and the portal poller skips result_type
786: // "notify" rows. outcome is "sent", "failed", or "skipped"; detail carries the
787: // human-readable destination + result (e.g. "email_report -> ops@x: sent").
788: func (q *Queue) recordNotifyDelivery(f *FaxJob, dest NotifyDestination, outcome, detail string, start time.Time) {
...
793: 	record := FaxJobResult{
...
797: 		CallUUID:       f.UUID, // no call of its own; correlate by job
...
803: 		ResultType:     "notify",
804: 		EndpointType:   dest.Type,
805: 		Status:         outcome,
806: 		Success:        outcome == "sent",
807: 		ResultText:     detail,
808: 		StartTs:        &start,
809: 		EndTs:          &end,
810: 		CreatedAt:      end,
811: 	}
```

Call site: **`notify.go:870-877`** — a `defer` inside the per-destination goroutine, so **every** terminal path records a leg (default `outcome = "skipped"`):

```go
870: 			// Every terminal path through the switch sets outcome/detail;
871: 			// the deferred record persists the dispatch as a "notify" leg so
872: 			// deliveries are visible with the job in the all-jobs view.
873: 			dispatchStart := time.Now()
874: 			outcome, detail := "skipped", fmt.Sprintf("%s -> %s: no dispatch performed", dest.Type, dest.Destination)
875: 			defer func() {
876: 				q.recordNotifyDelivery(nFR.FaxJob, dest, outcome, detail, dispatchStart)
877: 			}()
```

Destination types handled in the switch (`notify.go:880-1300+`): `email`/`email_report` (881), `email_full`/`email_full_failure` (908), `webhook` (974), `webhook_form` (1068), `portal` (1220).

## 1.7 `web_faxresults.go` — the exposure endpoint

Route registration — **`gofaxserver/web.go:44`**: `admin.Get("/fax-results", s.handleListFaxResults)`.

### Query parsing — `web_faxresults.go:34-155`

```go
35: type faxResultQuery struct {
36: 	TenantID   uint       // matches src_tenant_id OR dst_tenant_id
37: 	ResultType string     // reception | bridge | transmission | delivery
38: 	Success    *bool      // nil = no filter
39: 	Origin     string     // "" = all | portal | non-portal (submission source marker)
40: 	Number     string     // substring match on caller or callee number
41: 	JobUUID    *uuid.UUID // exact job correlation
42: 	From       *time.Time // created_at >= from
43: 	To         *time.Time // created_at <= to
44: 	Limit      int
45: 	Offset     int
46: }
```

Defaults: `limit=50` (clamped to max **500**, lines 74-86); times accept RFC3339 or `YYYY-MM-DD` (`parseTimeBound`, lines 58-70).

### Group shape — `web_faxresults.go:180-205`

```go
180: // FaxResultGroup is one fax job (correlated by job_uuid) with all of its
181: // call legs/attempts (each with its own call_uuid). The group-level outcome
182: // (success, status, pages) is derived from the final primary leg — the latest
183: // non-delivery, non-submission, non-notify leg, falling back to the latest
184: // leg overall. Attempts counts real outbound attempts: the highest
185: // attempt_number seen on transmission/delivery legs (receptions, bridges,
186: // submissions and notify deliveries are the job's source/intake/receipts,
187: // not attempts).
188: type FaxResultGroup struct {
189: 	JobUUID          uuid.UUID      `json:"job_uuid"`
190: 	CallerIDNumber   string         `json:"caller_id_number"`
191: 	CallerIDName     string         `json:"caller_id_name"`
192: 	CalleeNumber     string         `json:"callee_number"`
193: 	SrcTenantID      uint           `json:"src_tenant_id"`
194: 	DstTenantID      uint           `json:"dst_tenant_id"`
195: 	Attempts         int            `json:"attempts"`
196: 	LegTypes         []string       `json:"leg_types"`
197: 	Success          bool           `json:"success"`
198: 	Status           string         `json:"status"`
199: 	TransferredPages uint           `json:"transferred_pages"`
200: 	TotalPages       uint           `json:"total_pages"`
201: 	FirstTs          time.Time      `json:"first_ts"`
202: 	LastTs           time.Time      `json:"last_ts"`
203: 	Portal           bool           `json:"portal"` // intake came via the portal (submission leg source marker)
204: 	Legs             []FaxJobResult `json:"legs"`
205: }
```

### Group derivation — `web_faxresults.go:207-271` (`deriveGroup`)

- `LegTypes` = deduped `ResultType` list (lines 223-228).
- `Attempts` = max `AttemptNumber` over **transmission|delivery** legs only (lines 229-235).
- `Portal` = true if any `submission` leg's `SourceInfo` unmarshals with `Source == "portal"` (lines 236-243).
- Primary leg = latest leg that is **not** `delivery`/`submission`/`notify`, else latest overall (lines 246-255).
- Submission-only groups never report success; status comes from `primary.ResultText` (lines 260-269).

### Handler — `web_faxresults.go:273-377` (`handleListFaxResults`)

Doc comment (lines 273-283) documents the query params and `{total, items}` envelope. Key behaviours:

- `result_type` filter is a **job-level** `job_uuid IN (subquery)` (lines 294-299) — all legs still returned.
- `origin` filter matches `source_info LIKE '%"source":"portal"%'` on submission legs (lines 301-311).
- `success` filter uses Postgres `DISTINCT ON (job_uuid)` excluding submission+notify, ranking delivery last (lines 313-327):

```go
319: 	if q.Success != nil {
320: 		latest := s.DB.Model(&FaxJobResult{}).
321: 			Select("DISTINCT ON (job_uuid) job_uuid, success").
322: 			Where("result_type NOT IN ?", []string{"submission", "notify"}).
323: 			Order("job_uuid, CASE WHEN result_type = 'delivery' THEN 1 ELSE 0 END, created_at DESC")
324: 		sub := s.DB.Table("(?) AS latest_legs", latest).
325: 			Select("job_uuid").Where("success = ?", *q.Success)
326: 		base = base.Where("job_uuid IN (?)", sub)
327: 	}
```

- Pagination is **per job** (`Group("job_uuid").Order("last_at DESC")`, lines 336-349), then legs fetched in one `job_uuid IN ?` query ordered `created_at ASC` (lines 357-367).

Tests: `gofaxserver/web_faxresults_test.go:28-328` (query parsing + 8 `deriveGroup` tests, incl. `TestDeriveGroupNotifyDoesNotDecide` at 304).

### Second (raw, ungrouped) exposure — `web.go:900-925`

`GET /fax/status?uuid=...` (`getFaxLogByUUID`, route at `web.go:125`) returns **raw `[]FaxJobResult`** for one job, tenant-user Basic auth. This is what the portal poller and `adminJobLive` consume.

---

# 2. Portal side

## 2.1 `portal/internal/models` — there is **no** `FaxJobResult` equivalent

**`portal/internal/models/models.go`** has no fax-result/leg model. The closest is the portal-local outbound job mirror:

**`models.go:108-127`**:

```go
type FaxJob struct {
	ID               uint       `gorm:"primaryKey" json:"id"`
	JobUUID          string     `gorm:"index;not null" json:"job_uuid"`
	OrgID            uint       `gorm:"index;not null" json:"org_id"`
	UserID           uint       `gorm:"index;not null" json:"user_id"`
	CallerNumber     string     `gorm:"not null" json:"caller_number"`
	CalleeNumber     string     `gorm:"not null" json:"callee_number"`
	OriginalFilename string     `json:"original_filename"`
	Status           string     `gorm:"index;not null;default:'queued'" json:"status"`
	Pages            int        `json:"pages"`
	TotalPages       int        `json:"total_pages"` // document page count when known (0 = unknown)
	Attempts         int        `json:"attempts"`
	ResultText       string     `json:"result_text"`
	LastError        string     `json:"last_error"`
	SeenActive       bool       `json:"-"` // poller: job observed in /admin/faxes
	SubmittedAt      time.Time  `json:"submitted_at"`
	CompletedAt      *time.Time `json:"completed_at"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}
```

Status constants — **`models.go:27-32`**: `JobQueued="queued"`, `JobSending="sending"`, `JobSuccess="success"`, `JobFailed="failed"`.

The actual leg/result DTOs live in **`portal/internal/fsclient/client.go`**:

- **`FaxStatusRow`** (one `fax_job_results` row, from `/fax/status`) — `client.go:316-330`: `JobUUID, ResultType, AttemptNumber, StartTs, EndTs, HangupCause, TransferredPages, TotalPages, Success, ResultText, T38Status, Gateway`.
- **`FaxResultRow`** (one call leg, from `/admin/fax-results`) — `client.go:332-388`. **This is a strict subset of `FaxJobResult`** — notably it **omits** `endpoint_id`, `endpoints`, `source_info`, `page_results`, `applied_policies`, `returned`, `tot_dials/n_dials/tot_tries`, `job_time/conn_time`, `ts`, `result_code`, `negotiate_count`, `softmodem_*`, `bridge_start_ts/end_ts/duration`. It **does** carry `result_type`, `attempt_number`, **`endpoint_type`**, `gateway`, and `trace_file` + `result_metadata`.
- **`FaxResultGroup`** — `client.go:390-409` (mirrors upstream, `Legs []FaxResultRow`).
- **`FaxResultList`** — `client.go:411-415` (`{total, items}`).
- **`FaxRunState` / `ActiveFaxes`** — `client.go:290-314`.
- Client methods: `ListFaxResults` (`client.go:735-743`), `ListActiveFaxes` (`client.go:726-730`), `GetFaxStatus` (`client.go:783-787`).

## 2.2 Portal API handlers that list legs / results / active faxes

Routes — **`portal/internal/api/server.go:237-244`**:

```go
237: 	admin.Get("/faxes/active", s.adminActiveFaxes)
238: 	admin.Get("/jobs", s.adminListAllJobs)
239: 	admin.Get("/jobs/{id:uint}/live", s.adminJobLive)
240: 	admin.Get("/fax-results", s.adminListFaxResults)
241: 	admin.Get("/inbox", s.adminListInbound)
242: 	admin.Get("/inbox/{id:uint}/attempts", s.adminInboundAttempts)
243: 	admin.Delete("/inbox/{id:uint}", s.adminDeleteInbound)
244: 	admin.Get("/audit", s.adminAuditLog)
```

### `adminListFaxResults` — `handlers_admin.go:1887-1928`

```go
1887: // adminListFaxResults proxies gofaxserver's persisted fax job results — every
1888: // call the server handled (bridged calls, inbound receptions, outbound
1889: // transmissions, deliveries), not just portal-submitted jobs — grouped by job
1890: // UUID, one entry per job with its legs attached.
1891: func (s *Server) adminListFaxResults(ctx iris.Context) {
1892: 	q := url.Values{}
1893: 	for _, k := range []string{"tenant_id", "result_type", "success", "origin", "number", "job_uuid", "from", "to", "limit", "offset"} {
1894: 		if v := ctx.URLParam(k); v != "" {
1895: 			q.Set(k, v)
1896: 		}
1897: 	}
1898: 	out, err := s.FX.ListFaxResults(q)
```

Enrichment types — `handlers_admin.go:1869-1885`:

```go
1873: type adminFaxResultGroup struct {
1874: 	fsclient.FaxResultGroup
1875: 	SrcTenantName string `json:"src_tenant_name"`
1876: 	DstTenantName string `json:"dst_tenant_name"`
1877: 	PortalOrg     string `json:"portal_org,omitempty"`
1878: 	PortalUser    string `json:"portal_user,omitempty"`
1879: }
```

`portalJobMeta` (`handlers_admin.go:1930-1954`) joins local `fax_jobs` → `orgs` → `portal_users` by job UUID.

### `adminInboundAttempts` — the per-job leg list — `handlers_inbound.go:378-401`

```go
378: // adminInboundAttempts returns the upstream call-attempt metadata for one
379: // received fax (correlated by job UUID) — result type, success, pages,
380: // hangup cause, T.38 status. Metadata only; no fax content.
381: func (s *Server) adminInboundAttempts(ctx iris.Context) {
...
388: 	out, err := s.FX.ListFaxResults(url.Values{"job_uuid": {fax.JobUUID}})
...
394: 	// Upstream returns jobs grouped by job UUID; the UI wants the flat leg
395: 	// (attempt) list of this one job.
396: 	legs := []fsclient.FaxResultRow{}
397: 	if len(out.Items) > 0 {
398: 		legs = out.Items[0].Legs
399: 	}
400: 	ctx.JSON(legs)
401: }
```

### `adminActiveFaxes` — `handlers_admin.go:1843-1867`

```go
1843: // adminActiveRun is one in-flight job enriched with tenant display names.
1844: type adminActiveRun struct {
1845: 	fsclient.FaxRunState
1846: 	SrcTenantName string `json:"src_tenant_name"`
1847: 	DstTenantName string `json:"dst_tenant_name"`
1848: }
1849:
1850: func (s *Server) adminActiveFaxes(ctx iris.Context) {
1851: 	out, err := s.FX.ListActiveFaxes()
...
1866: 	ctx.JSON(map[string]any{"active": out.Active, "items": items})
```

### `adminJobLive` — `handlers_admin.go:1993-2015`

Uses the **org service account** to hit `GET /fax/status?uuid=` and returns raw `FaxStatusRow[]` for one local job.

## 2.3 Vue components

### `FaxLegList.vue` — `/Users/shaunagostinho/Antigravity/gofaxserver/portal/frontend/src/components/FaxLegList.vue` (279 lines)

The `FaxLeg` TS interface — **lines 5-52**:

```ts
export interface FaxLeg {
  id: number
  call_uuid: string
  result_type: string // reception | bridge | transmission | delivery | submission | notify
  attempt_number: number
  endpoint_type: string
  gateway: string // actual FS gateway used (transmission: winning gw; reception/bridge: arrival gw)
  success: boolean
  transferred_pages: number
  total_pages: number
  hangup_cause: string
  result_text: string
  t38_status: string
  used_t38: boolean
  bridge_t38_a_leg?: string
  bridge_t38_b_leg?: string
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
```

**Per-leg rendered row (the "columns"/badges) — lines 251-279:**

```html
251: <template>
252:   <div class="legs">
253:     <div v-for="leg in legs" :key="leg.id" class="leg">
254:       <button type="button" class="leg-head" @click="toggle(leg.id)">
255:         <span class="chip">#{{ leg.attempt_number }}</span>
256:         <span class="badge" :class="leg.result_type">{{ leg.result_type }}</span>
257:         <span v-if="leg.result_type === 'submission'" class="badge" :class="leg.success ? 'processed' : 'queued'">{{ leg.success ? 'processed' : 'queued' }}</span>
258:         <span v-else-if="leg.result_type === 'notify'" class="badge" :class="notifyBadge(leg)">{{ leg.status || (leg.success ? 'sent' : 'failed') }}</span>
259:         <span v-else class="badge" :class="leg.success ? 'success' : 'failed'">{{ leg.success ? 'success' : 'failed' }}</span>
260:         <span class="leg-summary">{{ summary(leg) }}</span>
261:         <span class="leg-when muted">
262:           <template v-if="duration(leg.start_ts, leg.end_ts)">{{ duration(leg.start_ts, leg.end_ts) }} · </template>{{ fmtWhen(leg.created_at) }}
263:         </span>
264:         <span class="leg-caret">{{ open[leg.id] ? '▾' : '▸' }}</span>
265:       </button>
266:       <div v-if="open[leg.id]" class="leg-detail">
267:         <div class="kv-grid">
268:           <div v-for="r in detailRows(leg)" :key="r.k">
...
```

So a collapsed leg renders **5 things**: attempt chip `#N`, `result_type` badge, outcome badge, one-line summary, timestamp(+duration). Expandable detail is a `kv-grid` from `detailRows()`.

**How notify legs are shown** — lines 121-127 + 258:

```ts
121: // notifyBadge maps a notify leg's dispatch outcome (status: sent | failed |
122: // skipped) onto a badge class — a skipped receipt (e.g. email_full_failure
123: // with any successful attempt) is not a failure.
124: function notifyBadge(l: FaxLeg): string {
125:   if (l.status === 'skipped') return 'skipped'
126:   return l.success ? 'success' : 'failed'
127: }
```

Badge CSS — **`portal/frontend/src/style.css:70-78`**:

```css
70: /* Fax leg result-type badges */
71: .badge.reception { background: #fef3c7; color: #92400e; }
72: .badge.bridge { background: #dbeafe; color: #1e40af; }
73: .badge.transmission { background: #e0e7ff; color: #3730a3; }
74: .badge.delivery { background: #e5e7eb; color: #374151; }
75: .badge.submission { background: #f3e8ff; color: #6b21a8; }
76: .badge.notify { background: #cffafe; color: #155e75; }
77: .badge.skipped { background: #e5e7eb; color: #374151; }
78: .badge.processed { background: #dcfce7; color: var(--ok); }
```

**Is `endpoint_type` displayed? Yes — but only as a fallback.** In the one-line summary (**lines 157-165**):

```ts
157: function summary(l: FaxLeg): string {
158:   const facts: string[] = []
159:   if (l.is_bridge) {
160:     facts.push(bridgePath(l))
161:   } else if (l.gateway) {
162:     facts.push(`via ${l.gateway}`)
163:   } else if (l.endpoint_type) {
164:     facts.push(`endpoint ${l.endpoint_type}`)
165:   }
```

And in the expanded grid (**lines 194-206**):

```ts
196:   if (l.call_uuid) rows.push({ k: 'Call UUID', v: l.call_uuid, copy: l.call_uuid })
197:   if (l.is_bridge) {
198:     rows.push({ k: 'Bridge', v: bridgePath(l) })
199:     rows.push({ k: 'Outbound gateway', v: l.bridge_gateway || '—' })
200:   } else if (l.endpoint_type) {
201:     rows.push({ k: 'Endpoint', v: l.endpoint_type })
202:   }
203:   if (l.gateway) {
204:     const label = l.result_type === 'reception' || l.result_type === 'bridge' ? 'Arrival gateway' : 'Gateway'
205:     rows.push({ k: label, v: l.gateway })
206:   }
```

So for a **notify** leg (no gateway, not bridge), the summary shows `endpoint email_report` / `endpoint portal` etc., and the detail grid shows an `Endpoint` row. There is **no** `endpoint_id` anywhere in the portal (it's not in `FaxResultRow`).

Other notable leg logic:
- `fmtPages` (lines 97-115): submission → bare `N pages`; non-transmission → bare transferred count; transmission → `x/y pages`.
- `bridgePath` (lines 129-137): `arrival → outbound (direction)`.
- `isRescaled` / `rescaledDetail` (lines 139-154).
- T.38 precedence (lines 173-186): `t38_status` > `bridge_t38_a_leg`/`bridge_t38_b_leg` == `'negotiated'` > `used_t38` → "T.38 enabled".
- **`trace_file`** is the only "trace" surfaced — **`FaxLegList.vue:238`**: `if (l.trace_file) rows.push({ k: 'Trace file', v: l.trace_file })`.
- `submissionMarker = 'WEBHOOK'` (line 119) suppresses the fake hangup cause from summary/detail.

### `views/admin/JobsView.vue` (273 lines) — the grouped "all jobs" view

Filters (lines 42-49): `tenantFilter`, `typeFilter` (→ `result_type`), `sourceFilter` (→ `origin`), `successFilter`, `numberSearch`, `uuidSearch`, `fromDate`, `toDate`. Type dropdown options — **lines 178-186** include all 6 values (`transmission`, `reception`, `bridge`, `delivery`, `submission`, `notify`).

Group-level outcome — **lines 85-99**:

```ts
85: // A job whose only persisted legs are submissions is queued/in-flight — no
86: // real attempt has concluded, so it must not render as failed. The group
87: // status carries the intake lifecycle state ("queued" / "processed").
88: function isIntakeGroup(g: ResultGroup): boolean {
89:   return g.attempts === 0 && g.leg_types.length > 0 &&
90:     g.leg_types.every(t => t === 'submission')
91: }
92: function outcomeClass(g: ResultGroup): string {
93:   return g.success ? 'success' : isIntakeGroup(g) ? 'queued' : 'failed'
94: }
```

Table columns — **line 220**: `Last activity | Type | Source | From → To | Tenant (src → dst) | Outcome | Att. | Pages | (Legs button)`. `Type` cell renders one badge per `leg_types` entry (line 227). `Source` renders a `portal` badge + org name (lines 229-235).

Expanded row (lines 243-258) shows the copyable job UUID, `N attempts · M legs · span …`, `outcome from final leg`, then **`<FaxLegList :legs="g.legs" />`** (line 255).

### `views/admin/ActiveFaxesView.vue` (143 lines)

Polls `/admin/faxes/active` every **3s** (line 43). Columns — **line 123**: `Job | Phase | Tenant (src → dst) | From → To | Endpoint / Gateway | Attempt | Elapsed | Last result`.

```ts
90: function phaseBadge(phase: string): string {
91:   switch (phase) {
92:     case 'SENDING': case 'ATTEMPTING': return 'sending'
93:     case 'RECEIVING': case 'BRIDGING': return 'active'
94:     case 'WAITING': return 'queued'
95:     default: return 'inactive'
96:   }
97: }
```

Endpoint rendering for bridges — lines 69-80 (`r.gateway → r.endpoint_value (r.endpoint_label)` when `phase === 'BRIDGING'`).

### `views/admin/InboundView.vue` (179 lines) — **this is the "InboundFaxesView"** (no file named `InboundFaxesView.vue` exists)

Confirmed: `portal/frontend/src/views/admin/` contains `InboundView.vue`; `views/user/` contains `InboxView.vue`. `find -iname '*InboundFaxes*'` → no results.

Columns — **line 129**: `Received | Org | From | To | Pages | Size | Job UUID | (Attempts/Delete)`. `toggleAttempts` (lines 61-73) lazily fetches `/admin/inbox/{id}/attempts` and renders `<FaxLegList :legs="attempts[f.id]" />` (line 162). Admin inbox is **metadata only** (line 104: "fax contents are visible to the receiving organization's users, never to admins").

### `views/user/JobsView.vue` (86 lines) — the user-realm job list

**No legs at all.** Polls `/faxes?limit=100` every 5s (lines 28, 39). Columns — line 67: `Submitted | Document | From → To | Status | Pages | Attempts | Result`. Renders only the local `models.FaxJob` fields — no `result_type`, no `endpoint_type`, no per-leg breakdown, no trace.

### `views/user/InboxView.vue` (91 lines)

Columns — line 63: `Received | From | To | Pages | Size | (View PDF)`. `partial` badge (lines 71-77). **No legs / attempts / trace.**

### Router — `portal/frontend/src/router.ts:45-55`

```
/admin/endpoints → EndpointsView.vue
/admin/gateways  → GatewaysView.vue
/admin/templates → TemplatesView.vue
/admin/dialplan  → DialplanView.vue
/admin/fax-policies → FaxPoliciesView.vue
/admin/active    → ActiveFaxesView.vue
/admin/jobs      → JobsView.vue
/admin/inbound   → InboundView.vue
```

---

# 3. Is there a "trace" / timeline / breakdown view?

**No.** There is no timeline component, no per-job "trace" endpoint, and no `breakdown` concept anywhere.

Exhaustive search results (excluding `portal/internal/web/dist/**` build artifacts):

| Term | Where it appears |
|---|---|
| `trace` | Only as the **`trace_file` column** — `gofaxserver/faxjobresult.go:105` (`TraceFile string \`json:"trace_file"\``), set at `faxjobresult.go:365` from `job.Result.TraceFile`; portal DTO `fsclient/client.go:386`; displayed once as a `Trace file` key/value row in `FaxLegList.vue:238`. **No trace UI, no trace download endpoint, no trace list.** |
| `legs` | `FaxResultGroup.Legs` (`web_faxresults.go:204`, `fsclient/client.go:408`), `FaxLegList.vue` component + `.legs/.leg/.leg-head/.leg-summary/.leg-detail/.leg-caret` CSS (`style.css:80-93`), `adminInboundAttempts` (`handlers_inbound.go:396-400`), `admin/JobsView.vue:255`, `admin/InboundView.vue:162` |
| `breakdown` | **Zero matches** in the repo (outside vendored/build dirs) |
| `timeline` | **Zero matches** |
| `attempt` | `attempt_number` (per leg), `attempts` (group-level), `FaxTracker.Attempt/MaxAttempts`, `retryWithBackoff` in `queue.go:250-282`, poller `decide()` (`poller.go:180-246`), `ActiveFaxesView.vue:132`, `user/JobsView.vue:76` |

**The closest thing to a per-job breakdown is the expanded `FaxLegList` inside `admin/JobsView.vue` and `admin/InboundView.vue`** — a flat, chronologically-ordered (`created_at ASC`, enforced at `web_faxresults.go:363`) list of legs, each expandable into a key/value grid. It is a list, not a timeline; there is no visual time axis, no swimlane, no grouping by phase.

---

# 4. gofaxserver `FaxTracker` — full API

**File: `/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/faxtracker.go` (306 lines).** Purely in-memory (`sync.RWMutex` + two maps). Nothing persisted.

## 4.1 Phases — lines 30-40

```go
30: type FaxPhase string
31:
32: const (
33: 	PhaseRouted    FaxPhase = "ROUTED"     // enqueued/routed into Queue
34: 	PhaseAttempt   FaxPhase = "ATTEMPTING" // an attempt is in-flight (outbound)
35: 	PhaseReceiving FaxPhase = "RECEIVING"  // receiving an inbound fax
36: 	PhaseBridging  FaxPhase = "BRIDGING"   // bridging/transcoding a call
37: 	PhaseSending   FaxPhase = "SENDING"    // actively sending fax data
38: 	PhaseWaiting   FaxPhase = "WAITING"    // backoff between attempts
39: 	PhaseDone      FaxPhase = "DONE"       // finished (success/fail)
40: )
```

## 4.2 `FaxRunState` — lines 42-72

```go
42: type FaxRunState struct {
43: 	// identity
44: 	JobUUID  uuid.UUID `json:"job_uuid"`
45: 	CallUUID uuid.UUID `json:"call_uuid"` // latest active call UUID (changes per attempt)
46:
47: 	// who/where
48: 	SrcTenantID uint   `json:"src_tenant_id"`
49: 	DstTenantID uint   `json:"dst_tenant_id"`
50: 	Caller      string `json:"caller"`
51: 	Callee      string `json:"callee"`
52: 	Gateway     string `json:"gateway"` // arrival/source gateway (inbound) or source identifier
53:
54: 	// progress
55: 	Phase          FaxPhase            `json:"phase"`
56: 	Attempt        int                 `json:"attempt"`
57: 	MaxAttempts    int                 `json:"max_attempts"`
58: 	CurrentPrio    uint                `json:"current_priority"`
59: 	EndpointType   string              `json:"endpoint_type"` // gateway, webhook, ...
60: 	EndpointLabel  string              `json:"endpoint_label"`
61: 	EndpointValue  string              `json:"endpoint_value"`
62: 	LastError      string              `json:"last_error"`
63: 	LastResult     string              `json:"last_result"` // e.g. "OK", "RETRY", "FAILED"
64: 	ResultSuccess  *bool               `json:"result_success,omitempty"`
65: 	ResultSnapshot *gofaxlib.FaxResult `json:"result_snapshot,omitempty"`
66:
67: 	// timing
68: 	EnqueuedAt  time.Time  `json:"enqueued_at"`
69: 	StartedAt   time.Time  `json:"started_at"`
70: 	UpdatedAt   time.Time  `json:"updated_at"`
71: 	CompletedAt *time.Time `json:"completed_at,omitempty"`
72: }
```

## 4.3 Struct + constructor — lines 74-87

```go
74: // FaxTracker tracks all in-flight jobs.
75: type FaxTracker struct {
76: 	mu      sync.RWMutex
77: 	byJob   map[uuid.UUID]*FaxRunState
78: 	byCall  map[uuid.UUID]uuid.UUID // CallUUID -> JobUUID (reverse index)
79: 	running int                     // fast counter of active jobs
80: }
81:
82: func NewFaxTracker() *FaxTracker {
83: 	return &FaxTracker{
84: 		byJob:  make(map[uuid.UUID]*FaxRunState),
85: 		byCall: make(map[uuid.UUID]uuid.UUID),
86: 	}
87: }
```

## 4.4 Full method API

| Method | Lines | Behaviour |
|---|---|---|
| `Begin(job *FaxJob)` | 90-125 | Insert-or-refresh. First call creates `PhaseRouted`, sets `EnqueuedAt`, increments `running`. Subsequent calls refresh `CallUUID`/`Caller`/`Callee`/`Gateway`, reset `Phase = PhaseRouted`, **do not** re-increment `running`. Registers `byCall[job.CallUUID] = job.UUID` |
| `SetCall(jobID, callID uuid.UUID)` | 128-144 | Drops old reverse index, sets new `CallUUID`, registers `byCall[callID] = jobID` |
| `MarkAttempt(jobID, callID uuid.UUID, attempt, maxAttempts int, prio uint, epType, epLabel, epValue string)` | 147-165 | Stamps attempt start: `CallUUID`, `Attempt`, `MaxAttempts`, `CurrentPrio`, `EndpointType/Label/Value`, `Phase = PhaseAttempt`, `StartedAt`, `UpdatedAt`, `byCall` |
| `MarkResult(jobID, callID uuid.UUID, success bool, returned, lastErr string, res *gofaxlib.FaxResult)` | 168-185 | Captures attempt outcome: `LastResult`, `LastError`, `ResultSuccess`, `ResultSnapshot`. **Phase deliberately stays Attempt/Waiting until `Complete()`** (line 183) |
| `MarkWaiting(jobID uuid.UUID)` | 188-195 | `Phase = PhaseWaiting` (backoff between attempts) |
| `MarkReceiving(jobID uuid.UUID)` | 198-209 | `Phase = PhaseReceiving`; sets `StartedAt` if zero |
| `MarkBridging(jobID uuid.UUID, bridgeDirection, bridgeGateway string)` | 212-225 | `Phase = PhaseBridging`; stashes direction into `EndpointLabel`, gateway into `EndpointValue` |
| `MarkSending(jobID uuid.UUID)` | 228-239 | `Phase = PhaseSending` |
| `Complete(jobID uuid.UUID)` | 243-266 | Terminal. Clears reverse index, decrements `running` (guarded `> 0`), sets `Phase = PhaseDone` + `CompletedAt`, then **`delete(t.byJob, jobID)`** — the state is removed from memory (lines 262-264) |
| `ActiveCount() int` | 269-273 | Returns `t.running` |
| `Snapshot() []*FaxRunState` | 276-286 | Shallow struct copies of all live states, for UI/API |
| `Get(jobID) (*FaxRunState, bool)` | 289-298 | Lookup by job UUID (returns a copy) |
| `FindJobByCall(callID) (uuid.UUID, bool)` | 301-306 | Reverse-index lookup |

**Important for a drain gate:** `Complete()` **deletes** the state, so once a job finishes it is no longer visible in `Snapshot()` / `/admin/faxes`. `running` is a monotonic-decrement counter, not `len(byJob)`.

## 4.5 Where the tracker is driven

| Call | Site |
|---|---|
| `NewFaxTracker()` | `server.go:109` |
| Field declaration | `server.go:62` — `FaxTracker *FaxTracker \`json:"fax_tracker,omitempty"\`` |
| `Begin` | `freeswitch_inbound.go:544`; `queue.go:108` (in `processFax`) |
| `MarkBridging` | `freeswitch_inbound.go:548`, `:616`, `:662`, `:674` |
| `MarkReceiving` | `freeswitch_inbound.go:550` |
| `SetCall` + `MarkAttempt` | `queue.go:386-387` (gateway global-batch), `:481-482` (gateway single), `:679-680` (webhook/portal) |
| `MarkWaiting` | `queue.go:270` (inside `retryWithBackoff`) |
| `Complete` | `queue.go:118` via `completeOnce sync.Once` + `defer complete("function-exit")` (`queue.go:115-127`); explicit reasons: `"zero-page-failed-reception"` (859), `"notify-destinations-error"` (865), `"notify-dispatched"` (873) |

## 4.6 The HTTP endpoint exposing active/in-flight faxes

**`gofaxserver/web.go:43`** — `admin.Get("/faxes", s.handleFaxes)`

**`gofaxserver/web.go:173-181`** (note the copy-paste-wrong doc comment):

```go
171: // handleAddTenantUser reads a JSON payload for a new tenant user, creates the user (encrypting the password),
172: // and returns the created user.
173: func (s *Server) handleFaxes(ctx iris.Context) {
174: 	ctx.JSON(struct {
175: 		Active int            `json:"active"`
176: 		Items  []*FaxRunState `json:"items"`
177: 	}{
178: 		Active: s.FaxTracker.ActiveCount(),
179: 		Items:  s.FaxTracker.Snapshot(),
180: 	})
181: }
```

Protected by `s.basicAuthMiddleware` (admin API key) via `admin := app.Party("/admin", s.basicAuthMiddleware)` (`web.go:40`).

**`web_list.go` contains NO active-faxes handler.** Its full contents (`web_list.go:1-115`) are four read-only reconciliation listers: `handleListTenants` (38), `handleListTenantNumbers` (50), `handleListTenantUsers` (72), `handleListEndpoints` (94) — routes at `web.go:47-50`.

Portal-side chain: `GET /portal/api/admin/faxes/active` (`portal/internal/api/server.go:237`) → `adminActiveFaxes` (`handlers_admin.go:1850`) → `fsclient.ListActiveFaxes()` (`client.go:726-730`, `GET /admin/faxes`) → `ActiveFaxesView.vue` (3s poll).

---

# 5. Draining / maintenance mode / pausing / blocking new calls

**None of this exists.** Exhaustive search results:

| Term | Result |
|---|---|
| `drain` | **1 hit, unrelated**: `gofaxlib/faxresult_test.go:29` — `// drained log channel never blocks SendLog.` |
| `maintenance` | 3 hits, all doc/test-comment prose: `docs/DIRECT_TENANTS.md:422`, `docs/PORTAL_USAGE.md:291`, `portal/internal/api/server_test.go:82` (`// Org maintenance routes`) |
| `pause` / `paused` | **Zero** functional hits. Only `gofaxlib/config.go:100` — a comment about FreeSWITCH pausing a bridged channel |
| `block` / `blocked` | Only the **SIP brute-force IP sentry** (`ipsentry.go`, `ipsentry_backend.go`, `web_security.go`) and CSS `display:block`. Nothing about blocking *calls* |
| `reject` | `freeswitch_inbound.go:238` (banned-IP log message), `faxpolicy.go:386` (`FACILITY_REJECTED` hangup cause), `T38Status: "rejected"`, various validation-error prose |
| `503` / `StatusServiceUnavailable` | **Zero.** No 503 anywhere in either codebase |
| `shutdown` | `debian/changelog:62` (`Exit with 0 not 1 on shutdown`); `gofaxlib/log.go:254` (`CloseLogManager gracefully shuts down the log manager`); `examples/freeswitch/autoload_configs/sofia.conf.xml:21` (`shutdown-on-fail`) |
| `graceful` | Only `notify.go:1077` ("Skip gracefully"), `docs/PORTAL.md:830`, `docs/TENANTS.md:328` |

## What *does* exist that is adjacent

### 5.1 Signal handling (hard kill, not graceful)

**`gofaxserver/server.go:130-132`** registers the channel:

```go
130: 	// Shut down receiving lines when killed
131: 	sigchan := make(chan os.Signal, 1)
132: 	signal.Notify(sigchan, syscall.SIGTERM, syscall.SIGINT)
```

**`server.go:350-356`** — the entire shutdown path is a 3-second sleep then `os.Exit(0)`:

```go
350: 	select {
351: 	case sig := <-sigchan:
352: 		fmt.Print("Received ", sig, ", killing all channels")
353: 		time.Sleep(3 * time.Second)
354: 		//logger.Logger.Print("Terminating")
355: 		os.Exit(0)
356: 	}
```

**`freeswitch_outbound.go:744-746`** — per-outbound-call signal listener (also present in the outbound event loop):

```go
744: 	// Listen for system signals to be able to kill the channel
745: 	sigchan := make(chan os.Signal, 1)
746: 	signal.Notify(sigchan, syscall.SIGTERM, syscall.SIGINT)
```

**`freeswitch_inbound.go:641-646`** — the `killChan` branch in the inbound event loop, which **destroys** the channel:

```go
641: 		case <-e.killChan:
642: 			logf(logrus.ErrorLevel, "Kill request received, destroying channel", map[string]interface{}{"uuid": channelUUID.String(), "bridge": enableBridge})
643: 			_, _ = c.Send(fmt.Sprintf("api uuid_kill %v", channelUUID))
644: 			c.Close()
645: 			return
646: 		}
```

`EventSocketServer.Kill()` (`freeswitch_inbound.go:137-139`) just does `close(e.killChan)` and is **never called** anywhere. Its own doc comment admits there is no wait-for-drain: *"Right now we have not way implemented to wait until all connections have closed and signal to the caller, so we have to wait a few seconds after calling Kill()"* (lines 132-136).

### 5.2 The two "dangerous action" confirm gates that exist today

These are the only `confirm=true` gates, and both are about **destroying in-flight calls** — the opposite of draining:

- `handleRestartFSProfile` — **`web_gateways.go:308-322`**: *"refusing to restart the sofia profile (drops active calls) without confirm=true query param"*. Portal mirror: `handlers_admin_direct.go:48-61`. UI: `GatewaysView.vue:320-331` (double `confirm()`).
- `handleDeleteUnmanagedGateway` — `web_gateways.go:172-185`. Portal: `handlers_admin.go:1497-1511`.
- Plus `adminDeprovisionGateway` (`handlers_admin.go:1590-1604`) and `adminDeleteEndpoint` global-scope (`handlers_admin.go:1383-1404`).

### 5.3 Portal-side pause-adjacent state

Only org/user deactivation, which blocks portal login/sending but **not** gofaxserver calls:
- `requireUserRealm` — `portal/internal/api/server.go:356-361`: `if err := s.DB.First(&org, user.OrgID).Error; err != nil || !org.Active { 403 "organization is inactive" }`
- `handleSendFax` — `handlers_user.go:140-145`: same `!org.Active` → 403.
- `handlers_auth.go:68-71` — login blocked for inactive org.
- `models.Org.Active` (`models.go:53`), `models.PortalUser.Active` (`models.go:65`).

**Conclusion:** there is no drain flag, no maintenance mode, no admission gate, no in-flight counter usable for "wait until empty" other than `FaxTracker.ActiveCount()`, and no HTTP endpoint to set/clear any such state. Nothing to reuse — this would be net-new.

---

# 6. Inbound call accept/reject in `freeswitch_inbound.go`

**File: `/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/freeswitch_inbound.go` (808 lines).** Single entry point: `func (e *EventSocketServer) handler(c *eventsocket.Connection)` — **line 143**.

## 6.1 The `send` / `exec` helpers — lines 153-167

```go
153: 	send := func(cmd string) bool {
154: 		if _, err := c.Send(cmd); err != nil {
155: 			logf(logrus.ErrorLevel, "Send failed: %s", map[string]interface{}{"cmd": cmd}, err)
156: 			return false
157: 		}
158: 		return true
159: 	}
160:
161: 	exec := func(app, args string, sync bool) bool {
162: 		if _, err := c.Execute(app, args, sync); err != nil {
163: 			logf(logrus.ErrorLevel, "Execute failed: %s %s", map[string]interface{}{"app": app, "args": args}, err)
164: 			return false
165: 		}
166: 		return true
167: 	}
```

## 6.2 The complete ordered accept/reject sequence

**Step 0 — handshake + channel UUID (lines 181-197):** `c.Send("connect")`, parse `Unique-Id`. On failure: `_, _ = c.Send("exit"); return`.

**Step 1 — event subscription (lines 199-208):**
```go
200: 	send("linger")
201: 	send(fmt.Sprintf("filter Unique-ID %s", channelUUID.String()))
208: 	send("event plain CHANNEL_CALLSTATE CHANNEL_BRIDGE CHANNEL_HANGUP CUSTOM spandsp::rxfaxnegociateresult spandsp::rxfaxpageresult spandsp::rxfaxresult")
```

**Step 2 — recipient extraction (lines 210-228).** Rejection path #1 — Diversion header parse failure:
```go
218: 	if gofaxlib.Config.Faxing.RecipientFromDiversionHeader {
219: 		recipient, err = getNumberFromSIPURI(connectev.Get("Variable_sip_h_diversion"))
220: 		if err != nil || recipient == "" {
221: 			logf(logrus.ErrorLevel, "failed to parse Diversion header: %v", map[string]interface{}{"uuid": channelUUID.String()}, err)
222: 			exec("respond", "404", true)
223: 			_, _ = c.Send("exit")
224: 			return
225: 		}
226: 	} else {
227: 		recipient = connectev.Get("Variable_sip_to_user")
228: 	}
```

**Step 3 — IPSentry fast path. Rejection path #2 (lines 230-246):**
```go
230: 	// Fast-path: source IP banned by the brute-force sentry. The firewall
231: 	// normally drops these packets before they reach FreeSWITCH; this covers
232: 	// log-only mode and the gap before the kernel rule lands. Logging is
233: 	// sampled so a banned scanner cannot spam the logs/Loki.
234: 	if e.server.IPSentry != nil && e.server.IPSentry.IsBanned(sourceIP) {
235: 		if e.server.IPSentry.ShouldLogBlocked(sourceIP) {
236: 			logf(
237: 				logrus.WarnLevel,
238: 				"rejected call from banned ip %s (to: %s from: %s <%s>)",
239: 				map[string]interface{}{"uuid": channelUUID.String(), "ip": sourceIP},
240: 				sourceIP, recipient, cidNum, cidName,
241: 			)
242: 		}
243: 		exec("respond", "403", true)
244: 		_, _ = c.Send("exit")
245: 		return
246: 	}
```

**Step 4 — the gateway ACL. Rejection path #3 (lines 248-264) — THE canonical early-reject template:**
```go
248: 	// Validate against FS gateway ACLs
249: 	ep1, err := e.server.fsGatewayACL(sourceIP)
250: 	if err != nil {
251: 		if e.server.IPSentry != nil {
252: 			e.server.IPSentry.RecordFailure(sourceIP)
253: 		}
254: 		logf(

...34444 bytes truncated...

The tool call succeeded but the output was truncated. Full output saved to: /Users/shaunagostinho/.local/share/opencode/tool-output/tool_242e7b0030010ye7r7gkURbAB4
Use the Task tool to have explore agent process this file with Grep and Read (with offset/limit). Do NOT read the full file yourself - delegate to save context.
```

**Tool: task**

**Input:**
```json
{
  "description": "Explore active call tracking and server lifecycle",
  "prompt": "In the repo /Users/shaunagostinho/Antigravity/gofaxserver, research the server lifecycle, active-call/in-flight tracking, and HTTP surface, to inform designing a \"drain calls\" maintenance mode.\n\nI need in detail (exact file paths + line numbers, verbatim key snippets):\n1. `gofaxserver/server.go` — the full `Server` struct, `Start()` startup ordering, `ReloadData()`, and any shutdown/stop handling. Is there graceful shutdown? Signal handling in main.go?\n2. `gofaxserver/faxtracker.go` (or wherever FaxTracker lives) — full source: struct, all methods (Begin, Complete, MarkAttempt, MarkWaiting, SetCall, any List/Snapshot/Active), locking, and what state it holds per job.\n3. `gofaxserver/freeswitch_inbound.go` — the complete inbound call handling flow: how a call is accepted, ACL check, `exec`/`respond` commands, how the ESL connection lifecycle works (async/full), how long a connection lives, and where a call could be rejected early. Include the bridging path and where `FaxJobRouting` / `Queue` channels are fed.\n4. `gofaxserver/freeswitch_outbound.go` — `SendFax`, how outbound originates are issued, `SendRetry` semantics, and how long a call blocks.\n5. `gofaxserver/web.go` + `web_list.go` + `web_gateways.go` — the full admin route table and handlers relevant to: active faxes listing, reload, endpoints CRUD, freeswitch rescan/restart. Show the route registration block verbatim.\n6. `gofaxserver/queue.go` already read — but confirm: how many concurrent jobs does the queue process (unbounded goroutines?), and is there any concurrency limit or worker pool?\n7. Any existing health/status endpoint, and how the portal polls for active faxes (portal/internal/api handlers for active faxes, polling intervals in Vue).\n8. The `IPSentry` — briefly, how bans/rejections work (as an example of an existing call-rejection mechanism).\n9. Whether FreeSWITCH itself has any relevant hooks used here: search for `sofia`, `shutdown`, `disable`, `profile` commands in Go code.\n\nReport a precise picture with verbatim snippets of the key structs/functions. Do NOT modify any files. Be thorough.",
  "subagent_type": "explore"
}
```

**Output:**
```
<task id="ses_dbd1cddfcffe4kG1sp86blWr69" state="completed">
<task_result>
I have a complete picture. Here is the detailed report.

---

# gofaxserver — Server Lifecycle, In-Flight Tracking, and HTTP Surface

All paths absolute. Line numbers from current on-disk source.

---

## 1. `gofaxserver/server.go` — Server struct, `Start()`, `ReloadData()`, shutdown

### 1a. The full `Server` struct — `/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/server.go:36-73`

```go
type Server struct {
	FsSocket      *EventSocketServer   `json:"fs_socket,omitempty"`
	Router        *Router              `json:"router,omitempty"`
	Queue         *Queue               `json:"queue,omitempty"`
	LogManager    *gofaxlib.LogManager `json:"log_manager,omitempty"`
	FaxJobRouting chan *FaxJob         `json:"fax_job_routing,omitempty"`
	DB            *gorm.DB             `json:"d_b,omitempty"`
	// dialplan holds the active DialplanManager; swapped atomically on reload
	// in "db" source mode. Access via Dialplan().
	dialplan atomic.Pointer[DialplanManager]
	// In-memory maps for Tenants and TenantNumbers.
	mu            sync.RWMutex
	Tenants       map[uint]*Tenant         `json:"tenants,omitempty"`        // keyed by Tenant.ID
	TenantNumbers map[string]*TenantNumber `json:"tenant_numbers,omitempty"` // keyed by the phone number string
	// Endpoints assigned directly to a tenant (keyed by tenant ID).
	TenantEndpoints map[uint][]*Endpoint `json:"tenant_endpoints,omitempty"`
	// Endpoints assigned to a specific number (keyed by the phone number string).
	NumberEndpoints     map[string][]*Endpoint `json:"number_endpoints,omitempty"`
	Endpoints           map[string]*Endpoint
	GatewayEndpointsACL []string `json:"gateway_endpoint_acl,omitempty"` // allowed source IPs/hosts for SIP trunks
	// GatewayACLResolved maps hostname-valued GatewayEndpointsACL entries to
	// their last successfully resolved IPs. Populated by loadEndpoints and
	// refreshed by the gateway monitor so far-end IP changes are picked up
	// automatically. Guarded by mu.
	GatewayACLResolved map[string][]string `json:"gateway_acl_resolved,omitempty"`
	UpstreamFsGateways []string            `json:"upstream_fs_gateways"` // upstream gateway names defined in the global endpoints config/DB
	FaxTracker         *FaxTracker         `json:"fax_tracker,omitempty"`
	// IPSentry is the SIP brute-force sentry (dynamic IP banning). Nil when
	// disabled via the security config section.
	IPSentry *IPSentry `json:"ip_sentry,omitempty"`
	// faxPolicies holds the active fax policy rules; swapped atomically on
	// reload. Access via ResolveFaxPolicy().
	faxPolicies atomic.Pointer[[]FaxPolicyRule]
	// pairStates is the write-through cache of persisted flip-flop pair
	// state (fax_pair_states table), guarded by pairStateMu.
	pairStateMu sync.Mutex
	pairStates  map[string]*FaxPairState
}
```

Constructor — `server.go:85-93`. **`FaxJobRouting` is UNBUFFERED**:

```go
func NewServer() *Server {
	return &Server{FaxJobRouting: make(chan *FaxJob),
		Tenants:         make(map[uint]*Tenant),
		TenantNumbers:   make(map[string]*TenantNumber),
		TenantEndpoints: make(map[uint][]*Endpoint),
		NumberEndpoints: make(map[string][]*Endpoint),
		pairStates:      make(map[string]*FaxPairState),
	}
}
```

Hot-reload accessor — `server.go:78-83`:

```go
func (s *Server) Dialplan() *DialplanManager {
	if dm := s.dialplan.Load(); dm != nil {
		return dm
	}
	return NewDialplanManager(DefaultTransformationRules())
}
```

### 1b. `Start()` startup ordering — `server.go:95-357`

Exact order (with line anchors):

| Line | Step |
|---|---|
| 96-98 | Default `gofaxlib.Config.Loki.Job = "faxserver"` if empty |
| 105-107 | `NewLogManager` + `LoadTemplates()`; assign `s.LogManager` |
| **109** | **`s.FaxTracker = NewFaxTracker()`** — tracker created before anything else |
| 120-128 | If `dialplanSource() == "config"`: `s.dialplan.Store(loadDialplan())` |
| **130-132** | **Signal handler registered: `sigchan := make(chan os.Signal, 1)`; `signal.Notify(sigchan, syscall.SIGTERM, syscall.SIGINT)`** |
| 134-147 | `gorm.Open(postgres...)`; **errors only logged, not fatal**; `s.DB = db` |
| 149-161 | `s.migrateSchema()` |
| 169-176 | `s.seedGatewayTemplates()` |
| 181-188 | `s.reloadFaxPolicies()` |
| 189 | `s.loadPairStates()` |
| 191-211 | If `dialplanSource() == "db"`: `loadDialplanFromDB()`, fallback to `DefaultTransformationRules()`, `s.dialplan.Store(dm)` |
| 213-225 | `s.loadTenantNumbers()` |
| 226-238 | `s.loadTenants()` |
| 240-252 | `s.loadEndpoints()` |
| **262-263** | **`queue := NewQueue(s); go queue.Start()`** |
| **265-269** | **`router := NewRouter(s); go router.Start()`; `s.Router`, `s.Queue` assigned** |
| 273 | `go s.startGatewayMonitor()` |
| 277 | `go s.startTempJanitor()` |
| 282-292 | `newIPSentry(s)` → `s.IPSentry = sentry; sentry.Start()` |
| **302-316** | **`fsSocket := NewEventSocketServer(s); fsSocket.Start()`** + error-drain goroutine; `s.FsSocket = fsSocket` |
| 321-327 | `webIris := iris.New()`; `s.loadWebPaths(webIris)`; **`webIris.Get("/health", ...)`** |
| 336-348 | `webIris.Listen(gofaxlib.Config.Web.Listen)` — **blocks** |
| **350-356** | **Shutdown `select` on `sigchan`** |

### 1c. Is there graceful shutdown? — **No. There is an abrupt `os.Exit(0)`.**

`server.go:350-357` (end of `Start()`):

```go
	select {
	case sig := <-sigchan:
		fmt.Print("Received ", sig, ", killing all channels")
		time.Sleep(3 * time.Second)
		//logger.Logger.Print("Terminating")
		os.Exit(0)
	}
```

Key facts for drain design:
- The `select` at line 350 is **unreachable until `webIris.Listen()` returns** (line 336) — i.e. it only fires if the HTTP listener errors out. In the normal path, `Listen` blocks forever, so **the signal handler at line 350 never runs**; instead `main.go` has `select {}` and the process is killed by the default SIGTERM disposition.
- No `context.Context`, no `iris.Application.Shutdown`, no `http.Server.Shutdown`, no WaitGroup tracking of in-flight work. Verified: the only `os.Exit` calls in the repo are `main.go:72`, `gofaxserver/cmd/gofaxserver/main.go:72`, and `server.go:355`. The only `Shutdown` is in the *portal* (`portal/cmd/portal/main.go:94`).
- The `time.Sleep(3 * time.Second)` + `os.Exit(0)` is a "best effort" non-graceful stop.

### 1d. Signal handling in `main.go` — `/Users/shaunagostinho/Antigravity/gofaxserver/main.go:66-83`

```go
func main() {
	defer logPanic()
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		os.Exit(1)
	}

	// logger.Logger.Printf("%v gofaxserver %v starting", productName, version)
	gofaxlib.LoadConfig(*configFile)

	// Start event socket server to handle incoming calls
	server := gofaxserver.NewServer()
	go server.Start()

	select {}
}
```

**No signal handling in `main.go` at all.** `server.Start()` runs in a goroutine and `main` parks on `select {}`. `/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/cmd/gofaxserver/main.go` is byte-identical (duplicated main).

### 1e. `ReloadData()` — `server.go:387-401`

```go
func (s *Server) ReloadData() error {
	if err := s.loadEndpoints(); err != nil {
		return fmt.Errorf("failed to reload endpoints: %w", err)
	}
	if err := s.reloadTenantsAndNumbers(); err != nil {
		return fmt.Errorf("failed to reload tenants: %w", err)
	}
	if err := s.reloadDialplan(); err != nil {
		return fmt.Errorf("failed to reload dialplan: %w", err)
	}
	if err := s.reloadFaxPolicies(); err != nil {
		return fmt.Errorf("failed to reload fax policies: %w", err)
	}
	return nil
}
```

Sub-reloaders:
- `loadEndpoints()` — `endpoints.go:105-187`. Takes `s.mu.Lock()`, **fully resets** `TenantEndpoints`, `NumberEndpoints`, `Endpoints`, `UpstreamFsGateways`, `GatewayEndpointsACL` (lines 113-119), rebuilds from DB, then releases lock, resolves hostname ACLs **outside** the lock (lines 168-179), re-locks to store `GatewayACLResolved` (181-183), then calls `s.reconcileBans()` (186). **This is the hot-path mutation that affects in-flight ACL checks** — a window exists between map reset and repopulation while holding the lock (safe, but blocking).
- `reloadTenantsAndNumbers()` — `tenants.go:109-117` → `loadTenants()` (`tenants.go:54-71`, whole-map swap under `s.mu.Lock()`) + `loadTenantNumbers()` (`tenants.go:90-107`, same).
- `reloadDialplan()` — `dialplan.go:137-147`: no-op unless `dialplanSource() == "db"`; then `s.dialplan.Store(dm)` (atomic swap).
- `reloadFaxPolicies()` — `faxpolicy.go:323-343`: reads all rules, prunes expired `auto` rules from DB, `s.faxPolicies.Store(&kept)`.

---

## 2. `gofaxserver/faxtracker.go` — full source (306 lines)

File: `/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/faxtracker.go`

### Phases — `faxtracker.go:30-40`

```go
type FaxPhase string

const (
	PhaseRouted    FaxPhase = "ROUTED"     // enqueued/routed into Queue
	PhaseAttempt   FaxPhase = "ATTEMPTING" // an attempt is in-flight (outbound)
	PhaseReceiving FaxPhase = "RECEIVING"  // receiving an inbound fax
	PhaseBridging  FaxPhase = "BRIDGING"   // bridging/transcoding a call
	PhaseSending   FaxPhase = "SENDING"    // actively sending fax data
	PhaseWaiting   FaxPhase = "WAITING"    // backoff between attempts
	PhaseDone      FaxPhase = "DONE"       // finished (success/fail)
)
```

### Per-job state — `faxtracker.go:42-72`

```go
type FaxRunState struct {
	// identity
	JobUUID  uuid.UUID `json:"job_uuid"`
	CallUUID uuid.UUID `json:"call_uuid"` // latest active call UUID (changes per attempt)

	// who/where
	SrcTenantID uint   `json:"src_tenant_id"`
	DstTenantID uint   `json:"dst_tenant_id"`
	Caller      string `json:"caller"`
	Callee      string `json:"callee"`
	Gateway     string `json:"gateway"` // arrival/source gateway (inbound) or source identifier

	// progress
	Phase          FaxPhase            `json:"phase"`
	Attempt        int                 `json:"attempt"`
	MaxAttempts    int                 `json:"max_attempts"`
	CurrentPrio    uint                `json:"current_priority"`
	EndpointType   string              `json:"endpoint_type"` // gateway, webhook, ...
	EndpointLabel  string              `json:"endpoint_label"`
	EndpointValue  string              `json:"endpoint_value"`
	LastError      string              `json:"last_error"`
	LastResult     string              `json:"last_result"` // e.g. "OK", "RETRY", "FAILED"
	ResultSuccess  *bool               `json:"result_success,omitempty"`
	ResultSnapshot *gofaxlib.FaxResult `json:"result_snapshot,omitempty"`

	// timing
	EnqueuedAt  time.Time  `json:"enqueued_at"`
	StartedAt   time.Time  `json:"started_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
}
```

### The tracker struct + locking — `faxtracker.go:74-87`

```go
// FaxTracker tracks all in-flight jobs.
type FaxTracker struct {
	mu      sync.RWMutex
	byJob   map[uuid.UUID]*FaxRunState
	byCall  map[uuid.UUID]uuid.UUID // CallUUID -> JobUUID (reverse index)
	running int                     // fast counter of active jobs
}

func NewFaxTracker() *FaxTracker {
	return &FaxTracker{
		byJob:  make(map[uuid.UUID]*FaxRunState),
		byCall: make(map[uuid.UUID]uuid.UUID),
	}
}
```

**Single `sync.RWMutex`.** All mutators take `Lock()`; `ActiveCount`, `Snapshot`, `Get`, `FindJobByCall` take `RLock()`.

### `Begin` — `faxtracker.go:89-125`

```go
// Begin inserts/updates a job when it’s routed/enqueued.
func (t *FaxTracker) Begin(job *FaxJob) {
	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()

	st, ok := t.byJob[job.UUID]
	if !ok {
		st = &FaxRunState{
			JobUUID:     job.UUID,
			CallUUID:    job.CallUUID,
			SrcTenantID: job.SrcTenantID,
			DstTenantID: job.DstTenantID,
			Caller:      job.CallerIdNumber,
			Callee:      job.CalleeNumber,
			Gateway:     job.SourceInfo.Source,
			Phase:       PhaseRouted,
			EnqueuedAt:  now,
			UpdatedAt:   now,
		}
		t.byJob[job.UUID] = st
		t.running++
	} else {
		// refresh identity/caller/callee if changed
		st.CallUUID = job.CallUUID
		st.Caller = job.CallerIdNumber
		st.Callee = job.CalleeNumber
		if job.SourceInfo.Source != "" {
			st.Gateway = job.SourceInfo.Source
		}
		st.Phase = PhaseRouted
		st.UpdatedAt = now
	}
	if job.CallUUID != uuid.Nil {
		t.byCall[job.CallUUID] = job.UUID
	}
}
```

> **Drain-relevant gotcha:** `Begin` is called *twice* for inbound jobs — once at `freeswitch_inbound.go:544` and again at `queue.go:108`. The second call resets `Phase` back to `ROUTED` and overwrites `CallUUID` (from `job.CallUUID`). The `running++` only fires on first insert, so it is idempotent for the counter.

### `SetCall` — `faxtracker.go:127-144`

```go
// SetCall ties a new attempt CallUUID to the job.
func (t *FaxTracker) SetCall(jobID, callID uuid.UUID) {
	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()

	if st, ok := t.byJob[jobID]; ok {
		// drop old reverse index
		if st.CallUUID != uuid.Nil {
			delete(t.byCall, st.CallUUID)
		}
		st.CallUUID = callID
		st.UpdatedAt = now
		if callID != uuid.Nil {
			t.byCall[callID] = jobID
		}
	}
}
```

### `MarkAttempt` — `faxtracker.go:146-165`

```go
// MarkAttempt stamps the start of an attempt.
func (t *FaxTracker) MarkAttempt(jobID uuid.UUID, callID uuid.UUID, attempt int, maxAttempts int, prio uint, epType, epLabel, epValue string) {
	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()

	if st, ok := t.byJob[jobID]; ok {
		st.CallUUID = callID
		st.Attempt = attempt
		st.MaxAttempts = maxAttempts
		st.CurrentPrio = prio
		st.EndpointType = epType
		st.EndpointLabel = epLabel
		st.EndpointValue = epValue
		st.Phase = PhaseAttempt
		st.StartedAt = now
		st.UpdatedAt = now
		t.byCall[callID] = jobID
	}
}
```

### `MarkResult` — `faxtracker.go:167-185`

```go
// MarkResult captures the outcome of an attempt (success or not).
func (t *FaxTracker) MarkResult(jobID uuid.UUID, callID uuid.UUID, success bool, returned string, lastErr string, res *gofaxlib.FaxResult) {
	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()

	if st, ok := t.byJob[jobID]; ok {
		st.CallUUID = callID
		st.LastResult = returned
		st.LastError = lastErr
		st.ResultSuccess = &success
		if res != nil {
			// copy pointer reference (read only elsewhere)
			st.ResultSnapshot = res
		}
		st.UpdatedAt = now
		// phase stays Attempt/Waiting until Complete()
	}
}
```

> **Note: `MarkResult` has no callers** anywhere in the repo (verified via grep). Same for `MarkSending` — the `SENDING` phase is never entered. `MarkReceiving`, `MarkBridging`, `MarkWaiting`, `MarkAttempt`, `SetCall`, `Begin`, `Complete` are used.

### `MarkWaiting` — `faxtracker.go:187-195`

```go
// MarkWaiting sets backoff/idle phase between attempts.
func (t *FaxTracker) MarkWaiting(jobID uuid.UUID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if st, ok := t.byJob[jobID]; ok {
		st.Phase = PhaseWaiting
		st.UpdatedAt = time.Now()
	}
}
```

### `MarkReceiving` — `faxtracker.go:197-209`

```go
// MarkReceiving sets the receiving phase for inbound fax reception.
func (t *FaxTracker) MarkReceiving(jobID uuid.UUID) {
	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	if st, ok := t.byJob[jobID]; ok {
		st.Phase = PhaseReceiving
		if st.StartedAt.IsZero() {
			st.StartedAt = now
		}
		st.UpdatedAt = now
	}
}
```

### `MarkBridging` — `faxtracker.go:211-225`

```go
// MarkBridging sets the bridging phase for fax transcoding/bridge calls.
func (t *FaxTracker) MarkBridging(jobID uuid.UUID, bridgeDirection string, bridgeGateway string) {
	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	if st, ok := t.byJob[jobID]; ok {
		st.Phase = PhaseBridging
		st.EndpointLabel = bridgeDirection
		st.EndpointValue = bridgeGateway
		if st.StartedAt.IsZero() {
			st.StartedAt = now
		}
		st.UpdatedAt = now
	}
}
```

### `MarkSending` — `faxtracker.go:227-239` (dead code — no callers)

```go
// MarkSending sets the sending phase when actively transmitting fax data.
func (t *FaxTracker) MarkSending(jobID uuid.UUID) {
	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	if st, ok := t.byJob[jobID]; ok {
		st.Phase = PhaseSending
		if st.StartedAt.IsZero() {
			st.StartedAt = now
		}
		st.UpdatedAt = now
	}
}
```

### `Complete` — `faxtracker.go:241-266`

```go
// Complete finalizes the job and removes reverse index; keeps a terminal snapshot.
// replace previous Complete()
func (t *FaxTracker) Complete(jobID uuid.UUID) {
	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()

	if st, ok := t.byJob[jobID]; ok && st.Phase != PhaseDone {
		// clear reverse index
		if st.CallUUID != uuid.Nil {
			delete(t.byCall, st.CallUUID)
		}
		// decrement running
		if t.running > 0 {
			t.running--
		}
		// if you want to keep a terminal timestamp before delete:
		st.Phase = PhaseDone
		st.CompletedAt = &now
		st.UpdatedAt = now

		// REMOVE from memory
		delete(t.byJob, jobID)
		return
	}
}
```

> **Drain-relevant:** `Complete` **deletes** the entry — there is no terminal-state retention. Once complete, the job is invisible to `Snapshot()`/`ActiveCount()`. This is why the portal's `decide()` uses `seen_active` + a 30s `failureGrace` rather than relying on a "done" record.

### Read API — `faxtracker.go:268-306`

```go
// ActiveCount returns number of non-DONE jobs.
func (t *FaxTracker) ActiveCount() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.running
}

// Snapshot returns a shallow copy of all states (for UI/API).
func (t *FaxTracker) Snapshot() []*FaxRunState {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make([]*FaxRunState, 0, len(t.byJob))
	for _, st := range t.byJob {
		// copy the struct to avoid external mutation
		cp := *st
		out = append(out, &cp)
	}
	return out
}

// Lookup by JobUUID
func (t *FaxTracker) Get(jobID uuid.UUID) (*FaxRunState, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	st, ok := t.byJob[jobID]
	if !ok {
		return nil, false
	}
	cp := *st
	return &cp, true
}

// Lookup job by CallUUID (fast reverse index)
func (t *FaxTracker) FindJobByCall(callID uuid.UUID) (uuid.UUID, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	j, ok := t.byCall[callID]
	return j, ok
}
```

**There is no `List` method — `Snapshot()` is the list.** `Get` and `FindJobByCall` have no callers either (dead but exported).

> **Drain-relevant accounting hole:** `running` is only decremented in `Complete`, and `Complete` only fires via `queue.go`'s `completeOnce` (see §6). If a job is dropped in `router.go` (the "no direct endpoints and no upstreams available" path, `router.go:211-225` — plain `return`, no enqueue), **it is never `Complete`d → `running` leaks upward permanently**. Same for any inbound handler that returns before `FaxTracker.Begin` (no leak) vs. after (leak, e.g. a `c.Close(); return` from the event loop paths that don't reach the `FaxJobRouting` send).

---

## 3. `gofaxserver/freeswitch_inbound.go` — complete inbound flow (808 lines)

File: `/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/freeswitch_inbound.go`

### 3a. `EventSocketServer` — `freeswitch_inbound.go:88-139`

```go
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
```

> **`Kill()` has ZERO callers** (verified). It is the only existing "abort all calls" primitive and it is unwired. It also only *closes a channel* — there is no WaitGroup, no completion signal, no way to know when all handlers have drained. Note it is `close()` not `sync.Once`, so calling it twice panics.

### 3b. ESL connection lifecycle — **async (outbound-socket) mode, `linger`, unbounded goroutines**

`ListenAndServe` in the vendored lib — `/Users/shaunagostinho/Antigravity/gofaxserver/vendor/github.com/fiorix/go-eventsocket/eventsocket/eventsocket.go:92-106`:

```go
func ListenAndServe(addr string, fn HandleFunc) error {
	srv, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	for {
		c, err := srv.Accept()
		if err != nil {
			return err
		}
		h := newConnection(c)
		go h.readLoop()
		go fn(h)
	}
}
```

→ **Two goroutines per inbound call, unbounded. No accept throttle, no max-connections, no semaphore.**

Key lib constants — `eventsocket.go:35-37`:

```go
const bufferSize = 1024 << 6 // For the socket reader
const eventsBuffer = 16      // For the events channel (memory eater!)
const timeoutPeriod = 60 * time.Second
```

`Send()` has a **hard 60s timeout** — `eventsocket.go:330-354`:

```go
func (h *Connection) Send(command string) (*Event, error) {
	...
	_, err = fmt.Fprintf(h.conn, "%s\r\n\r\n", command)
	if err != nil {
		return nil, err
	}

	select {
	case err = <-h.ret:
		return nil, err
	case ev = <-h.cmd:
		return ev, nil
	case ev = <-h.api:
		return ev, nil
	case <-time.After(timeoutPeriod):
		return nil, errTimeout
	}
}
```

`Execute` = `SendMsg` with `call-command: execute`; `lock bool` maps to `event-lock: true` — `eventsocket.go:433-446`:

```go
func (h *Connection) Execute(appName, appArg string, lock bool) (*Event, error) {
	var evlock string
	if lock {
		// Could be strconv.FormatBool(lock), but we don't want to
		// send event-lock when it's set to false.
		evlock = "true"
	}
	return h.SendMsg(MSG{
		"call-command":     "execute",
		"execute-app-name": appName,
		"execute-app-arg":  appArg,
		"event-lock":       evlock,
	}, "", "")
}
```

**Every `exec(...)` in the inbound handler passes `sync = true`** → `event-lock: true` → **each app blocks until it completes**, and `SendMsg` inherits the same 60s `timeoutPeriod`. So `exec("rxfax", filename, true)` blocks for the *entire fax reception*.

### 3c. Handler entry: `send`/`exec` closures — `freeswitch_inbound.go:143-167`

```go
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
```

> **Critical for drain:** `send()` and `exec()` **swallow errors and return bool** — but **no caller ever checks the return value**. Every `exec("respond", "404", true)` etc. is fire-and-forget. A failure to reject a call is silently ignored and the handler `return`s.

### 3d. Per-call state — `freeswitch_inbound.go:169-179`

```go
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
```

### 3e. Connect handshake — `freeswitch_inbound.go:181-197`

```go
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
```

### 3f. Event subscription + `linger` — `freeswitch_inbound.go:199-208`

```go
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
```

**`linger` = the connection outlives the channel.** So the goroutine's lifetime is: accept → connect → linger → all app execution → **event loop until a-leg `CHANNEL_CALLSTATE HANGUP`** → post-processing → `FaxJobRouting` send → return.

### 3g. Caller/callee extraction — `freeswitch_inbound.go:210-228`

```go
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
		recipient = connectev.Get("Variable_sip_to-user")
	}
```

### 3h. Rejection point #1 — IPSentry ban — `freeswitch_inbound.go:230-246`

```go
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
```

### 3i. Rejection point #2 — gateway ACL — `freeswitch_inbound.go:248-271`

```go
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

	logf(
		logrus.InfoLevel,
		"Incoming call to %s from %s <%s> via gateway %s",
		map[string]interface{}{"uuid": channelUUID.String(), "ip": sourceIP},
		recipient, cidName, cidNum, gateway,
	)
```

`fsGatewayACL` — `/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/endpoints.go:374-405` (RLock, exact `name:IP` match, then hostname-resolved match):

```go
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
```

> **This is the natural insertion point for a drain-mode gate** — a check right after `fsGatewayACL` (line 263) / before `exec("answer", ...)` (line 490). Note the two existing rejections use `exec("respond", "<code>", true)` then `c.Send("exit")` then `return`. **There is no `answer` before line 490**, so rejecting there is a clean early SIP rejection with no media negotiated.

### 3j. Transforms, bridge decision, policy — `freeswitch_inbound.go:273-327`

```go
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
	...
	mediaVars := rtpMediaVars(policy.VarOverrides)
	for _, kv := range chanVarPairs(mediaVars) {
		exec("set", kv, true)
	}
```

### 3k. Bridge path (upstream + downstream) — `freeswitch_inbound.go:329-409`

```go
	// --- Bridge mode path -----------------------------------------------------
	if enableBridge {
		// Flip-flop probing applies only when no rule decided T.38.
		if !policy.T38Decided {
			pairAllowT38 := e.server.ShouldAllowT38ForPair(srcNum, dstNum, CallTypeBridge, time.Now())
			...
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

			dsGateways := endpointGatewayDialstringTagged(e.server.UpstreamFsGateways, dstNum)
			logf(logrus.InfoLevel, "FS_INBOUND → OUTBOUND BRIDGE %s", map[string]interface{}{"uuid": channelUUID.String()}, dsGateways)

			// Subscribe to the tagged upstream b-legs before dialing: the
			// gateway tag rides each attempted leg from channel creation, so
			// even failed attempts emit events (per-gateway hangup causes) —
			// the only attribution signal when no leg ever answers. ESL
			// filters are ORed, so the a-leg filter is unaffected.
			for _, gw := range e.server.UpstreamFsGateways {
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
```

> **`exec("bridge", ..., true)` with `event-lock: true` blocks for the entire bridged call.** `bridgeStart = time.Now()` is stamped before, `bridgeEnd` after the event loop. For an upstream bridge, ALL `UpstreamFsGateways` are dialed as a comma-separated failover list (`endpointGatewayDialstringTagged`, `endpoints.go:525-537`), each leg tagged `[gofax_bridge_gw=<gw>,export_vars=gofax_bridge_gw]`.

### 3l. Non-bridge receive path — `freeswitch_inbound.go:468-500`

```go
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
```

> **This is a fully synchronous, blocking sequence.** `answer` (490) → optional `playback silence` (493) → **`rxfax` blocks for the whole reception** (498) → `hangup` (499). `filename` = `<temp_dir>/fax_<channelUUID>.tiff`.

### 3m. `FaxJob` construction + tracker registration — `freeswitch_inbound.go:502-551`

```go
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
		...
		faxjob.SrcTenantID = srcTenant.ID
	}
	if dstTenant, _ := e.server.getTenantByNumber(dstNum); dstTenant != nil {
		faxjob.DstTenantID = dstTenant.ID
	} else if enableBridge && bridgeGateway != "" && bridgeGateway != "upstream" {
		...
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
```

> **Important ordering quirk:** `FaxTracker.Begin` + `MarkReceiving`/`MarkBridging` happen at lines 544-551 — i.e. **AFTER** the entire blocking `answer`/`rxfax`/`hangup` (or `bridge`) sequence at lines 471-500 / 394-407. **For the whole duration of an inbound fax reception, the job is NOT in the tracker.** `ActiveCount()` under-reports in-flight inbound calls by exactly the set of calls currently inside `rxfax`. This is a critical gap for a drain mode that waits on `ActiveCount() == 0`.

### 3n. Event loop — `freeswitch_inbound.go:553-647`

```go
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
				// Event for a bridge b-leg ...
				result.AddBridgeBLegEvent(ev)
				if ev.Get("Event-Name") == "CHANNEL_HANGUP" {
					if gw := ev.Get("Variable_" + bridgeGatewayTagVar); gw != "" {
						bridgeAttempts = append(bridgeAttempts, bridgeAttempt{Gateway: gw, HangupCause: ev.Get("Hangup-Cause")})
					}
				}
			} else {
				result.AddEvent(ev)

				// Once bridged, subscribe to the b-leg's events too ...
				if enableBridge && bridgeBLegUUID == "" && ev.Get("Event-Name") == "CHANNEL_BRIDGE" {
					if bleg := ev.Get("Other-Leg-Unique-Id"); bleg != "" {
						bridgeBLegUUID = bleg
						send(fmt.Sprintf("filter Unique-ID %s", bleg))
					}
				}

				// Upstream-direction bridges dial ALL upstream gateways ...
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
```

**Loop exits:**
1. `result.HangupCause != ""` (a-leg `CHANNEL_CALLSTATE HANGUP`) → `c.Close()` → `break EventLoop`
2. `es.Errors()` (EOF or stream error) → `break EventLoop`
3. `<-e.killChan` → `api uuid_kill <uuid>` + `c.Close()` + **`return`** (skips all post-processing AND never enqueues to `FaxJobRouting` — and **never calls `FaxTracker.Complete`**, leaking `running`)

`gofaxlib.EventStream` — `/Users/shaunagostinho/Antigravity/gofaxserver/gofaxlib/eventstream.go:42-74`:

```go
func NewEventStream(conn *eventsocket.Connection) EventStream {
	e := &evs{
		conn:   conn,
		events: make(chan *eventsocket.Event),
		errors: make(chan error),
	}
	go e.loop()
	return e
}
...
func (e *evs) loop() {
	for {
		ev, err := e.conn.ReadEvent()
		if err != nil {
			e.errors <- err
			break
		} else {
			e.events <- ev
		}
	}
}
```
→ **a third goroutine per inbound call**, unbuffered channels.

`HangupCause` is set only in `FaxResult.AddEvent` on `CHANNEL_CALLSTATE`/`HANGUP` — `/Users/shaunagostinho/Antigravity/gofaxserver/gofaxlib/faxresult.go:158-175`:

```go
	case "CHANNEL_CALLSTATE":
		...
		if callstate == "ACTIVE" {
			f.StartTs = time.Now()
		}
		if callstate == "HANGUP" {
			f.EndTs = time.Now()
			f.HangupCause = ev.Get("Hangup-Cause")
		}
```

### 3o. Post-loop: gateway attribution — `freeswitch_inbound.go:649-682`

```go
	bridgeEnd = time.Now()

	// Fallback gateway attribution for upstream bridges: ...
	if enableBridge && bridgeDirection == "upstream" && bridgeGateway == "upstream" {
		if resp, err := c.Send(fmt.Sprintf("api uuid_getvar %s %s", channelUUID, bridgeGatewayTagVar)); err == nil {
			if gw := strings.TrimSpace(resp.Body); gw != "" {
				...
				bridgeGateway = gw
				e.server.FaxTracker.MarkBridging(faxjob.UUID, bridgeDirection, bridgeGateway)
			}
		}
	}

	// Failed upstream bridges never answered, so neither CHANNEL_BRIDGE nor
	// the export_vars/uuid_getvar fallbacks above ever fired. ...
	if enableBridge && bridgeDirection == "upstream" {
		if resolved := resolveUpstreamBridgeGateway(bridgeGateway, bridgeAttempts); resolved != bridgeGateway {
			bridgeGateway = resolved
			e.server.FaxTracker.MarkBridging(faxjob.UUID, bridgeDirection, bridgeGateway)
			...
		}
	}
```

### 3p. Policy learning + bridge metadata — `freeswitch_inbound.go:684-747`

Feeds `LearnFaxPolicySuccess` / `LearnFaxPolicyFailure` (non-bridge) or `LearnFaxPolicyBridgeFailure` (bridge + T.38 hangup), then sets `faxjob.ConnTime = bridgeEnd.Sub(bridgeStart)` (line 717) and the `IsBridge`/`BridgeDirection`/`BridgeGateway`/`BridgeStartTs`/`BridgeEndTs`/`BridgeT38` fields (720-727), `faxjob.Result = result` (729), then `UpdateT38PairState` (732-768).

### 3q. **Where `FaxJobRouting` is fed** — `freeswitch_inbound.go:749-807`

**Bridge path — `freeswitch_inbound.go:749-780`:**

```go
	if enableBridge {
		now := time.Now()
		if !bridgeEnd.IsZero() {
			now = bridgeEnd
		}

		if !fallbackHit {
			// Only let non-fallback bridged calls influence flip-flop state.
			e.server.UpdateT38PairState(srcNum, dstNum, CallTypeBridge, faxjob.BridgeT38, now)
		} else {
			...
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
```

**Non-bridge path — `freeswitch_inbound.go:782-807`:**

```go
	// --- Non-bridge: route to the queue --------------------------------------
	level := logrus.InfoLevel

	if !result.Success {
		level = logrus.ErrorLevel
	}
	if !result.Success && result.TransferredPages == 0 {
		// Zero-page failed receptions ... go through the router + queue as
		// notify-only jobs: there is no usable content to deliver. ...
		faxjob.NotifyOnly = true
	}
	e.server.FaxJobRouting <- faxjob

	logf(level, "Success: %v, Hangup Cause: %v, Result: %v",
		map[string]interface{}{"uuid": channelUUID.String(), "bridge": enableBridge},
		result.Success, result.HangupCause, result.ResultText)

	return
}
```

> **Both sends are on the UNBUFFERED `FaxJobRouting` channel → they block until `Router.Start()`'s loop picks the job up.** `Router.Start()` (`router.go:39-46`) immediately does `go r.routeFax(fax)`, so the handoff is fast — but if the router goroutine were ever wedged, every inbound handler would block here, holding the ESL connection open. **This is the second natural drain hook: a `select { case e.server.FaxJobRouting <- faxjob: case <-drainCh: ... }`.**

**Full set of early-rejection / early-return points in the inbound handler:**

| Line | Condition | Action |
|---|---|---|
| 185-189 | `connect` failed | `Send("exit")`, return |
| 191-196 | invalid `Unique-Id` | `Send("exit")`, return |
| 218-225 | Diversion header unparseable (when `recipient_from_diversion_header`) | `exec("respond","404",true)` + `exit` + return |
| 234-246 | IPSentry banned | `exec("respond","403",true)` + `exit` + return |
| 249-263 | ACL failure | `RecordFailure` + `exec("respond","401",true)` + `exit` + return |
| 641-645 | `killChan` closed | `api uuid_kill` + `c.Close()` + return (no enqueue, no `Complete`) |

**No rejection exists between ACL pass (263) and `answer` (490) / `bridge` (394/407).** That's the gap for drain mode.

---

## 4. `gofaxserver/freeswitch_outbound.go` — `SendFax`, originates, `SendRetry`

File: `/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/freeswitch_outbound.go` (864 lines)

### 4a. `SendResult` enum — `freeswitch_outbound.go:311-346`

```go
func (r SendResult) String() string {
	switch r {
	case SendRetry:
		return "SendRetry"
	case SendFailed:
		return "SendFailed"
	case SendDone:
		return "SendDone"
	case SendReformat:
		return "SendReformat"
	case SendV34fail:
		return "SendV34fail"
	case SendV17fail:
		return "SendV17fail"
	case SendBatchfail:
		return "SendBatchfail"
	case SendNobatch:
		return "SendNobatch"
	default:
		return fmt.Sprintf("UnknownSendResult(%d)", int(r))
	}
}

const (
	// Return codes for Hylafax.
	SendRetry SendResult = iota
	SendFailed
	SendDone
	SendReformat
	SendV34fail
	SendV17fail
	SendBatchfail
	SendNobatch
)

type SendResult int
```

### 4b. `SendFax` signature + pre-flight — `freeswitch_outbound.go:50-119`

```go
// SendFax immediately tries to send the given qfile using FreeSWITCH
func (e *EventSocketServer) SendFax(faxjob *FaxJob) (returned SendResult, err error) {
	returned = SendFailed
	... // initial job snapshot log (55-71)

	// Auto fallback to slow baudrate after too many tries
	v17retry, err := strconv.Atoi(gofaxlib.Config.Faxing.DisableV17AfterRetry)
	if err != nil {
		v17retry = 0
	}
	if v17retry > 0 && faxjob.TotTries >= v17retry && !faxjob.DisableV17 {
		...
		faxjob.DisableV17 = true
	}

	// Auto disable ECM after too many tries
	ecmretry, err := strconv.Atoi(gofaxlib.Config.Faxing.DisableECMAfterRetry)
	if err != nil {
		ecmretry = 0
	}
	if ecmretry > 0 && faxjob.TotTries >= ecmretry && faxjob.UseECM {
		...
		faxjob.UseECM = false
	}

	// Update status counters
	faxjob.TotDials++

	// Default: Retry when eventClient fails
	returned = SendRetry

	// Start eventClient goroutine
	transmitTs := time.Now()
	t := newEventClient(faxjob, e.server.LogManager, e.server)
	result := &gofaxlib.FaxResult{}
	var status string
```

### 4c. The blocking status loop — `freeswitch_outbound.go:123-223`

```go
	// Wait for events
StatusLoop:
	for {
		select {
		case page := <-t.PageSent():
			faxjob.NPages = int(page.Page)
			... // debug log

		case result = <-t.Result():
			faxjob.SignalRate = int(result.TransferRate)
			faxjob.CSI = result.RemoteID

			if result.HangupCause != "" {
				// Final result
				status = result.ResultText
				faxjob.Status = status
				... // info log
				if result.Success {
					faxjob.Result = result
				}
				break StatusLoop
			}

			// Negotiation finished, but call still up
			negstatus := fmt.Sprintf("Sending %d", result.TransferRate)
			if result.Ecm {
				negstatus += "/ECM"
			}
			status = negstatus
			faxjob.TotTries++
			faxjob.NDials = 0
			faxjob.Status = status
			... // debug log

		case faxerr := <-t.Errors():
			faxjob.NDials++
			status = faxerr.Error()
			if faxerr.Retry() {
				returned = SendRetry
			} else {
				returned = SendFailed
			}
			... // error log
			break StatusLoop
		}
	}
```

**`SendFax` blocks for the entire call.** There is **no `context.Context`, no timeout, no cancel channel** — the `select` has exactly three cases (`PageSent`, `Result`, `Errors`) and all three are fed by the `eventClient` goroutine. There is no way to interrupt an in-flight `SendFax` from outside short of `os.Exit` or FreeSWITCH-side `uuid_kill`.

> **Drain-relevant:** `SendFax` is the single blocking outbound primitive. `queue.go:390` and `queue.go:485` are its only two callers, both inside `sendOnce`/`sendOne` closures that run inside `retryWithBackoff`. A drain mode cannot cancel an in-flight `SendFax` — it must wait for it.

### 4d. `SendRetry` semantics — `freeswitch_outbound.go:225-308`

```go
	faxjob.Status = status
	faxjob.Returned = strconv.Itoa(int(returned))
	faxjob.Ts = transmitTs
	faxjob.JobTime = time.Since(transmitTs)

	if result != nil {
		if result.Success {
			returned = SendDone
			faxjob.Result = result
			err = nil
			...
		} else {
			faxjob.Result = result
			err = errors.New("faxing failed")
			...
		}
	} else {
		// No result object – treat as call failure and retry
		returned = SendRetry
		err = errors.New("call failed")
		...
	}

	return returned, err
}
```

**`SendRetry` semantics summary:**
- **Default is `SendRetry`** (line 115, set *before* the loop).
- `SendFailed` is set only from `t.Errors()` when `faxerr.Retry() == false` (line 204), or from `gofaxlib.FailedHangUpCause(hangupcause)` in `eventClient.start` (line 722-726).
- **`SendDone`** only when `result != nil && result.Success` (line 232).

...47465 bytes truncated...

The tool call succeeded but the output was truncated. Full output saved to: /Users/shaunagostinho/.local/share/opencode/tool-output/tool_242e71a5e001EZD1bVMvv484HF
Use the Task tool to have explore agent process this file with Grep and Read (with offset/limit). Do NOT read the full file yourself - delegate to save context.
```

---

## Assistant (Plan · MiniMax-M4 · 5.8s)

_Thinking:_

I have a lot of information. Let me get the remaining pieces:
1. The EndpointsView.vue / GatewaysView.vue details (truncated in the first explore agent).
2. The queue concurrency / web route table (truncated).

Let me delegate to explore agents to read those truncated output files, and also read the key portal files directly.

Actually, let me be efficient. I need:
- Portal EndpointsView.vue + GatewaysView.vue full detail
- web.go route table
- Queue concurrency (unbounded goroutines confirmed by queue.go reading — `go q.processFax(fax)` in a loop, yes unbounded)

Let me read the portal endpoints view and gateways view directly, plus web.go routes.

Let me fill in the remaining gaps: portal endpoint/gateway UI and the admin route table.

**Tool: read**

**Input:**
```json
{
  "filePath": "/Users/shaunagostinho/Antigravity/gofaxserver/portal/frontend/src/views/admin/EndpointsView.vue"
}
```

**Output:**
```
<path>/Users/shaunagostinho/Antigravity/gofaxserver/portal/frontend/src/views/admin/EndpointsView.vue</path>
<type>file</type>
<content>
1: <script setup lang="ts">
2: import { computed, onMounted, ref } from 'vue'
3: import { api } from '../../api'
4: import { useScopeTargets } from '../../scope'
5: import Modal from '../../components/Modal.vue'
6: 
7: interface Ep {
8:   id: number
9:   type: string
10:   type_id: number
11:   endpoint_type: string
12:   endpoint: string
13:   priority: number
14:   bridge: boolean
15: }
16: 
17: const eps = ref<Ep[]>([])
18: const managedBy = ref<Record<number, string>>({}) // endpoint_id -> gateway name
19: const gatewayNames = ref<string[]>([])            // provisioned gateway names (alias sources)
20: const pageError = ref('')
21: const createError = ref('')
22: const editError = ref('')
23: const busy = ref(false)
24: const form = ref({ type: 'tenant', scope_source: 'portal', type_id: 0, endpoint_type: 'gateway', endpoint: '', priority: 0, bridge: false })
25: const aliasGateway = ref('') // when set + number scope + gateway kind: create via the alias API
26: const confirmGlobal = ref(false)
27: 
28: const scope = useScopeTargets()
29: const scopeOptions = computed(() => scope.options(form.value.type, form.value.scope_source))
30: 
31: // Alias creation is number-scoped only; other scopes use the manual value.
32: const aliasMode = computed(() =>
33:   form.value.endpoint_type === 'gateway' && form.value.type === 'number' && aliasGateway.value !== ''
34: )
35: 
36: // endpoint_id → gateway name for alias rows (unmanaged endpoints whose value
37: // points at a provisioned gateway) so they are visually marked as aliases.
38: const aliasOf = computed(() => {
39:   const m: Record<number, string> = {}
40:   for (const ep of eps.value) {
41:     if (ep.endpoint_type !== 'gateway' || managedBy.value[ep.id]) continue
42:     const name = ep.endpoint.split(':')[0]
43:     if (gatewayNames.value.includes(name)) m[ep.id] = name
44:   }
45:   return m
46: })
47: 
48: async function load() {
49:   pageError.value = ''
50:   try {
51:     const [list, gw] = await Promise.all([
52:       api<Ep[]>('/admin/endpoints'),
53:       api<{ gateways: { gateway: { name: string; endpoint_id: number } }[] }>('/admin/gateways').catch(() => null),
54:       scope.load(),
55:     ])
56:     eps.value = list
57:     const map: Record<number, string> = {}
58:     const names: string[] = []
59:     for (const gs of gw?.gateways || []) {
60:       if (gs.gateway.endpoint_id) map[gs.gateway.endpoint_id] = gs.gateway.name
61:       names.push(gs.gateway.name)
62:     }
63:     managedBy.value = map
64:     gatewayNames.value = names
65:   } catch (e: any) { pageError.value = e.message }
66: }
67: onMounted(load)
68: 
69: async function create() {
70:   createError.value = ''
71:   busy.value = true
72:   try {
73:     if (aliasMode.value) {
74:       await api(`/admin/gateways/${aliasGateway.value}/endpoints`, {
75:         json: { type_id: form.value.type_id, priority: form.value.priority, bridge: form.value.bridge, scope_source: form.value.scope_source },
76:       })
77:     } else {
78:       const body: Record<string, any> = { ...form.value }
79:       if (form.value.type === 'global') { body.type_id = 0; delete body.scope_source }
80:       await api('/admin/endpoints', { json: body })
81:     }
82:     form.value = { type: 'tenant', scope_source: 'portal', type_id: 0, endpoint_type: 'gateway', endpoint: '', priority: 0, bridge: false }
83:     aliasGateway.value = ''
84:     await load()
85:   } catch (e: any) { createError.value = e.message } finally { busy.value = false }
86: }
87: 
88: async function remove(ep: Ep) {
89:   const q = ep.type === 'global' ? '?confirm=true' : ''
90:   if (!confirm(`Delete endpoint ${ep.endpoint}?`)) return
91:   if (ep.type === 'global' && !confirmGlobal.value && !confirm('This is a GLOBAL upstream gateway. Really delete?')) return
92:   pageError.value = ''
93:   try { await api(`/admin/endpoints/${ep.id}${q}`, { method: 'DELETE' }); await load() }
94:   catch (e: any) { pageError.value = e.message }
95: }
96: 
97: const editFor = ref<Ep | null>(null)
98: const epForm = ref({ endpoint: '', priority: 0, bridge: false })
99: 
100: function openEdit(ep: Ep) {
101:   editFor.value = ep
102:   editError.value = ''
103:   epForm.value = { endpoint: ep.endpoint, priority: ep.priority, bridge: ep.bridge }
104: }
105: 
106: async function saveEdit() {
107:   if (!editFor.value) return
108:   editError.value = ''
109:   try {
110:     await api(`/admin/endpoints/${editFor.value.id}`, {
111:       method: 'PUT',
112:       json: { ...editFor.value, ...epForm.value },
113:     })
114:     editFor.value = null
115:     await load()
116:   } catch (e: any) {
117:     if (e?.status === 404) {
118:       editFor.value = null
119:       await load()
120:       pageError.value = e.message
121:     } else {
122:       editError.value = e.message
123:     }
124:   }
125: }
126: </script>
127: 
128: <template>
129:   <main class="page">
130:     <div class="panel">
131:       <h2>Endpoints <span class="muted">(live from gofaxserver)</span></h2>
132:       <form class="inline" @submit.prevent="create">
133:         <div>
134:           <label>Scope type</label>
135:           <select v-model="form.type"><option value="tenant">tenant</option><option value="number">number</option><option value="global">global</option></select>
136:         </div>
137:         <div v-if="form.type !== 'global'">
138:           <label>Scope source</label>
139:           <select v-model="form.scope_source" @change="form.type_id = 0">
140:             <option value="portal">portal (orgs/numbers)</option>
141:             <option value="direct">direct (gofaxserver tenant)</option>
142:           </select>
143:         </div>
144:         <div v-if="form.type !== 'global'">
145:           <label>Target</label>
146:           <select v-model.number="form.type_id" required>
147:             <option :value="0" disabled>select…</option>
148:             <option v-for="o in scopeOptions" :key="o.id" :value="o.id">{{ o.label }}</option>
149:           </select>
150:         </div>
151:         <div>
152:           <label>Endpoint kind</label>
153:           <select v-model="form.endpoint_type"><option>gateway</option><option>webhook</option><option>email</option><option>portal</option></select>
154:         </div>
155:         <div v-if="form.endpoint_type === 'gateway' && form.type === 'number'">
156:           <label>Source</label>
157:           <select v-model="aliasGateway">
158:             <option value="">manual value…</option>
159:             <option v-for="n in gatewayNames" :key="n" :value="n">alias of provisioned: {{ n }}</option>
160:           </select>
161:         </div>
162:         <div v-if="!aliasMode"><label>Value</label><input v-model="form.endpoint" placeholder="gw_name:IP | https://… | a@b.c" required /></div>
163:         <div><label>Priority</label><input v-model.number="form.priority" /></div>
164:         <div style="align-self:center"><label style="font-size:13px;color:var(--text)"><input type="checkbox" v-model="form.bridge" /> bridge</label></div>
165:         <button :disabled="busy">{{ aliasMode ? 'Add alias endpoint' : 'Add endpoint' }}</button>
166:       </form>
167:       <p v-if="aliasMode" class="muted">
168:         Alias: the number routes to provisioned gateway <strong>{{ aliasGateway }}</strong> alongside its other
169:         endpoints (parallel per endpoint type) — no re-provisioning. Value is derived from the gateway and
170:         tracked automatically on gateway updates.
171:       </p>
172:       <p class="muted">Editing endpoints changes fax routing — prefer the CLI for carrier-level changes unless you know what you're doing.</p>
173:       <p v-if="createError" class="error" role="alert">{{ createError }}</p>
174:     </div>
175: 
176:     <div class="panel">
177:       <p v-if="pageError" class="error" role="alert">{{ pageError }}</p>
178:       <table>
179:         <thead>
180:           <tr><th>ID</th><th>Scope</th><th>Type ID</th><th>Kind</th><th>Value</th><th>Pri</th><th>Bridge</th><th></th></tr>
181:         </thead>
182:         <tbody>
183:           <tr v-for="ep in eps" :key="ep.id">
184:             <td>{{ ep.id }}</td>
185:             <td>{{ ep.type }}</td>
186:             <td>{{ ep.type_id }}</td>
187:             <td>{{ ep.endpoint_type }}</td>
188:             <td>
189:               {{ ep.endpoint }}
190:               <span v-if="managedBy[ep.id]" class="muted" :title="`Managed by gateway ${managedBy[ep.id]} — edit via the Gateways tab`">⚙ {{ managedBy[ep.id] }}</span>
191:               <span v-else-if="aliasOf[ep.id]" class="muted" :title="`Alias of provisioned gateway ${aliasOf[ep.id]} — value is gateway-derived and locked`">⚡ alias of {{ aliasOf[ep.id] }}</span>
192:             </td>
193:             <td>{{ ep.priority }}</td>
194:             <td>{{ ep.bridge ? 'yes' : '' }}</td>
195:             <td class="actions-cell">
196:               <template v-if="!managedBy[ep.id]">
197:                 <button class="secondary" @click="openEdit(ep)">Edit</button>
198:                 <button class="danger" @click="remove(ep)">Delete</button>
199:               </template>
200:               <span v-else class="muted">via Gateways</span>
201:             </td>
202:           </tr>
203:         </tbody>
204:       </table>
205:     </div>
206: 
207:     <Modal v-if="editFor" :title="`Edit endpoint #${editFor.id}`" @close="editFor = null">
208:       <p class="muted" style="margin-top:0">
209:         Scope <strong>{{ editFor.type }}<template v-if="editFor.type !== 'global'"> / #{{ editFor.type_id }}</template></strong> ·
210:         kind <strong>{{ editFor.endpoint_type }}</strong> — to change scope or kind, delete and re-add the endpoint.
211:       </p>
212:       <div class="field">
213:         <label>Value <span class="muted">(gw_name:IP · https://… · a@b.c)</span></label>
214:         <input v-model="epForm.endpoint" required :disabled="!!aliasOf[editFor.id]" />
215:         <p v-if="aliasOf[editFor.id]" class="muted" style="margin:4px 0 0">
216:           Alias of gateway {{ aliasOf[editFor.id] }} — the value is derived from the gateway and changes with it;
217:           only priority/bridge are editable here.
218:         </p>
219:       </div>
220:       <div class="field">
221:         <label>Priority <span class="muted">(lower = preferred; 666 = no inbound)</span></label>
222:         <input v-model.number="epForm.priority" type="number" />
223:       </div>
224:       <div class="field">
225:         <label style="font-size:13px; color:var(--text)"><input type="checkbox" v-model="epForm.bridge" /> bridge calls to this endpoint</label>
226:       </div>
227:       <p v-if="editError" class="error" role="alert">{{ editError }}</p>
228:       <template #footer>
229:         <button class="secondary" @click="editFor = null">Cancel</button>
230:         <button :disabled="!epForm.endpoint" @click="saveEdit">Save</button>
231:       </template>
232:     </Modal>
233:   </main>
234: </template>

(End of file - total 234 lines)
</content>
```

**Tool: read**

**Input:**
```json
{
  "filePath": "/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/web.go",
  "limit": 140
}
```

**Output:**
```
<path>/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/web.go</path>
<type>file</type>
<content>
1: // This file is part of gofaxserver - https://github.com/sagostin/gofaxserver
2: // Copyright (C) 2025-2026 Shaun Agostinho
3: //
4: // This program is free software; you can redistribute it and/or
5: // modify it under the terms of the GNU General Public License
6: // as published by the Free Software Foundation; version 2
7: // of the License.
8: //
9: // This program is distributed in the hope that it will be useful,
10: // but WITHOUT ANY WARRANTY; without even the implied warranty of
11: // MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
12: // GNU General Public License for more details.
13: //
14: // You should have received a copy of the GNU General Public License
15: // along with this program; if not, write to the Free Software
16: // Foundation, Inc., 51 Franklin Street, Fifth Floor, Boston, MA  02110-1301, USA.
17: 
18: package gofaxserver
19: 
20: import (
21: 	"crypto/subtle"
22: 	"encoding/base64"
23: 	"errors"
24: 	"fmt"
25: 	"github.com/google/uuid"
26: 	"github.com/kataras/iris/v12"
27: 	"github.com/sirupsen/logrus"
28: 	"gofaxserver/gofaxlib"
29: 	"gorm.io/gorm"
30: 	"io"
31: 	"net/http"
32: 	"path/filepath"
33: 	"strconv"
34: 	"strings"
35: 	"time"
36: )
37: 
38: // loadWebPaths sets up the HTTP routes for tenant user management.
39: func (s *Server) loadWebPaths(app *iris.Application) {
40: 	admin := app.Party("/admin", s.basicAuthMiddleware)
41: 	{
42: 		admin.Get("/reload", s.handleReloadData)
43: 		admin.Get("/faxes", s.handleFaxes)
44: 		admin.Get("/fax-results", s.handleListFaxResults)
45: 
46: 		// Read-only listing endpoints (for reconciliation by external tools).
47: 		admin.Get("/tenants", s.handleListTenants)
48: 		admin.Get("/numbers", s.handleListTenantNumbers)
49: 		admin.Get("/users", s.handleListTenantUsers)
50: 		admin.Get("/endpoints", s.handleListEndpoints)
51: 
52: 		// Tenant management endpoints.
53: 		admin.Post("/tenant", s.handleAddTenant)
54: 		admin.Put("/tenant/{id}", s.handleUpdateTenant)
55: 		admin.Delete("/tenant/{id}", s.handleDeleteTenant)
56: 
57: 		admin.Post("/fallback", s.handleFallbackNumber) // deprecated shim → creates a manual fax policy rule
58: 
59: 		// Fax policy rules (Postgres-backed T.38/ECM/V.17 policy engine;
60: 		// replaces the old mod_db softmodem fallback).
61: 		admin.Get("/fax-policies", s.handleListFaxPolicies)
62: 		admin.Post("/fax-policies", s.handleCreateFaxPolicyRule)
63: 		admin.Put("/fax-policies/{id}", s.handleUpdateFaxPolicyRule)
64: 		admin.Delete("/fax-policies/{id}", s.handleDeleteFaxPolicyRule)
65: 		admin.Post("/fax-policies/{id}/expire", s.handleExpireFaxPolicyRule)
66: 		admin.Get("/fax-policies/resolve", s.handleResolveFaxPolicy)
67: 		admin.Get("/fax-policies/pair-states", s.handleListFaxPairStates)
68: 		admin.Delete("/fax-policies/pair-states/{id}", s.handleDeleteFaxPairState)
69: 
70: 		// Tenant Numbers management.
71: 		admin.Post("/number", s.handleAddTenantNumber)
72: 		admin.Put("/number/{id}", s.handleUpdateTenantNumber)
73: 		admin.Delete("/number", s.handleDeleteTenantNumber)
74: 
75: 		// Endpoints management.
76: 		admin.Post("/endpoint", s.handleAddEndpoint)
77: 		admin.Put("/endpoint/{id}", s.handleUpdateEndpoint)
78: 		admin.Delete("/endpoint/{id}", s.handleDeleteEndpoint)
79: 
80: 		// FreeSWITCH gateway provisioning (templates + combined provision calls).
81: 		admin.Get("/gateway/templates", s.handleListGatewayTemplates)
82: 		admin.Post("/gateway/templates", s.handleCreateGatewayTemplate)
83: 		admin.Put("/gateway/templates/{id}", s.handleUpdateGatewayTemplate)
84: 		admin.Delete("/gateway/templates/{id}", s.handleDeleteGatewayTemplate)
85: 		admin.Get("/gateways", s.handleListGateways)
86: 		admin.Post("/gateways/adopt", s.handleAdoptGateway)
87: 		admin.Post("/gateways/from-endpoint", s.handleProvisionGatewayFromEndpoint)
88: 		admin.Delete("/gateways/unmanaged/{name}", s.handleDeleteUnmanagedGateway)
89: 		admin.Post("/gateway", s.handleProvisionGateway)
90: 		admin.Put("/gateway/{name}", s.handleUpdateGateway)
91: 		admin.Post("/gateway/{name}/endpoints", s.handleCreateGatewayAlias)
92: 		admin.Post("/gateway/{name}/repair", s.handleRepairGateway)
93: 		admin.Delete("/gateway/{name}", s.handleDeprovisionGateway)
94: 
95: 		// FreeSWITCH profile control (rescan is safe; restart drops calls).
96: 		admin.Post("/freeswitch/rescan", s.handleRescanFSProfile)
97: 		admin.Post("/freeswitch/profile/restart", s.handleRestartFSProfile)
98: 
99: 		// SIP brute-force sentry (dynamic IP banning).
100: 		admin.Get("/security/status", s.handleSecurityStatus)
101: 		admin.Get("/security/blocked-ips", s.handleListBlockedIPs)
102: 		admin.Post("/security/blocked-ips", s.handleBanIP)
103: 		admin.Delete("/security/blocked-ips/{ip}", s.handleUnbanIP)
104: 
105: 		// Dialplan rule management (active when dialplan.source = "db").
106: 		admin.Get("/dialplan", s.handleGetDialplan)
107: 		admin.Post("/dialplan/rules", s.handleCreateDialplanRule)
108: 		admin.Put("/dialplan/rules/{id}", s.handleUpdateDialplanRule)
109: 		admin.Delete("/dialplan/rules/{id}", s.handleDeleteDialplanRule)
110: 		admin.Post("/dialplan/rules/reorder", s.handleReorderDialplanRules)
111: 
112: 		admin.Post("/user", s.handleAddTenantUser)
113: 		admin.Put("/user/{id}", s.handleUpdateTenantUser)
114: 		admin.Delete("/user/{id}", s.handleDeleteTenantUser)
115: 	}
116: 
117: 	// Tenant-user self-service authentication endpoint (no middleware;
118: 	// the handler itself validates the Basic Auth credentials).
119: 	app.Post("/tenant/user/authenticate", s.handleAuthenticateTenantUser)
120: 
121: 	fax := app.Party("/fax", s.basicTenantUserAuthMiddleware)
122: 	{
123: 		fax.Post("/send", s.handleDocumentUpload)
124: 		// New endpoint to retrieve fax logs by job UUID.
125: 		fax.Get("/status", s.getFaxLogByUUID)
126: 	}
127: }
128: 
129: // -------------------------
130: // Tenant User Web Handlers
131: // -------------------------
132: 
133: // handleAuthenticateTenantUser authenticates a tenant user using Basic Auth.
134: // The credentials are expected to be in the Authorization header in the format "Basic username:password".
135: // On successful authentication, the handler returns a JSON with a success message, API key, user ID, and tenant ID.
136: func (s *Server) handleAuthenticateTenantUser(ctx iris.Context) {
137: 	const prefix = "Basic "
138: 	authHeader := ctx.GetHeader("Authorization")
139: 	if len(authHeader) < len(prefix) || authHeader[:len(prefix)] != prefix {
140: 		unauthorized(ctx, s, "Missing or invalid Authorization header")

(Showing lines 1-140 of 934. Use offset=141 to continue.)
</content>
```

---

## Assistant (Plan · MiniMax-M4 · 4.8s)

_Thinking:_

I now have a comprehensive picture. Let me check a few final things:
1. The `notify.go` email dispatch code — I want to see the exact email_report/email_full arms for reuse in an email endpoint worker.
2. `SendEmailWithAttachment` signature.
3. `tiffToPdf`.

Also I want to verify how `getEndpointsForNumber` handles priority ordering, and whether priority 666 semantics matter.

Let me also verify the `DeprovisionGateway` and `handleRescanFSProfile` — I have those.

Let me read notify.go around the email dispatch, and check the docs for DIRECT_TENANTS.md email endpoint note.

Actually I have enough from the explore agents. Let me read the key parts of notify.go for the email dispatch arms precisely, since the email endpoint worker will need to reuse them.

Let me also quickly confirm the queue's `processNotifyDestinationsAsync` signature and `recordNotifyDelivery`.

Let me read notify.go sections.

**Tool: read**

**Input:**
```json
{
  "filePath": "/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/notify.go",
  "offset": 640,
  "limit": 340
}
```

**Output:**
```
<path>/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/notify.go</path>
<type>file</type>
<content>
640: 	recipients := strings.FieldsFunc(dest, func(r rune) bool {
641: 		return r == ';' || r == ','
642: 	})
643: 	out := make([]string, 0, len(recipients))
644: 	for _, r := range recipients {
645: 		if r = strings.TrimSpace(r); r != "" {
646: 			out = append(out, r)
647: 		}
648: 	}
649: 	return out
650: }
651: 
652: // SendEmailWithAttachment sends an email with a plain text body and a file attachment via SMTP.
653: // If the SMTP username is empty, it sends the email without authentication.
654: // The "to" parameter can be a semicolon-separated list of email addresses.
655: // SendEmailWithAttachment sends an email with a plain text body and multiple file attachments via SMTP.
656: // If the SMTP username is empty, it sends the email without authentication.
657: // The "to" parameter can be a semicolon-separated list of email addresses.
658: func SendEmailWithAttachment(subject, to, body string, attachmentPaths []string) error {
659: 	// Create a MIME boundary.
660: 	boundary := "myBoundary123456789"
661: 
662: 	// Build the email message.
663: 	from := fmt.Sprintf("%s <%s>", gofaxlib.Config.SMTP.FromName, gofaxlib.Config.SMTP.FromAddress)
664: 	headers := map[string]string{
665: 		"From":         from,
666: 		"To":           to,
667: 		"Subject":      subject,
668: 		"MIME-Version": "1.0",
669: 		"Content-Type": fmt.Sprintf("multipart/mixed; boundary=%s", boundary),
670: 	}
671: 
672: 	var msg strings.Builder
673: 	for k, v := range headers {
674: 		msg.WriteString(fmt.Sprintf("%s: %s\r\n", k, v))
675: 	}
676: 	msg.WriteString("\r\n") // End headers
677: 
678: 	// Plain text part.
679: 	msg.WriteString(fmt.Sprintf("--%s\r\n", boundary))
680: 	msg.WriteString("Content-Type: text/plain; charset=\"utf-8\"\r\n")
681: 	msg.WriteString("Content-Transfer-Encoding: 7bit\r\n")
682: 	msg.WriteString("\r\n")
683: 	msg.WriteString(body + "\r\n")
684: 
685: 	// Process each attachment.
686: 	for _, attachmentPath := range attachmentPaths {
687: 		// Read the attachment file from disk.
688: 		attachmentBytes, err := os.ReadFile(attachmentPath)
689: 		if err != nil {
690: 			return fmt.Errorf("failed to read attachment %s: %w", attachmentPath, err)
691: 		}
692: 
693: 		// Encode the attachment in base64.
694: 		encodedAttachment := base64.StdEncoding.EncodeToString(attachmentBytes)
695: 
696: 		// Attachment part.
697: 		filename := filepath.Base(attachmentPath)
698: 		msg.WriteString(fmt.Sprintf("--%s\r\n", boundary))
699: 		msg.WriteString(fmt.Sprintf("Content-Type: application/octet-stream; name=\"%s\"\r\n", filename))
700: 		msg.WriteString("Content-Transfer-Encoding: base64\r\n")
701: 		msg.WriteString(fmt.Sprintf("Content-Disposition: attachment; filename=\"%s\"\r\n", filename))
702: 		msg.WriteString("\r\n")
703: 
704: 		const maxLineLen = 76
705: 		for i := 0; i < len(encodedAttachment); i += maxLineLen {
706: 			end := i + maxLineLen
707: 			if end > len(encodedAttachment) {
708: 				end = len(encodedAttachment)
709: 			}
710: 			msg.WriteString(encodedAttachment[i:end] + "\r\n")
711: 		}
712: 	}
713: 
714: 	// End boundary.
715: 	msg.WriteString(fmt.Sprintf("--%s--\r\n", boundary))
716: 
717: 	// Split the "to" field on semicolons or commas (legacy notify strings
718: 	// sometimes comma-separate recipients) and trim spaces. Empty tokens are
719: 	// dropped by FieldsFunc.
720: 	recipients := strings.FieldsFunc(to, func(r rune) bool {
721: 		return r == ';' || r == ','
722: 	})
723: 	for i, r := range recipients {
724: 		recipients[i] = strings.TrimSpace(r)
725: 	}
726: 
727: 	addr := fmt.Sprintf("%s:%d", gofaxlib.Config.SMTP.Host, gofaxlib.Config.SMTP.Port)
728: 	var auth smtp.Auth
729: 	if gofaxlib.Config.SMTP.Username != "" {
730: 		auth = smtp.PlainAuth("", gofaxlib.Config.SMTP.Username, gofaxlib.Config.SMTP.Password, gofaxlib.Config.SMTP.Host)
731: 	}
732: 
733: 	enc := strings.ToLower(gofaxlib.Config.SMTP.Encryption)
734: 	if enc == "tls" || enc == "ssl" {
735: 		tlsConfig := &tls.Config{
736: 			InsecureSkipVerify: false, // adjust if necessary
737: 			ServerName:         gofaxlib.Config.SMTP.Host,
738: 		}
739: 		conn, err := tls.Dial("tcp", addr, tlsConfig)
740: 		if err != nil {
741: 			return fmt.Errorf("failed to dial TLS: %w", err)
742: 		}
743: 		client, err := smtp.NewClient(conn, gofaxlib.Config.SMTP.Host)
744: 		if err != nil {
745: 			return fmt.Errorf("failed to create SMTP client: %w", err)
746: 		}
747: 		if auth != nil {
748: 			if err = client.Auth(auth); err != nil {
749: 				return fmt.Errorf("failed to authenticate: %w", err)
750: 			}
751: 		}
752: 		if err = client.Mail(gofaxlib.Config.SMTP.FromAddress); err != nil {
753: 			return err
754: 		}
755: 		// Add each recipient.
756: 		for _, r := range recipients {
757: 			if err = client.Rcpt(r); err != nil {
758: 				return err
759: 			}
760: 		}
761: 		w, err := client.Data()
762: 		if err != nil {
763: 			return err
764: 		}
765: 		_, err = w.Write([]byte(msg.String()))
766: 		if err != nil {
767: 			return err
768: 		}
769: 		if err = w.Close(); err != nil {
770: 			return err
771: 		}
772: 		client.Quit()
773: 	} else {
774: 		if err := smtp.SendMail(addr, auth, gofaxlib.Config.SMTP.FromAddress, recipients, []byte(msg.String())); err != nil {
775: 			return fmt.Errorf("failed to send email: %w", err)
776: 		}
777: 	}
778: 	return nil
779: }
780: 
781: // recordNotifyDelivery persists one notify dispatch outcome as a "notify" leg
782: // in fax_job_results, so notification deliveries (email, webhook, portal push)
783: // are visible alongside the job's call legs in the all-jobs view. Notify legs
784: // never decide the job's outcome: deriveGroup and the /admin/fax-results
785: // success filter exclude them, and the portal poller skips result_type
786: // "notify" rows. outcome is "sent", "failed", or "skipped"; detail carries the
787: // human-readable destination + result (e.g. "email_report -> ops@x: sent").
788: func (q *Queue) recordNotifyDelivery(f *FaxJob, dest NotifyDestination, outcome, detail string, start time.Time) {
789: 	if f == nil {
790: 		return
791: 	}
792: 	end := time.Now()
793: 	record := FaxJobResult{
794: 		SrcTenantID:    f.SrcTenantID,
795: 		DstTenantID:    f.DstTenantID,
796: 		JobUUID:        f.UUID,
797: 		CallUUID:       f.UUID, // no call of its own; correlate by job
798: 		CalleeNumber:   f.CalleeNumber,
799: 		CallerIdNumber: f.CallerIdNumber,
800: 		CallerIdName:   f.CallerIdName,
801: 		FileName:       f.FileName,
802: 		IsBridge:       f.IsBridge,
803: 		ResultType:     "notify",
804: 		EndpointType:   dest.Type,
805: 		Status:         outcome,
806: 		Success:        outcome == "sent",
807: 		ResultText:     detail,
808: 		StartTs:        &start,
809: 		EndTs:          &end,
810: 		CreatedAt:      end,
811: 	}
812: 	if err := q.server.DB.Create(&record).Error; err != nil {
813: 		q.server.LogManager.SendLog(q.server.LogManager.BuildLog(
814: 			"Notify",
815: 			fmt.Sprintf("failed to persist notify delivery leg: %v", err),
816: 			logrus.ErrorLevel,
817: 			map[string]interface{}{"uuid": f.UUID.String(), "type": dest.Type},
818: 		))
819: 	}
820: }
821: 
822: // processNotifyDestinationsAsync processes each NotifyDestination concurrently.
823: func (q *Queue) processNotifyDestinationsAsync(nFR NotifyFaxResults, destinations []NotifyDestination, firstPageTiffPDF string) {
824: 	var notifyWg sync.WaitGroup
825: 
826: 	// Log the start of notify processing with destination summary
827: 	destTypes := make(map[string]int)
828: 	for _, d := range destinations {
829: 		destTypes[d.Type]++
830: 	}
831: 	q.server.LogManager.SendLog(q.server.LogManager.BuildLog(
832: 		"Notify",
833: 		"starting notify dispatch",
834: 		logrus.InfoLevel,
835: 		map[string]interface{}{
836: 			"uuid":              nFR.FaxJob.UUID.String(),
837: 			"destination_count": len(destinations),
838: 			"destination_types": destTypes,
839: 		},
840: 	))
841: 
842: 	if len(destinations) == 0 {
843: 		q.server.LogManager.SendLog(q.server.LogManager.BuildLog(
844: 			"Notify",
845: 			"no notify destinations configured, skipping",
846: 			logrus.DebugLevel,
847: 			map[string]interface{}{"uuid": nFR.FaxJob.UUID.String()},
848: 		))
849: 		return
850: 	}
851: 
852: 	faxReport, err := nFR.GenerateFaxResultsPDF()
853: 	if err != nil {
854: 		q.server.LogManager.SendLog(q.server.LogManager.BuildLog(
855: 			"Notify",
856: 			"failed to save fax result report",
857: 			logrus.ErrorLevel,
858: 			map[string]interface{}{"uuid": nFR.FaxJob.UUID.String(), "pdf_path": faxReport, "error": err.Error()},
859: 		))
860: 		return
861: 	}
862: 
863: 	for _, nD := range destinations {
864: 		// Capture the loop variable.
865: 		dest := nD
866: 		notifyWg.Add(1)
867: 		go func() {
868: 			defer notifyWg.Done()
869: 
870: 			// Every terminal path through the switch sets outcome/detail;
871: 			// the deferred record persists the dispatch as a "notify" leg so
872: 			// deliveries are visible with the job in the all-jobs view.
873: 			dispatchStart := time.Now()
874: 			outcome, detail := "skipped", fmt.Sprintf("%s -> %s: no dispatch performed", dest.Type, dest.Destination)
875: 			defer func() {
876: 				q.recordNotifyDelivery(nFR.FaxJob, dest, outcome, detail, dispatchStart)
877: 			}()
878: 
879: 			// Process each destination based on its type.
880: 			switch dest.Type {
881: 			case "email", "email_report":
882: 				// "email" is the legacy alias for email_report (normally
883: 				// normalized at parse time; kept here for robustness).
884: 				subject, body := nFR.emailSubjectBody("email_report")
885: 				if err := SendEmailWithAttachment(subject, dest.Destination, body, []string{faxReport}); err != nil {
886: 					outcome = "failed"
887: 					detail = fmt.Sprintf("email_report -> %s: %v", dest.Destination, err)
888: 					q.server.LogManager.SendLog(q.server.LogManager.BuildLog(
889: 						"Notify",
890: 						fmt.Sprintf("failed to send email to %s: %v", dest.Destination, err),
891: 						logrus.ErrorLevel,
892: 						map[string]interface{}{"uuid": nFR.FaxJob.UUID.String()},
893: 					))
894: 				} else {
895: 					outcome = "sent"
896: 					detail = fmt.Sprintf("email_report -> %s: sent", dest.Destination)
897: 					q.server.LogManager.SendLog(q.server.LogManager.BuildLog(
898: 						"Notify",
899: 						"email_report sent successfully",
900: 						logrus.InfoLevel,
901: 						map[string]interface{}{
902: 							"uuid":        nFR.FaxJob.UUID.String(),
903: 							"destination": dest.Destination,
904: 							"type":        "email_report",
905: 						},
906: 					))
907: 				}
908: 			case "email_full", "email_full_failure":
909: 				if dest.Type == "email_full_failure" {
910: 					if !nFR.AllAttemptsFailed {
911: 						detail = fmt.Sprintf("email_full_failure -> %s: skipped, not all attempts failed", dest.Destination)
912: 						q.server.LogManager.SendLog(q.server.LogManager.BuildLog(
913: 							"Notify",
914: 							"skipping email_full_failure: not all attempts failed",
915: 							logrus.InfoLevel,
916: 							map[string]interface{}{"uuid": nFR.FaxJob.UUID.String()},
917: 						))
918: 						break
919: 					}
920: 				}
921: 
922: 				subject, body := nFR.emailSubjectBody(dest.Type)
923: 
924: 				attachments := []string{faxReport}
925: 				pdf, err := tiffToPdf(nFR.FaxJob.FileName)
926: 				if err != nil {
927: 					// Report-only fallback: a conversion failure (e.g. a
928: 					// partial TIFF from a failed reception, or a missing
929: 					// file for a bridged call) must not kill the
930: 					// notification entirely.
931: 					q.server.LogManager.SendLog(q.server.LogManager.BuildLog(
932: 						"Notify",
933: 						fmt.Sprintf("failed to convert tiff to pdf; sending report-only email: %v", err),
934: 						logrus.ErrorLevel,
935: 						map[string]interface{}{"uuid": nFR.FaxJob.UUID.String(), "file": nFR.FaxJob.FileName},
936: 					))
937: 				} else {
938: 					attachments = append(attachments, pdf)
939: 					defer func(name string) {
940: 						if err := os.Remove(name); err != nil {
941: 							q.server.LogManager.SendLog(q.server.LogManager.BuildLog(
942: 								"Notify",
943: 								fmt.Sprintf("failed to remove full fax file: %s", name),
944: 								logrus.ErrorLevel,
945: 								map[string]interface{}{"uuid": nFR.FaxJob.UUID.String()},
946: 							))
947: 						}
948: 					}(pdf)
949: 				}
950: 
951: 				if err := SendEmailWithAttachment(subject, dest.Destination, body, attachments); err != nil {
952: 					outcome = "failed"
953: 					detail = fmt.Sprintf("%s -> %s: %v", dest.Type, dest.Destination, err)
954: 					q.server.LogManager.SendLog(q.server.LogManager.BuildLog(
955: 						"Notify",
956: 						fmt.Sprintf("failed to send email to %s: %v", dest.Destination, err),
957: 						logrus.ErrorLevel,
958: 						map[string]interface{}{"uuid": nFR.FaxJob.UUID.String()},
959: 					))
960: 				} else {
961: 					outcome = "sent"
962: 					detail = fmt.Sprintf("%s -> %s: sent", dest.Type, dest.Destination)
963: 					q.server.LogManager.SendLog(q.server.LogManager.BuildLog(
964: 						"Notify",
965: 						"email_full sent successfully",
966: 						logrus.InfoLevel,
967: 						map[string]interface{}{
968: 							"uuid":        nFR.FaxJob.UUID.String(),
969: 							"destination": dest.Destination,
970: 							"type":        dest.Type,
971: 						},
972: 					))
973: 				}
974: 			case "webhook":
975: 				// Read the fax file from disk.
976: 				fileBytes, err := os.ReadFile(faxReport)
977: 				if err != nil {
978: 					outcome = "failed"
979: 					detail = fmt.Sprintf("webhook -> %s: failed to read fax file: %v", dest.Destination, err)

(Showing lines 640-979 of 1381. Use offset=980 to continue.)
</content>
```

**Tool: read**

**Input:**
```json
{
  "filePath": "/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/notify.go",
  "offset": 140,
  "limit": 260
}
```

**Output:**
```
<path>/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/notify.go</path>
<type>file</type>
<content>
140: // an inbound reception or a bridged call). It mirrors the direction phrasing
141: // in emailSubjectBody.
142: func jobIsOutboundSend(j *FaxJob) bool {
143: 	return !j.IsBridge && j.SourceInfo.SourceType != "gateway"
144: }
145: 
146: // pagesSummary renders page counts for subjects/bodies. showTotal controls
147: // whether the "transferred/total" ratio is meaningful: for OUTBOUND sends the
148: // total is authoritative (the intake TIFF page count and SpanDSP's
149: // Fax-Document-Total-Pages both describe our own file), so the ratio answers
150: // "did every page cross before the call terminated?" — including the "failed
151: // but transferred == total" partial-success case. For INBOUND receptions the
152: // sender never announces a page count (T.30 has no such signal) and SpanDSP's
153: // total is merely the count of pages written locally, so a ratio would fake
154: // completeness (a 3-of-10 partial receive would render "3/3"); only the bare
155: // received count is shown.
156: func pagesSummary(transferred, total uint, showTotal bool) string {
157: 	if showTotal && total > 0 {
158: 		if transferred == 1 && total == 1 {
159: 			return "1/1 page"
160: 		}
161: 		return fmt.Sprintf("%d/%d pages", transferred, total)
162: 	}
163: 	if transferred == 1 {
164: 		return "1 page"
165: 	}
166: 	return fmt.Sprintf("%d pages", transferred)
167: }
168: 
169: // pagesSummaryPlain renders the bare "transferred/total" ratio (no unit) for
170: // aligned body fields, falling back to the transferred count alone. showTotal
171: // carries the same direction semantics as pagesSummary.
172: func pagesSummaryPlain(transferred, total uint, showTotal bool) string {
173: 	if showTotal && total > 0 {
174: 		return fmt.Sprintf("%d/%d", transferred, total)
175: 	}
176: 	return fmt.Sprintf("%d", transferred)
177: }
178: 
179: // emailSubjectBody builds a human-readable subject and plain-text body for
180: // fax notification emails from the collapsed job outcome, so recipients can
181: // see the result (direction, parties, pages, status, cause) without opening
182: // the attached report. kind tailors the attachment note ("email_report" vs
183: // the "email_full*" types which also attach the original fax).
184: func (nfr *NotifyFaxResults) emailSubjectBody(kind string) (subject, body string) {
185: 	p := nfr.buildPortalStatusPayload()
186: 	j := nfr.FaxJob
187: 
188: 	// Direction and remote party. Reception/bridge results come from the
189: 	// pre-queue call; outbound jobs are submitted via the API/portal.
190: 	var phrase, direction string
191: 	switch {
192: 	case j.IsBridge:
193: 		direction = "Bridged"
194: 		phrase = fmt.Sprintf("Bridged fax %s → %s", j.CallerIdNumber, j.CalleeNumber)
195: 	case j.SourceInfo.SourceType == "gateway":
196: 		direction = "Received"
197: 		phrase = fmt.Sprintf("Fax from %s", j.CallerIdNumber)
198: 	default:
199: 		direction = "Sent"
200: 		phrase = fmt.Sprintf("Fax to %s", j.CalleeNumber)
201: 	}
202: 
203: 	pages := pagesSummary(p.TransferredPages, p.TotalPages, jobIsOutboundSend(j))
204: 
205: 	if p.Success {
206: 		subject = fmt.Sprintf("%s succeeded (%s)", phrase, pages)
207: 	} else {
208: 		cause := p.HangupCause
209: 		if cause == "" {
210: 			cause = p.ResultText
211: 		}
212: 		if cause == "" {
213: 			cause = "unknown error"
214: 		}
215: 		subject = fmt.Sprintf("%s FAILED (%s)", phrase, cause)
216: 	}
217: 
218: 	status := "SUCCESS"
219: 	if !p.Success {
220: 		status = "FAILED"
221: 	}
222: 
223: 	from := j.CallerIdNumber
224: 	if j.CallerIdName != "" {
225: 		from = fmt.Sprintf("%s (%s)", j.CallerIdNumber, j.CallerIdName)
226: 	}
227: 
228: 	var b strings.Builder
229: 	fmt.Fprintf(&b, "%s\n\n", subject)
230: 	fmt.Fprintf(&b, "Status:    %s\n", status)
231: 	fmt.Fprintf(&b, "Direction: %s\n", direction)
232: 	fmt.Fprintf(&b, "From:      %s\n", from)
233: 	fmt.Fprintf(&b, "To:        %s\n", j.CalleeNumber)
234: 	fmt.Fprintf(&b, "Pages:     %s\n", pagesSummaryPlain(p.TransferredPages, p.TotalPages, jobIsOutboundSend(j)))
235: 	fmt.Fprintf(&b, "Attempts:  %d\n", p.Attempts)
236: 	if p.ResultText != "" {
237: 		fmt.Fprintf(&b, "Result:    %s\n", p.ResultText)
238: 	}
239: 	if p.HangupCause != "" {
240: 		fmt.Fprintf(&b, "Cause:     %s\n", p.HangupCause)
241: 	}
242: 	if !p.StartTs.IsZero() {
243: 		fmt.Fprintf(&b, "Started:   %s\n", p.StartTs.Format("2006-01-02 15:04:05 MST"))
244: 	}
245: 	if !p.EndTs.IsZero() {
246: 		fmt.Fprintf(&b, "Completed: %s\n", p.EndTs.Format("2006-01-02 15:04:05 MST"))
247: 	}
248: 	fmt.Fprintf(&b, "Job UUID:  %s\n", p.UUID)
249: 	if kind == "email_full" || kind == "email_full_failure" {
250: 		b.WriteString("\nThe detailed fax report and the original fax are attached.\n")
251: 	} else {
252: 		b.WriteString("\nThe detailed fax report is attached.\n")
253: 	}
254: 	return subject, b.String()
255: }
256: 
257: func (nfr *NotifyFaxResults) GenerateFaxResultsPDF() (string, error) {
258: 	// Construct output path using the FaxJob UUID.
259: 	outputPath := filepath.Join(gofaxlib.Config.Faxing.TempDir, fmt.Sprintf("notify_%s.pdf", nfr.FaxJob.UUID.String()))
260: 
261: 	// Create a new A4 portrait PDF document.
262: 	pdf := fpdf.New("P", "mm", "A4", "")
263: 	pdf.AddPage()
264: 
265: 	// Title and header.
266: 	pdf.SetFont("Arial", "B", 16)
267: 	pdf.CellFormat(190, 10, "Fax Results Report", "", 1, "C", false, 0, "")
268: 	pdf.SetFont("Arial", "", 8)
269: 	pdf.CellFormat(190, 8, "ID: "+nfr.FaxJob.UUID.String(), "", 1, "C", false, 0, "")
270: 	pdf.SetFont("Arial", "", 10)
271: 	pdf.CellFormat(190, 8, "Caller: "+nfr.FaxJob.CallerIdNumber, "", 1, "C", false, 0, "")
272: 	pdf.CellFormat(190, 8, "Callee: "+nfr.FaxJob.CalleeNumber, "", 1, "C", false, 0, "")
273: 	pdf.CellFormat(190, 8, "Timestamp (received): "+nfr.FaxJob.SourceInfo.Timestamp.Format("2006-01-02 15:04:05"), "", 1, "C", false, 0, "")
274: 	pdf.Ln(4)
275: 
276: 	// Define a map of column headers to their widths.
277: 	columns := map[string]float64{
278: 		"Call ID":   45,
279: 		"Message":   38,
280: 		"Timestamp": 45,
281: 		"Status":    40,
282: 		"Pages":     22,
283: 	}
284: 	// Define the desired order of the columns.
285: 	order := []string{"Call ID", "Timestamp", "Status", "Pages", "Message"}
286: 
287: 	// Draw the table header.
288: 	pdf.SetFont("Arial", "B", 12)
289: 	for _, colName := range order {
290: 		width := columns[colName]
291: 		pdf.CellFormat(width, 10, fitText(pdf, colName, width), "1", 0, "C", false, 0, "")
292: 	}
293: 	pdf.Ln(-1)
294: 
295: 	var keys []string
296: 	for k := range nfr.Results {
297: 		keys = append(keys, k)
298: 	}
299: 	sort.Slice(keys, func(i, j int) bool {
300: 		jobI := nfr.Results[keys[i]]
301: 		jobJ := nfr.Results[keys[j]]
302: 		if jobI.Result == nil || jobJ.Result == nil {
303: 			return keys[i] < keys[j]
304: 		}
305: 		return jobI.Result.EndTs.Before(jobJ.Result.EndTs)
306: 	})
307: 
308: 	// Draw table rows.
309: 	pdf.SetFont("Arial", "", 12)
310: 	// The transferred/total ratio is only meaningful for outbound sends — see
311: 	// pagesSummary. Inbound reception/bridge rows show the bare received
312: 	// count; a ratio there would fake completeness.
313: 	showTotal := jobIsOutboundSend(nfr.FaxJob)
314: 	for _, key := range keys {
315: 		faxJob := nfr.Results[key]
316: 
317: 		/*marshal, err := json.Marshal(faxJob)
318: 		if err != nil {
319: 			return "", err
320: 		}
321: 		fmt.Println(string(marshal))*/
322: 
323: 		// For Call ID, display only the last segment of the UUID.
324: 		callIDFull := faxJob.CallUUID.String()
325: 		parts := strings.Split(callIDFull, "-")
326: 		shortCallID := parts[len(parts)-1]
327: 
328: 		// Format timestamp; fall back to job status when no result exists.
329: 		// (Notify-only jobs — failed receptions, bridged calls — always have
330: 		// a result, but endpoint-less jobs must never panic here.)
331: 		timestamp := ""
332: 		resultText := faxJob.Status
333: 		success := "failed"
334: 		pages := ""
335: 		if faxJob.Result != nil {
336: 			timestamp = faxJob.Result.EndTs.Format("2006-01-02 15:04:05")
337: 			if faxJob.Result.ResultText != "" {
338: 				resultText = faxJob.Result.ResultText
339: 			} else if faxJob.Result.HangupCause != "" {
340: 				// Failed receptions often carry only a hangup cause.
341: 				resultText = faxJob.Result.HangupCause
342: 			}
343: 			if faxJob.Result.Success {
344: 				success = "success"
345: 			}
346: 			// transferred/total when known — surfaces the "failed but every
347: 			// page crossed" case directly on the report (outbound only).
348: 			if faxJob.Result.TransferredPages > 0 || (showTotal && faxJob.Result.TotalPages > 0) {
349: 				pages = pagesSummaryPlain(faxJob.Result.TransferredPages, faxJob.Result.TotalPages, showTotal)
350: 			}
351: 		}
352: 
353: 		// Endpoint type is best-effort: notify-only jobs carry no endpoints.
354: 		endpointType := "fax"
355: 		if len(faxJob.Endpoints) > 0 && faxJob.Endpoints[0] != nil {
356: 			endpointType = faxJob.Endpoints[0].EndpointType
357: 		}
358: 
359: 		// Create a row data map.
360: 		rowData := map[string]string{
361: 			"Call ID":   shortCallID,
362: 			"Timestamp": timestamp,
363: 			"Status":    success + " (" + endpointType + ")",
364: 			"Pages":     pages,
365: 			"Message":   resultText,
366: 		}
367: 
368: 		// Draw each cell in order.
369: 		for _, colName := range order {
370: 			width := columns[colName]
371: 			cellText := fitText(pdf, rowData[colName], width)
372: 			pdf.CellFormat(width, 10, cellText, "1", 0, "C", false, 0, "")
373: 		}
374: 		pdf.Ln(-1)
375: 	}
376: 
377: 	// Output the PDF file.
378: 	err := pdf.OutputFileAndClose(outputPath)
379: 	return outputPath, err
380: }
381: 
382: // fitText ensures that the given text fits within the specified width.
383: // If the text is too long, it truncates it and appends an ellipsis.
384: func fitText(pdf *fpdf.Fpdf, text string, width float64) string {
385: 	if pdf.GetStringWidth(text) <= width {
386: 		return text
387: 	}
388: 	ellipsis := "..."
389: 	for pdf.GetStringWidth(text+ellipsis) > width && len(text) > 0 {
390: 		text = text[:len(text)-1]
391: 	}
392: 	return text + ellipsis
393: }
394: 
395: // processNotifyDestinations resolves the notify destinations for a completed
396: // fax job. Number-level and tenant-level notify strings are MERGED (both
397: // fire) for the source side (sender receipts) and the destination side
398: // (recipient receipts), with duplicates removed by type+destination. Two
399: // post-merge filters then apply: recipients covered by an email_full

(Showing lines 140-399 of 1381. Use offset=400 to continue.)
</content>
```

---

## Assistant (Plan · MiniMax-M4 · 44.2s)

_Thinking:_

I have a complete picture now. Let me check a couple final things:
1. The `docs/DIRECT_TENANTS.md` note about email endpoints (to confirm docs contradiction).
2. Portal `handlers_admin.go` endpoint validation & `validateEndpoint`.
3. The `GatewaysView.vue` rescan/restart actions.

Actually I have enough. Let me now check whether there's an existing plan/spec doc in the repo I should be aware of, and check git status/branch for context.

Let me also verify the portal's endpoint handler validation and whether there's an "endpoint kind" restriction I need to know for the email endpoint. I already have `validEndpointKinds = {gateway, webhook, email, portal}`.

Let me check the git log/branch quickly and see if there's an existing plan doc.

Now, key design questions I should clarify with the user before finalizing the plan. Let me think about what's ambiguous:

### Feature 1: "email" endpoint type
Requirements:
- Functions similar to notify email rule
- Dedicated failover points / catch-all based on priority
- Appended to fax log / trace breakdown in portal

Design questions:
1. **What does the email endpoint attach?** Notify email rules come in 3 flavors: `email_report` (report PDF only), `email_full` (report + fax PDF), `email_full_failure` (full, only on failure). For an *endpoint*, the natural semantics is "deliver the fax" — i.e. `email_full` behavior (report + full fax PDF). But should we support sub-flavors? Options:
    - Single behavior: always attach report + full fax PDF (delivery semantics).
    - Sub-flavor via endpoint value prefix or a new column.

2. **Failover/catch-all semantics**: The queue already groups by `EndpointType` then `Priority`, running each type's priorities in ascending order, escalating on failure, and `break prioLoop` on success. Note: each endpoint *type* runs in its own goroutine in parallel. So an `email` endpoint type would run in parallel with gateway/webhook. That's important: "dedicated failover points / catch all based on priority" — should email be:
    - (a) Just another endpoint type running in parallel per type (current queue semantics) — priority ordering within email group only.
    - (b) A true **catch-all** that only fires when all other types fail (i.e. serialized after gateway/webhook).

   This is a key design decision. The current architecture is per-type-parallel, per-priority-serial. A "catch-all" would need cross-type ordering. Given the user says "dedicated failover points / catch all based on priority", I think they want email endpoints to participate in a *global* priority order so a high-priority (low number) email can be primary and a low-priority (high number) email acts as catch-all when gateways fail.

   I should ask.

3. **Should email endpoints respect priority 666** (no inbound)? `getEndpointsForNumber` filters 666. Probably yes, consistent.

4. **Leg classification**: `classifyFaxResult` → `default: resultType = "delivery"` for email. So an email endpoint delivery leg would be `result_type=delivery`, `endpoint_type=email`. That already flows into the portal trace (FaxLegList shows `endpoint_type` in summary + detail grid). Need to confirm:
    - `web_faxresults.go` `faxResultTypes` already includes `delivery`. Good.
    - Portal `FaxResultRow` includes `endpoint_type`. Good.
    - `deriveGroup` treats delivery legs as non-primary. Good — an email delivery leg won't override the call outcome.
    - But: `Attempts` counts max attempt_number over transmission|delivery. Email endpoint legs would inflate attempts. Hmm — that's existing behavior for webhook too.

   So actually the "appended to fax log / trace breakdown" mostly works already via `delivery` + `endpoint_type=email`. But there are gaps:
    - `FaxLegList.summary()` shows `endpoint email` only when no gateway. Fine.
    - No badge color for `endpoint_type`; there IS a `.badge.delivery`. Fine.
    - **Missing**: `endpoint_id` is not in `FaxResultRow`, so you can't tell *which* email endpoint. And `endpoints` JSON isn't exposed. So the trace can't show the recipient address. Need to add `endpoint_id` + maybe a redacted endpoint value to the portal DTO.

   Also `storeQueueFaxResult` sets `Endpoints` as JSON-encoded endpoints slice — that includes the email address. Need to consider PII exposure in portal.

5. **Where does the report PDF come from for an email endpoint?** The notify tail generates `notify_<uuid>.pdf` via `GenerateFaxResultsPDF()`. But endpoint delivery happens *before* the notify tail (in the endpoint worker phase). So an email endpoint worker would need its own report generation, OR run after. Design decision: email endpoint worker generates its own results PDF from the current `notifyFaxResults` snapshot (which is being built concurrently...). Actually `notifyFaxResults.Results` is populated via `sendResult` during endpoint delivery. So an email endpoint worker running in parallel with gateway workers would see a partial results set.

   This is a real ordering problem. Options:
    - (a) Email endpoint worker generates a *delivery-scoped* report (its own attempt only) — simple but less useful.
    - (b) Make email endpoints run in a **second phase** after all other endpoint types complete, so the report includes all legs. This aligns with "catch-all" semantics AND solves the report problem.
    - (c) Email endpoint attaches only the fax PDF (no report) — the report is what notify rules produce.

   I think (b) is cleanest and matches "catch all / failover". Let me propose it but ask.

### Feature 2: Drain calls
Requirements: block any new calls while current ones complete, for maintenance.

Key facts:
- `FaxTracker.ActiveCount()` under-reports: inbound calls are only `Begin`n AFTER the blocking `answer`/`rxfax`/`bridge` sequence (freeswitch_inbound.go:544). So during a whole inbound reception the job isn't tracked. Need to fix: register a "call in flight" counter at handler entry (or right after ACL pass), independent of FaxTracker.
- `router.go:211-225` drops jobs without `Complete` → `running` leaks.
- Outbound submission: `POST /fax/send` → `handleDocumentUpload`. Need a gate.
- Inbound: gate between ACL pass (line 263) and `answer` (490)/`bridge` (394/407) — respond 503 (SIP) and exit.
- Queue retry/backoff: `retryWithBackoff` sleeps — during drain, should we let retries continue? Probably yes (they're "current calls"), but a job in WAITING phase that hasn't dialed yet is arguably "new call". Decision needed.
- `SendFax` cannot be cancelled.
- No graceful shutdown exists (`os.Exit(0)` after 3s sleep; signal handler unreachable because `Listen` blocks).
- Queue has unbounded goroutines.

Design:
- New `DrainState` on Server: atomic bool + in-flight call counter + `drainedAt`.
- New admin endpoints: `POST /admin/drain` (enable), `POST /admin/drain/release` (disable), `GET /admin/drain/status`.
- Inbound gate in `freeswitch_inbound.go` after ACL: if draining → `exec("respond", "503", true)` + exit.
- Outbound gate in `handleDocumentUpload` → 503. And in `queue.go` before each `SendFax` attempt? Or only at submission?
- In-flight counting: need a counter incremented at inbound handler entry (post-ACL) and at each `SendFax`, decremented on exit. Plus a condition variable / channel to signal "drained".
- Portal: surface drain state + toggle in admin UI, and show it in Active Faxes view.

Questions to ask:
1. Should drain also block **outbound submissions** (portal/API sends), or only inbound calls?
2. Should drain block **retries** of already-queued jobs (i.e. a job in backoff that hasn't dialed yet)?
3. Should drain be **global** or **per-gateway / per-tenant**?
4. What SIP response for inbound during drain? 503 Service Unavailable is standard. Or should we not answer at all / let it ring?
5. Should there be an auto-timeout / forced release?

### Feature 3: Reprovision bug — routing/processing rule not refreshed in memory
Findings:
- `DeprovisionGateway` retains the endpoint row and does NOT call `loadEndpoints()`.
- `handleRescanFSProfile` only does FreeSWITCH reload — no `loadEndpoints()`.
- `ProvisionGatewayFromEndpoint` does NOT call `loadEndpoints()` and does NOT rewrite `ep.Endpoint`.
- `handleUpdateEndpoint` DOES call `loadEndpoints()` — but `updateEndpoint` has bugs:
    - `removeEndpoint` early-returns for tenant/number, leaving stale `s.Endpoints["type/OLD_VALUE"]` keys.
    - `updateEndpoint`/`addEndpointToDB`/`addEndpoint` never touch `GatewayEndpointsACL` / `GatewayACLResolved`.
    - `ReloadData` ordering: `loadEndpoints()` before `reloadTenantsAndNumbers()` → number-scoped endpoints for newly-added numbers silently dropped.
    - Race windows: unlocked reads of `s.Endpoints` (`getEndpointByName`) and `s.UpstreamFsGateways`.
    - `loadEndpoints` has a window where ACL is new but resolved is old.
- So if the user's flow is: deprovision → rescan → edit endpoint → reprovision, the `PUT /admin/endpoint/{id}` DOES call `loadEndpoints()`. So why would routing be stale?

Hmm. Let me think about what "processing rule stored in memory" could be. Candidates:
1. **FreeSWITCH side**: `reloadxml` + `sofia profile fax rescan`. A known FreeSWITCH issue: `sofia profile <p> rescan` does NOT re-read profile `<settings>`, and for **gateway changes to an existing gateway** rescan can be unreliable — `sofia killgw` + rescan is needed. Also: if the gateway XML file is rewritten with the **same name**, rescan may not pick up param changes reliably. The user says "i need to restart the profile" — that's exactly the symptom of `rescan` not picking up changes, requiring `sofia profile fax restart`.

   Actually — important: the user says deprovision → rescan → edit endpoint → reprovision. Deprovision does `killgw` + reload. Reprovision writes the file + `reloadxml` + `rescan`. If `rescan` alone doesn't fully re-register, `sofia profile fax restart` is the fix. This is a known FreeSWITCH behavior: `rescan` re-reads gateway configs but **existing registrations/calls** and some cached state persist; `restart` fully tears down.

2. **gofaxserver side**:
    - `ProvisionGatewayFromEndpoint` doesn't call `loadEndpoints()` — so if the endpoint value changed (edited in step 3), and step 3's `loadEndpoints()` failed or was skipped... but step 3 does call it.
    - **BUT**: If the user edits the endpoint via the **portal**, does the portal call gofaxserver's `PUT /admin/endpoint/{id}`? Let me verify. Portal `adminUpdateEndpoint` → `fsclient`. Need to check whether it hits the same handler. Likely yes.
    - **`s.GatewayACLResolved`**: if endpoint value is `name:hostname`, `loadEndpoints` re-resolves. If it fails, fail-closed.
    - **`ReloadData` ordering bug** is real: if a number was added and endpoints loaded before tenant numbers reload, number endpoints are dropped. In the reprovision flow, if the endpoint is number-scoped and the number is new... plausible.
    - **The stale `s.Endpoints` key bug** in `removeEndpoint` — after `updateEndpoint`, the old key `type/oldvalue` remains in `s.Endpoints`. `getEndpointByName` iterates `s.Endpoints` and does `strings.Contains(epName, name)` — a stale entry could match. But `loadEndpoints()` right after rebuilds `s.Endpoints` fresh, so it's cleaned... unless `loadEndpoints` fails.
    - **Actually the biggest one**: `getEndpointByName` and `router.go`/`freeswitch_inbound.go` read `s.UpstreamFsGateways` and `s.Endpoints` **without locks** while `loadEndpoints` replaces them → data race, and `go test -race` would flag. Not the user's symptom though.
    - **`UpdateGateway` doesn't roll back the XML file on reload failure** — leaves disk/FS out of sync.
    - **Deprovision retains endpoint → ACL stays open** for a gateway FS no longer has.

3. **The "processing rule" phrase** — could also refer to **fax policy rules** (`s.faxPolicies`) or **dialplan** (`s.dialplan`). Neither is touched by gateway ops. `reloadDialplan()` is a no-op unless `dialplan.source == "db"`. If the user changed dialplan rules, they'd need `/admin/reload`.

Given ambiguity, I should ask the user to pin down the symptom precisely:
- Which direction fails (inbound from the gateway? outbound to it?)
- What exactly is stale (ACL rejection? routing to wrong endpoint? gateway not registered in FS?)
- Is it the endpoint value (name:IP) that they edit?

Actually, let me reconsider: they say "deprovisioning, rescanning, editing the endpoint and reprovisioning does not refresh the routing / processing rule that seems to be stored in memory fully where i need to restart the profile".

"restart the profile" = `POST /admin/freeswitch/profile/restart` = `sofia profile fax restart`. That's a FreeSWITCH-side operation. So the stale state is very likely **FreeSWITCH-side** — the sofia gateway registry / profile state. That's consistent with: `rescan` being insufficient.

Known FreeSWITCH behavior: `sofia profile <name> rescan` re-reads the XML and updates gateways, but:
- It does **not** re-read `<settings>` (profile params).
- For gateways that already exist, rescan does a diff and can leave stale registration state.
- `reloadxml` + `rescan` should handle new/removed gateways.
- **`sofia killgw` before rescan** is more reliable for a changed gateway.

Also crucially: `writeGatewayFile` writes to `gateway_config_dir`. If FreeSWITCH's include glob is `../gateways/*.xml` **relative to the sofia.conf.xml dir**, and `gateway_config_dir` is a different path than what FS reads → FS never sees it. The explore agent noted the docker mount requirement.

Another strong candidate: **the ACL check is gofaxserver-side, and the gateway name is derived from the ACL entry** (`strings.Split(ep1, ":")[0]`). So if the endpoint value's IP changes, the ACL entry changes; `loadEndpoints` handles that. But `GatewayACLResolved` (hostname) needs DNS.

And: **`detectAndRouteToBridge` uses `getEndpointByName(srcGateway)` which reads `s.Endpoints` unlocked** — stale key possible.

I should ask the user to clarify the exact symptom. But I can also propose a robust fix that covers both sides:
- Add a **combined "resync" operation**: FreeSWITCH reload (`reloadxml` + `killgw` if needed + `rescan`) **and** `loadEndpoints()` + `reloadTenantsAndNumbers()` (in the right order) + `reloadDialplan()` + `reloadFaxPolicies()`.
- Fix `ReloadData` ordering.
- Make `removeEndpoint` clean `s.Endpoints` for all scopes.
- Make `addEndpointToDB`/`updateEndpoint` maintain `GatewayEndpointsACL` (or always call `loadEndpoints`).
- Add locking to `getEndpointByName` and `UpstreamFsGateways` reads.
- Have `ProvisionGatewayFromEndpoint` call `loadEndpoints()` and optionally sync `ep.Endpoint` from params.
- Add a `sofia killgw` before rescan on reprovision of an existing name.
- Add diagnostics: a "routing state" endpoint showing the in-memory maps so you can diff DB vs memory vs FreeSWITCH.

That last one is valuable: an admin "explain routing for number X" endpoint that shows DB endpoints, in-memory endpoints, and FS gateway state. That makes the bug diagnosable.

Let me ask clarifying questions now. I have 3 features, and several genuine design forks. Let me pick the most important ones — I shouldn't ask too many.

Key questions:
1. **Email endpoint semantics**: what should it attach, and should it be a cross-type catch-all (serialized after gateway/webhook) or per-type parallel like today?
2. **Drain scope**: global vs per-gateway/tenant; block outbound submissions too?; block retries?
3. **Reprovision bug**: what exactly is the symptom — need to know if it's FreeSWITCH-side or gofaxserver-side.

Let me also verify a couple of things quickly while asking — actually let me ask first since the answers shape the plan.

Let me check git status first for context, and check if there's a docs/plan dir.

Actually, let me just ask the questions — I have enough context. But let me do one quick check on whether there's an existing plan/spec file and the branch state, so my plan references the right place.

Let me batch: git status + branch, and check docs dir listing.

Actually — plan mode. Read-only bash is fine.

Let me ask questions and simultaneously gather the last bits.

I have a thorough picture. Let me confirm a couple of details and clarify the key design forks.

**Tool: bash**

**Input:**
```json
{
  "command": "git -C /Users/shaunagostinho/Antigravity/gofaxserver status --short | head -30; echo \"--- branch ---\"; git -C /Users/shaunagostinho/Antigravity/gofaxserver branch --show-current; echo \"--- recent ---\"; git -C /Users/shaunagostinho/Antigravity/gofaxserver log --oneline -8"
}
```

**Output:**
```
--- branch ---
master
--- recent ---
38a0394 Portal API reference docs, and user guides for admin portal.
d360a20 Add portal backup scripts to `backup-all.sh` and update backup logic for fax and portal components
ac8382a Add new portal views: GatewaysView, OrgSettings, UserManager, JobsView, OrgDetailView, and ActiveFaxesView
f3e3d07 update gateway page view to improve ui/ux
480f12c update endpoint update portion on 404 when updating.
9429713 Update page count rendering logic
68a2df6 Add PDF normalization step via pdfcpu to repair producer quirks, prevent Ghostscript rendering failures, and ensure consistent validations
9d2c798 Pin FreeSWITCH and spandsp versions in Dockerfile to avoid fax header rendering regression; update INSTALLATION.md with relevant notes and references.

```

**Tool: read**

**Input:**
```json
{
  "filePath": "/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/gateway_provision.go",
  "offset": 794,
  "limit": 170
}
```

**Output:**
```
<path>/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/gateway_provision.go</path>
<type>file</type>
<content>
794: func (s *Server) UpdateGateway(name string, spec GatewayProvisionSpec) (*GatewayStatus, error) {
795: 	spec.Name = name
796: 	if err := validateSpec(spec); err != nil {
797: 		return nil, err
798: 	}
799: 	dir, err := gatewayDir()
800: 	if err != nil {
801: 		return nil, err
802: 	}
803: 
804: 	var gw GatewayConfig
805: 	if err := s.DB.Preload("Template").Where("name = ?", name).First(&gw).Error; err != nil {
806: 		return nil, fmt.Errorf("gateway %q: %w", name, err)
807: 	}
808: 
809: 	tpl := gw.Template
810: 	if spec.TemplateID != 0 && spec.TemplateID != gw.TemplateID {
811: 		if err := s.DB.First(&tpl, spec.TemplateID).Error; err != nil {
812: 			return nil, fmt.Errorf("template %d: %w", spec.TemplateID, err)
813: 		}
814: 	}
815: 
816: 	params := provisionDefaults(spec.Params)
817: 	// Secrets left as the mask sentinel keep their previously stored value.
818: 	if stored, err := decodeParams(gw.Params); err == nil {
819: 		for k, v := range params {
820: 			if isSensitiveParam(k) && v == maskSentinel {
821: 				if old, ok := stored[k]; ok {
822: 					params[k] = old
823: 				}
824: 			}
825: 		}
826: 	}
827: 	params["name"] = name
828: 	rendered, err := renderGatewayTemplate(tpl.Body, params)
829: 	if err != nil {
830: 		return nil, err
831: 	}
832: 
833: 	spec.Name = name
834: 
835: 	path, err := writeGatewayFile(dir, name, rendered)
836: 	if err != nil {
837: 		return nil, err
838: 	}
839: 	applyGatewayFileOwner(s.LogManager, path)
840: 	if err := fsReloadGateways(); err != nil {
841: 		return nil, fmt.Errorf("updated %s but FreeSWITCH reload failed: %w", path, err)
842: 	}
843: 
844: 	// Endpoint handling on update: preserve the linked endpoint's scope,
845: 	// priority and bridge flag — only the name:ip value may change (e.g. the
846: 	// peer moved). Adopted gateways (endpoint_id 0) never get an endpoint
847: 	// created here; provisioning is the only path that creates endpoints.
848: 	newValue := endpointValue(name, spec.EndpointIP, params)
849: 	if gw.EndpointID != 0 {
850: 		var ep Endpoint
851: 		if err := s.DB.First(&ep, gw.EndpointID).Error; err != nil {
852: 			return nil, fmt.Errorf("gateway file updated but linked endpoint %d read failed: %w", gw.EndpointID, err)
853: 		}
854: 		ep.Endpoint = newValue
855: 		if err := s.updateEndpoint(&ep); err != nil {
856: 			return nil, fmt.Errorf("gateway file updated but endpoint update failed: %w", err)
857: 		}
858: 	}
859: 	// Propagate the value change to alias endpoints (number-scoped endpoints
860: 	// routing onto this gateway) so a peer move does not strand them. Their
861: 	// scope/priority/bridge are untouched; the loadEndpoints below refreshes
862: 	// the in-memory maps and ACL.
863: 	aliases, err := s.gatewayAliasEndpoints(&gw)
864: 	if err != nil {
865: 		return nil, fmt.Errorf("gateway file updated but alias lookup failed: %w", err)
866: 	}
867: 	for _, al := range aliases {
868: 		if al.Endpoint == newValue {
869: 			continue
870: 		}
871: 		al.Endpoint = newValue
872: 		if err := s.DB.Save(&al).Error; err != nil {
873: 			return nil, fmt.Errorf("gateway file updated but alias endpoint %d update failed: %w", al.ID, err)
874: 		}
875: 	}
876: 	paramsJSON, err := encodeParams(params)
877: 	if err != nil {
878: 		return nil, fmt.Errorf("encode gateway params: %w", err)
879: 	}
880: 	gw.TemplateID = tpl.ID
881: 	gw.Params = paramsJSON
882: 	if err := s.DB.Save(&gw).Error; err != nil {
883: 		return nil, fmt.Errorf("persist gateway config: %w", err)
884: 	}
885: 	// Reload endpoints so a changed realm/endpoint_ip refreshes the in-memory
886: 	// GatewayEndpointsACL (and its DNS resolution) without a restart.
887: 	if err := s.loadEndpoints(); err != nil {
888: 		return nil, fmt.Errorf("gateway updated but endpoint reload failed: %w", err)
889: 	}
890: 
891: 	s.LogManager.SendLog(s.LogManager.BuildLog(
892: 		"Gateway.Provision",
893: 		fmt.Sprintf("updated gateway %s", name),
894: 		logrus.InfoLevel,
895: 		map[string]interface{}{"gateway": name, "template": tpl.Name, "file": path},
896: 	))
897: 	gw.Template = tpl
898: 	gw.Params = maskedParamsJSON(gw.Params)
899: 	return &GatewayStatus{Gateway: gw, File: path, State: fsGatewayState(name), Exists: true}, nil
900: }
901: 
902: // DeprovisionGateway removes the gateway XML and tears it down in FreeSWITCH.
903: // It refuses (ErrGatewayHasAliases) while alias endpoints reference the
904: // gateway. The linked endpoint row is RETAINED (decoupled, becomes
905: // unmanaged): routing config survives deprovisioning so the gateway can later
906: // be reprovisioned onto the same endpoint via ProvisionGatewayFromEndpoint.
907: // Until then the endpoint dangles — deliveries routed to it fail and its
908: // "name:ip" ACL entry stays. Delete it manually if the gateway is gone for
909: // good.
910: func (s *Server) DeprovisionGateway(name string) error {
911: 	if err := validateGatewayName(name); err != nil {
912: 		return err
913: 	}
914: 	dir, err := gatewayDir()
915: 	if err != nil {
916: 		return err
917: 	}
918: 
919: 	var gw GatewayConfig
920: 	if err := s.DB.Where("name = ?", name).First(&gw).Error; err != nil {
921: 		return fmt.Errorf("gateway %q: %w", name, err)
922: 	}
923: 
924: 	aliases, err := s.gatewayAliasEndpoints(&gw)
925: 	if err != nil {
926: 		return fmt.Errorf("alias lookup for gateway %q: %w", name, err)
927: 	}
928: 	if len(aliases) > 0 {
929: 		ids := make([]uint, 0, len(aliases))
930: 		for _, al := range aliases {
931: 			ids = append(ids, al.ID)
932: 		}
933: 		return fmt.Errorf("%w: gateway %q has %d alias endpoint(s) (ids %v); remove them before deprovisioning",
934: 			ErrGatewayHasAliases, name, len(aliases), ids)
935: 	}
936: 
937: 	_ = os.Remove(filepath.Join(dir, name+".xml"))
938: 	if err := fsKillGateway(name); err != nil {
939: 		return fmt.Errorf("file removed but FreeSWITCH reload failed: %w", err)
940: 	}
941: 	if gw.EndpointID != 0 {
942: 		s.LogManager.SendLog(s.LogManager.BuildLog(
943: 			"Gateway.Provision",
944: 			fmt.Sprintf("gateway %s deprovisioned; linked endpoint %d retained (now unmanaged, routes will fail until reprovisioned or deleted)", name, gw.EndpointID),
945: 			logrus.WarnLevel,
946: 			map[string]interface{}{"gateway": name, "endpoint_id": gw.EndpointID},
947: 		))
948: 	}
949: 	if err := s.DB.Delete(&gw).Error; err != nil {
950: 		return fmt.Errorf("delete gateway config: %w", err)
951: 	}
952: 	s.LogManager.SendLog(s.LogManager.BuildLog(
953: 		"Gateway.Provision",
954: 		fmt.Sprintf("deprovisioned gateway %s", name),
955: 		logrus.InfoLevel,
956: 		map[string]interface{}{"gateway": name},
957: 	))
958: 	return nil
959: }
960: 
961: // ProvisionGatewayFromEndpointSpec is the payload for bringing an existing
962: // (e.g. imported) endpoint under gateway management: the endpoint's value
963: // ("name:ip") supplies the gateway name and default realm, the chosen

(Showing lines 794-963 of 1245. Use offset=964 to continue.)
</content>
```

---

## Assistant (Plan · MiniMax-M4 · 156.9s)

_Thinking:_

I have a complete picture. Now let me ask the clarifying questions. The three features each have genuine design forks that materially change the plan.

Let me formulate 4 focused questions:

1. **Email endpoint failover semantics** — cross-type catch-all (serialized after other types) vs per-type parallel (current architecture).
2. **Email endpoint payload** — what to attach.
3. **Drain scope** — global vs scoped; block outbound too; block retries.
4. **Reprovision bug symptom** — need to pin down whether it's FreeSWITCH-side or gofaxserver-side.

Let me be careful not to ask too many. I'll ask 4 in one call.

Actually for #4, rather than asking a vague question, I should ask what the observable symptom is with concrete options.

Let me write these.

I have a complete picture of all three areas. Before I write the plan, four design forks materially change the implementation:

**Tool: question**

**Input:**
```json
{
  "questions": [
    {
      "header": "Email endpoint ordering",
      "question": "Today the queue runs each endpoint TYPE in its own parallel goroutine, and only escalates by priority WITHIN a type. So an `email` endpoint would fire in parallel with gateway/webhook — it could never act as a \"catch-all when everything else failed\". Which do you want?",
      "options": [
        {
          "label": "Cross-type catch-all (Recommended)",
          "description": "Email endpoints run in a SECOND phase after all gateway/webhook priorities are exhausted. Priority still orders them among themselves, so you can stack email failovers. Also lets the email attach a complete report of every prior leg."
        },
        {
          "label": "Global priority across all types",
          "description": "Flatten gateway/webhook/portal/email into ONE priority ladder, so a prio-1 email beats a prio-5 gateway. Bigger change: breaks the current parallel-by-type fan-out and per-type short-circuit semantics."
        },
        {
          "label": "Per-type parallel (as-is)",
          "description": "Minimal change: add an `email` case to the existing switch. Email fires alongside gateway/webhook, ordering only within the email group. Fastest, but no true catch-all behavior."
        }
      ]
    },
    {
      "header": "Email endpoint payload",
      "question": "What should an `email` endpoint actually send? (Notify rules today come in three flavors: `email_report` = report PDF only, `email_full` = report + fax PDF, `email_full_failure` = full but only on failure.)",
      "options": [
        {
          "label": "Full fax + report (Recommended)",
          "description": "Endpoint = delivery, so always attach the fax PDF plus the results report. Mirrors `email_full`. Simplest mental model: \"this endpoint receives the fax.\""
        },
        {
          "label": "Full fax only, no report",
          "description": "Attach just the converted fax PDF. Leaner email; the report/trace lives in the portal instead."
        },
        {
          "label": "Per-endpoint flavor",
          "description": "Add a sub-type (e.g. `email_report` / `email_full` / `email_full_failure` as endpoint kinds, or a suffix on the value) so each email endpoint picks its own payload and failure gating."
        }
      ]
    },
    {
      "header": "Drain scope",
      "question": "How should \"drain\" gate calls? Note: inbound calls are not currently registered in FaxTracker until AFTER the blocking rxfax/bridge completes, so in-flight counting needs a new counter regardless.",
      "options": [
        {
          "label": "Global, inbound + outbound (Recommended)",
          "description": "One server-wide flag. New inbound INVITEs get SIP 503; new POST /fax/send submissions get HTTP 503. In-flight calls and already-queued jobs run to completion. Portal shows drain state + toggle."
        },
        {
          "label": "Global, inbound only",
          "description": "Block new inbound calls only; portal/API submissions keep working. Useful if you only need to take a trunk down for maintenance."
        },
        {
          "label": "Global, plus freeze retries",
          "description": "As above, but also stop jobs sitting in retry backoff from dialing their next attempt — they resume on release. Tighter quiescence, but jobs may sit longer."
        },
        {
          "label": "Per-gateway / per-tenant drain",
          "description": "Scope the drain to specific gateways or tenants so you can maintain one trunk while the rest keep running. More surface area (UI + matching logic)."
        }
      ]
    },
    {
      "header": "Reprovision symptom",
      "question": "To pin the reprovision bug: what is the observable failure after deprovision → rescan → edit endpoint → reprovision, that a `sofia profile fax restart` fixes?",
      "options": [
        {
          "label": "FreeSWITCH doesn't see the gateway",
          "description": "Outbound dials to sofia/gateway/<name>/ fail or inbound INVITEs aren't matched — FreeSWITCH's registry is stale and only a profile restart clears it. Points at rescan being insufficient (needs killgw before rescan / file-path mismatch)."
        },
        {
          "label": "gofaxserver routing is stale",
          "description": "FreeSWITCH is fine, but gofaxserver still routes by the OLD endpoint value / old ACL / old upstream list. Points at the in-memory map bugs (missing loadEndpoints on some paths, stale s.Endpoints keys, ReloadData ordering, unlocked reads)."
        },
        {
          "label": "Inbound ACL rejects or mis-attributes",
          "description": "Calls from the gateway get 401, or are attributed to the wrong gateway name. Points at GatewayEndpointsACL / GatewayACLResolved staleness and the name:IP derivation."
        },
        {
          "label": "Not sure — want diagnostics first",
          "description": "Add a read-only \"explain routing\" admin endpoint that dumps DB endpoints vs in-memory maps vs FreeSWITCH gateway state for a number/gateway, so the stale layer is identifiable before fixing."
        }
      ]
    }
  ]
}
```

**Output:**
```
User has answered your questions: "Today the queue runs each endpoint TYPE in its own parallel goroutine, and only escalates by priority WITHIN a type. So an `email` endpoint would fire in parallel with gateway/webhook — it could never act as a "catch-all when everything else failed". Which do you want?"="the notify is a catch-all if all failed (as an option), but i mean more so where if theres say 2 gateway endpoints, both reject, we could have higher priority to email the fax if previous ones fail, or say have 2 email endpoints, that distribute to primary email, then secondary, or fire both at priority 0 in that sense?", "What should an `email` endpoint actually send? (Notify rules today come in three flavors: `email_report` = report PDF only, `email_full` = report + fax PDF, `email_full_failure` = full but only on failure.)"="Full fax + report (Recommended)", "How should "drain" gate calls? Note: inbound calls are not currently registered in FaxTracker until AFTER the blocking rxfax/bridge completes, so in-flight counting needs a new counter regardless."="Global, inbound + outbound (Recommended)", "To pin the reprovision bug: what is the observable failure after deprovision → rescan → edit endpoint → reprovision, that a `sofia profile fax restart` fixes?"="i think the gofaxserver routing is stale, so maybe check on that first?". You can now continue with the user's answers in mind.
```

---

## Assistant (Plan · MiniMax-M4 · 36.1s)

_Thinking:_

The user clarified:

1. **Email endpoint ordering**: They want a **unified priority ladder** where email endpoints participate in the same priority ordering as gateways. Specifically:
    - "if there's say 2 gateway endpoints, both reject, we could have higher priority to email the fax if previous ones fail" → email at a LOWER priority number (higher priority) than gateways? No wait — "higher priority to email the fax if previous ones fail" — hmm, ambiguous. Let me re-read.

   "i mean more so where if theres say 2 gateway endpoints, both reject, we could have higher priority to email the fax if previous ones fail, or say have 2 email endpoints, that distribute to primary email, then secondary, or fire both at priority 0 in that sense?"

   So they want:
    - A **global priority ladder** across endpoint types: gateway prio 0, gateway prio 1, email prio 2 → email only fires if both gateways fail. That's the "failover" semantic.
    - OR 2 email endpoints: primary (prio 0) then secondary (prio 1) → sequential failover.
    - OR both at prio 0 → fire both (parallel).

   And they also said "the notify is a catch-all if all failed (as an option)" — so they want notify to remain as the ultimate catch-all, optionally.

   So: they want **global priority ordering across types** — this is option 2 from my question ("Global priority across all types"), which I flagged as the bigger change. But it's clearly what they want: "if there's say 2 gateway endpoints, both reject, we could have higher priority to email the fax if previous ones fail".

   Wait — re-reading again: "we could have higher priority to email the fax if previous ones fail". Hmm, "higher priority" here likely means "we could give [it] a priority [such that it] email[s] the fax if previous ones fail" — i.e., email sits lower in the ladder (higher priority number) so it fires after gateways fail. Actually "higher priority" in their phrasing is ambiguous but the intent is clear: **email participates in the same priority ladder as gateways, so it can be a failover step after gateway attempts fail.**

   And "or fire both at priority 0" — parallel within the same priority level.

   So the design: **flatten to a global priority ladder** where:
    - Priority levels are ordered ascending (0 first).
    - Within a priority level, endpoints run **in parallel** (all of them, across types) — "fire both at priority 0".
    - On total failure of a priority level, escalate to the next priority level.
    - On first success within a level... hmm. Current semantics: gateway Strategy B short-circuits on first success within the priority group (`break`). Webhook/portal: `break` on first success within group, then `break prioLoop`.

   So: within a priority group, try endpoints; on first success, stop. On all fail, escalate to next priority.

   That gives:
    - 2 gateways at prio 0, email at prio 1 → email fires only if both gateways fail. ✓
    - 2 emails at prio 0 and 1 → primary then secondary. ✓
    - 2 emails both at prio 0 → both fire in parallel. ✓

   And "the notify is a catch-all if all failed (as an option)" — so notify rules stay as-is (they always fire at the end today), and optionally gate them on all-attempts-failed. Note `email_full_failure` already does exactly that. So they may want an explicit option. I'll treat it as: keep notify tail as-is (it already always runs), and note `email_full_failure` is the existing "only if all failed" option. Maybe add a small note.

   This is a significant refactor of `queue.go`'s endpoint dispatch. Let me think carefully.

   **Current structure** (queue.go:130-136, 304-803):
   ```
   groupMap[endpointType][priority] = []*Endpoint
   for each endpointType (parallel goroutine):
     sort priorities (999 last)
     for each prio:
       switch epType:
         gateway: Strategy A (global batch) or Strategy B (per-endpoint sequential w/ retries)
         webhook|portal: per-endpoint w/ retries
         default: warn + escalate
       on all-fail: continue to next prio
       on success: break (stop escalating)
   wg.Wait()
   ```

   **New structure** (global priority ladder):
   ```
   ladder[priority] = []*Endpoint   // all types mixed
   sort priorities ascending, 999 last
   for each prio:
     run all endpoints in this level IN PARALLEL (one goroutine each), each with its own type-specific delivery fn + retries
     collect outcomes
     if any succeeded: break (stop escalating)   // or: should all at this level still complete? yes — wait for all in-level before deciding
     else: continue to next prio
   ```

   Important detail: within a level, "fire both at priority 0" means both must be attempted. So we must wait for all in-level goroutines, then decide whether to escalate. Current code short-circuits (`break`) on first success — which for a parallel level would mean abandoning in-flight siblings. Better: wait for all in-level, then if ≥1 succeeded → don't escalate.

   But that changes gateway semantics: currently gateway Strategy B breaks on first success within a priority group (so a second gateway at the same priority isn't attempted). Under "fire both at priority 0" the user explicitly wants both to fire. So the new semantics: **all endpoints at a priority level are attempted; escalation happens only if all fail.**

   That's a behavior change for gateways/webhooks too. I should flag it. Actually — it's arguably a fix: "fire both at priority 0" is what they asked for. But it changes existing gateway behavior (currently short-circuits). Need to call this out as a decision, and offer a per-endpoint "exclusive" flag? That's scope creep. Let me flag it clearly in the plan as a behavior change with a note, and offer to preserve short-circuit via a flag if they want.

   Hmm, but careful: `isGlobalUpstreamGatewayGroup` / Strategy A (global batch fan-out) — that's the router's fallback path where ALL upstream gateways are dialed as one comma-separated FreeSWITCH dialstring with FreeSWITCH-native failover. That must be preserved as a unit: the synthetic "global upstream batch" endpoints must stay as ONE logical attempt at priority 999.

   So the ladder needs to handle: a group of endpoints that must be delivered as a single unit (the global upstream batch). I'll model that as a "delivery unit" abstraction:
    - `unit{ priority, kind, endpoints []*Endpoint, deliver func(...) }`
    - For the global upstream batch: one unit with kind=gateway-batch.
    - For a normal gateway endpoint: one unit, kind=gateway.
    - For webhook/portal: one unit each.
    - For email: one unit each.

   Then: group units by priority; run each priority level's units in parallel; escalate if all units in the level failed.

   But wait — the router's fallback (router.go:243-252) creates synthetic endpoints for each upstream with Priority 999. `isGlobalUpstreamGatewayGroup` detects that all endpoints in a group are global/gateway/typeid=0 and collapses them into one FS fan-out dialstring. If I mix them into a global ladder, I need to preserve that collapse. I'll key on: a set of endpoints that are all `global`+`gateway`+`TypeID==0` at the same priority → collapse into one batch unit.

   Also careful: `999` is currently special-cased in the sort. With a global ladder, 999 still sorts last. Keep.

   Also: `detectAndRouteToBridge` is called once per priority group today (queue.go:362) — with a ladder, call it once per job (or once per gateway unit).

2. **Email endpoint payload**: Full fax + report (report + fax PDF). Good — mirrors `email_full`.

3. **Drain**: Global, inbound + outbound. New inbound → SIP 503; new `POST /fax/send` → HTTP 503. In-flight + already-queued jobs complete. New in-flight counter needed.

4. **Reprovision bug**: They believe gofaxserver routing is stale. "so maybe check on that first" — they want me to verify/investigate the gofaxserver-side staleness. So I should do a focused deep-dive on the in-memory staleness paths and include a diagnostics endpoint.

Let me now do that focused investigation on the gofaxserver routing staleness, since they asked me to check that first. Let me look at:
- `handleUpdateEndpoint` full source (web.go:512-571)
- `removeEndpoint` (already read — confirmed the early-return bug)
- `ReloadData` ordering (confirmed)
- Unlocked reads (confirmed)
- `ProvisionGatewayFromEndpoint` (confirmed no loadEndpoints)
- `DeprovisionGateway` (confirmed no loadEndpoints)
- `handleRescanFSProfile` (confirmed no loadEndpoints)

Let me verify the exact stale-key bug and think about the specific reprovision flow.

Flow: deprovision → rescan → edit endpoint (PUT /admin/endpoint/{id}) → reprovision (POST /admin/gateways/from-endpoint)

Step 3 `handleUpdateEndpoint`:
1. reads JSON into `ep`
2. `ep.ID = uint(id)`
3. `gatewayManagingEndpoint(ep.ID)` — false now (GatewayConfig deleted)
4. reads `existing` from DB
5. guard on endpoint value change — no GatewayConfig row, so passes
6. `s.updateEndpoint(&ep)`:
    - `DB.Save(endpoint)` ✓
    - `removeEndpoint(endpoint.ID)`:
        - scans `TenantEndpoints` → if found, removes and **returns immediately** — leaving `s.Endpoints["tenant/OLD_VALUE"]` **stale**
        - or scans `NumberEndpoints` → same
        - or global path → cleans `UpstreamFsGateways` + `s.Endpoints`
    - re-adds to scope map with new value
    - **never updates `GatewayEndpointsACL` or `GatewayACLResolved`**
7. `s.loadEndpoints()` — full rebuild, so all of the above is fixed... **IF it succeeds**.

So step 3 does fix the maps. Then why stale?

Possibilities:
a. **`loadEndpoints()` fails** → 500, DB committed, maps partially stale. User may not notice the 500.
b. **The portal's endpoint edit path doesn't hit gofaxserver's `PUT /admin/endpoint/{id}`.** Need to verify portal `adminUpdateEndpoint`. Let me check.
c. **`ProvisionGatewayFromEndpoint` (step 4) doesn't call `loadEndpoints()`** — but nothing changed in `endpoints`, so that's fine... UNLESS the reprovision path writes something. It doesn't write `ep.Endpoint`.
d. **`ReloadData` ordering bug**: `loadEndpoints()` before `reloadTenantsAndNumbers()`. If the endpoint is **number-scoped** and `s.TenantNumbers` doesn't yet contain the number (e.g. number added via portal, which may not trigger a tenant reload), `loadEndpoints` hits `continue` at endpoints.go:157 and **silently drops the endpoint from `s.NumberEndpoints`**. Then routing for that number fails or falls back to upstream. This is a strong candidate! And `PUT /admin/endpoint/{id}` calls `loadEndpoints()` but NOT `reloadTenantsAndNumbers()`. So if the tenant numbers map is stale, number-scoped endpoints vanish.

Actually even worse: `handleAddTenantNumber` / `handleUpdateTenantNumber` — do they reload `s.TenantNumbers`? Need to check. If a number is added and `s.TenantNumbers` isn't refreshed, then any subsequent `loadEndpoints()` drops number-scoped endpoints.

e. **Unlocked reads / races** — `getEndpointByName` iterates `s.Endpoints` without a lock while `loadEndpoints` replaces it. Concurrent map read+write → **Go runtime can fatal with "concurrent map iteration and map write"**, or return stale/garbage. This is a real correctness bug.

f. **`UpstreamFsGateways` unlocked reads** in router.go:85/123/303, freeswitch_inbound.go:381/389/416, queue.go:375, freeswitch_outbound.go:545.

g. **`s.Endpoints` key collision**: `s.Endpoints[ep.Type+"/"+ep.Endpoint]`. If two endpoints have the same type+value (e.g. duplicate rows from ProvisionGateway creating a second endpoint for the same gateway — the explore agent flagged this), one silently overwrites the other. After deprovision+reprovision via `ProvisionGateway` (path B) you'd get TWO endpoint rows for the same gateway → duplicate ACL entries, and `s.Endpoints` collision.

h. **`removeEndpoint` global-path operator precedence bug** — endpoints.go:354:
   ```go
   if ep.ID == endpointID && ep.Type == "global" && strings.HasPrefix(ep.Endpoint, gwName+":") || (ep.ID == endpointID && ep.Type == "global" && ep.Endpoint == gwName) {
   ```
`&&` binds tighter than `||`, so this is `(A && B && C) || (D && E && F)` — which happens to be correct here, but it's fragile. Also: it only removes ONE gateway name from `UpstreamFsGateways` (`break` after first match) — if multiple global endpoints share a gateway name prefix... and it removes the gateway name from `UpstreamFsGateways` even if OTHER global endpoints still reference that gateway. **That's a real bug**: if you have 2 global endpoints pointing at the same gateway name (aliases at global scope), removing one drops the gateway from `UpstreamFsGateways` entirely.

i. **`loadEndpoints` `s.Endpoints[ep.Type+"/"+ep.Endpoint] = &ep`** — line 123 uses `&ep` where `ep` is the **loop variable** (Go 1.22+ per-iteration, but let me check the go.mod Go version). Then line 125 `epCopy := ep` and `&epCopy` is used for the scope maps. So `s.Endpoints` holds `&ep` (loop var address) and scope maps hold `&epCopy`. In Go < 1.22, `&ep` would be the SAME address for all iterations → all `s.Endpoints` values point to the last endpoint! **That would be a serious bug.** Let me check go.mod.

That's a very strong candidate for "routing/processing rule stored in memory doesn't refresh"! If Go < 1.22, `s.Endpoints` entries all alias the same loop variable, so `getEndpointByName` returns the LAST endpoint loaded regardless of name. Let me verify go.mod.

Let me check that and the portal endpoint update path.

Let me investigate these specific things.

Good — that clarifies the design significantly. Let me verify the gofaxserver-side staleness paths you flagged, since that's the first thing to nail down.

**Tool: bash**

**Input:**
```json
{
  "command": "cd /Users/shaunagostinho/Antigravity/gofaxserver && echo \"=== go.mod head ===\" && head -5 go.mod && echo && echo \"=== go version ===\" && go version 2>/dev/null || echo \"go not on PATH\""
}
```

**Output:**
```
=== go.mod head ===
module gofaxserver

go 1.22

toolchain go1.23.2

=== go version ===
go version go1.27.4 darwin/arm64

```

**Tool: read**

**Input:**
```json
{
  "filePath": "/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/web.go",
  "offset": 510,
  "limit": 70
}
```

**Output:**
```
<path>/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/web.go</path>
<type>file</type>
<content>
510: 
511: // handleUpdateEndpoint updates an existing endpoint using the ID from the URL.
512: func (s *Server) handleUpdateEndpoint(ctx iris.Context) {
513: 	idStr := ctx.Params().Get("id")
514: 	id, err := strconv.Atoi(idStr)
515: 	if err != nil {
516: 		ctx.StatusCode(http.StatusBadRequest)
517: 		ctx.JSON(iris.Map{"error": "invalid endpoint id"})
518: 		return
519: 	}
520: 	var ep Endpoint
521: 	if err := ctx.ReadJSON(&ep); err != nil {
522: 		ctx.StatusCode(http.StatusBadRequest)
523: 		ctx.JSON(iris.Map{"error": "invalid payload: " + err.Error()})
524: 		return
525: 	}
526: 	ep.ID = uint(id)
527: 	if gwName, managed := s.gatewayManagingEndpoint(ep.ID); managed {
528: 		ctx.StatusCode(http.StatusConflict)
529: 		ctx.JSON(iris.Map{"error": fmt.Sprintf("endpoint is managed by gateway %q; update it via PUT /admin/gateway/%s", gwName, gwName)})
530: 		return
531: 	}
532: 	// Alias endpoints are unmanaged, but their value is derived from the
533: 	// provisioned gateway they point at — lock the value so it cannot drift
534: 	// (scope/priority/bridge stay editable). Once the gateway is deprovisioned
535: 	// the endpoint decouples and its value becomes editable again.
536: 	var existing Endpoint
537: 	if err := s.DB.First(&existing, ep.ID).Error; err != nil {
538: 		if errors.Is(err, gorm.ErrRecordNotFound) {
539: 			ctx.StatusCode(http.StatusNotFound)
540: 			ctx.JSON(iris.Map{"error": "endpoint not found"})
541: 			return
542: 		}
543: 		ctx.StatusCode(http.StatusInternalServerError)
544: 		ctx.JSON(iris.Map{"error": "failed to load endpoint: " + err.Error()})
545: 		return
546: 	}
547: 	if existing.EndpointType == "gateway" && ep.Endpoint != existing.Endpoint {
548: 		gwName, _, _ := strings.Cut(existing.Endpoint, ":")
549: 		var cnt int64
550: 		s.DB.Model(&GatewayConfig{}).Where("name = ?", gwName).Count(&cnt)
551: 		if cnt > 0 {
552: 			ctx.StatusCode(http.StatusConflict)
553: 			ctx.JSON(iris.Map{"error": fmt.Sprintf("endpoint value is derived from provisioned gateway %q; update it via PUT /admin/gateway/%s", gwName, gwName)})
554: 			return
555: 		}
556: 	}
557: 	if err := s.updateEndpoint(&ep); err != nil {
558: 		ctx.StatusCode(http.StatusInternalServerError)
559: 		ctx.JSON(iris.Map{"error": "failed to update endpoint: " + err.Error()})
560: 		return
561: 	}
562: 
563: 	err = s.loadEndpoints()
564: 	if err != nil {
565: 		ctx.StatusCode(http.StatusInternalServerError)
566: 		ctx.JSON(iris.Map{"error": "added endpoint but failed to reload: " + err.Error()})
567: 		return
568: 	}
569: 
570: 	ctx.JSON(ep)
571: }
572: 
573: // handleDeleteEndpoint deletes an endpoint based on the ID provided in the URL.
574: func (s *Server) handleDeleteEndpoint(ctx iris.Context) {
575: 	idStr := ctx.Params().Get("id")
576: 	id, err := strconv.Atoi(idStr)
577: 	if err != nil {
578: 		ctx.StatusCode(http.StatusBadRequest)
579: 		ctx.JSON(iris.Map{"error": "invalid endpoint id"})

(Showing lines 510-579 of 934. Use offset=580 to continue.)
</content>
```

**Tool: grep**

**Input:**
```json
{
  "pattern": "adminUpdateEndpoint|adminCreateEndpoint|adminDeleteEndpoint",
  "path": "/Users/shaunagostinho/Antigravity/gofaxserver/portal/internal/api"
}
```

**Output:**
```
Found 7 matches
/Users/shaunagostinho/Antigravity/gofaxserver/portal/internal/api/handlers_test.go:
  Line 264: 			app.Put("/admin/endpoints/{id:uint}", s.adminUpdateEndpoint)


/Users/shaunagostinho/Antigravity/gofaxserver/portal/internal/api/server.go:
  Line 170: 	endpoints.Post("/", s.adminCreateEndpoint)

  Line 171: 	endpoints.Put("/{id:uint}", s.adminUpdateEndpoint)

  Line 172: 	endpoints.Delete("/{id:uint}", s.adminDeleteEndpoint)


/Users/shaunagostinho/Antigravity/gofaxserver/portal/internal/api/handlers_admin.go:
  Line 1323: func (s *Server) adminCreateEndpoint(ctx iris.Context) {

  Line 1347: func (s *Server) adminUpdateEndpoint(ctx iris.Context) {

  Line 1383: func (s *Server) adminDeleteEndpoint(ctx iris.Context) {

```

---

## Assistant (Plan · MiniMax-M4 · 5.0s)

_Thinking:_

Go 1.22 — so `&ep` in the range loop is per-iteration (Go 1.22 changed loop variable semantics). So that bug is NOT present. Good — `s.Endpoints[ep.Type+"/"+ep.Endpoint] = &ep` is safe in Go 1.22+.

Now let me look at the portal's `adminUpdateEndpoint` to see if it forwards correctly, and check whether tenant number add/update reloads `s.TenantNumbers`.

Key remaining staleness candidates to verify:
1. Portal `adminUpdateEndpoint` — does it forward the full endpoint (type, type_id, endpoint_type)?
2. `handleAddTenantNumber` / `handleUpdateTenantNumber` — do they reload `s.TenantNumbers` / `s.Tenants`?
3. Confirm the `removeEndpoint` early-return stale-key bug.
4. Confirm the `UpstreamFsGateways` multi-endpoint removal bug.

Let me read the portal handler and the tenant number handlers.

**Tool: read**

**Input:**
```json
{
  "filePath": "/Users/shaunagostinho/Antigravity/gofaxserver/portal/internal/api/handlers_admin.go",
  "limit": 110,
  "offset": 1280
}
```

**Output:**
```
<path>/Users/shaunagostinho/Antigravity/gofaxserver/portal/internal/api/handlers_admin.go</path>
<type>file</type>
<content>
1280: 		return 0, "unknown tenant scope: no such upstream tenant id"
1281: 	case "number":
1282: 		numbers, err := s.FX.ListNumbers(0)
1283: 		if err != nil {
1284: 			return 0, "failed to validate number upstream: " + err.Error()
1285: 		}
1286: 		for _, n := range numbers {
1287: 			if n.ID == typeID {
1288: 				return typeID, ""
1289: 			}
1290: 		}
1291: 		return 0, "unknown number scope: no such upstream number id"
1292: 	}
1293: 	return 0, ""
1294: }
1295: 
1296: func (s *Server) validateEndpoint(ep *fsclient.Endpoint, scopeSource string) string {
1297: 	if !validEndpointKinds[ep.EndpointType] {
1298: 		return "endpoint_type must be gateway, webhook, email or portal"
1299: 	}
1300: 	if strings.TrimSpace(ep.Endpoint) == "" {
1301: 		return "endpoint value required"
1302: 	}
1303: 	tid, msg := s.resolveScopeTypeID(ep.Type, scopeSource, ep.TypeID)
1304: 	if msg != "" {
1305: 		return msg
1306: 	}
1307: 	ep.TypeID = tid
1308: 	return ""
1309: }
1310: 
1311: func (s *Server) adminListEndpoints(ctx iris.Context) {
1312: 	t := ctx.URLParam("type")
1313: 	tid := uint(ctx.URLParamIntDefault("type_id", 0))
1314: 	eps, err := s.FX.ListEndpoints(t, tid)
1315: 	if err != nil {
1316: 		ctx.StatusCode(502)
1317: 		ctx.JSON(map[string]string{"error": "failed to list upstream endpoints: " + err.Error()})
1318: 		return
1319: 	}
1320: 	ctx.JSON(eps)
1321: }
1322: 
1323: func (s *Server) adminCreateEndpoint(ctx iris.Context) {
1324: 	var req endpointReq
1325: 	if err := ctx.ReadJSON(&req); err != nil {
1326: 		ctx.StatusCode(400)
1327: 		ctx.JSON(map[string]string{"error": "invalid payload"})
1328: 		return
1329: 	}
1330: 	ep := req.Endpoint
1331: 	if msg := s.validateEndpoint(&ep, req.ScopeSource); msg != "" {
1332: 		ctx.StatusCode(400)
1333: 		ctx.JSON(map[string]string{"error": msg})
1334: 		return
1335: 	}
1336: 	created, err := s.FX.AddEndpoint(ep)
1337: 	if err != nil {
1338: 		ctx.StatusCode(502)
1339: 		ctx.JSON(map[string]string{"error": "upstream create failed: " + err.Error()})
1340: 		return
1341: 	}
1342: 	s.audit(ctx, "ENDPOINT_CREATE", fmt.Sprintf("endpoint:%d", created.ID), ep)
1343: 	ctx.StatusCode(201)
1344: 	ctx.JSON(created)
1345: }
1346: 
1347: func (s *Server) adminUpdateEndpoint(ctx iris.Context) {
1348: 	id := ctx.Params().GetUintDefault("id", 0)
1349: 	var req endpointReq
1350: 	if err := ctx.ReadJSON(&req); err != nil {
1351: 		ctx.StatusCode(400)
1352: 		ctx.JSON(map[string]string{"error": "invalid payload"})
1353: 		return
1354: 	}
1355: 	ep := req.Endpoint
1356: 	ep.ID = id
1357: 	if msg := s.validateEndpoint(&ep, req.ScopeSource); msg != "" {
1358: 		ctx.StatusCode(400)
1359: 		ctx.JSON(map[string]string{"error": msg})
1360: 		return
1361: 	}
1362: 	if err := s.FX.UpdateEndpoint(ep); err != nil {
1363: 		status := 502
1364: 		message := "upstream update failed: " + err.Error()
1365: 		var ae *fsclient.APIError
1366: 		if errors.As(err, &ae) && ae.Status >= 400 && ae.Status < 500 && ae.Status != 401 && ae.Status != 403 {
1367: 			// Upstream auth failures indicate a server configuration problem, not
1368: 			// an expired portal session, so keep those mapped to 502.
1369: 			status = ae.Status
1370: 			message = "upstream update failed: " + ae.Message
1371: 			if ae.Status == 404 {
1372: 				message = fmt.Sprintf("endpoint #%d no longer exists on gofaxserver; it may have been deleted or recreated. Refresh the endpoint list and try again", id)
1373: 			}
1374: 		}
1375: 		ctx.StatusCode(status)
1376: 		ctx.JSON(map[string]string{"error": message})
1377: 		return
1378: 	}
1379: 	s.audit(ctx, "ENDPOINT_UPDATE", fmt.Sprintf("endpoint:%d", id), ep)
1380: 	ctx.JSON(ep)
1381: }
1382: 
1383: func (s *Server) adminDeleteEndpoint(ctx iris.Context) {
1384: 	id := ctx.Params().GetUintDefault("id", 0)
1385: 	existing, _ := s.FX.ListEndpoints("", 0)
1386: 	isGlobal := false
1387: 	for _, ep := range existing {
1388: 		if ep.ID == id {
1389: 			isGlobal = ep.Type == "global"

(Showing lines 1280-1389 of 2031. Use offset=1390 to continue.)
</content>
```

**Tool: read**

**Input:**
```json
{
  "filePath": "/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/web.go",
  "limit": 70,
  "offset": 410
}
```

**Output:**
```
<path>/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/web.go</path>
<type>file</type>
<content>
410: 
411: // -------------------------
412: // Admin Handlers for Tenant Number Management
413: // -------------------------
414: 
415: // handleAddTenantNumber reads a JSON payload and calls addTenantNumber to persist the new tenant number.
416: func (s *Server) handleAddTenantNumber(ctx iris.Context) {
417: 	var tn TenantNumber
418: 	if err := ctx.ReadJSON(&tn); err != nil {
419: 		ctx.StatusCode(http.StatusBadRequest)
420: 		ctx.JSON(iris.Map{"error": "invalid payload: " + err.Error()})
421: 		return
422: 	}
423: 	if err := s.addTenantNumber(tn.TenantID, &tn); err != nil {
424: 		ctx.StatusCode(http.StatusInternalServerError)
425: 		ctx.JSON(iris.Map{"error": "failed to add tenant number: " + err.Error()})
426: 		return
427: 	}
428: 	ctx.JSON(tn)
429: }
430: 
431: // handleUpdateTenantNumber updates an existing tenant number.
432: func (s *Server) handleUpdateTenantNumber(ctx iris.Context) {
433: 	idStr := ctx.Params().Get("id")
434: 	id, err := strconv.Atoi(idStr)
435: 	if err != nil {
436: 		ctx.StatusCode(http.StatusBadRequest)
437: 		ctx.JSON(iris.Map{"error": "invalid tenant number id"})
438: 		return
439: 	}
440: 	var tn TenantNumber
441: 	if err := ctx.ReadJSON(&tn); err != nil {
442: 		ctx.StatusCode(http.StatusBadRequest)
443: 		ctx.JSON(iris.Map{"error": "invalid payload: " + err.Error()})
444: 		return
445: 	}
446: 	tn.ID = uint(id)
447: 	if err := s.DB.Save(&tn).Error; err != nil {
448: 		ctx.StatusCode(http.StatusInternalServerError)
449: 		ctx.JSON(iris.Map{"error": "failed to update tenant number: " + err.Error()})
450: 		return
451: 	}
452: 	// Update in-memory map.
453: 	s.mu.Lock()
454: 	s.TenantNumbers[tn.Number] = &tn
455: 	s.mu.Unlock()
456: 	ctx.JSON(tn)
457: }
458: 
459: // handleDeleteTenantNumber deletes a tenant number.
460: // Expects query parameters: ?number=...&tenant_id=...
461: func (s *Server) handleDeleteTenantNumber(ctx iris.Context) {
462: 	numberStr := ctx.URLParam("number")
463: 	tenantIDStr := ctx.URLParam("tenant_id")
464: 	if numberStr == "" || tenantIDStr == "" {
465: 		ctx.StatusCode(http.StatusBadRequest)
466: 		ctx.JSON(iris.Map{"error": "both number and tenant_id are required"})
467: 		return
468: 	}
469: 	tenantID, err := strconv.Atoi(tenantIDStr)
470: 	if err != nil {
471: 		ctx.StatusCode(http.StatusBadRequest)
472: 		ctx.JSON(iris.Map{"error": "invalid tenant_id"})
473: 		return
474: 	}
475: 	if err := s.removeTenantNumber(uint(tenantID), numberStr); err != nil {
476: 		ctx.StatusCode(http.StatusInternalServerError)
477: 		ctx.JSON(iris.Map{"error": "failed to delete tenant number: " + err.Error()})
478: 		return
479: 	}

(Showing lines 410-479 of 934. Use offset=480 to continue.)
</content>
```

**Tool: read**

**Input:**
```json
{
  "filePath": "/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/tenants.go",
  "limit": 70,
  "offset": 108
}
```

**Output:**
```
<path>/Users/shaunagostinho/Antigravity/gofaxserver/gofaxserver/tenants.go</path>
<type>file</type>
<content>
108: // reloadTenantsAndNumbers reloads Tenants and tenant numbers.
109: func (s *Server) reloadTenantsAndNumbers() error {
110: 	if err := s.loadTenants(); err != nil {
111: 		return err
112: 	}
113: 	if err := s.loadTenantNumbers(); err != nil {
114: 		return err
115: 	}
116: 	return nil
117: }
118: 
119: // addTenantNumber adds a new number for a tenant.
120: func (s *Server) addTenantNumber(tenantID uint, number *TenantNumber) error {
121: 	s.mu.RLock()
122: 	_, tenantExists := s.Tenants[tenantID]
123: 	s.mu.RUnlock()
124: 	if !tenantExists {
125: 		return fmt.Errorf("tenant with id %d does not exist", tenantID)
126: 	}
127: 
128: 	s.mu.RLock()
129: 	_, exists := s.TenantNumbers[number.Number]
130: 	s.mu.RUnlock()
131: 	if exists {
132: 		return fmt.Errorf("number %s already exists", number.Number)
133: 	}
134: 
135: 	number.TenantID = tenantID
136: 	if err := s.DB.Create(number).Error; err != nil {
137: 		return fmt.Errorf("failed to add number to database: %w", err)
138: 	}
139: 
140: 	s.mu.Lock()
141: 	s.TenantNumbers[number.Number] = number
142: 	s.mu.Unlock()
143: 
144: 	s.LogManager.SendLog(s.LogManager.BuildLog(
145: 		"TenantNumber.Add",
146: 		fmt.Sprintf("Added number %s to tenant %d", number.Number, tenantID),
147: 		logrus.InfoLevel,
148: 		map[string]interface{}{
149: 			"tenant_id": tenantID,
150: 			"number":    number.Number,
151: 		},
152: 	))
153: 	return nil
154: }
155: 
156: // removeTenantNumber removes a tenant number based on tenant id and number string.
157: func (s *Server) removeTenantNumber(tenantID uint, numberStr string) error {
158: 	s.mu.RLock()
159: 	number, exists := s.TenantNumbers[numberStr]
160: 	s.mu.RUnlock()
161: 	if !exists || number.TenantID != tenantID {
162: 		return fmt.Errorf("number %s not found for tenant id %d", numberStr, tenantID)
163: 	}
164: 
165: 	if err := s.DB.Delete(&TenantNumber{}, number.ID).Error; err != nil {
166: 		return fmt.Errorf("failed to remove number from database: %w", err)
167: 	}
168: 
169: 	s.mu.Lock()
170: 	delete(s.TenantNumbers, numberStr)
171: 	s.mu.Unlock()
172: 
173: 	s.LogManager.SendLog(s.LogManager.BuildLog(
174: 		"TenantNumber.Remove",
175: 		fmt.Sprintf("Removed number %s from tenant %d", numberStr, tenantID),
176: 		logrus.InfoLevel,
177: 		map[string]interface{}{

(Showing lines 108-177 of 310. Use offset=178 to continue.)
</content>
```

---

## Assistant (Plan · MiniMax-M4 · 76.8s)

_Thinking:_

Now I have a very clear picture of the gofaxserver-side staleness. Let me consolidate the confirmed defects:

**Confirmed gofaxserver in-memory staleness defects:**

1. **`removeEndpoint` early-returns, leaving stale `s.Endpoints` keys** (endpoints.go:325-372)
    - Tenant scope: removes from `TenantEndpoints`, `return nil` at line 334 — never touches `s.Endpoints["tenant/OLD"]`.
    - Number scope: same, `return nil` at line 346.
    - Only global scope reaches the `s.Endpoints` cleanup loop.
    - `getEndpointByName` (endpoints.go:415) reads `s.Endpoints` and does substring matching → can resolve a **deleted/old** endpoint.
    - Mitigated only if the follow-up `loadEndpoints()` succeeds.

2. **Incremental mutators never maintain `GatewayEndpointsACL` / `GatewayACLResolved`** (endpoints.go:199-236, 249-288, 291-322)
    - `addEndpointToDB`, `updateEndpoint`, `addEndpoint` touch only scope maps + `UpstreamFsGateways` + `Endpoints`.
    - The ACL — which is what decides whether an inbound call is accepted at all, and which gateway name it gets — is only rebuilt by `loadEndpoints()`.
    - So there is a window (and a permanent state if `loadEndpoints` fails) where the ACL is stale.

3. **`loadEndpoints` has a fail-open/fail-closed asymmetry + a swap window** (endpoints.go:105-187)
    - Maps reset and repopulated under one `Lock()` — fine.
    - Then lock released for DNS (line 165), re-acquired at 179 to set `GatewayACLResolved`. Between 165 and 181, `GatewayEndpointsACL` is NEW but `GatewayACLResolved` is OLD → hostname ACL entries can mismatch.
    - If a `loadEndpoints()` call **fails at the DB query** (line 107), it returns early — **after nothing was mutated**, so maps keep old state while the DB has new state. Callers that already committed the DB write (e.g. `handleUpdateEndpoint` line 557 then 563) return 500 with memory stale. Recovery requires `GET /admin/reload`.

4. **`ReloadData` ordering bug** (server.go:387-401)
    - `loadEndpoints()` runs **before** `reloadTenantsAndNumbers()`.
    - `loadEndpoints` resolves number-scoped endpoints by scanning `s.TenantNumbers` (endpoints.go:143-148) and `continue`s (drops the endpoint, logs a warning) if the number isn't in the map yet.
    - So `/admin/reload` after adding a number **silently drops all number-scoped endpoints for that number**. And `handleAddTenantNumber` / `handleUpdateTenantNumber` update `s.TenantNumbers` directly but do NOT call `loadEndpoints()`, so a number-scoped endpoint created before the number existed stays dropped until a *second* reload.
    - This is a strong candidate for the reported symptom.

5. **`DeprovisionGateway` doesn't call `loadEndpoints()`** (gateway_provision.go:910-959) — endpoint row retained, maps untouched, ACL stays open for a gateway FreeSWITCH no longer has.

6. **`ProvisionGatewayFromEndpoint` doesn't call `loadEndpoints()`** (gateway_provision.go:974-1058) — and never rewrites `ep.Endpoint`, so the XML `realm` and the gofaxserver ACL value can diverge. Also doesn't re-resolve DNS for hostname-valued endpoint values.

7. **`handleRescanFSProfile` is FreeSWITCH-only** (web_gateways.go:297-305) — no `loadEndpoints()`. So "rescan" in the user's flow does nothing for gofaxserver memory.

8. **Unlocked reads of mutable maps** — data races:
    - `getEndpointByName` iterates `s.Endpoints` with no lock (endpoints.go:415-431).
    - `s.UpstreamFsGateways` read unlocked at router.go:85, 123, 303; freeswitch_inbound.go:381, 389, 416; queue.go:375; freeswitch_outbound.go:545.
    - `loadEndpoints` replaces both under `Lock()`. Concurrent map iteration + write is a **Go runtime fatal** ("concurrent map iteration and map write") and at minimum yields stale reads. `go test -race` would flag all of these.

9. **`removeEndpoint` global path removes a gateway name from `UpstreamFsGateways` even when other global endpoints still reference it** (endpoints.go:350-363) — it `break`s after the first match. Two global endpoints on the same gateway name → removing one drops the gateway from the upstream list entirely.

10. **`s.Endpoints` key collision** — `s.Endpoints[ep.Type+"/"+ep.Endpoint]` (endpoints.go:123, 231, 283, 317). Two endpoints with identical scope+value silently overwrite. Reprovisioning via `ProvisionGateway` (path B) after a deprovision that retained the endpoint creates a **second** endpoint row for the same gateway → duplicate ACL entries, and `getEndpointByName` returns an arbitrary one.

11. **`UpdateGateway` doesn't roll back the XML file when `fsReloadGateways()` fails** (gateway_provision.go:840-842) — unlike `ProvisionGateway` (750-753) and `ProvisionGatewayFromEndpoint` (1026-1029). Leaves disk and FreeSWITCH out of sync.

12. **`handleUpdateEndpoint` doesn't reload tenants/numbers** — it calls `loadEndpoints()` only. If the endpoint is number-scoped and `s.TenantNumbers` is stale for that number, the endpoint is silently dropped (defect 4).

13. **`loadEndpoints` `&ep` loop-variable address** — Go 1.22 per-iteration semantics make this safe. **Not a bug.** Good to note I checked.

14. `MarkResult` and `MarkSending` on FaxTracker are dead code (no callers) — minor.

Now, the **email endpoint** design based on the user's answer:

They want a **global priority ladder**:
- 2 gateways at prio 0/1, email at prio 2 → email fires only if both gateways fail.
- 2 emails at prio 0 and 1 → primary then secondary.
- 2 emails both at prio 0 → both fire.
- Notify stays as the ultimate catch-all ("if all failed (as an option)") — `email_full_failure` already gates on `AllAttemptsFailed`; I'll note it and optionally add an explicit "notify only on total failure" toggle.

So: **flatten `groupMap[endpointType][priority]` → `ladder[priority][]*Endpoint`**, run each priority level's units in parallel, wait for the level, escalate only if ALL units in the level failed.

This is a real behavior change: today gateway Strategy B `break`s on first success within a priority group, so a second same-priority gateway is NOT attempted. Under the new rule both fire. I must flag this.

Also need to preserve:
- `isGlobalUpstreamGatewayGroup` collapse (router fallback synthetic endpoints at prio 999 → one FreeSWITCH fan-out dialstring with native failover). Must stay ONE unit.
- `detectAndRouteToBridge` — currently called per gateway priority group; should be computed once per job.
- `999` sorts last.
- `666` filtered out by `getEndpointsForNumber` (unchanged).
- `break prioLoop` semantics → replaced by level-level success check.

**Email endpoint delivery**:
- New `case "email"` in the delivery switch.
- Payload: report PDF + full fax PDF (mirrors `email_full`).
- Problem: the report PDF is generated in the notify tail via `nFR.GenerateFaxResultsPDF()` from `notifyFaxResults.Results`, which is populated by `sendResult` as legs complete. If email runs at a priority level mid-ladder, its report would only contain legs completed so far.
    - Solution: generate a **per-attempt report** for the email endpoint leg, OR defer report generation. Cleanest: for an email endpoint leg, build the report from the current `notifyFaxResults` snapshot at send time (mutex-guarded), which naturally contains all legs from *earlier* priority levels (since levels are sequential) plus any parallel siblings completed so far. Since the ladder is sequential by level, an email at a higher priority number sees all prior levels' legs. That's actually the desired semantics.
    - Need `GenerateFaxResultsPDF` to be callable with a snapshot — it already takes `nFR NotifyFaxResults` by value, but `Results` is a map (shared reference). Need to deep-copy the map under `resultsMu` before generating, to avoid a race with concurrent `sendResult` writes.
    - Also the report path is `notify_<uuid>.pdf` — a **fixed name per job**. Concurrent email endpoint legs would collide. Need a unique path per attempt (e.g. `endpoint_email_<uuid>_<callUUID>.pdf`).
- Attachment: `tiffToPdf(f.FileName)` → same as `email_full`. Must not delete a shared PDF twice; use per-attempt paths.
- Retry: reuse `retryWithBackoff`. SMTP failures — retriable? Treat network errors as retriable; 5xx SMTP as retriable. Simplest: treat any error as retriable (SMTP has no status code surface here) — or make it non-retriable to avoid duplicate emails. **Duplicate-email risk on retry is real** — need to flag: an SMTP timeout after the server accepted the message would resend. Recommend: single attempt (no retry) by default, or retry only on dial/connection errors before `DATA`. `SendEmailWithAttachment` doesn't distinguish. I'll flag this as a decision but default to **no retry** for email endpoints (matching notify behavior, which never retries).
- Leg classification: `classifyFaxResult` → `default: "delivery"` already handles `email`. Good.
- `stampAndSend` / `sendResult` — reuse so the leg lands in `fax_job_results` with `result_type=delivery`, `endpoint_type=email`, `endpoint_id=<id>`.

**Portal trace changes**:
- `fsclient.FaxResultRow` omits `endpoint_id` and `endpoints`. Add `endpoint_id` (and optionally a redacted endpoint value) so the trace shows *which* email endpoint.
- `FaxLegList.vue`: add an `email` badge / show recipient. Currently `summary()` shows `endpoint email` only when no gateway. Add endpoint_id + masked recipient.
- Consider PII: the endpoint value for email is an address. The portal already shows `endpoint_type`; exposing the address to portal admins is consistent with EndpointsView showing it. But for org-scoped users (`views/user/JobsView.vue`) there's no leg list, so no leak. OK.
- `web_faxresults.go` `faxResultTypes` already has `delivery`. Good.
- `deriveGroup` excludes delivery from the primary leg. Good — email delivery won't override the call outcome.
- `Attempts` = max attempt_number over transmission|delivery → email legs would inflate it. With no-retry email, attempt_number comes from `TotDials`/`TotTries` which are 0 for email → `attemptNumber` stays 1. Fine.
- Note: `classifyFaxResult` reads `job.Endpoints[0]` — with the ladder refactor, `ff.Endpoints` must be set to the single endpoint per unit (as it is today) so classification stays correct.

**Drain mode**:
- New `DrainState` on `Server`: `atomic.Bool` draining + `int64` inFlight + `sync.Cond`/channel for "drained" notification.
- In-flight counter: increment at inbound handler entry (right after the `connect` handshake / before ACL is fine, but best right after ACL pass so rejected calls don't count — actually count from handler entry to be safe, decrement via `defer`), and around each `SendFax` call in `queue.go`.
    - Also count queued-but-not-yet-dialed jobs? User said "blocks any new calls while the current ones complete" — so in-flight calls only. But a job sitting in retry backoff will dial a NEW call. Hmm — "current ones complete" — a job in backoff is arguably current. I'll let retries proceed (they belong to an admitted job) and note it.
- Gate inbound: after ACL pass (freeswitch_inbound.go:263), before `answer` (490) / `bridge` (394/407) → `exec("respond", "503", true)` + `c.Send("exit")` + return. **Must not** call `IPSentry.RecordFailure`.
- Gate outbound submission: `handleDocumentUpload` → 503 with a clear message. Also portal `handleSendFax` → surface it.
- Admin API: `POST /admin/drain` (enable), `POST /admin/drain/release`, `GET /admin/drain` (status: draining bool, in-flight count, since timestamp).
- Portal: admin toggle + banner; show in ActiveFaxesView.
- Fix the `FaxTracker` counter leak (router.go:211-225 drops jobs without `Complete`) — needed for drain to ever reach zero, if we rely on FaxTracker. But I'll use a **separate** counter that is strictly `defer`-balanced, so it can't leak.
- Also: `EventSocketServer.Kill()` has no callers and `close(killChan)` panics on second call — leave alone, or note.
- Optionally add a `wait` query param / blocking `GET /admin/drain?wait=60` that blocks until drained or timeout — very useful for scripted maintenance.

Now let me write the plan. I should be comprehensive but well-organized. Let me structure it:

- Summary of findings (what exists vs. what's missing)
- Part A: Routing staleness fix (do first, per user request)
- Part B: Email endpoint + global priority ladder
- Part C: Drain mode
- Part D: Portal surfacing
- Testing / verification
- Open decisions

Let me also decide: should I use `todowrite`? The instructions say use it for 3+ step tasks. But this is plan mode — I'm producing a plan, not executing. A todo list would be part of the plan. I'll skip todowrite since I'm not executing; the plan document serves that purpose. Actually, plan mode — I shouldn't create todos that imply execution. I'll skip.

Let me write the plan concisely but completely. I should note file:line references.

Let me be careful about length — comprehensive yet concise. I'll use tables and precise file:line refs.

One more thing to verify — does `docs/` have a plan location? The user didn't ask me to write a file, and plan mode forbids edits. So I'll present the plan in my response.

Let me write it.

I have everything I need. Here's the plan.

---

# Plan: Email endpoints + global priority failover, drain mode, and routing-staleness fix

## What I found

**Three of your four asks are net-new; one is a set of concrete bugs.**

| Ask | Status |
|---|---|
| `email` endpoint type | **Allowed but inert.** `validEndpointKinds` whitelists it (`portal/internal/api/handlers_admin.go:1224`), the UI offers it (`EndpointsView.vue:153`), docs document it — but `queue.go:793` `default:` warns and skips. An admin can create one today and it silently never delivers. |
| Global priority failover across types | **Does not exist.** `queue.go:130-136` groups by `EndpointType` *then* priority, and runs each type in its own goroutine (`queue.go:306`). Priorities only order *within* a type — so email could never be a failover step after gateways. |
| Drain | **Nothing exists.** No drain/maintenance/pause flag, no admission gate, no 503 anywhere. `FaxTracker.ActiveCount()` exists but is unusable as-is (see below). |
| Reprovision doesn't refresh routing | **Confirmed: 10 distinct gofaxserver-side staleness defects.** Details in Part A. |

---

## Part A — Routing staleness (do first, per your call)

You said you think it's gofaxserver memory, and you're right — but it's **ten** separate defects, not one. Ranked by likelihood of causing your symptom:

### A1. `ReloadData` reloads in the wrong order — **most likely culprit** (`server.go:387-401`)

```go
func (s *Server) ReloadData() error {
	if err := s.loadEndpoints(); err != nil { ... }        // ← runs FIRST
	if err := s.reloadTenantsAndNumbers(); err != nil { ... }
```

`loadEndpoints` resolves number-scoped endpoints by scanning `s.TenantNumbers` (`endpoints.go:143-148`) and **silently drops** the endpoint (`continue`, warn-log only) if the number isn't in the map yet. So `/admin/reload` after adding a number **drops every number-scoped endpoint for that number** — and `handleAddTenantNumber` (`web.go:416`) / `handleUpdateTenantNumber` (`web.go:432`) update `s.TenantNumbers` directly *without* calling `loadEndpoints()`, so the endpoint stays dropped until a *second* reload.

**Fix:** reload tenants/numbers → dialplan → policies → endpoints. Also have `handleAddTenantNumber` / `handleUpdateTenantNumber` / `handleDeleteTenantNumber` call `loadEndpoints()` (or at least re-run it for affected numbers).

### A2. `removeEndpoint` early-returns, leaving stale `s.Endpoints` keys (`endpoints.go:325-372`)

Tenant scope removes and `return nil` at **:334**; number scope at **:346**. Only the global path reaches the `s.Endpoints` cleanup loop at :364. `getEndpointByName` (:415) reads `s.Endpoints` and does `strings.Contains` substring matching — so it can resolve a **deleted or renamed** endpoint. `updateEndpoint` (:249) relies on `removeEndpoint`, so every endpoint edit leaves an orphan key.

**Fix:** don't early-return; clean all three maps in one pass, then return.

### A3. Incremental mutators never maintain the ACL (`endpoints.go:199-236`, `249-288`, `291-322`)

`addEndpointToDB`, `updateEndpoint`, and `addEndpoint` touch only the scope maps + `UpstreamFsGateways` + `Endpoints`. **`GatewayEndpointsACL` and `GatewayACLResolved` are never updated** — yet `fsGatewayACL` (`endpoints.go:374`) is what decides whether an inbound call is accepted *at all* and which gateway name it gets (`freeswitch_inbound.go:249-263`). Only `loadEndpoints()` rebuilds them.

**Fix:** after any incremental mutation, rebuild the ACL (or just always call `loadEndpoints()` — it's a full DB read, cheap at this scale, and every handler already calls it anyway). Simplest correct answer: **delete the incremental mutators' map-writes and make `loadEndpoints()` the single writer.**

### A4. Data races on the routing maps — **correctness + crash risk**

`loadEndpoints` replaces these under `s.mu.Lock()`. These read them **with no lock**:

| Reader | Location |
|---|---|
| `getEndpointByName` iterates `s.Endpoints` | `endpoints.go:415-431` |
| `s.UpstreamFsGateways` | `router.go:85,123,303`; `freeswitch_inbound.go:381,389,416`; `queue.go:375`; `freeswitch_outbound.go:545` |

Concurrent map iteration + write is a **Go runtime fatal** (`concurrent map iteration and map write`), not just a stale read. `go test -race` will flag every one.

**Fix:** `RLock` in `getEndpointByName`; add an `Upstreams()` snapshot accessor and route all reads through it.

### A5. `loadEndpoints` has a two-phase swap window (`endpoints.go:164-181`)

Lock released at :165 for DNS, re-acquired at :179. Between them `GatewayEndpointsACL` is **new** but `GatewayACLResolved` is **old** → hostname ACL entries mismatch and inbound calls 401. Also: if the DB query at :107 fails, it returns *before* mutating anything — so callers that already committed (`handleUpdateEndpoint:557` then `:563`) return 500 with **DB new / memory old**, recoverable only via `/admin/reload`.

**Fix:** build the new maps + resolved ACL into locals, then swap all four under one `Lock()`.

### A6. `handleRescanFSProfile` is FreeSWITCH-only (`web_gateways.go:297-305`)

Your flow's "rescan" step does **nothing** for gofaxserver memory — no `loadEndpoints()`, no tenant reload. There is no endpoint anywhere that combines a FreeSWITCH rescan with an in-memory reload.

**Fix:** new `POST /admin/freeswitch/resync` = `reloadxml` + `sofia profile <p> rescan` + full `ReloadData()` (correctly ordered). Make `/admin/freeswitch/rescan` an alias or keep both and document the difference.

### A7. `DeprovisionGateway` never reloads (`gateway_provision.go:910-959`)

Endpoint row is deliberately **retained**, maps untouched — so `GatewayEndpointsACL` stays open for a gateway FreeSWITCH no longer has. Inbound calls from that IP are accepted (no 401) then fail downstream.

**Fix:** call `loadEndpoints()`; and add an explicit "dangling endpoint" warning in `GET /admin/gateways` / the endpoints list so the retained endpoint is visible rather than silent.

### A8. `ProvisionGatewayFromEndpoint` never reloads and never syncs `ep.Endpoint` (`gateway_provision.go:974-1058`)

The reprovision path. It derives `name`/`ip` from the endpoint value but **never rewrites `ep.Endpoint`**, so if you pass an explicit `params.realm` that differs from the endpoint value's IP, the FreeSWITCH XML realm and the gofaxserver ACL value **diverge permanently**. It also doesn't re-resolve DNS for hostname-valued endpoint values.

**Fix:** call `loadEndpoints()`; optionally sync `ep.Endpoint` from `endpointValue(name, ip, params)` and reject a `params.realm` that contradicts the endpoint value (or update both).

### A9. `removeEndpoint` global path over-removes from `UpstreamFsGateways` (`endpoints.go:350-363`)

It `break`s after the first match — so with two global endpoints on the same gateway name, removing one drops the gateway from the upstream list entirely. Also the condition at :354 mixes `&&`/`||` without parens (happens to be correct, but fragile).

**Fix:** recompute `UpstreamFsGateways` from the remaining global gateway endpoints instead of surgically splicing.

### A10. `s.Endpoints` key collisions + duplicate rows (`endpoints.go:123`)

Key is `Type + "/" + Endpoint`. Two rows with the same scope+value silently overwrite. Reprovisioning via `ProvisionGateway` (path B) after a deprovision that *retained* the endpoint creates a **second** endpoint row for the same gateway → duplicate ACL entries, and `getEndpointByName` returns an arbitrary one.

**Fix:** key by `ID`; add a unique index on `(type, type_id, endpoint_type, endpoint)`; make `ProvisionGateway` detect and reuse a matching retained endpoint instead of creating a duplicate.

### A11. `UpdateGateway` doesn't roll back the XML on reload failure (`gateway_provision.go:840-842`)

Unlike `ProvisionGateway` (:750-753) and `ProvisionGatewayFromEndpoint` (:1026-1029), a failed `fsReloadGateways()` leaves the **new** file on disk with the **old** gateway loaded.

**Fix:** roll back the file (or restore the previous content) on reload failure.

> **Checked and cleared:** `loadEndpoints:123` stores `&ep` (loop-variable address). Go 1.22+ has per-iteration loop vars (`go.mod` says `go 1.22`), so this is safe — *not* your bug. It would have been a catastrophic one pre-1.22.

### A12. Diagnostics — build this first

New read-only `GET /admin/routing/explain?number=…&gateway=…` returning, side by side:
- DB rows (`endpoints`, `gateway_configs`, `tenant_numbers`)
- In-memory state (`NumberEndpoints`, `TenantEndpoints`, `Endpoints`, `UpstreamFsGateways`, `GatewayEndpointsACL`, `GatewayACLResolved`)
- FreeSWITCH state (`sofia status gateway <name>`, file present in `gateway_config_dir`)
- A computed diff flagging every mismatch

This makes the stale layer identifiable in one call instead of by restart-and-observe, and it's the regression test for A1–A11.

---

## Part B — `email` endpoint + global priority ladder

### B1. Flatten to a global priority ladder (`queue.go:130-136`, `304-803`)

Replace `groupMap[endpointType][priority][]*Endpoint` with `ladder[priority][]*Endpoint`. Semantics:

- Priorities sorted ascending, `999` always last (unchanged).
- **All endpoints at a priority level are attempted** (parallel goroutines) — this is what gives you "fire both at priority 0".
- Wait for the level; **escalate to the next priority only if every unit in the level failed**.
- On ≥1 success in a level, stop escalating.

This delivers all three of your cases:

| Config | Behaviour |
|---|---|
| gateway@0, gateway@1, email@2 | Email fires only after both gateways reject |
| email@0, email@1 | Primary, then secondary on failure |
| email@0, email@0 | Both fire |

**⚠️ Behavior change to flag:** today gateway Strategy B `break`s on first success within a priority group (`queue.go:536-541`), so a second same-priority gateway is *not* attempted. The new rule attempts all of them. This is what you asked for ("fire both at priority 0"), but it changes existing gateway and webhook behaviour. If you want to keep short-circuit for some endpoints, say so and I'll add a per-endpoint `exclusive` flag.

**Must preserve:**
- `isGlobalUpstreamGatewayGroup` (`queue.go:92-104`) — the router's synthetic prio-999 upstream endpoints (`router.go:243-252`) must stay collapsed into **one** delivery unit (a single FreeSWITCH comma-separated failover dialstring via `endpointGatewayDialstringTagged`). Model it as one unit, not N.
- `detectAndRouteToBridge` — currently called per gateway priority group (`queue.go:362`); hoist to once per job.
- `666` still filtered by `getEndpointsForNumber` (`tenants.go:219-227`) — unchanged.
- Each unit sets `ff.Endpoints = []*Endpoint{ep}` so `classifyFaxResult` (`faxjobresult.go:178`) still reads the right endpoint.

Refactor into a `deliveryUnit` struct (`priority`, `kind`, `endpoints`, `deliver func(*FaxJob) (ok bool)`) so the ladder loop is type-agnostic and each kind keeps its existing retry/backoff logic.

### B2. `email` delivery unit

New `case "email"` alongside `gateway` / `webhook` / `portal`. Per your answer: **full fax + report** (mirrors `email_full`).

- Recipients: `ep.Endpoint`, split on `;`/`,` — reuse `splitEmailRecipients` (`notify.go:639`) and `SendEmailWithAttachment` (`notify.go:658`).
- Subject/body: reuse `NotifyFaxResults.emailSubjectBody` (`notify.go:184`) with `kind = "email_full"`.
- Report PDF: `GenerateFaxResultsPDF` (`notify.go:257`) — but its output path is **fixed per job** (`notify_<uuid>.pdf`, `notify.go:259`), which collides across parallel email legs. Need a per-attempt path (`endpoint_email_<uuid>_<callUUID>.pdf`) and cleanup.
- Report **content** race: `notifyFaxResults.Results` is a map mutated by `sendResult` under `resultsMu` (`queue.go:144-153`). Snapshot it under the lock before generating. Since the ladder is sequential by level, an email at a higher priority number naturally sees every prior level's legs — exactly the desired semantics.
- Fax PDF: `tiffToPdf(f.FileName)` (`tiff.go:35`), same report-only fallback as `email_full` (`notify.go:926-949`) for partial TIFFs / missing files.
- `stampAndSend` / `sendResult` → the leg lands in `fax_job_results` as `result_type=delivery`, `endpoint_type=email`, `endpoint_id=<id>`.

**⚠️ Retry decision (needs your call):** `retryWithBackoff` on SMTP is risky — an SMTP timeout *after* the server accepted the message produces a **duplicate fax email** to the customer. `SendEmailWithAttachment` doesn't distinguish pre-`DATA` connection failures from post-`DATA` timeouts. Recommendation: **single attempt, no retry** (matches notify behaviour, which never retries), and record the failure as a leg. Say the word if you'd rather have retries with that risk.

### B3. Notify stays the ultimate catch-all

Per your note ("the notify is a catch-all if all failed (as an option)"): the notify tail already always runs after all endpoint levels (`queue.go:863-873`), and `email_full_failure` already gates on `AllAttemptsFailed` (`notify.go:909-919`). No change strictly needed. Optional addition: an explicit per-number/tenant notify flag for "notify only when all endpoint delivery failed" — I'd skip unless you want it, since `email_full_failure` covers it.

Also fix while in here: `NotifyRulesEditor.vue:23` offers `gateway` as a notify type, but `notify.go:1309-1321` is an explicit no-op stub. Either implement or remove it from the dropdown.

---

## Part C — Drain mode

### C1. State (`server.go`)

New `DrainState` on `Server`:
- `atomic.Bool` draining + `since time.Time`
- `inFlight int64` — **strictly `defer`-balanced**, incremented/decremented around each call, so it cannot leak
- `sync.Cond` (or a broadcast channel) to signal "drained"

**Do not reuse `FaxTracker.ActiveCount()`** — it has three defects that make it unusable as a drain gate:
1. Inbound calls aren't `Begin`n until **after** the blocking `answer`/`rxfax`/`bridge` sequence (`freeswitch_inbound.go:544` vs `:471-500` / `:394-407`) — so a whole inbound reception is invisible.
2. `router.go:211-225` drops jobs with a plain `return` and never calls `Complete` → `running` **leaks upward permanently**.
3. `Complete` deletes the entry (`faxtracker.go:262-264`), so there's no terminal record.

### C2. Gates

| Path | Gate | Response |
|---|---|---|
| Inbound | `freeswitch_inbound.go`, after ACL pass (:263), before `answer` (:490) / `bridge` (:394/:407) | `exec("respond","503",true)` + `c.Send("exit")` + return. **Do not** call `IPSentry.RecordFailure` — a drain is not a brute-force attempt. |
| Outbound submit | `handleDocumentUpload` (`web.go:123`) | HTTP 503 + clear message |
| Portal send | `handlers_user.go:140` | surface the 503 |

Note: **in-flight calls and already-admitted jobs run to completion** — `SendFax` (`freeswitch_outbound.go:50`) is uninterruptible (no `context`, no cancel channel), so drain waits rather than kills. Jobs in retry backoff keep retrying (they were admitted before the drain).

### C3. Admin API + portal

- `POST /admin/drain` — enable
- `POST /admin/drain/release` — disable
- `GET /admin/drain` — `{draining, since, in_flight, active_jobs}`
- `GET /admin/drain?wait=120` — block until `in_flight == 0` or timeout (for scripted maintenance windows)

Portal: admin toggle + persistent banner, plus drain state in `ActiveFaxesView.vue`. Proxy via `fsclient`; audit-log the toggles (matching `FS_PROFILE_RESCAN` / `FS_PROFILE_RESTART` in `handlers_admin_direct.go:38-61`).

---

## Part D — Portal fax log / trace

Mostly already wired — `classifyFaxResult` sends unknown endpoint types to `delivery` (`faxjobresult.go:189-191`), `faxResultTypes` already accepts `delivery` (`web_faxresults.go:48-55`), `deriveGroup` already excludes delivery from the primary leg, and `FaxResultRow` already carries `endpoint_type`. Gaps to close:

1. **`fsclient.FaxResultRow` omits `endpoint_id`** (`client.go:332-388`) — you can't tell *which* email endpoint a leg used. Add `endpoint_id` (and optionally a masked endpoint value).
2. **`FaxLegList.vue`**: `summary()` (:157-165) shows `endpoint email` only when there's no gateway; `detailRows()` (:200-202) shows an `Endpoint` row. Add endpoint ID + recipient so email failover legs are legible. Consider a distinct `email` badge.
3. **Verify `endpoint_id` flows** through `storeQueueFaxResult` (`faxjobresult.go:262`) → `web_faxresults.go` → portal.
4. **PII check**: the email endpoint value is a recipient address. `views/user/JobsView.vue` has no leg list, so org users aren't affected; portal admins already see addresses in `EndpointsView.vue`. Confirm that's the intent.

---

## Sequencing

1. **A12** diagnostics endpoint — makes everything else verifiable
2. **A1–A11** staleness fixes (A1, A2, A3, A4 first — highest impact)
3. **C** drain mode (independent of A and B)
4. **B1** ladder refactor, then **B2** email unit, then **D** portal trace

## Verification

- `go build ./...`, `go vet ./...`, `gofmt -l .`
- `go test -race ./...` — must be clean after A4; today it should flag the unlocked map reads
- Extend `gofaxserver/faxjobresult_test.go` (classification) and `web_faxresults_test.go` (`deriveGroup`) for email legs
- New tests: ladder escalation (all-fail → escalate; any-success → stop; same-priority parallel), `loadEndpoints` ordering (number added *then* reload), `removeEndpoint` no-orphan-keys, drain gate balance
- Manual: create 2 gateway + 1 email endpoint at prio 0/1/2 → confirm email fires only after both gateways fail, and appears as a `delivery`/`email` leg in the portal trace

## Open decisions for you

1. **Same-priority short-circuit change** (B1) — confirm you want all same-priority endpoints attempted, including for existing gateway/webhook endpoints.
2. **Email endpoint retry** (B2) — recommend no retry to avoid duplicate customer emails; confirm.
3. **Drain: retries** (C2) — jobs in backoff keep dialing. Freeze them too, or let them run?
4. **Drain: SIP code** — 503 is the standard "service unavailable, try later". Confirm, or prefer 480/486.

---

