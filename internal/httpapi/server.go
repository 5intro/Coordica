// Package httpapi decodes the versioned protocol and delegates business rules.
package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"coordica/internal/app"
	"coordica/internal/domain"
	"coordica/internal/jsoninput"
	"coordica/internal/localhttp"
	"coordica/internal/networkconfig"
	"coordica/internal/nodedelivery"
	"coordica/internal/selfupdate"
)

type HostLifecycle interface {
	Initialize(context.Context) (domain.HostLifecycleStatus, error)
	Status(context.Context) (domain.HostLifecycleStatus, error)
}
type Server struct {
	PRInspection    *app.PRInspection
	Host            HostLifecycle
	Service         *app.Service
	Integration     *app.Integrator
	UI              fs.FS
	ConnectionInfo  domain.ConnectionInfo
	Updates         *selfupdate.Manager
	Network         *networkconfig.Manager
	FormalExecution localhttp.FormalExecutionDiagnostic
}

// Handler combines console and runner operations for a loopback listener.
// Separate listeners must use AdminHandler and RunnerHandler instead.
func (s *Server) Handler() http.Handler { return localhttp.Guard(s.handler(true, true)) }

// AdminHandler serves the Web console and owner API. Its listener must be bound
// to loopback; node credentials are never accepted on this surface.
func (s *Server) AdminHandler() http.Handler { return localhttp.Guard(s.handler(false, true)) }

// RunnerHandler exposes only pairing and node execution operations. It may be
// mounted on the center's authenticated HTTPS listener for remote runners.
func (s *Server) RunnerHandler() http.Handler { return s.handler(true, false) }

func (s *Server) handler(runners, admin bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		value, e := s.Service.PublicHealth(r.Context())
		respond(w, value, e)
	})
	if admin {
		for _, route := range []string{"GET /api/v1/local/formal-execution", "POST /api/v1/local/formal-execution"} {
			mux.HandleFunc(route, s.auth("owner", func(w http.ResponseWriter, r *http.Request) { localhttp.FormalExecution(s.FormalExecution, w, r) }))
		}
		mux.HandleFunc("GET /api/v1/local/info", func(w http.ResponseWriter, r *http.Request) {
			respond(w, domain.LocalInfo{Mode: "center", CenterConsoleURL: s.ConnectionInfo.ConsoleURL, UpdateSupported: s.Updates != nil}, nil)
		})
	}
	if runners {
		mux.HandleFunc("POST /api/v1/runner/register", s.register)
	}
	if admin && s.Network != nil {
		mux.HandleFunc("GET /api/v1/local/network", s.auth("owner", s.Network.HTTP))
		mux.HandleFunc("POST /api/v1/local/network", s.auth("owner", s.Network.HTTP))
		mux.HandleFunc("POST /api/v1/local/network/probe", s.auth("owner", s.Network.ProbeHTTP))
	}
	if admin && s.Updates != nil {
		for _, route := range []string{"GET /api/v1/local/update", "POST /api/v1/local/update/check", "POST /api/v1/local/update/stage", "POST /api/v1/local/update/install"} {
			mux.HandleFunc(route, s.auth("owner", s.Updates.HTTP))
		}
	}
	if admin {
		registerCoordination(mux, s)
		registerAdminWorkspaces(mux, s)
		registerReviewIssues(mux, s)
		registerPRInspection(mux, s)
		registerPRExternalReviewPreview(mux, s)
		registerPRMaterial(mux, s)
	}
	chatAPI := s.auth("chat", func(w http.ResponseWriter, r *http.Request) {
		a := r.Context().Value(actorKey{}).(app.Actor)
		if !admin && a.ChatScope != domain.ChatScopeNode || !runners && a.ChatScope != domain.ChatScopeCenter {
			respond(w, nil, domain.Fail("forbidden", "chat credential does not match listener audience"))
			return
		}
		s.chatAPI(w, r)
	})
	ownerAPI, nodeAPI := s.auth("owner", s.api), s.auth("node", s.api)
	mux.HandleFunc("/api/v1/", func(w http.ResponseWriter, r *http.Request) {
		// Check the transport audience before authentication: the network
		// listener has no owner API, even when a valid owner token is supplied.
		if chatRoute(r) {
			chatAPI(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/v1/chat/") {
			http.NotFound(w, r)
			return
		}
		if runnerRoute(r) {
			if runners {
				nodeAPI(w, r)
				return
			}
		} else if admin {
			ownerAPI(w, r)
			return
		}
		http.NotFound(w, r)
	})
	if !admin {
		mux.HandleFunc("/", http.NotFound)
	} else if s.UI != nil {
		files := http.FileServer(http.FS(s.UI))
		mux.Handle("/", files)
	} else {
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "Web assets unavailable; build web first", http.StatusServiceUnavailable)
		})
	}
	return securedConsole(mux)
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	var in domain.RegisterRequest
	if e := decode(r, &in); e != nil {
		respond(w, nil, e)
		return
	}
	// The one-time pairing code is authenticated by the shared use case.
	v, e := s.Service.Register(r.Context(), in)
	respond(w, v, e)
}

// runnerRoute is the complete network execution surface. Unknown methods and
// paths never fall through to owner dispatch when new admin operations appear.
func runnerRoute(r *http.Request) bool {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/")
	if r.Method == http.MethodGet && (path == "runner/tests" || path == "runner/test-executions" || path == "runner/state" || path == "runner/local-entry" || path == "runner/dsh-resume-request" || path == "runner/pr-inspection" || path == "runner/pr-inspection/status") {
		return true
	}
	if r.Method == http.MethodPost && (path == "runner/tests" || path == "runner/register" || path == "runner/claim" || path == "runner/claim-retire" || path == "runner/presence" || path == "runner/runtime-identity" || path == "runner/requirements" || path == "runner/chat-credentials" || path == "runner/pr-inspection/receipt") {
		return true
	}
	parts := strings.Split(path, "/")
	if r.Method == http.MethodGet && len(parts) == 3 && parts[0] == "runner" && parts[1] == "test-executions" {
		return true
	}
	if r.Method == http.MethodPost && len(parts) == 3 && parts[0] == "runner" && parts[1] == "node-delivery" {
		switch parts[2] {
		case "next", "authorize", "receipt", "input":
			return true
		}
	}
	if r.Method == http.MethodPost && len(parts) == 4 && parts[0] == "runner" && parts[1] == "chat-credentials" && parts[2] != "" && parts[3] == "revoke" {
		return true
	}
	if len(parts) < 2 || parts[0] != "runs" || parts[1] == "" {
		return false
	}
	if r.Method == http.MethodGet {
		if len(parts) == 3 {
			switch parts[2] {
			case "context", "input.bundle", "dsh-binding-link", "dsh-resume-authorization", "review-evidence":
				return true
			}
		}
		return len(parts) == 2
	}
	if r.Method == http.MethodPost && len(parts) == 3 {
		switch parts[2] {
		case "heartbeat", "complete", "artifacts", "block", "request_scope", "scope-preservation", "dsh-binding-link-correction",
			"dsh-resume-evidence", "dsh-resume-claim", "dsh-resume-result", "dsh-followup-claim", "dsh-followup-prepared", "dsh-dispatch-take", "dsh-dispatch-open", "dsh-dispatch-prompt", "dsh-dispatch-report":
			return true
		}
	}
	return false
}

type actorKey struct{}

func (s *Server) auth(role string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw := r.Header.Get("Authorization")
		if !strings.HasPrefix(raw, "Bearer ") {
			respond(w, nil, domain.Fail("unauthorized", "请输入访问令牌"))
			return
		}
		a, e := s.Service.Authenticate(r.Context(), strings.TrimPrefix(raw, "Bearer "))
		if e != nil {
			respond(w, nil, e)
			return
		}
		if a.Role != role {
			respond(w, nil, domain.Fail("forbidden", "访问凭据不适用于此接口"))
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), actorKey{}, a)))
	}
}
func (s *Server) api(w http.ResponseWriter, r *http.Request) {
	a := r.Context().Value(actorKey{}).(app.Actor)
	ctx := r.Context()
	key := r.Header.Get("Idempotency-Key")
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/")
	parts := strings.Split(path, "/")
	var result any
	var err error
	if r.Method == http.MethodGet {
		switch {
		case len(parts) == 2 && parts[0] == "failure-assessments":
			result, err = (app.FailureRecoveries{Service: s.Service}).Read(ctx, a, parts[1])
		case len(parts) == 3 && parts[0] == "tasks" && parts[1] != "" && parts[2] == "publication-preview":
			result, err = s.Service.PreviewTaskPublication(ctx, a, parts[1], s.hasPublicationAdapter())
		case len(parts) == 3 && parts[0] == "candidates" && parts[1] != "" && parts[2] == "publication-preview":
			result, err = s.Service.PreviewCandidatePublication(ctx, a, parts[1], s.hasPublicationAdapter())
		case path == "leader/configuration":
			result, err = (app.LeaderConfigurations{Service: s.Service}).Read(ctx, a)
		case path == "planning/budget":
			result, err = app.ReadGoalBudget(ctx, s.Service, a)
		case path == "continuous-planning":
			result, err = s.Service.ContinuousPlanningAuthorizations(ctx, a)
		case len(parts) == 3 && parts[0] == "continuous-planning" && parts[1] != "" && parts[2] == "history":
			result, err = s.Service.ContinuousPlanningAuthorizationHistory(ctx, a, parts[1])
		case path == "tests/executions":
			result, err = s.Service.TestExecutions(ctx, a)
		case path == "tests/readiness":
			result, err = s.Service.TestReadiness(ctx, a, r.URL.Query().Get("commit"))
		case path == "system/host":
			if s.Host == nil {
				err = domain.Fail("host_setup_required", "trusted center host configuration required")
			} else {
				result, err = s.Host.Status(ctx)
			}
		case path == "system/identity":
			var status domain.CenterRuntimeStatus
			status, err = s.Service.CenterStatus(ctx, a)
			result = status.Identity
		case path == "system/host-status":
			result, err = s.Service.CenterStatus(ctx, a)
		case path == "initialization/confirmation":
			query := r.URL.Query()
			approvedVersion, parseErr := strconv.ParseInt(query.Get("version"), 10, 64)
			if parseErr != nil {
				err = domain.ErrNotFound
				break
			}
			result, err = s.Service.InitializationConfirmation(ctx, a, query.Get("project"), approvedVersion, query.Get("digest"))
		case path == "initialization/agreement-history":
			result, err = s.Service.AgreementHistory(ctx, a)
		case path == "initialization/operation":
			result, err = s.Service.InitializationOperation(ctx, a)
		case path == "initialization":
			result, err = s.Service.Initialization(ctx, a)
		case path == "state":
			var state domain.Snapshot
			state, err = s.Service.Snapshot(ctx, a)
			if err == nil {
				now := s.Service.Now()
				state.ServerTime = &now
			}
			result = state
		case len(parts) == 2 && parts[0] == "requirements":
			var before int64
			if text := r.URL.Query().Get("before"); text != "" {
				before, err = strconv.ParseInt(text, 10, 64)
				if err != nil {
					err = domain.Fail("invalid_input", "历史游标无效")
				}
			}
			if err == nil {
				result, err = s.Service.RequirementDetail(ctx, a, parts[1], before)
			}
		case path == "export":
			result, err = s.Service.Export(ctx, a)
		case path == "system/connection":
			result = s.ConnectionInfo
		case path == "runner/pr-inspection/status":
			if r.URL.RawQuery != "" || s.PRInspection == nil {
				err = domain.ErrNotFound
			} else {
				result, err = s.PRInspection.NodePatrolStatus(ctx, a)
			}
		case path == "runner/pr-inspection":
			if r.URL.RawQuery != "" || s.PRInspection == nil {
				err = domain.ErrNotFound
			} else {
				result, err = s.PRInspection.NextNodePatrol(ctx, a)
				if err == nil {
					w.Header().Set(domain.PRInspectionViewerHeader, "1")
				}
			}
		case path == "runner/dsh-resume-request":
			result, err = s.Service.NextDSHResumeRequest(ctx, a)
		case path == "runner/tests":
			result, err = s.Service.NodeTests(ctx, a, a.NodeID)
		case path == "runner/test-executions" || len(parts) == 3 && parts[0] == "runner" && parts[1] == "test-executions":
			if r.URL.RawQuery != "" {
				err = domain.Fail("invalid_input", "测试历史仅接受路径游标")
				break
			}
			cursor := ""
			if len(parts) == 3 {
				cursor = parts[2]
			}
			result, err = s.Service.NodeTestExecutions(ctx, a, cursor)
		case len(parts) == 3 && parts[0] == "nodes" && parts[2] == "tests":
			result, err = s.Service.NodeTests(ctx, a, parts[1])
		case len(parts) == 4 && parts[0] == "nodes" && parts[2] == "tests" && parts[3] == "permission":
			var v domain.NodeTestsSnapshot
			v, err = s.Service.NodeTests(ctx, a, parts[1])
			result = v.Permission
		case path == "runner/state":
			result, err = s.runnerState(w, r, a)
		case path == "runner/local-entry":
			result = domain.CenterEntry{ConsoleURL: s.ConnectionInfo.ConsoleURL, RunnerURL: s.ConnectionInfo.RunnerURL}
		case len(parts) == 3 && parts[0] == "runs" && parts[2] == "review-evidence":
			if r.URL.RawQuery != "" {
				err = domain.Fail("invalid_input", "证据接口不接受自选路径或对象")
				break
			}
			result, err = s.Service.ReadReviewEvidenceFile(ctx, a, parts[1])
		case len(parts) == 3 && parts[0] == "runs" && parts[2] == "context":
			result, err = s.Service.RunContext(ctx, a, parts[1])
		case len(parts) == 2 && parts[0] == "runs":
			result, err = s.Service.AssignmentRun(ctx, a, parts[1])
		case len(parts) == 2 && parts[0] == "dsh-binding-links",
			len(parts) == 3 && parts[0] == "runs" && parts[2] == "dsh-binding-link":
			result, err = s.Service.DSHBindingLink(ctx, a, parts[1])
		case len(parts) == 2 && parts[0] == "dsh-resume-authorizations",
			len(parts) == 3 && parts[0] == "runs" && parts[2] == "dsh-resume-authorization":
			result, err = s.Service.DSHResumeAuthorization(ctx, a, parts[1])
		case len(parts) == 3 && parts[0] == "runs" && parts[2] == "input.bundle":
			var run domain.Run
			run, err = s.Service.InputRun(ctx, a, parts[1])
			if err == nil {
				var file string
				file, err = s.Integration.InputBundle(ctx, run)
				if err == nil {
					w.Header().Set("Content-Type", "application/octet-stream")
					http.ServeFile(w, r, file)
					return
				}
			}
		default:
			err = domain.ErrNotFound
		}
		respond(w, result, err)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", 405)
		return
	}
	switch {
	case len(parts) == 3 && parts[0] == "requirements" && parts[2] == "reassess":
		var in domain.VersionRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.ReassessRequirement(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "requirements" && (parts[2] == "revise" || parts[2] == "withdraw"):
		var in domain.RequirementEdit
		if err = decode(r, &in); err == nil {
			result, err = s.Service.EditRequirement(ctx, a, key, parts[1], parts[2], in)
		}
	case path == "runner/tests":
		var in domain.NodeTestSave
		if err = decode(r, &in); err == nil {
			result, err = s.Service.SaveNodeTest(ctx, a, key, in)
		}
	case len(parts) == 4 && parts[0] == "nodes" && parts[2] == "tests" && parts[3] == "permission":
		var in domain.NodeTestPermissionSave
		if err = decode(r, &in); err == nil {
			result, err = s.Service.SetNodeTestPermission(ctx, a, key, parts[1], in)
		}
	case path == "tests/suites":
		var in domain.TestSuiteSave
		if err = decode(r, &in); err == nil {
			result, err = s.Service.SaveTestSuite(ctx, a, key, in)
		}
	case path == "tests/run":
		var in domain.VerificationRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.StartVerification(ctx, a, key, in)
		}
	case len(parts) == 3 && parts[0] == "requirements" && parts[2] == "link":
		var in domain.RequirementLinkRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.LinkRequirements(ctx, a, key, parts[1], in)
		}
	case path == "system/host/initialize" || path == "system/host/start":
		var in struct{}
		if err = decodeChat(r, &in); err == nil {
			if s.Host == nil {
				err = domain.Fail("host_setup_required", "trusted center host configuration required")
			} else {
				result, err = s.Host.Initialize(ctx)
			}
		}
	case path == "initialization/cancel":
		var in domain.VersionRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.CancelInitialization(ctx, a, key, in)
		}
	case path == "initialization/confirm-stopped":
		var in domain.StopConfirmation
		if err = decode(r, &in); err == nil {
			result, err = s.Service.ConfirmInitializationStopped(ctx, a, key, in)
		}
	case path == "initialization/analyze":
		var in domain.InitializationRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.RequestInitialization(ctx, a, key, in)
		}
	case path == "initialization/answer":
		var in domain.InitializationAnswer
		if err = decode(r, &in); err == nil {
			result, err = s.Service.AnswerInitialization(ctx, a, key, in)
		}
	case path == "initialization/revise-agreement":
		var in domain.AgreementRevisionRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.ReviseAgreement(ctx, a, key, in)
		}
	case path == "initialization/confirm":
		var in domain.InitializationConfirm
		if err = decode(r, &in); err == nil {
			result, err = s.Service.ConfirmInitialization(ctx, a, key, in)
		}
	case path == "runner/chat-credentials":
		var in domain.ChatCredentialRequest
		if err = decodeChat(r, &in); err == nil {
			result, err = s.Service.CreateNodeChatCredential(ctx, a, key, in)
		}
	case len(parts) == 4 && parts[0] == "runner" && parts[1] == "chat-credentials" && parts[3] == "revoke":
		result, err = s.Service.RevokeChatCredential(ctx, a, key, parts[2])
	case path == "chat-credentials":
		var in domain.ChatCredentialRequest
		if err = decodeChat(r, &in); err == nil {
			result, err = s.Service.CreateChatCredential(ctx, a, key, in)
		}
	case len(parts) == 3 && parts[0] == "chat-credentials" && parts[2] == "revoke":
		result, err = s.Service.RevokeChatCredential(ctx, a, key, parts[1])
	case path == "planning/consult" || path == "planning/propose":
		var in domain.ConversationInput
		if err = decodeChat(r, &in); err == nil {
			kind := "consultation"
			if path == "planning/propose" {
				kind = "proposal"
			}
			result, err = s.Service.ConsultLeader(ctx, a, key, kind, in)
		}
	case path == "planning/consult-cancel":
		var in domain.ChatCancelRequest
		if err = decodeChat(r, &in); err == nil {
			result, err = s.Service.CancelConversation(ctx, a, key, in)
		}
	case len(parts) == 3 && parts[0] == "consultation-runs" && parts[2] == "confirm-stopped":
		var in domain.StopConfirmation
		if err = decodeChat(r, &in); err == nil {
			result, err = s.Service.ConfirmConsultationStopped(ctx, a, key, parts[1], in)
		}
	case path == "system/automation/task-approval":
		var in domain.TaskApprovalAutomationRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.ConfigureTaskApprovalAutomation(ctx, a, key, in)
		}
	case path == "system/automation":
		var in domain.AutomationRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.ConfigureAutomation(ctx, a, key, in)
		}
	case path == "leader/configuration":
		var in domain.LeaderConfigureRequest
		if err = decode(r, &in); err == nil {
			result, err = (app.LeaderConfigurations{Service: s.Service}).Configure(ctx, a, key, in)
		}
	case path == "planning/budget":
		var in domain.GoalBudgetRequest
		if err = decode(r, &in); err == nil {
			result, err = app.IncreaseGoalBudget(ctx, s.Service, a, key, in)
		}
	case path == "planning/save":
		var in domain.PlanningSaveRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.SavePlanning(ctx, a, key, in)
		}
	case path == "planning/authorize":
		var in domain.VersionRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.AuthorizePlanning(ctx, a, key, in)
		}
	case path == "planning/messages" || path == "planning/evaluate":
		var in domain.PlanningMessageRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.SchedulePlanning(ctx, a, key, in)
		}
	case path == "planning/cancel":
		var in domain.VersionRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.CancelPlanning(ctx, a, key, in)
		}
	case len(parts) == 3 && parts[0] == "nodes" && parts[2] == "configure":
		var in domain.NodeConfigureRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.ConfigureNode(ctx, a, key, parts[1], in)
		}
	case path == "decisions/group/resolve":
		var in domain.DecisionGroupResolveRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.ResolveDecisionGroup(ctx, a, key, in)
		}
	case len(parts) == 3 && parts[0] == "decisions" && parts[2] == "resolve":
		var in domain.DecisionResolveRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.ResolveDecision(ctx, a, key, parts[1], in)
		}
	case path == "project/check-parameters":
		var in domain.ProjectPolicyRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.ReviseCheckParameters(ctx, a, key, in)
		}
	case path == "project/policy":
		var in domain.ProjectPolicyRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.UpdateProjectPolicy(ctx, a, key, in)
		}
	case path == "project/publication/preview":
		var in domain.PublicationTransitionRequest
		if err = decodePublicationTransition(r, &in, "expected_version", "policy"); err == nil {
			result, err = s.Service.PreviewPublicationTransition(ctx, a, in, s.hasPublicationAdapter())
		}
	case path == "project/publication/confirm":
		var in domain.PublicationTransitionConfirmation
		if err = decodePublicationTransition(r, &in, "expected_version", "policy", "preview_digest", "reason"); err == nil {
			result, err = s.Service.ConfirmPublicationTransition(ctx, a, key, in, s.hasPublicationAdapter())
		}
	case len(parts) == 4 && parts[0] == "candidates" && parts[1] != "" && parts[2] == "delivery-migration" && parts[3] == "preview":
		var in domain.CandidateDeliveryMigrationPreviewRequest
		if err = decodePublicationTransition(r, &in, "policy"); err == nil {
			if s.Integration == nil {
				err = domain.Fail("publication_unavailable", "当前 Center 无可用集成程序")
			} else {
				result, err = s.Integration.PreviewCandidateDeliveryMigration(ctx, a, parts[1], in)
			}
		}
	case len(parts) == 3 && parts[0] == "candidates" && parts[1] != "" && parts[2] == "delivery-migration":
		var in domain.CandidateDeliveryMigrationRequest
		if err = decodePublicationTransition(r, &in, "expected_digest", "policy", "reason", "action"); err == nil {
			if s.Integration == nil {
				err = domain.Fail("publication_unavailable", "当前 Center 无可用集成程序")
			} else {
				result, err = s.Integration.MigrateCandidateDelivery(ctx, a, key, parts[1], in)
			}
		}
	case path == "project/publication":
		var in domain.PublicationRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.ConfigurePublication(ctx, a, key, in)
		}
	case len(parts) == 3 && parts[0] == "candidates" && parts[2] == "ci-reference":
		var in domain.ExternalCIReferenceRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.ReferenceExternalCI(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "candidates" && parts[2] == "sync":
		var in domain.VersionRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.RequestPullRequestSync(ctx, a, key, parts[1], in)
		}
	case path == "project/open":
		var in domain.Project
		if err = decode(r, &in); err == nil {
			result, err = s.Service.CreateDraftProject(ctx, a, key, in)
		}
	case path == "project":
		var in domain.Project
		if err = decode(r, &in); err == nil {
			result, err = s.Service.CreateProject(ctx, a, key, in)
		}
	case path == "requirements":
		var in domain.Requirement
		if err = decode(r, &in); err == nil {
			result, err = s.Service.CreateRequirement(ctx, a, key, in)
		}
	case len(parts) == 2 && parts[0] == "continuous-planning" && parts[1] != "":
		var in domain.ContinuousPlanningAuthorizationRequest
		if err = decodeContinuousPlanning(r, &in); err == nil {
			result, err = s.Service.SetContinuousPlanningAuthorization(ctx, a, key, parts[1], in)
		}
	case path == "work-shares":
		var in domain.WorkShareCreateRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.CreateWorkShare(ctx, a, key, in)
		}
	case len(parts) == 3 && parts[0] == "work-shares" && parts[2] == "bind":
		var in domain.WorkShareBindRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.BindWorkShare(ctx, a, key, parts[1], in)
		}
	case path == "repository-network/retry":
		result, err = s.Integration.RetryRepositoryNetwork(ctx, a)
	case path == "task-scope/preview":
		var in domain.TaskScopePreviewRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Integration.PreviewTaskScope(ctx, a, in)
		}
	case len(parts) == 3 && parts[0] == "scope-requests" && parts[2] == "resolve":
		var in domain.ScopeResolutionRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Integration.ResolveScopeRequest(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "tasks" && parts[2] == "fixed-handoff-reconfirm-preview":
		var in domain.FixedHandoffReconfirmRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Integration.PreviewFixedHandoffReconfirm(ctx, a, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "tasks" && parts[2] == "fixed-handoff-reconfirm":
		var in domain.FixedHandoffReconfirmRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Integration.ReconfirmFixedHandoff(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "tasks" && parts[2] == "fixed-handoff-preview":
		var in domain.FixedCandidateHandoffRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Integration.PreviewFixedHandoff(ctx, a, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "tasks" && parts[2] == "fixed-handoff":
		var in domain.FixedCandidateHandoffRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Integration.HandoffFixedCandidate(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "tasks" && parts[2] == "routing":
		var in domain.TaskRoutingRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.BindTaskRouting(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "tasks" && parts[2] == "work-share":
		var in domain.TaskWorkShareRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.BindTaskWorkShare(ctx, a, key, parts[1], in)
		}
	case path == "tasks":
		var in domain.Task
		if err = decode(r, &in); err == nil {
			result, err = s.Service.CreateTask(ctx, a, key, in)
		}
	case path == "pairings":
		var in struct {
			Name string `json:"name"`
		}
		if err = decode(r, &in); err == nil {
			result, err = s.Service.CreatePairing(ctx, a, key, in.Name)
		}
	case path == "project/budget":
		var in domain.BudgetRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.ProjectBudget(ctx, a, key, in)
		}
	case len(parts) == 2 && parts[0] == "project":
		var in domain.VersionRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.ProjectAction(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "runs" && parts[2] == "confirm-stopped":
		var in domain.StopConfirmation
		if err = decode(r, &in); err == nil {
			result, err = s.Service.ConfirmStopped(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "tasks" && parts[2] == "dsh-binding-link":
		var in domain.DSHBindingLinkRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.RequestDSHBindingLink(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "runs" && parts[2] == "dsh-binding-link-correction":
		var in domain.DSHBindingLinkCorrectionReport
		if err = decode(r, &in); err == nil {
			result, err = s.Service.StageDSHBindingLinkCorrection(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "dsh-binding-links" && parts[2] == "confirm-correction":
		var in domain.DSHBindingLinkCorrectionConfirm
		if err = decode(r, &in); err == nil {
			result, err = s.Service.ConfirmDSHBindingLinkCorrection(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "runs" && parts[2] == "dsh-resume-evidence":
		var in domain.DSHResumeEvidence
		if err = decode(r, &in); err == nil {
			result, err = s.Service.ReportDSHResumeEvidence(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "dsh-resume-authorizations" && parts[2] == "request-execution":
		var in domain.DSHResumeDecision
		if err = decode(r, &in); err == nil {
			result, err = s.Service.RequestDSHResumeExecution(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "dsh-resume-authorizations" && parts[2] == "authorize":
		var in domain.DSHResumeDecision
		if err = decode(r, &in); err == nil {
			result, err = s.Service.AuthorizeDSHResume(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "dsh-resume-authorizations" && parts[2] == "dispatch-followup":
		var in domain.DSHDispatchDecision
		if err = decode(r, &in); err == nil {
			result, err = s.Service.AuthorizeDSHDispatch(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "runs" && parts[2] == "dsh-dispatch-take":
		var in domain.DSHDispatchClaim
		if err = decode(r, &in); err == nil {
			result, err = s.Service.TakeDSHDispatch(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "runs" && (parts[2] == "dsh-dispatch-open" || parts[2] == "dsh-dispatch-prompt"):
		var in domain.DSHDispatchCommand
		if err = decode(r, &in); err == nil {
			result, err = s.Service.FenceDSHDispatch(ctx, a, key, parts[1], in, parts[2] == "dsh-dispatch-prompt")
		}
	case len(parts) == 3 && parts[0] == "runs" && parts[2] == "dsh-dispatch-report":
		var in domain.DSHDispatchReport
		if err = decode(r, &in); err == nil {
			result, err = s.Service.SettleDSHDispatch(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "dsh-resume-authorizations" && parts[2] == "reserve-followup":
		var in domain.DSHFollowupResourceRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.ReserveDSHFollowup(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "dsh-resume-authorizations" && parts[2] == "release-followup":
		var in domain.DSHFollowupResourceRelease
		if err = decode(r, &in); err == nil {
			result, err = s.Service.ReleaseDSHFollowup(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "dsh-resume-authorizations" && parts[2] == "authorize-followup":
		var in domain.DSHFollowupDecision
		if err = decode(r, &in); err == nil {
			result, err = s.Service.AuthorizeDSHFollowup(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "dsh-resume-authorizations" && parts[2] == "revoke-followup":
		var in domain.DSHFollowupReference
		if err = decode(r, &in); err == nil {
			result, err = s.Service.RevokeDSHFollowup(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "runs" && parts[2] == "dsh-followup-prepared":
		var in domain.DSHFollowupClaim
		if err = decode(r, &in); err == nil {
			result, err = s.Service.RecordDSHPreparation(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "runs" && parts[2] == "dsh-followup-claim":
		var in domain.DSHFollowupClaim
		if err = decode(r, &in); err == nil {
			result, err = s.Service.ClaimDSHFollowup(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "runs" && parts[2] == "dsh-resume-claim":
		var in domain.DSHResumeClaim
		if err = decode(r, &in); err == nil {
			result, err = s.Service.ClaimDSHResume(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "runs" && parts[2] == "dsh-resume-result":
		var in domain.DSHResumeSettlement
		if err = decode(r, &in); err == nil {
			result, err = s.Service.RecordDSHResumeResult(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "tasks" && parts[1] != "" && (parts[2] == "delivery-resume" || parts[2] == "delivery-resume-preview"):
		var in domain.DeliveryResumeRequest
		if err = decode(r, &in); err == nil {
			if s.Integration == nil {
				err = domain.Fail("conflict", "Center 集成程序尚不可用")
			} else {
				if parts[2] == "delivery-resume-preview" {
					result, err = s.Integration.PreviewDeliveryResume(ctx, a, parts[1], in)
				} else {
					result, err = s.Integration.ResumeDelivery(ctx, a, key, parts[1], in)
				}
			}
		}
	case len(parts) == 3 && parts[0] == "tasks" && parts[2] == "delivery-verify":
		var in domain.HeldDeliveryVerificationRequest
		if err = decode(r, &in); err == nil {
			if s.Integration == nil {
				err = domain.Fail("conflict", "Center 集成程序尚不可用")
			} else {
				result, err = s.Integration.StartHeldDeliveryVerification(ctx, a, key, parts[1], in)
			}
		}
	case len(parts) == 3 && parts[0] == "tasks" && parts[2] == "retry-review-evidence":
		var in domain.ReviewInputRetryRequest
		if err = decode(r, &in); err == nil {
			result, err = app.RetryReviewEvidence(ctx, s.Service, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "tasks" && parts[2] == "retry-review-input":
		var in domain.ReviewInputRetryRequest
		if err = decode(r, &in); err == nil {
			result, err = app.RetryReviewInput(ctx, s.Service, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "tasks" && parts[2] == "acceptance":
		var in domain.TaskAcceptanceRequest
		if err = decode(r, &in); err == nil {
			result, err = app.ReviseTaskAcceptance(ctx, s.Service, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "tasks" && parts[2] == "tool":
		var in domain.TaskToolRequest
		if err = decode(r, &in); err == nil {
			result, err = app.ChangeTaskTool(ctx, s.Service, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "tasks" && parts[2] == "budget":
		var in domain.BudgetRequest
		if err = decodeTaskBudget(r, &in); err == nil {
			result, err = s.Service.TaskBudget(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "tasks" && parts[2] == "scope":
		var in domain.ScopeRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.Scope(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "tasks" && parts[2] == "confirm-preparation-stopped":
		var in domain.StopConfirmation
		if err = decode(r, &in); err == nil {
			result, err = s.Service.ConfirmPreparationStopped(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "tasks":
		var in domain.VersionRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.TaskAction(ctx, a, key, parts[1], parts[2], in)
		}
	case len(parts) == 3 && parts[0] == "nodes" && parts[2] == "revoke":
		result, err = s.Service.RevokeNode(ctx, a, key, parts[1])
	case len(parts) == 3 && parts[0] == "candidates" && parts[2] == "node-delivery-retry":
		var in domain.VersionRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.RetryNodeDeliveryTest(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "candidates" && parts[2] == "approve":
		var in domain.VersionRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.ApproveCandidate(ctx, a, key, parts[1], in)
		}
	case path == "runner/pr-inspection/receipt":
		var in domain.PRInspectionNodeReceipt
		if s.PRInspection == nil || r.URL.RawQuery != "" {
			err = domain.ErrNotFound
		} else if err = decode(r, &in); err == nil {
			result, err = s.PRInspection.ReceiveNodePatrol(ctx, a, key, in)
		}
	case path == "runner/runtime-identity":
		var in domain.NodeRuntimeReport
		if err = decode(r, &in); err == nil {
			err = s.Service.ReportNodeRuntime(ctx, a, in)
			if err == nil {
				result = map[string]bool{"recorded": true}
			}
		}
	case path == "runner/presence":
		var in domain.ClaimRequest
		if err = decode(r, &in); err == nil {
			err = s.Service.ReportNodePresence(ctx, a, in)
			if err == nil {
				// Existing Runner clients ignore this response. New clients
				// opt in to the typed outcome only after the authenticated
				// Center explicitly advertises its accepted contract version.
				w.Header().Set(domain.RuntimeIdentityHeader, "1")
				w.Header().Set(domain.CodexDiagnosticsHeader, "1")
				if s.PRInspection != nil && s.PRInspection.NodePatrolAdvertised(ctx, a) {
					w.Header().Set(domain.PRInspectionNodeHeader, "1")
					w.Header().Set(domain.PRInspectionViewerHeader, "1")
				}
				result = map[string]int{"delivery_outcome_version": domain.DeliveryOutcomeContractVersion}
			}
		}
	case path == "runner/node-delivery/next":
		result, err = s.Service.NextNodeDelivery(ctx, a)
	case path == "runner/node-delivery/authorize":
		var in app.NodeDeliveryOperation
		if err = decode(r, &in); err == nil {
			err = s.Service.AuthorizeNodeDelivery(ctx, a, in)
		}
	case path == "runner/node-delivery/receipt":
		var in nodedelivery.Receipt
		if err = decode(r, &in); err == nil {
			err = s.Service.ReceiveNodeDelivery(ctx, a, in)
		}
	case path == "runner/node-delivery/input":
		var in nodedelivery.Grant
		if err = decode(r, &in); err == nil {
			var path string
			path, err = s.Integration.NodeDeliveryBundle(ctx, a, in)
			if err == nil {
				w.Header().Set("Content-Type", "application/octet-stream")
				http.ServeFile(w, r, path)
				return
			}
		}
	case path == "runner/claim-retire":
		var in domain.ClaimRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.RetireClaim(ctx, a, key, in)
		}
	case path == "runner/claim":
		var in domain.ClaimRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Integration.Claim(ctx, a, key, in)
		}
	case path == "runner/requirements":
		var in domain.RequirementProposal
		if err = decode(r, &in); err == nil {
			result, err = s.Service.SubmitRequirement(ctx, a, key, in)
		}
	case len(parts) == 3 && parts[0] == "runs" && parts[2] == "scope-preservation":
		var in domain.ScopePreservationReceipt
		if err = decode(r, &in); err == nil {
			result, err = s.Service.RecordScopePreservation(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "runs" && parts[2] == "heartbeat":
		var in domain.HeartbeatRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.Heartbeat(ctx, a, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "runs" && parts[2] == "complete":
		var in domain.CompleteRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.Complete(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "runs" && parts[2] == "artifacts":
		result, err = s.Service.UploadArtifact(ctx, a, parts[1], r.Body)
	case len(parts) == 3 && parts[0] == "runs" && parts[2] == "request_scope":
		var in domain.RunScopeRequest
		if err = decode(r, &in); err == nil {
			result, err = s.Service.RequestScope(ctx, a, key, parts[1], in)
		}
	case len(parts) == 3 && parts[0] == "runs" && parts[2] == "block":
		var in struct {
			Generation int64  `json:"generation"`
			Reason     string `json:"reason"`
		}
		if err = decode(r, &in); err == nil {
			result, err = s.Service.Block(ctx, a, key, parts[1], in.Generation, in.Reason)
		}
	case path == "backups":
		if a.Role != "owner" {
			err = domain.Fail("forbidden", "需要用户权限")
		} else {
			var location string
			location, err = s.Integration.Backup(ctx, a)
			result = map[string]string{"path": location}
		}
	default:
		err = domain.ErrNotFound
	}
	respond(w, result, err)
}
func decode(r *http.Request, out any) error {
	defer r.Body.Close()
	body, err := io.ReadAll(io.LimitReader(r.Body, (1<<20)+1))
	if err != nil || len(body) > 1<<20 {
		return domain.Fail("invalid_input", "JSON请求不能超过1MiB")
	}
	var required []string
	switch out.(type) {
	case *domain.InitializationRequest:
		required = []string{"expected_version", "kind"}
	case *domain.InitializationAnswer:
		required = []string{"expected_version", "question_id", "original_text", "source"}
	case *domain.InitializationConfirm:
		required = []string{"expected_version", "digest"}
	case *domain.ProjectPolicyRequest:
		required = []string{"expected_version", "checks", "protected_paths"}
	case *domain.DeliveryResumeRequest:
		required = []string{"expected_version", "source_run_id", "expected_head", "reason"}
		var fields map[string]json.RawMessage
		if jsoninput.Decode(body, &fields, 64<<10) != nil || len(fields) != len(required) {
			return domain.Fail("invalid_input", "接续请求字段须精确匹配")
		}
		for _, name := range required {
			if _, ok := fields[name]; !ok {
				return domain.Fail("invalid_input", "接续请求字段须精确匹配")
			}
		}

	}
	if required != nil {
		if e := jsoninput.Required(body, required...); e != nil {
			return domain.Fail("invalid_input", e.Error())
		}
		if e := jsoninput.Decode(body, out, 64<<10); e != nil {
			return domain.Fail("invalid_input", e.Error())
		}
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return domain.Fail("invalid_input", "无效JSON: "+err.Error())
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return domain.Fail("invalid_input", "请求必须恰好包含一个JSON对象")
	}
	return nil
}
func respond(w http.ResponseWriter, value any, err error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err != nil {
		status := 500
		problem := domain.Problem{Code: "internal_error", Message: "中心处理失败，请查看运行日志"}
		var e *domain.Error
		var scopeErr *domain.ScopePathError
		if errors.As(err, &scopeErr) {
			problem.ScopeIssue = &scopeErr.Issue
		}
		if errors.As(err, &e) {
			problem.Code = e.Code
			problem.Message = e.Message
			switch e.Code {
			case "unauthorized":
				status = 401
			case "forbidden":
				status = 403
			case "invalid_input":
				status = 400
			case "not_found":
				status = 404
			case "claim_repository_unavailable":
				status = 500
			default:
				status = 409
			}
		} else if errors.Is(err, domain.ErrNotFound) {
			status = 404
			problem = domain.Problem{Code: "not_found", Message: "对象不存在"}
		}
		if status == 500 {
			slog.Error("API request failed", "error", err)
		}
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(problem)
		return
	}
	_ = json.NewEncoder(w).Encode(value)
}
