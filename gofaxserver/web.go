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
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/kataras/iris/v12"
	"github.com/sirupsen/logrus"
	"gofaxserver/gofaxlib"
	"gorm.io/gorm"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// loadWebPaths sets up the HTTP routes for tenant user management.
func (s *Server) loadWebPaths(app *iris.Application) {
	admin := app.Party("/admin", s.basicAuthMiddleware)
	{
		admin.Get("/reload", s.handleReloadData)
		admin.Get("/faxes", s.handleFaxes)
		admin.Get("/fax-results", s.handleListFaxResults)

		// Read-only listing endpoints (for reconciliation by external tools).
		admin.Get("/tenants", s.handleListTenants)
		admin.Get("/numbers", s.handleListTenantNumbers)
		admin.Get("/users", s.handleListTenantUsers)
		admin.Get("/endpoints", s.handleListEndpoints)

		// Tenant management endpoints.
		admin.Post("/tenant", s.handleAddTenant)
		admin.Put("/tenant/{id}", s.handleUpdateTenant)
		admin.Delete("/tenant/{id}", s.handleDeleteTenant)

		admin.Post("/fallback", s.handleFallbackNumber) // deprecated shim → creates a manual fax policy rule

		// Fax policy rules (Postgres-backed T.38/ECM/V.17 policy engine;
		// replaces the old mod_db softmodem fallback).
		admin.Get("/fax-policies", s.handleListFaxPolicies)
		admin.Post("/fax-policies", s.handleCreateFaxPolicyRule)
		admin.Put("/fax-policies/{id}", s.handleUpdateFaxPolicyRule)
		admin.Delete("/fax-policies/{id}", s.handleDeleteFaxPolicyRule)
		admin.Post("/fax-policies/{id}/expire", s.handleExpireFaxPolicyRule)
		admin.Get("/fax-policies/resolve", s.handleResolveFaxPolicy)
		admin.Get("/fax-policies/pair-states", s.handleListFaxPairStates)
		admin.Delete("/fax-policies/pair-states/{id}", s.handleDeleteFaxPairState)

		// Tenant Numbers management.
		admin.Post("/number", s.handleAddTenantNumber)
		admin.Put("/number/{id}", s.handleUpdateTenantNumber)
		admin.Delete("/number", s.handleDeleteTenantNumber)

		// Endpoints management.
		admin.Post("/endpoint", s.handleAddEndpoint)
		admin.Put("/endpoint/{id}", s.handleUpdateEndpoint)
		admin.Delete("/endpoint/{id}", s.handleDeleteEndpoint)

		// FreeSWITCH gateway provisioning (templates + combined provision calls).
		admin.Get("/gateway/templates", s.handleListGatewayTemplates)
		admin.Post("/gateway/templates", s.handleCreateGatewayTemplate)
		admin.Put("/gateway/templates/{id}", s.handleUpdateGatewayTemplate)
		admin.Delete("/gateway/templates/{id}", s.handleDeleteGatewayTemplate)
		admin.Get("/gateways", s.handleListGateways)
		admin.Post("/gateways/adopt", s.handleAdoptGateway)
		admin.Post("/gateways/from-endpoint", s.handleProvisionGatewayFromEndpoint)
		admin.Delete("/gateways/unmanaged/{name}", s.handleDeleteUnmanagedGateway)
		admin.Post("/gateway", s.handleProvisionGateway)
		admin.Put("/gateway/{name}", s.handleUpdateGateway)
		admin.Post("/gateway/{name}/endpoints", s.handleCreateGatewayAlias)
		admin.Post("/gateway/{name}/repair", s.handleRepairGateway)
		admin.Delete("/gateway/{name}", s.handleDeprovisionGateway)

		// FreeSWITCH profile control (rescan is safe; restart drops calls).
		admin.Post("/freeswitch/rescan", s.handleRescanFSProfile)
		admin.Post("/freeswitch/profile/restart", s.handleRestartFSProfile)
		// Rescan FreeSWITCH AND rebuild all in-memory routing state. Safe —
		// drops no calls. Use this instead of a profile restart.
		admin.Post("/freeswitch/resync", s.handleResyncRouting)

		// Routing diagnostics: database vs in-memory vs FreeSWITCH, with a
		// computed list of mismatches. Read-only.
		admin.Get("/routing/explain", s.handleExplainRouting)

		// Maintenance drain: refuse new calls, let in-flight calls finish.
		admin.Get("/drain", s.handleDrainStatus)
		admin.Post("/drain", s.handleStartDrain)
		admin.Post("/drain/release", s.handleReleaseDrain)

		// SIP brute-force sentry (dynamic IP banning).
		admin.Get("/security/status", s.handleSecurityStatus)
		admin.Get("/security/blocked-ips", s.handleListBlockedIPs)
		admin.Post("/security/blocked-ips", s.handleBanIP)
		admin.Delete("/security/blocked-ips/{ip}", s.handleUnbanIP)

		// Dialplan rule management (active when dialplan.source = "db").
		admin.Get("/dialplan", s.handleGetDialplan)
		admin.Post("/dialplan/rules", s.handleCreateDialplanRule)
		admin.Put("/dialplan/rules/{id}", s.handleUpdateDialplanRule)
		admin.Delete("/dialplan/rules/{id}", s.handleDeleteDialplanRule)
		admin.Post("/dialplan/rules/reorder", s.handleReorderDialplanRules)

		admin.Post("/user", s.handleAddTenantUser)
		admin.Put("/user/{id}", s.handleUpdateTenantUser)
		admin.Delete("/user/{id}", s.handleDeleteTenantUser)
	}

	// Tenant-user self-service authentication endpoint (no middleware;
	// the handler itself validates the Basic Auth credentials).
	app.Post("/tenant/user/authenticate", s.handleAuthenticateTenantUser)

	fax := app.Party("/fax", s.basicTenantUserAuthMiddleware)
	{
		fax.Post("/send", s.handleDocumentUpload)
		// New endpoint to retrieve fax logs by job UUID.
		fax.Get("/status", s.getFaxLogByUUID)
	}
}

// -------------------------
// Tenant User Web Handlers
// -------------------------

// handleAuthenticateTenantUser authenticates a tenant user using Basic Auth.
// The credentials are expected to be in the Authorization header in the format "Basic username:password".
// On successful authentication, the handler returns a JSON with a success message, API key, user ID, and tenant ID.
func (s *Server) handleAuthenticateTenantUser(ctx iris.Context) {
	const prefix = "Basic "
	authHeader := ctx.GetHeader("Authorization")
	if len(authHeader) < len(prefix) || authHeader[:len(prefix)] != prefix {
		unauthorized(ctx, s, "Missing or invalid Authorization header")
		return
	}
	encodedCredentials := authHeader[len(prefix):]
	decodedBytes, err := base64.StdEncoding.DecodeString(encodedCredentials)
	if err != nil {
		unauthorized(ctx, s, "Failed to decode credentials")
		return
	}
	credentials := string(decodedBytes)
	colonIndex := indexOf(credentials, ':')
	if colonIndex < 0 {
		unauthorized(ctx, s, "Invalid credentials format")
		return
	}
	username := credentials[:colonIndex]
	password := credentials[colonIndex+1:]
	user, err := s.AuthenticateTenantUser(username, password)
	if err != nil {
		unauthorized(ctx, s, "Authentication failed: "+err.Error())
		return
	}
	// Authentication successful.
	ctx.JSON(iris.Map{
		"message":   "authentication successful",
		"api_key":   user.APIKey,
		"user_id":   user.ID,
		"tenant_id": user.TenantID,
	})
}

// handleAddTenantUser reads a JSON payload for a new tenant user, creates the user (encrypting the password),
// and returns the created user.
func (s *Server) handleFaxes(ctx iris.Context) {
	ctx.JSON(struct {
		Active int            `json:"active"`
		Items  []*FaxRunState `json:"items"`
	}{
		Active: s.FaxTracker.ActiveCount(),
		Items:  s.FaxTracker.Snapshot(),
	})
}

// handleAddTenantUser reads a JSON payload for a new tenant user, creates the user (encrypting the password),
// and returns the created user.
func (s *Server) handleAddTenantUser(ctx iris.Context) {
	var user TenantUser
	if err := ctx.ReadJSON(&user); err != nil {
		ctx.StatusCode(http.StatusBadRequest)
		ctx.JSON(iris.Map{"error": "invalid input: " + err.Error()})
		return
	}
	if err := s.AddTenantUser(&user); err != nil {
		ctx.StatusCode(http.StatusInternalServerError)
		ctx.JSON(iris.Map{"error": "failed to add tenant user: " + err.Error()})
		return
	}
	ctx.JSON(user)
}

// handleUpdateTenantUser updates an existing tenant user using the ID provided in the URL.
func (s *Server) handleUpdateTenantUser(ctx iris.Context) {
	idStr := ctx.Params().Get("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		ctx.StatusCode(http.StatusBadRequest)
		ctx.JSON(iris.Map{"error": "invalid user id"})
		return
	}
	var user TenantUser
	if err := ctx.ReadJSON(&user); err != nil {
		ctx.StatusCode(http.StatusBadRequest)
		ctx.JSON(iris.Map{"error": "invalid input: " + err.Error()})
		return
	}
	user.ID = uint(id)
	if err := s.UpdateTenantUser(&user); err != nil {
		ctx.StatusCode(http.StatusInternalServerError)
		ctx.JSON(iris.Map{"error": "failed to update tenant user: " + err.Error()})
		return
	}
	ctx.JSON(user)
}

// handleDeleteTenantUser deletes a tenant user by its ID.
func (s *Server) handleDeleteTenantUser(ctx iris.Context) {
	idStr := ctx.Params().Get("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		ctx.StatusCode(http.StatusBadRequest)
		ctx.JSON(iris.Map{"error": "invalid user id"})
		return
	}
	if err := s.DeleteTenantUser(uint(id)); err != nil {
		ctx.StatusCode(http.StatusInternalServerError)
		ctx.JSON(iris.Map{"error": "failed to delete tenant user: " + err.Error()})
		return
	}
	ctx.JSON(iris.Map{"message": "tenant user deleted successfully"})
}

// getTenantUsers retrieves all tenant users. Optionally, you might filter these by tenant ID.
func (s *Server) getTenantUsers(ctx iris.Context) {
	var users []TenantUser
	if err := s.DB.Find(&users).Error; err != nil {
		ctx.StatusCode(http.StatusInternalServerError)
		ctx.JSON(iris.Map{"error": "failed to retrieve tenant users: " + err.Error()})
		return
	}
	ctx.JSON(users)
}

// -------------------------
// Middleware for Tenant User Authentication
// -------------------------

// basicTenantUserAuthMiddleware authenticates tenant users using Basic Auth.
// If authentication fails, it logs the attempt and responds with 401.
/*func (s *Server) basicTenantUserAuthMiddleware(ctx iris.Context) {
	const prefix = "Basic "
	authHeader := ctx.GetHeader("Authorization")
	if len(authHeader) < len(prefix) || authHeader[:len(prefix)] != prefix {
		unauthorized(ctx, s, "Missing or invalid Authorization header")
		return
	}
	encodedCredentials := authHeader[len(prefix):]
	decodedBytes, err := base64.StdEncoding.DecodeString(encodedCredentials)
	if err != nil {
		unauthorized(ctx, s, "Failed to decode credentials")
		return
	}
	credentials := string(decodedBytes)
	colonIndex := indexOf(credentials, ':')
	if colonIndex < 0 {
		unauthorized(ctx, s, "Invalid credentials format")
		return
	}
	username := credentials[:colonIndex]
	password := credentials[colonIndex+1:]
	user, err := s.AuthenticateTenantUser(username, password)
	if err != nil {
		unauthorized(ctx, s, "Authentication failed: "+err.Error())
		return
	}
	// Store the authenticated tenant user in context for downstream handlers.
	ctx.Values().Set("tenantUser", user)
	ctx.Next()
}*/

// -------------------------
// Admin Handlers for Tenant Management
// -------------------------

// handleFallbackNumber is a DEPRECATED back-compat shim for the old
// FreeSWITCH mod_db softmodem fallback. It now creates a manual dst-scoped
// fax policy rule (t38_off, applies to both call types) in Postgres.
// Expects a JSON body: {"number": "2505551234"}.
func (s *Server) handleFallbackNumber(ctx iris.Context) {
	fallbackNumber := struct {
		Number string `json:"number"`
	}{}

	if err := ctx.ReadJSON(&fallbackNumber); err != nil {
		ctx.StatusCode(http.StatusBadRequest)
		ctx.JSON(iris.Map{"error": "invalid payload: " + err.Error()})
		return
	}
	number := strings.TrimSpace(fallbackNumber.Number)
	if number == "" {
		ctx.StatusCode(http.StatusBadRequest)
		ctx.JSON(iris.Map{"error": "no fallback number provided"})
		return
	}

	rule := FaxPolicyRule{
		Scope:     PolicyScopeDst,
		DstNumber: number,
		Effect:    PolicyEffectT38Off,
		AppliesTo: "both",
		Origin:    PolicyOriginManual,
		Enabled:   true,
		Notes:     "created via deprecated /admin/fallback shim",
	}
	if err := s.DB.Create(&rule).Error; err != nil {
		ctx.StatusCode(http.StatusInternalServerError)
		ctx.JSON(iris.Map{"error": "failed to set fallback number: " + err.Error()})
		return
	}
	if err := s.reloadFaxPolicies(); err != nil {
		ctx.StatusCode(http.StatusInternalServerError)
		ctx.JSON(iris.Map{"error": "rule saved but reload failed: " + err.Error()})
		return
	}

	ctx.JSON(iris.Map{
		"success": true,
		"number":  number,
		"rule_id": rule.ID,
	})
}

// handleAddTenant creates a new tenant.
func (s *Server) handleAddTenant(ctx iris.Context) {
	var tenant Tenant
	if err := ctx.ReadJSON(&tenant); err != nil {
		ctx.StatusCode(http.StatusBadRequest)
		ctx.JSON(iris.Map{"error": "invalid payload: " + err.Error()})
		return
	}
	if err := s.DB.Create(&tenant).Error; err != nil {
		ctx.StatusCode(http.StatusInternalServerError)
		ctx.JSON(iris.Map{"error": "failed to add tenant: " + err.Error()})
		return
	}
	// Update in-memory map.
	s.mu.Lock()
	if s.Tenants == nil {
		s.Tenants = make(map[uint]*Tenant)
	}
	s.Tenants[tenant.ID] = &tenant
	s.mu.Unlock()
	ctx.JSON(tenant)
}

// handleUpdateTenant updates an existing tenant using tenant ID from the URL.
func (s *Server) handleUpdateTenant(ctx iris.Context) {
	idStr := ctx.Params().Get("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		ctx.StatusCode(http.StatusBadRequest)
		ctx.JSON(iris.Map{"error": "invalid tenant id"})
		return
	}
	var tenant Tenant
	if err := ctx.ReadJSON(&tenant); err != nil {
		ctx.StatusCode(http.StatusBadRequest)
		ctx.JSON(iris.Map{"error": "invalid payload: " + err.Error()})
		return
	}
	tenant.ID = uint(id)
	if err := s.DB.Save(&tenant).Error; err != nil {
		ctx.StatusCode(http.StatusInternalServerError)
		ctx.JSON(iris.Map{"error": "failed to update tenant: " + err.Error()})
		return
	}
	s.mu.Lock()
	s.Tenants[tenant.ID] = &tenant
	s.mu.Unlock()
	ctx.JSON(tenant)
}

// handleDeleteTenant deletes a tenant by its ID.
func (s *Server) handleDeleteTenant(ctx iris.Context) {
	idStr := ctx.Params().Get("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		ctx.StatusCode(http.StatusBadRequest)
		ctx.JSON(iris.Map{"error": "invalid tenant id"})
		return
	}
	if err := s.DB.Delete(&Tenant{}, id).Error; err != nil {
		ctx.StatusCode(http.StatusInternalServerError)
		ctx.JSON(iris.Map{"error": "failed to delete tenant: " + err.Error()})
		return
	}
	s.mu.Lock()
	delete(s.Tenants, uint(id))
	s.mu.Unlock()
	ctx.JSON(iris.Map{"message": "tenant deleted successfully"})
}

// -------------------------
// Admin Handlers for Tenant Number Management
// -------------------------

// handleAddTenantNumber reads a JSON payload and calls addTenantNumber to persist the new tenant number.
func (s *Server) handleAddTenantNumber(ctx iris.Context) {
	var tn TenantNumber
	if err := ctx.ReadJSON(&tn); err != nil {
		ctx.StatusCode(http.StatusBadRequest)
		ctx.JSON(iris.Map{"error": "invalid payload: " + err.Error()})
		return
	}
	if err := s.addTenantNumber(tn.TenantID, &tn); err != nil {
		ctx.StatusCode(http.StatusInternalServerError)
		ctx.JSON(iris.Map{"error": "failed to add tenant number: " + err.Error()})
		return
	}
	// A new number can make previously-unresolvable number-scoped endpoints
	// routable, so refresh the routing maps rather than leaving them stale
	// until the next /admin/reload.
	if err := s.loadEndpoints(); err != nil {
		s.LogManager.SendLog(s.LogManager.BuildLog(
			"Endpoint.Load",
			fmt.Sprintf("number added but endpoint reload failed (routing may be stale until /admin/reload): %v", err),
			logrus.ErrorLevel,
			map[string]interface{}{"number": tn.Number},
		))
	}
	ctx.JSON(tn)
}

// handleUpdateTenantNumber updates an existing tenant number.
func (s *Server) handleUpdateTenantNumber(ctx iris.Context) {
	idStr := ctx.Params().Get("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		ctx.StatusCode(http.StatusBadRequest)
		ctx.JSON(iris.Map{"error": "invalid tenant number id"})
		return
	}
	var tn TenantNumber
	if err := ctx.ReadJSON(&tn); err != nil {
		ctx.StatusCode(http.StatusBadRequest)
		ctx.JSON(iris.Map{"error": "invalid payload: " + err.Error()})
		return
	}
	tn.ID = uint(id)
	if err := s.DB.Save(&tn).Error; err != nil {
		ctx.StatusCode(http.StatusInternalServerError)
		ctx.JSON(iris.Map{"error": "failed to update tenant number: " + err.Error()})
		return
	}
	// Update in-memory map.
	s.mu.Lock()
	s.TenantNumbers[tn.Number] = &tn
	s.mu.Unlock()
	// The number string is the routing key for number-scoped endpoints; if it
	// changed, the old key's endpoints must be re-resolved.
	if err := s.loadEndpoints(); err != nil {
		s.LogManager.SendLog(s.LogManager.BuildLog(
			"Endpoint.Load",
			fmt.Sprintf("number updated but endpoint reload failed (routing may be stale until /admin/reload): %v", err),
			logrus.ErrorLevel,
			map[string]interface{}{"number": tn.Number},
		))
	}
	ctx.JSON(tn)
}

// handleDeleteTenantNumber deletes a tenant number.
// Expects query parameters: ?number=...&tenant_id=...
func (s *Server) handleDeleteTenantNumber(ctx iris.Context) {
	numberStr := ctx.URLParam("number")
	tenantIDStr := ctx.URLParam("tenant_id")
	if numberStr == "" || tenantIDStr == "" {
		ctx.StatusCode(http.StatusBadRequest)
		ctx.JSON(iris.Map{"error": "both number and tenant_id are required"})
		return
	}
	tenantID, err := strconv.Atoi(tenantIDStr)
	if err != nil {
		ctx.StatusCode(http.StatusBadRequest)
		ctx.JSON(iris.Map{"error": "invalid tenant_id"})
		return
	}
	if err := s.removeTenantNumber(uint(tenantID), numberStr); err != nil {
		ctx.StatusCode(http.StatusInternalServerError)
		ctx.JSON(iris.Map{"error": "failed to delete tenant number: " + err.Error()})
		return
	}
	// Endpoints scoped to the removed number can no longer resolve their key;
	// reload so they stop being offered for routing.
	if err := s.loadEndpoints(); err != nil {
		s.LogManager.SendLog(s.LogManager.BuildLog(
			"Endpoint.Load",
			fmt.Sprintf("number deleted but endpoint reload failed (routing may be stale until /admin/reload): %v", err),
			logrus.ErrorLevel,
			map[string]interface{}{"number": numberStr},
		))
	}
	ctx.JSON(iris.Map{"message": "tenant number deleted successfully"})
}

// -------------------------
// Admin Handlers for Endpoint Management
// -------------------------

// handleAddEndpoint reads a JSON payload and persists a new endpoint.
func (s *Server) handleAddEndpoint(ctx iris.Context) {
	var ep Endpoint
	if err := ctx.ReadJSON(&ep); err != nil {
		ctx.StatusCode(http.StatusBadRequest)
		ctx.JSON(iris.Map{"error": "invalid payload: " + err.Error()})
		return
	}
	if err := s.addEndpointToDB(&ep); err != nil {
		ctx.StatusCode(http.StatusInternalServerError)
		ctx.JSON(iris.Map{"error": "failed to add endpoint: " + err.Error()})
		return
	}

	err := s.loadEndpoints()
	if err != nil {
		ctx.StatusCode(http.StatusInternalServerError)
		ctx.JSON(iris.Map{"error": "added endpoint but failed to reload: " + err.Error()})
		return
	}

	ctx.JSON(ep)
}

// handleUpdateEndpoint updates an existing endpoint using the ID from the URL.
func (s *Server) handleUpdateEndpoint(ctx iris.Context) {
	idStr := ctx.Params().Get("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		ctx.StatusCode(http.StatusBadRequest)
		ctx.JSON(iris.Map{"error": "invalid endpoint id"})
		return
	}
	var ep Endpoint
	if err := ctx.ReadJSON(&ep); err != nil {
		ctx.StatusCode(http.StatusBadRequest)
		ctx.JSON(iris.Map{"error": "invalid payload: " + err.Error()})
		return
	}
	ep.ID = uint(id)
	if gwName, managed := s.gatewayManagingEndpoint(ep.ID); managed {
		ctx.StatusCode(http.StatusConflict)
		ctx.JSON(iris.Map{"error": fmt.Sprintf("endpoint is managed by gateway %q; update it via PUT /admin/gateway/%s", gwName, gwName)})
		return
	}
	// Alias endpoints are unmanaged, but their value is derived from the
	// provisioned gateway they point at — lock the value so it cannot drift
	// (scope/priority/bridge stay editable). Once the gateway is deprovisioned
	// the endpoint decouples and its value becomes editable again.
	var existing Endpoint
	if err := s.DB.First(&existing, ep.ID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			ctx.StatusCode(http.StatusNotFound)
			ctx.JSON(iris.Map{"error": "endpoint not found"})
			return
		}
		ctx.StatusCode(http.StatusInternalServerError)
		ctx.JSON(iris.Map{"error": "failed to load endpoint: " + err.Error()})
		return
	}
	if existing.EndpointType == "gateway" && ep.Endpoint != existing.Endpoint {
		gwName, _, _ := strings.Cut(existing.Endpoint, ":")
		var cnt int64
		s.DB.Model(&GatewayConfig{}).Where("name = ?", gwName).Count(&cnt)
		if cnt > 0 {
			ctx.StatusCode(http.StatusConflict)
			ctx.JSON(iris.Map{"error": fmt.Sprintf("endpoint value is derived from provisioned gateway %q; update it via PUT /admin/gateway/%s", gwName, gwName)})
			return
		}
	}
	if err := s.updateEndpoint(&ep); err != nil {
		ctx.StatusCode(http.StatusInternalServerError)
		ctx.JSON(iris.Map{"error": "failed to update endpoint: " + err.Error()})
		return
	}

	err = s.loadEndpoints()
	if err != nil {
		ctx.StatusCode(http.StatusInternalServerError)
		ctx.JSON(iris.Map{"error": "added endpoint but failed to reload: " + err.Error()})
		return
	}

	ctx.JSON(ep)
}

// handleDeleteEndpoint deletes an endpoint based on the ID provided in the URL.
func (s *Server) handleDeleteEndpoint(ctx iris.Context) {
	idStr := ctx.Params().Get("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		ctx.StatusCode(http.StatusBadRequest)
		ctx.JSON(iris.Map{"error": "invalid endpoint id"})
		return
	}
	if gwName, managed := s.gatewayManagingEndpoint(uint(id)); managed {
		ctx.StatusCode(http.StatusConflict)
		ctx.JSON(iris.Map{"error": fmt.Sprintf("endpoint is managed by gateway %q; deprovision via DELETE /admin/gateway/%s", gwName, gwName)})
		return
	}
	if err := s.removeEndpointFromDB(uint(id)); err != nil {
		ctx.StatusCode(http.StatusInternalServerError)
		ctx.JSON(iris.Map{"error": "failed to delete endpoint: " + err.Error()})
		return
	}

	err = s.loadEndpoints()
	if err != nil {
		ctx.StatusCode(http.StatusInternalServerError)
		ctx.JSON(iris.Map{"error": "added endpoint but failed to reload: " + err.Error()})
		return
	}

	ctx.JSON(iris.Map{"message": "endpoint deleted successfully"})
}

// handleDocumentUpload receives an uploaded file, validates its type, converts it to TIFF using ImageMagick, and saves it.
// handleDocumentUpload receives an uploaded document, validates it, converts it to TIFF via ImageMagick,
// and enqueues a FaxJob for processing.
// handleDocumentUpload receives an uploaded document, validates it, converts it to TIFF using ImageMagick's 'convert' command,
// and enqueues a FaxJob for processing. It also extracts the source/destination numbers from the request.
func (s *Server) handleDocumentUpload(ctx iris.Context) {
	// Maintenance drain: refuse new outbound submissions. Jobs already admitted
	// keep their retries and complete normally (see drain.go).
	if s.Drain != nil && s.Drain.Draining() {
		ctx.StatusCode(http.StatusServiceUnavailable)
		ctx.JSON(iris.Map{
			"error":     "server is draining for maintenance; new fax submissions are temporarily refused",
			"in_flight": s.Drain.InFlight(),
		})
		return
	}

	// Retrieve the file from the form (field name "document")
	file, fileHeader, err := ctx.FormFile("file")
	if err != nil {
		ctx.StatusCode(iris.StatusBadRequest)
		ctx.JSON(iris.Map{"error": "failed to get document: " + err.Error()})
		return
	}
	defer file.Close()

	// Validate file extension.
	ext := strings.ToLower(filepath.Ext(fileHeader.Filename))
	allowedExts := map[string]bool{
		".pdf":  true,
		".tif":  true,
		".tiff": true,
	}
	if !allowedExts[ext] {
		ctx.StatusCode(iris.StatusBadRequest)
		ctx.JSON(iris.Map{"error": "unsupported file type"})
		return
	}

	// Validate MIME type.
	buffer := make([]byte, 512)
	n, err := file.Read(buffer)
	if err != nil && err != io.EOF {
		ctx.StatusCode(iris.StatusInternalServerError)
		ctx.JSON(iris.Map{"error": "failed to read file header: " + err.Error()})
		return
	}
	contentType := http.DetectContentType(buffer[:n])
	allowedContentTypes := map[string]bool{
		"application/pdf": true,
		"image/tiff":      true,
		"image/x-tiff":    true,
	}
	if !allowedContentTypes[contentType] {
		ctx.StatusCode(iris.StatusBadRequest)
		ctx.JSON(iris.Map{"error": fmt.Sprintf("unsupported MIME type: %s", contentType)})
		return
	}
	// Reset file pointer after reading header.
	if _, err := file.Seek(0, 0); err != nil {
		ctx.StatusCode(iris.StatusInternalServerError)
		ctx.JSON(iris.Map{"error": "failed to reset file pointer: " + err.Error()})
		return
	}

	docID := uuid.New()

	tiff, err := pdfToTiff(docID, ext, file, fileHeader)
	if err != nil {
		ctx.StatusCode(iris.StatusInternalServerError)
		ctx.JSON(iris.Map{"error": "failed to convert file using ghostscript: " + err.Error()})
		return
	}

	// Count the converted document's pages so the job carries its true total
	// from intake (queued/in-progress jobs show transferred/total in fax
	// results and notify emails). SpanDSP's Fax-Document-Total-Pages at
	// hangup remains authoritative on the real transmission legs. A count
	// failure is non-fatal: the fax goes out regardless.
	var totalPages uint
	if n, countErr := countTiffPages(tiff); countErr != nil {
		s.LogManager.SendLog(s.LogManager.BuildLog(
			"Web",
			fmt.Sprintf("failed to count TIFF pages at intake: %v", countErr),
			logrus.WarnLevel,
			map[string]interface{}{"uuid": docID.String(), "file": tiff},
		))
	} else {
		totalPages = uint(n)
	}

	// Extract source/destination numbers and caller name from form fields.
	// Use FormValue to get additional parameters from the request.
	calleeNumber := ctx.FormValue("callee_number")
	callerNumber := ctx.FormValue("caller_number")
	//callerIdName := ctx.FormValue("caller_id_name")

	// Optional intake marker identifying the submitting system (e.g.
	// "portal"). Stored on the job's submission leg so fax results can
	// distinguish portal-originated jobs from other API submissions.
	source := ctx.FormValue("source")
	if source == "" {
		source = "user"
	}

	// todo validate sender for tenants

	// (Optionally, validate these values and return an error if missing.)

	srcNum, err := s.getNumber(callerNumber)
	if err != nil || srcNum.TenantID != ctx.Values().Get("tenantID") {
		ctx.StatusCode(iris.StatusInternalServerError)
		ctx.JSON(iris.Map{"error": "failed to validate caller number: " + err.Error()})
		return
	}

	// Create a FaxJob using the converted TIFF and the request parameters.
	faxjob := &FaxJob{
		UUID:           docID,
		CalleeNumber:   calleeNumber, // from request
		CallerIdNumber: callerNumber, // from request
		// CallerIdName:   callerIdName,   // from request
		FileName:   tiff,
		UseECM:     false,
		DisableV17: false,
		Status:     "WEBHOOK",
		// Placeholder result marking the job's origin. It must NOT look like a
		// successful transmission: this result is attached to the routing
		// progress tick and would otherwise be persisted as a successful
		// attempt row (result_text "OK", end_ts ~submit time), causing
		// consumers of /fax/status (e.g. the portal poller) to report success
		// before any real attempt has run. HangupCause "WEBHOOK" is the
		// marker used to identify and skip this placeholder.
		Result: &gofaxlib.FaxResult{
			UUID:        uuid.New(),
			StartTs:     time.Now(),
			HangupCause: "WEBHOOK",
			ResultText:  "queued",
			Success:     false,
			TotalPages:  totalPages,
		},
		SourceInfo: FaxSourceInfo{
			Timestamp:  time.Now(),
			SourceType: "webhook",
			Source:     source,
			SourceID:   ctx.Values().GetString("userID"), // Placeholder – optionally extract from request.
		},
		Ts: time.Now(),
	}

	s.FaxJobRouting <- faxjob

	// Respond to the HTTP request.
	ctx.JSON(iris.Map{
		"message":  "fax enqueued",
		"job_uuid": faxjob.UUID.String(),
	})
}

// basicTenantUserAuthMiddleware authenticates tenant users using Basic Auth.
// It expects the credentials to be in the format "username:password" in the Authorization header.
func (s *Server) basicTenantUserAuthMiddleware(ctx iris.Context) {
	const prefix = "Basic "
	authHeader := ctx.GetHeader("Authorization")
	if len(authHeader) < len(prefix) || authHeader[:len(prefix)] != prefix {
		unauthorized(ctx, s, "Missing or invalid Authorization header")
		return
	}

	encodedCredentials := authHeader[len(prefix):]
	decodedBytes, err := base64.StdEncoding.DecodeString(encodedCredentials)
	if err != nil {
		unauthorized(ctx, s, "Failed to decode credentials")
		return
	}

	credentials := string(decodedBytes)
	colonIndex := indexOf(credentials, ':')
	if colonIndex < 0 {
		unauthorized(ctx, s, "Invalid credentials format")
		return
	}

	username := credentials[:colonIndex]
	password := credentials[colonIndex+1:]

	user, err := s.AuthenticateTenantUser(username, password)
	if err != nil {
		unauthorized(ctx, s, "Authentication failed: "+err.Error())
		return
	}

	// Store the authenticated tenant user in context.
	ctx.Values().Set("tenantID", user.TenantID)
	ctx.Values().Set("userID", user.ID)
	ctx.Next()
}

// basicAuthMiddleware is a middleware that enforces Basic Authentication using an API key
func (s *Server) basicAuthMiddleware(ctx iris.Context) {
	// Retrieve the expected API key from environment variables
	var lm = s.LogManager

	expectedAPIKey := gofaxlib.Config.Web.APIKey
	if expectedAPIKey == "" {
		lm.SendLog(lm.BuildLog(
			"Web.Auth",
			"Authenticated web client",
			logrus.WarnLevel,
			map[string]interface{}{
				"ip": ctx.Values().GetString("client_ip"),
			},
		))
		// Log the error
		/*logf := LoggingFormat{
			Type:    "middleware_auth",
			Level:   logrus.ErrorLevel,
			Message: "API_KEY environment variable not set",
		}
		logf.Print()*/

		// Respond with 500 Internal Server Error
		ctx.StatusCode(http.StatusInternalServerError)
		ctx.WriteString("Internal Server Error")
		return
	}

	// Get the Authorization header
	authHeader := ctx.GetHeader("Authorization")
	if authHeader == "" {
		// Missing Authorization header
		unauthorized(ctx, s, "Authorization header missing")
		return
	}

	// Check if the Authorization header starts with "Basic "
	const prefix = "Basic "
	if len(authHeader) < len(prefix) || authHeader[:len(prefix)] != prefix {
		// Invalid Authorization header format
		unauthorized(ctx, s, "Invalid Authorization header format")
		return
	}

	// Decode the Base64 encoded credentials
	encodedCredentials := authHeader[len(prefix):]
	decodedBytes, err := base64.StdEncoding.DecodeString(encodedCredentials)
	if err != nil {
		// Failed to decode credentials
		unauthorized(ctx, s, "Failed to decode credentials")
		return
	}
	credentials := string(decodedBytes)

	// In Basic Auth, credentials are in the format "username:password"
	colonIndex := indexOf(credentials, ':')
	if colonIndex < 0 {
		// Invalid credentials format
		unauthorized(ctx, s, "Invalid credentials format")
		return
	}

	// Extract the API key (password) from the credentials
	// Username can be ignored or used as needed
	// For this example, we'll assume the API key is the password
	apiKey := credentials[colonIndex+1:]

	// Constant-time comparison to avoid leaking the key via timing.
	if subtle.ConstantTimeCompare([]byte(apiKey), []byte(expectedAPIKey)) != 1 {
		// Invalid API key
		unauthorized(ctx, s, "Invalid API key")
		return
	}

	// Authentication successful, proceed to the handler
	ctx.Next()
}

// indexOf finds the index of the first occurrence of sep in s
func indexOf(s string, sep byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == sep {
			return i
		}
	}
	return -1
}

// unauthorized responds with a 401 status and a WWW-Authenticate header
func unauthorized(ctx iris.Context, gateway *Server, message string) {
	// Log the unauthorized access attempt
	var lm = gateway.LogManager
	lm.SendLog(lm.BuildLog(
		"Web.AuthMiddleware",
		"Unauthorized web client",
		logrus.ErrorLevel,
		map[string]interface{}{
			"ip": ctx.Values().GetString("client_ip"),
		},
	))

	// Set the WWW-Authenticate header to indicate Basic Auth is required
	ctx.Header("WWW-Authenticate", `Basic realm="Restricted"`)

	// Respond with 401 Unauthorized
	ctx.StatusCode(http.StatusUnauthorized)
	ctx.WriteString(message)
}

// getFaxLogByUUID retrieves all fax job result records that match the provided UUID query parameter.
func (s *Server) getFaxLogByUUID(ctx iris.Context) {
	uuidStr := ctx.URLParam("uuid")
	if uuidStr == "" {
		ctx.StatusCode(iris.StatusBadRequest)
		ctx.JSON(iris.Map{"error": "uuid query parameter is required"})
		return
	}

	// Parse the provided UUID string.
	jobUUID, err := uuid.Parse(uuidStr)
	if err != nil {
		ctx.StatusCode(iris.StatusBadRequest)
		ctx.JSON(iris.Map{"error": "invalid uuid format: " + err.Error()})
		return
	}

	var records []FaxJobResult
	if err := s.DB.Where("job_uuid = ?", jobUUID).Find(&records).Error; err != nil {
		ctx.StatusCode(iris.StatusInternalServerError)
		ctx.JSON(iris.Map{"error": "failed to retrieve fax logs: " + err.Error()})
		return
	}

	ctx.JSON(records)
}

func (s *Server) handleReloadData(ctx iris.Context) {
	if err := s.ReloadData(); err != nil {
		ctx.StatusCode(http.StatusInternalServerError)
		ctx.JSON(iris.Map{"error": err.Error()})
		return
	}
	ctx.JSON(iris.Map{"message": "Data reloaded successfully"})
}
