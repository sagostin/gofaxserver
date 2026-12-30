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
	"fmt"
	"github.com/kataras/iris/v12"
	"github.com/sirupsen/logrus"
	"gofaxserver/gofaxlib"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"log"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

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
	NumberEndpoints map[string][]*Endpoint `json:"number_endpoints,omitempty"`
	// Endpoints indexes every endpoint by ID. Keying by "type/value" used to
	// make two rows with the same scope and value silently overwrite each
	// other, so a reprovisioned gateway (which can leave a retained endpoint
	// behind) could shadow the live one and getEndpointByName returned an
	// arbitrary row. Guarded by mu; written only by loadEndpoints.
	Endpoints           map[uint]*Endpoint `json:"endpoints,omitempty"`
	GatewayEndpointsACL []string           `json:"gateway_endpoint_acl,omitempty"` // allowed source IPs/hosts for SIP trunks
	// GatewayACLResolved maps hostname-valued GatewayEndpointsACL entries to
	// their last successfully resolved IPs. Populated by loadEndpoints and
	// refreshed by the gateway monitor so far-end IP changes are picked up
	// automatically. Guarded by mu.
	GatewayACLResolved map[string][]string `json:"gateway_acl_resolved,omitempty"`
	UpstreamFsGateways []string            `json:"upstream_fs_gateways"` // upstream gateway names defined in the global endpoints config/DB
	FaxTracker         *FaxTracker         `json:"fax_tracker,omitempty"`
	// Drain gates new calls during maintenance while letting in-flight calls
	// complete. See drain.go.
	Drain *DrainState `json:"drain,omitempty"`
	// stopping is set once a shutdown signal arrives. Unfinished received
	// faxes are then left for the next start. See recovery.go.
	stopping atomic.Bool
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

// Dialplan returns the active DialplanManager (hot-reload safe). Falls back
// to the built-in defaults if none has been stored yet, so callers never
// dereference a nil manager.
func (s *Server) Dialplan() *DialplanManager {
	if dm := s.dialplan.Load(); dm != nil {
		return dm
	}
	return NewDialplanManager(DefaultTransformationRules())
}

func NewServer() *Server {
	return &Server{FaxJobRouting: make(chan *FaxJob),
		Tenants:         make(map[uint]*Tenant),
		TenantNumbers:   make(map[string]*TenantNumber),
		TenantEndpoints: make(map[uint][]*Endpoint),
		NumberEndpoints: make(map[string][]*Endpoint),
		pairStates:      make(map[string]*FaxPairState),
		Drain:           NewDrainState(),
	}
}

func (s *Server) Start() {
	if gofaxlib.Config.Loki.Job == "" {
		gofaxlib.Config.Loki.Job = "faxserver"
	}

	/*err := godotenv.Load()
	if err != nil {
		return
	}*/

	logManager := gofaxlib.NewLogManager(gofaxlib.NewLokiClient())
	logManager.LoadTemplates()
	s.LogManager = logManager

	s.FaxTracker = NewFaxTracker()

	s.LogManager.SendLog(s.LogManager.BuildLog(
		"Server.StartUp",
		fmt.Sprintf("starting gofaxserver"),
		logrus.InfoLevel,
		nil,
	))

	// In "config" mode the dialplan is static and can be loaded immediately.
	// In "db" mode it is loaded after the database connection below.
	if dialplanSource() == "config" {
		s.dialplan.Store(loadDialplan())
		s.LogManager.SendLog(s.LogManager.BuildLog(
			"Server.StartUp",
			fmt.Sprintf("loaded dialplan and transformations (source=config)"),
			logrus.InfoLevel,
			nil,
		))
	}

	// Shut down receiving lines when killed
	sigchan := make(chan os.Signal, 1)
	signal.Notify(sigchan, syscall.SIGTERM, syscall.SIGINT)
	stopchan := make(chan os.Signal, 1)
	signal.Notify(stopchan, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		<-stopchan
		s.stopping.Store(true)
	}()

	db, err := gorm.Open(postgres.Open(getPostgresDSN()), &gorm.Config{})
	if err != nil {
		s.LogManager.SendLog(s.LogManager.BuildLog(
			"Server.StartUp",
			"failed to connect to database: %v",
			logrus.ErrorLevel,
			/*		map[string]interface{}{
					"module": "Configuration",
				},*/
			nil,
			err,
		))
	}
	s.DB = db

	err = s.migrateSchema()
	if err != nil {
		s.LogManager.SendLog(s.LogManager.BuildLog(
			"Server.StartUp",
			"failed to connect to migrate schema: %v",
			logrus.ErrorLevel,
			/*		map[string]interface{}{
					"module": "Configuration",
				},*/
			nil,
			err,
		))
	}
	s.LogManager.SendLog(s.LogManager.BuildLog(
		"Server.StartUp",
		fmt.Sprintf("connected to database"),
		logrus.InfoLevel,
		nil,
	))

	if err := s.seedGatewayTemplates(); err != nil {
		s.LogManager.SendLog(s.LogManager.BuildLog(
			"Server.StartUp",
			fmt.Sprintf("failed to seed gateway templates: %v", err),
			logrus.ErrorLevel,
			nil,
		))
	}

	// Load the Postgres-backed fax policy rules (T.38/ECM/V.17) and the
	// persisted flip-flop pair state. These replace the old FreeSWITCH
	// mod_db softmodem fallback and the in-memory pair map.
	if err := s.reloadFaxPolicies(); err != nil {
		s.LogManager.SendLog(s.LogManager.BuildLog(
			"Server.StartUp",
			fmt.Sprintf("failed to load fax policies: %v", err),
			logrus.ErrorLevel,
			nil,
		))
	}
	s.loadPairStates()

	if dialplanSource() == "db" {
		dm, err := s.loadDialplanFromDB()
		if err != nil {
			// Never store a nil manager: every routed call dereferences it.
			// Fall back to the built-in defaults until a successful reload.
			s.LogManager.SendLog(s.LogManager.BuildLog(
				"Server.StartUp",
				fmt.Sprintf("failed to load dialplan from database (using built-in defaults until reload): %v", err),
				logrus.ErrorLevel,
				nil,
			))
			dm = NewDialplanManager(DefaultTransformationRules())
		}
		s.dialplan.Store(dm)
		s.LogManager.SendLog(s.LogManager.BuildLog(
			"Server.StartUp",
			fmt.Sprintf("loaded dialplan and transformations (source=db)"),
			logrus.InfoLevel,
			nil,
		))
	}

	err = s.loadTenantNumbers()
	if err != nil {
		s.LogManager.SendLog(s.LogManager.BuildLog(
			"Server.StartUp",
			"failed to connect to load numbers: %v",
			logrus.FatalLevel,
			/*		map[string]interface{}{
					"module": "Configuration",
				},*/
			nil,
			err,
		))
	}
	err = s.loadTenants()
	if err != nil {
		s.LogManager.SendLog(s.LogManager.BuildLog(
			"Server.StartUp",
			"failed to connect to load tenants: %v",
			logrus.FatalLevel,
			/*		map[string]interface{}{
					"module": "Configuration",
				},*/
			nil,
			err,
		))
	}

	err = s.loadEndpoints()
	if err != nil {
		s.LogManager.SendLog(s.LogManager.BuildLog(
			"Server.StartUp",
			"failed to connect to load endpoints: %v",
			logrus.FatalLevel,
			/*		map[string]interface{}{
					"module": "Configuration",
				},*/
			nil,
			err,
		))
	}

	s.LogManager.SendLog(s.LogManager.BuildLog(
		"Server.StartUp",
		fmt.Sprintf("loaded tenants, numbers, and endpoints"),
		logrus.InfoLevel,
		nil,
	))

	// start the router
	queue := NewQueue(s)
	go queue.Start()

	router := NewRouter(s)
	go router.Start()

	s.Router = router
	s.Queue = queue

	// start the gateway registration monitor (no-op unless gateways with
	// register=true are provisioned; disabled when gateway_monitor_seconds < 0)
	go s.startGatewayMonitor()

	// start the temp-file janitor (removes orphaned fax files from temp_dir;
	// see tempclean.go)
	go s.startTempJanitor()

	// start the SIP brute-force sentry AFTER endpoints are loaded: banning
	// decisions consult the gateway ACLs, and persisted bans are re-applied
	// to the firewall here (no-op when security.enabled = false).
	if sentry, err := newIPSentry(s); err != nil {
		s.LogManager.SendLog(s.LogManager.BuildLog(
			"Server.StartUp",
			fmt.Sprintf("failed to start IP sentry: %v", err),
			logrus.ErrorLevel,
			nil,
		))
	} else if sentry != nil {
		s.IPSentry = sentry
		sentry.Start()
	}

	s.LogManager.SendLog(s.LogManager.BuildLog(
		"Server",
		fmt.Sprintf("started queue and router"),
		logrus.InfoLevel,
		nil,
	))

	// re-queue faxes the previous run received but never delivered. Must be
	// listed before the event socket starts (see recovery.go).
	s.recoverFaxes(s.findStrandedFaxes())

	// start freeswitch inbound event socket server
	fsSocket := NewEventSocketServer(s)
	fsSocket.Start()
	go func() {
		select {
		case err := <-fsSocket.Errors():
			s.LogManager.SendLog(s.LogManager.BuildLog(
				"Server.StartUp",
				"error received from fs socket: %v",
				logrus.ErrorLevel,
				nil,
				err,
			))
		}
	}()
	s.FsSocket = fsSocket

	// start web server
	// todo

	webIris := iris.New()

	s.loadWebPaths(webIris)
	webIris.Get("/health", func(ctx iris.Context) {
		ctx.StatusCode(200)
		return
	})

	s.LogManager.SendLog(s.LogManager.BuildLog(
		"Server",
		"started web server on %s",
		logrus.InfoLevel,
		nil, gofaxlib.Config.Web.Listen,
	))

	err = webIris.Listen(gofaxlib.Config.Web.Listen)
	if err != nil {
		s.LogManager.SendLog(s.LogManager.BuildLog(
			"Server.Web",
			"GenericError",
			logrus.FatalLevel,
			/*		map[string]interface{}{
					"module": "Configuration",
				},*/
			nil,
			err,
		))
	}

	select {
	case sig := <-sigchan:
		fmt.Print("Received ", sig, ", killing all channels")
		time.Sleep(3 * time.Second)
		//logger.Logger.Print("Terminating")
		os.Exit(0)
	}
}

// loadDialplan builds the DialplanManager from configuration.
//
// If the `dialplan` section is absent from config.json, the built-in default
// rules are used (see DefaultTransformationRules). If the section is present,
// its rules fully replace the defaults — an empty rules list disables
// transformation entirely. An invalid pattern falls back to the defaults so
// a typo can never silently break routing.
func loadDialplan() *DialplanManager {
	cfg := gofaxlib.Config.Dialplan
	if cfg == nil {
		return NewDialplanManager(DefaultTransformationRules())
	}

	rules := make([]TransformationRule, 0, len(cfg.Rules))
	for _, r := range cfg.Rules {
		rule, err := compileRule(r.Pattern, r.Replacement)
		if err != nil {
			log.Printf("Dialplan: invalid pattern %q (%v); falling back to default rules", r.Pattern, err)
			return NewDialplanManager(DefaultTransformationRules())
		}
		rules = append(rules, rule)
	}
	return NewDialplanManager(rules)
}

// ReloadData reloads tenants, numbers, endpoints, dialplan and fax policies
// from the database, updating the in-memory state.
//
// ORDER MATTERS: tenants and numbers are reloaded BEFORE endpoints.
// loadEndpoints resolves number-scoped endpoints to their phone-number key by
// scanning s.TenantNumbers, and drops (with only a warning) any endpoint whose
// tenant number is not in memory yet. Reloading endpoints first meant a number
// added since the last reload lost every one of its number-scoped endpoints
// until a SECOND reload — which is why gateway/endpoint changes could appear
// not to take effect.
func (s *Server) ReloadData() error {
	if err := s.reloadTenantsAndNumbers(); err != nil {
		return fmt.Errorf("failed to reload tenants: %w", err)
	}
	if err := s.reloadDialplan(); err != nil {
		return fmt.Errorf("failed to reload dialplan: %w", err)
	}
	if err := s.reloadFaxPolicies(); err != nil {
		return fmt.Errorf("failed to reload fax policies: %w", err)
	}
	// Endpoints last: they depend on the tenant/number maps built above.
	if err := s.loadEndpoints(); err != nil {
		return fmt.Errorf("failed to reload endpoints: %w", err)
	}
	return nil
}
