package control

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/Blazzzeee/heimdall_py/internal/store"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// nowTS returns the canonical RFC3339 timestamp used for operation start/finish.
func nowTS() string { return time.Now().UTC().Format(time.RFC3339Nano) }

// inspectManifest asks the node agent to evaluate the flake's heimdall-manifest,
// returning its commands and healthcheck_url. Best-effort: failures yield nils.
func (s *Server) inspectManifest(c *gin.Context, nodeHost, flake string) (map[string]string, *string) {
	res, err := s.agent.Inspect(c.Request.Context(), nodeHost, flake)
	if err != nil {
		s.log.Warn("manifest inspection failed", "err", err)
		return nil, nil
	}
	if res.Status == "success" {
		return res.Manifest.Commands, res.Manifest.HealthcheckURL
	}
	return nil, nil
}

func queryInt(c *gin.Context, key string, def int) int {
	if v := c.Query(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

// GET /health
func (s *Server) handleHealth(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"status":    "ok",
		"timestamp": float64(time.Now().UnixNano()) / 1e9,
	})
}

// POST /services
func (s *Server) handleDeclareService(c *gin.Context) {
	ctx := c.Request.Context()
	var req declareServiceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		abort(c, http.StatusUnprocessableEntity, err.Error())
		return
	}

	node, err := s.store.GetNodeByName(ctx, req.NodeName)
	if errors.Is(err, store.ErrNotFound) {
		abort(c, http.StatusNotFound, fmt.Sprintf("Node '%s' not found", req.NodeName))
		return
	} else if err != nil {
		abort(c, http.StatusInternalServerError, err.Error())
		return
	}

	svc, err := s.store.GetServiceByNodeAndName(ctx, node.ID, req.Service)
	if errors.Is(err, store.ErrNotFound) {
		svc, err = s.store.CreateService(ctx, store.CreateServiceInput{
			NodeID:      node.ID,
			Name:        req.Service,
			ServiceUUID: req.Service,
		})
	}
	if err != nil {
		abort(c, http.StatusInternalServerError, err.Error())
		return
	}

	var manifestCommands map[string]string
	var manifestHealth *string
	if req.Flake != "" {
		manifestCommands, manifestHealth = s.inspectManifest(c, node.Host, req.Flake)
	}

	commands := svc.Commands
	if manifestCommands != nil {
		commands = manifestCommands
	}
	healthcheck := svc.HealthcheckURL
	if manifestHealth != nil {
		healthcheck = manifestHealth
	}

	if err := s.store.UpdateServiceDeclare(ctx, svc.ID,
		strOrNil(req.RepoURL), strOrNil(req.Flake), commands, healthcheck, strOrNil(req.TriggeredBy),
	); err != nil {
		abort(c, http.StatusInternalServerError, err.Error())
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  "success",
		"message": fmt.Sprintf("Service '%s' declared on node '%s'.", req.Service, req.NodeName),
	})
}

// GET /services
func (s *Server) handleListServices(c *gin.Context) {
	services, err := s.store.ListServicesWithNode(c.Request.Context())
	if err != nil {
		abort(c, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]gin.H, 0, len(services))
	for _, svc := range services {
		out = append(out, gin.H{
			"name":            svc.Name,
			"status":          svc.Status,
			"node_name":       svc.NodeName,
			"triggered_by":    svc.TriggeredBy,
			"healthcheck_url": svc.HealthcheckURL,
		})
	}
	c.JSON(http.StatusOK, out)
}

// GET /services/:name
func (s *Server) handleServiceDetail(c *gin.Context) {
	name := c.Param("name")
	svc, err := s.store.GetServiceWithNodeByName(c.Request.Context(), name)
	if errors.Is(err, store.ErrNotFound) {
		abort(c, http.StatusNotFound, fmt.Sprintf("Service '%s' not found", name))
		return
	} else if err != nil {
		abort(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"name":            svc.Name,
		"status":          svc.Status,
		"healthcheck_url": svc.HealthcheckURL,
		"node":            svc.NodeName,
		"node_host":       svc.NodeHost,
		"repo_url":        svc.RepoURL,
		"flake":           svc.Flake,
		"triggered_by":    svc.TriggeredBy,
		"created_at":      strOrNil(svc.CreatedAt),
	})
}

// POST /deploy-all
func (s *Server) handleDeployAll(c *gin.Context) {
	ctx := c.Request.Context()
	triggeredBy := c.Query("triggered_by")
	if triggeredBy == "" {
		var body struct {
			TriggeredBy string `json:"triggered_by"`
		}
		_ = c.ShouldBindJSON(&body)
		triggeredBy = body.TriggeredBy
	}

	services, err := s.store.ListServicesWithNode(ctx)
	if err != nil {
		abort(c, http.StatusInternalServerError, err.Error())
		return
	}
	if len(services) == 0 {
		c.JSON(http.StatusOK, gin.H{"status": "success", "message": "No services to deploy.", "operation_ids": []string{}})
		return
	}

	opIDs := make([]string, 0, len(services))
	for _, svc := range services {
		var healthcheck *string
		if svc.Flake != nil && *svc.Flake != "" {
			_, healthcheck = s.inspectManifest(c, svc.NodeHost, *svc.Flake)
		}
		value, kind, errMsg := resolveCommandFlake(svc, "deploy")
		opID := uuid.NewString()

		var commandFlake *string
		if kind == "flake" {
			commandFlake = &value
		}
		meta := map[string]any{
			"repo_url": svc.RepoURL, "flake": svc.Flake, "commands": svc.Commands,
			"command": "deploy", "command_flake": commandFlake, "healthcheck_url": healthcheck,
		}

		status, message := "pending", "Queued (Bulk)"
		started := nowTS()
		var finished *string
		if errMsg != "" {
			status, message = "failed", errMsg
			f := nowTS()
			finished = &f
		}
		version := "latest"
		if _, err := s.store.CreateOperation(ctx, store.CreateOperationInput{
			ID: opID, Type: "deploy", ServiceID: &svc.ID, ServiceName: &svc.Name,
			Version: &version, TriggeredBy: strOrNil(triggeredBy), Status: status,
			Message: &message, StartedAt: &started, FinishedAt: finished, Metadata: meta,
		}); err != nil {
			s.log.Error("deploy-all: create operation", "err", err)
			continue
		}

		opIDs = append(opIDs, opID)
		if errMsg != "" {
			continue
		}
		nodeName, nodeHost := svc.NodeName, svc.NodeHost
		svcName := svc.Name
		go s.runCommand(opID, svcName, nodeName, nodeHost, healthcheck, value, "deploy")
	}

	c.JSON(http.StatusOK, gin.H{
		"status":        "success",
		"message":       fmt.Sprintf("Queued %d deployments.", len(opIDs)),
		"operation_ids": opIDs,
	})
}

// POST /deploy
func (s *Server) handleDeploy(c *gin.Context) {
	ctx := c.Request.Context()
	var req deployRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		abort(c, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if req.Version == "" {
		req.Version = "latest"
	}

	svc, svcErr := s.store.GetServiceWithNodeByName(ctx, req.Service)
	svcFound := svcErr == nil
	if svcErr != nil && !errors.Is(svcErr, store.ErrNotFound) {
		abort(c, http.StatusInternalServerError, svcErr.Error())
		return
	}

	if req.NodeName == "" {
		if !svcFound {
			abort(c, http.StatusBadRequest, fmt.Sprintf("Service '%s' not declared. Please provide node_name.", req.Service))
			return
		}
		req.NodeName = svc.NodeName
	}

	node, err := s.store.GetNodeByName(ctx, req.NodeName)
	if errors.Is(err, store.ErrNotFound) {
		abort(c, http.StatusNotFound, fmt.Sprintf("Node '%s' not found", req.NodeName))
		return
	} else if err != nil {
		abort(c, http.StatusInternalServerError, err.Error())
		return
	}

	var flake *string
	if svcFound {
		flake = svc.Flake
	}
	if flake == nil || *flake == "" {
		abort(c, http.StatusBadRequest, fmt.Sprintf("Service '%s' has no flake configured. Declare the service with a flake first.", req.Service))
		return
	}

	_, healthcheck := s.inspectManifest(c, node.Host, *flake)
	value, kind, errMsg := resolveCommandFlake(svc, "deploy")

	var svcID *string
	if svcFound {
		svcID = &svc.ID
	}
	if err := s.store.SupersedePendingOps(ctx, req.Service); err != nil {
		s.log.Error("deploy: supersede ops", "err", err)
	}

	opID := uuid.NewString()
	var commandFlake *string
	if kind == "flake" {
		commandFlake = &value
	}
	meta := map[string]any{
		"repo_url": svc.RepoURL, "flake": flake, "commands": svc.Commands,
		"command": "deploy", "command_flake": commandFlake, "healthcheck_url": healthcheck,
	}
	status, message := "pending", "Queued"
	started := nowTS()
	var finished *string
	if errMsg != "" {
		status, message = "failed", errMsg
		f := nowTS()
		finished = &f
	}
	if _, err := s.store.CreateOperation(ctx, store.CreateOperationInput{
		ID: opID, Type: "deploy", ServiceID: svcID, ServiceName: &req.Service,
		Version: &req.Version, TriggeredBy: strOrNil(req.TriggeredBy), Status: status,
		Message: &message, StartedAt: &started, FinishedAt: finished, Metadata: meta,
	}); err != nil {
		abort(c, http.StatusInternalServerError, err.Error())
		return
	}

	if errMsg != "" {
		c.JSON(http.StatusOK, gin.H{"operation_id": opID, "status": "failed", "message": errMsg})
		return
	}
	go s.runCommand(opID, req.Service, req.NodeName, node.Host, healthcheck, value, "deploy")
	c.JSON(http.StatusOK, gin.H{
		"operation_id": opID, "status": "pending",
		"message": fmt.Sprintf("Deploy of %s@%s to %s queued.", req.Service, req.Version, req.NodeName),
	})
}

// POST /command
func (s *Server) handleCommand(c *gin.Context) {
	ctx := c.Request.Context()
	var req commandRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		abort(c, http.StatusUnprocessableEntity, err.Error())
		return
	}

	svc, err := s.store.GetServiceWithNodeByName(ctx, req.Service)
	if errors.Is(err, store.ErrNotFound) {
		abort(c, http.StatusBadRequest, fmt.Sprintf("Service '%s' not declared.", req.Service))
		return
	} else if err != nil {
		abort(c, http.StatusInternalServerError, err.Error())
		return
	}
	if req.NodeName == "" {
		req.NodeName = svc.NodeName
	}

	node, err := s.store.GetNodeByName(ctx, req.NodeName)
	if errors.Is(err, store.ErrNotFound) {
		abort(c, http.StatusNotFound, fmt.Sprintf("Node '%s' not found", req.NodeName))
		return
	} else if err != nil {
		abort(c, http.StatusInternalServerError, err.Error())
		return
	}

	value, kind, errMsg := resolveCommandFlake(svc, req.Command)
	s.log.Info("resolved_command_flake",
		"service", req.Service, "command", req.Command,
		"command_flake", value, "command_kind", kind, "error", errMsg,
	)

	opID := uuid.NewString()
	var commandFlake *string
	if kind == "flake" {
		commandFlake = &value
	}
	meta := map[string]any{
		"repo_url": svc.RepoURL, "flake": svc.Flake, "commands": svc.Commands,
		"command": req.Command, "command_flake": commandFlake,
	}
	status, message := "pending", "Queued"
	started := nowTS()
	var finished *string
	if errMsg != "" {
		status, message = "failed", errMsg
		f := nowTS()
		finished = &f
	}
	if _, err := s.store.CreateOperation(ctx, store.CreateOperationInput{
		ID: opID, Type: "command", ServiceID: &svc.ID, ServiceName: &req.Service,
		TriggeredBy: strOrNil(req.TriggeredBy), Status: status, Message: &message,
		StartedAt: &started, FinishedAt: finished, Metadata: meta,
	}); err != nil {
		abort(c, http.StatusInternalServerError, err.Error())
		return
	}

	if errMsg != "" {
		c.JSON(http.StatusOK, gin.H{"operation_id": opID, "status": "failed", "message": errMsg})
		return
	}
	go s.runCommand(opID, req.Service, req.NodeName, node.Host, nil, value, req.Command)
	c.JSON(http.StatusOK, gin.H{
		"operation_id": opID, "status": "pending",
		"message": fmt.Sprintf("Command '%s' queued for %s.", req.Command, req.Service),
	})
}

// POST /teardown
func (s *Server) handleTeardown(c *gin.Context) {
	ctx := c.Request.Context()
	var req teardownRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		abort(c, http.StatusUnprocessableEntity, err.Error())
		return
	}

	svc, err := s.store.GetServiceWithNodeByName(ctx, req.Service)
	if errors.Is(err, store.ErrNotFound) {
		abort(c, http.StatusBadRequest, fmt.Sprintf("Service '%s' not declared.", req.Service))
		return
	} else if err != nil {
		abort(c, http.StatusInternalServerError, err.Error())
		return
	}

	value, kind, errMsg := resolveCommandFlake(svc, "teardown")
	opID := uuid.NewString()
	var commandFlake, commandExec *string
	if kind == "flake" {
		commandFlake = &value
	}
	if kind == "exec" {
		commandExec = &value
	}
	meta := map[string]any{
		"repo_url": svc.RepoURL, "flake": svc.Flake, "commands": svc.Commands,
		"command": "teardown", "command_flake": commandFlake, "command_exec": commandExec,
	}
	status, message := "pending", "Queued"
	started := nowTS()
	var finished *string
	if errMsg != "" {
		status, message = "failed", errMsg
		f := nowTS()
		finished = &f
	}
	if _, err := s.store.CreateOperation(ctx, store.CreateOperationInput{
		ID: opID, Type: "teardown", ServiceID: &svc.ID, ServiceName: &req.Service,
		TriggeredBy: strOrNil(req.TriggeredBy), Status: status, Message: &message,
		StartedAt: &started, FinishedAt: finished, Metadata: meta,
	}); err != nil {
		abort(c, http.StatusInternalServerError, err.Error())
		return
	}

	if errMsg != "" {
		c.JSON(http.StatusOK, gin.H{"operation_id": opID, "status": "failed", "message": errMsg})
		return
	}
	go s.runCommand(opID, req.Service, svc.NodeName, svc.NodeHost, nil, value, "teardown")
	c.JSON(http.StatusOK, gin.H{
		"operation_id": opID, "status": "pending",
		"message": fmt.Sprintf("Teardown of %s queued.", req.Service),
	})
}

// POST /rollback
func (s *Server) handleRollback(c *gin.Context) {
	ctx := c.Request.Context()
	var req rollbackRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		abort(c, http.StatusUnprocessableEntity, err.Error())
		return
	}

	var svcID *string
	if svc, err := s.store.GetServiceByName(ctx, req.Service); err == nil {
		svcID = &svc.ID
	}

	opID := uuid.NewString()
	started := nowTS()
	message := "Queued"
	if _, err := s.store.CreateOperation(ctx, store.CreateOperationInput{
		ID: opID, Type: "rollback", ServiceID: svcID, ServiceName: &req.Service,
		TargetVersion: &req.TargetVersion, TriggeredBy: strOrNil(req.TriggeredBy),
		Message: &message, StartedAt: &started,
	}); err != nil {
		abort(c, http.StatusInternalServerError, err.Error())
		return
	}

	go s.runRollback(opID, req.Service, req.TargetVersion)
	c.JSON(http.StatusOK, gin.H{
		"operation_id": opID, "status": "pending",
		"message": fmt.Sprintf("Rollback of %s to %s queued.", req.Service, req.TargetVersion),
	})
}

// GET /operations/audit
func (s *Server) handleAudit(c *gin.Context) {
	limit := queryInt(c, "limit", 50)
	ops, err := s.store.ListOperations(c.Request.Context(), int64(limit))
	if err != nil {
		abort(c, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]gin.H, 0, len(ops))
	for _, op := range ops {
		out = append(out, gin.H{
			"id": op.ID, "type": op.Type, "service": op.ServiceName, "status": op.Status,
			"triggered_by": op.TriggeredBy, "created_at": op.CreatedAt, "message": op.Message,
		})
	}
	c.JSON(http.StatusOK, out)
}

// GET /operations
func (s *Server) handleListOperations(c *gin.Context) {
	limit := queryInt(c, "limit", 20)
	ctx := c.Request.Context()
	ops, err := s.store.ListOperations(ctx, int64(limit))
	if err != nil {
		abort(c, http.StatusInternalServerError, err.Error())
		return
	}
	total, err := s.store.CountOperations(ctx)
	if err != nil {
		abort(c, http.StatusInternalServerError, err.Error())
		return
	}
	items := make([]gin.H, 0, len(ops))
	for _, op := range ops {
		items = append(items, gin.H{
			"id": op.ID, "type": op.Type, "status": op.Status, "service": op.ServiceName,
			"version": op.Version, "target_version": op.TargetVersion,
			"message": op.Message, "error": op.Error,
			"started_at": epochPtr(op.StartedAt), "finished_at": epochPtr(op.FinishedAt),
		})
	}
	c.JSON(http.StatusOK, gin.H{"operations": items, "total": total})
}

// GET /operations/:operation_id
func (s *Server) handleGetOperation(c *gin.Context) {
	op, err := s.store.GetOperationByID(c.Request.Context(), c.Param("operation_id"))
	if errors.Is(err, store.ErrNotFound) {
		abort(c, http.StatusNotFound, "Operation not found.")
		return
	} else if err != nil {
		abort(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, operationStatusResponse{
		ID:             op.ID,
		Type:           op.Type,
		Status:         op.Status,
		Service:        deref(op.ServiceName),
		StartedAt:      epochOrZero(op.StartedAt),
		FinishedAt:     epochPtr(op.FinishedAt),
		Message:        deref(op.Message),
		Error:          op.Error,
		Version:        op.Version,
		TargetVersion:  op.TargetVersion,
		HealthcheckURL: metaString(op.Metadata, "healthcheck_url"),
	})
}

// POST /nodes
func (s *Server) handleRegisterNode(c *gin.Context) {
	ctx := c.Request.Context()
	var req registerNodeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		abort(c, http.StatusUnprocessableEntity, err.Error())
		return
	}

	node, err := s.store.GetNodeByNameOrUUID(ctx, req.Name, req.UUID)
	var message string
	if errors.Is(err, store.ErrNotFound) {
		if _, err := s.store.CreateNode(ctx, req.Name, req.UUID, req.Host); err != nil {
			abort(c, http.StatusInternalServerError, err.Error())
			return
		}
		message = fmt.Sprintf("Node '%s' registered successfully.", req.Name)
	} else if err != nil {
		abort(c, http.StatusInternalServerError, err.Error())
		return
	} else {
		if err := s.store.UpdateNode(ctx, node.ID, req.Name, req.Host); err != nil {
			abort(c, http.StatusInternalServerError, err.Error())
			return
		}
		message = fmt.Sprintf("Node '%s' updated successfully.", req.Name)
	}
	c.JSON(http.StatusOK, gin.H{"status": "success", "message": message})
}

// GET /nodes
func (s *Server) handleListNodes(c *gin.Context) {
	nodes, err := s.store.ListNodes(c.Request.Context())
	if err != nil {
		abort(c, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]gin.H, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, gin.H{
			"name": n.Name, "uuid": n.UUID, "host": n.Host, "status": n.Status,
			"fail_count": n.FailCount, "last_seen": n.LastSeen,
		})
	}
	c.JSON(http.StatusOK, out)
}
