package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"coordica/internal/agent"
	"coordica/internal/domain"
	"coordica/internal/gitops"
	"coordica/internal/process"
)

func (r *Runner) perform(parent context.Context, record spool, clock responseClock) {
	assignment := record.Assignment
	completion := domain.CompleteRequest{Generation: assignment.Run.Generation, Status: "failed", Quiescent: true}
	outcomeEnabled := enableDeliveryOutcome(assignment.Run)
	observation := newDeliveryObservation(assignment.Run.Kind)
	setOutcome := func(err error) {
		if outcomeEnabled {
			completion.DeliveryOutcome = observation.report(assignment.Run.Kind, assignment.Task.ArtifactType, completion, err)
		}
	}
	var evidenceLog *evidence
	var reviewSidecar *reviewEvidenceSidecar
	var outputText string
	finish := func(err error) {
		if reviewSidecar != nil {
			if completion.Quiescent && !errors.Is(err, process.ErrTreeNotStopped) {
				err = errors.Join(err, reviewSidecar.remove())
			} else {
				reviewSidecar.root.Close()
			}
			reviewSidecar = nil
		}
		if errors.Is(err, process.ErrTreeNotStopped) {
			completion.Quiescent = false
			if errors.Is(err, gitops.ErrGit) || errors.Is(err, gitops.ErrOutputLimit) {
				// The recorded PID belongs to the Agent, not a later Git command.
				// Never use its dead group as evidence for an uncertain Git tree.
				record.PID = 0
			}
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			completion.Status = "stopped"
		}
		completion.ElapsedSeconds = int64(time.Since(record.StartedAt) / time.Second)
		if err != nil {
			if assignment.Run.Kind == "implement" || errors.Is(err, agent.ErrExecutionPreflight) ||
				errors.Is(err, agent.ErrExecutionCommandDenied) || errors.Is(err, agent.ErrExecutionStartupEncoding) || errors.Is(err, agent.ErrExecutionNetwork) {
				setExecutionFailure(&completion, err)
			}
			completion.Detail = shortDetail(err)
			if completion.ExecutionFailureCode == "environment_unready" || completion.ExecutionFailureCode == "command_denied" || completion.ExecutionFailureCode == "scope_violation" {
				// Local evidence remains in the original run directory; avoid
				// exporting raw paths/command/proxy output for these failures.
				completion.Detail = completion.ExecutionFailureCode
				if localFailure := agent.ExecutionFailureDetail(err, completion.Quiescent); localFailure != "" {
					completion.Detail += ": " + localFailure
				}
				outputText = ""
			}
			if !outcomeEnabled && strings.TrimSpace(outputText) != "" {
				text, cut := boundedText(r.safeText(outputText), 2048)
				completion.Detail += "; agent output: " + text
				if cut {
					completion.Detail += " [truncated]"
				}
			}
			completion.Detail = r.safeText(completion.Detail)
			if outcomeEnabled {
				setOutcome(err)
				completion.Detail = completion.DeliveryOutcome.Diagnosis
			}
			r.report("run.failed", assignment.Run.ID, completion.Detail)
		}
		setOutcome(err)
		if outcomeEnabled && (err != nil || completion.Status != "succeeded" || completion.DeliveryOutcome.Outcome == "blocked") {
			completion.Detail = completion.DeliveryOutcome.Diagnosis
		}
		if evidenceLog != nil {
			if logErr := r.closeRunEvidence(evidenceLog, &completion); logErr != nil {
				setOutcome(errors.Join(err, logErr))
				if outcomeEnabled {
					completion.Detail = completion.DeliveryOutcome.Diagnosis
				}
				r.report("evidence.failed", assignment.Run.ID, completion.Detail)
			}
		}
		if record.Intent != nil {
			// Receipt replay must precede Complete, including after a restart.
			if record.Intent.Settled {
				completion.Detail = record.Intent.Completion.Detail
				completion.ScopePreservation = record.Intent.Completion.ScopePreservation
				if outcomeEnabled && completion.IntentStatus == "scope_requested" && completion.ScopePreservation == nil {
					observation.changes = nil
					observation.artifactState = "none"
				}
				setOutcome(err)
				if outcomeEnabled {
					completion.Detail = completion.DeliveryOutcome.Diagnosis
				}
				record.Request = &completion
			} else {
				record.Intent.Completion = completion
			}
		} else {
			record.Request = &completion
		}
		if err := writePrivateJSON(r.spoolPath(assignment.Run.ID), record); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := r.deliver(ctx, record); err != nil {
				r.report("handoff.pending", assignment.Run.ID, shortDetail(err))
			}
		} else {
			r.report("handoff.persistence_failed", assignment.Run.ID, shortDetail(err))
		}
	}
	if assignment.Run.ProgressVersion != 0 && (!domain.ProgressManaged(assignment.Run) ||
		assignment.Run.ProgressCheckSeconds < 1 || assignment.Run.ProgressCheckSeconds > domain.MaxProgressCheckSeconds) {
		finish(errors.New("unsupported progress-managed execution contract"))
		return
	}
	lease, err := localDeadline(assignment.Run.LeaseUntil, clock)
	if err != nil {
		finish(err)
		return
	}
	var deadline time.Time
	if !domain.ProgressManaged(assignment.Run) {
		deadline, err = localDeadline(assignment.Run.Deadline, clock)
		if err != nil {
			finish(err)
			return
		}
	}
	ctx, stop := context.WithCancel(parent)
	defer stop()
	progress := newProgressObserver(assignment.Run, record.StartedAt)
	if assignment.Task.CodexPilotNodeID != "" {
		lease, clock.Received, err = r.initialPilotPermission(ctx, assignment, progress.snapshot(time.Now()))
		if err != nil {
			finish(err)
			return
		}
	}
	stopHeartbeat, permissionUntil := r.watchPermission(ctx, stop, assignment, record.StartedAt, lease, deadline, clock.Received, progress)
	defer stopHeartbeat()
	base, err := gitops.ParseOID(assignment.Run.Base)
	if err != nil {
		finish(err)
		return
	}
	// A typed continuation's issued input may be the already-authored
	// snapshot H. Its original baseline B remains the cumulative scope and
	// delivery comparison, even if the resumed work only runs checks.
	deliveryBase := base
	if assignment.Run.DeliveryBase != "" {
		if !outcomeEnabled || assignment.Run.FixedHandoffDigest == "" {
			finish(errors.New("delivery continuation lacks an exact fixed material grant"))
			return
		}
		deliveryBase, err = gitops.ParseOID(assignment.Run.DeliveryBase)
		if err != nil {
			finish(err)
			return
		}
	}
	dir := filepath.Dir(record.WorkDir)
	if err = os.MkdirAll(dir, 0700); err != nil {
		finish(err)
		return
	}
	evidenceLog, err = newEvidence(filepath.Join(dir, "events.jsonl"), r.config.Token)
	if err != nil {
		finish(err)
		return
	}
	input := filepath.Join(dir, "input.bundle")
	file, err := os.OpenFile(input, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		finish(err)
		return
	}
	_, err = r.request(ctx, "GET", assignment.InputURL, "", nil, "", file)
	if syncErr := file.Sync(); err == nil {
		err = syncErr
	}
	file.Close()
	if err != nil {
		finish(err)
		return
	}
	observation.step = "已接收固定输入"
	if err = r.git.CloneSnapshot(ctx, input, base, record.WorkDir); err != nil {
		finish(err)
		return
	}
	if assignment.Run.FixedHandoffDigest != "" {
		digest, digestErr := r.fixedMaterialDigest(ctx, record.WorkDir, base)
		if digestErr != nil || digest != assignment.Run.FixedHandoffDigest {
			completion.Status = domain.CompletionTerminalFailure
			finish(scopeSafeFailure("交接候选实际文件内容校验失败：保留原候选，请 Owner 核对，不启动 Agent", digestErr))
			return
		}
		r.report("handoff.material_verified", assignment.Run.ID, "已核对固定候选的实际文件内容")
	}
	if deliveryBase != base {
		scope, scopeErr := gitops.NewScope(assignment.Task.AllowedPaths, assignment.Project.ProtectedPaths)
		if scopeErr != nil {
			finish(scopeErr)
			return
		}
		if ancestor, ancestorErr := r.git.IsAncestor(ctx, record.WorkDir, deliveryBase, base); ancestorErr != nil || !ancestor {
			finish(errors.Join(gitops.ErrNotAncestor, ancestorErr))
			return
		}
		if _, err = r.git.CheckScope(ctx, record.WorkDir, deliveryBase, base, scope); err != nil {
			finish(err)
			return
		}
	}
	if assignment.ScopeContinuation != nil {
		if err = r.restoreScopePreservation(ctx, assignment, assignment.ScopeContinuation, record.WorkDir); err != nil {
			completion.Status = domain.CompletionTerminalFailure
			finish(scopeSafeFailure("原范围保全续作校验失败：需 Owner 核对，禁止从零执行", err))
			return
		}
		r.report("scope.continued", assignment.Run.ID, "已校验并恢复原节点受授权差异")
	}

	observation.step = "已准备固定工作区"
	definition, registered := r.registry.Resolve(assignment.Run.Tool)
	if !registered {
		finish(errors.New("assignment tool is not locally registered"))
		return
	}
	prompt := assignmentPrompt(assignment, definition.CommitMode)
	if assignment.ScopeContinuation != nil {
		prompt += "\nThe original approved scope preservation has been restored and verified in this fixed-base workspace. Review the existing edits and continue this task; do not discard or redo them blindly.\n"
	}
	if err := domain.ValidateAssignmentContext(assignment); err != nil {
		finish(err)
		return
	}
	if len(prompt) > maxAssignmentPromptBytes {
		finish(errors.New("complete assignment context exceeds 256 KiB; split the task without dropping constraints"))
		return
	}
	if assignment.Run.Kind == "review" {
		reviewInput, err := r.readReviewInput(ctx, assignment, record.WorkDir)
		if err != nil {
			var cause error
			completion.Status, completion.Review, cause = reviewInputFailure(assignment.Run.Base, err, ctx.Err())
			if cause != nil {
				finish(cause)
				return
			}
			completion.Detail = "review blocked before agent execution: " + shortDetail(err)
			if assignment.Run.ReviewContractVersion == domain.ReviewContractVersion && completion.Review != nil {
				completion.Review.RulesDigest = assignment.Run.ReviewRulesDigest
				completion.Review.Findings = []string{}
				completion.Review.Issues = []domain.ReviewFinding{}
				completion.Review.Resolutions = []domain.ReviewResolution{}
			}
			r.report("review.blocked", assignment.Run.ID, completion.Detail)
			finish(nil)
			return
		}
		if assignment.ReviewEvidence != nil {
			tree, treeErr := r.git.CommitTree(ctx, record.WorkDir, base)
			if treeErr != nil {
				finish(treeErr)
				return
			}
			prompt += fmt.Sprintf("\nLocally verified fixed commit %s has Git tree %s. The commit cryptographically binds this tree; compare with the Center candidate identity above.\n", base, tree)
		}
		if reviewFileWanted(assignment, prompt) {
			if err = r.git.VerifyClean(ctx, record.WorkDir, base); err != nil {
				finish(err)
				return
			}
			reviewSidecar, err = r.prepareReviewEvidenceFile(ctx, assignment, record.WorkDir)
			if err != nil {
				var remote *apiError
				if ctx.Err() != nil || errors.As(err, &remote) && (remote.Status == 401 || remote.Status == 403) {
					finish(err)
					return
				}
				prompt += "\nExpanded review evidence unavailable; retain the exact inline receipt and mark any unresolved evidence gap, never fabricate it.\n"
			} else {
				prompt += reviewSidecar.prompt()
			}
		}
		prompt += reviewInput
	}
	request := agent.Request{Tool: assignment.Run.Tool, Executable: r.config.Executables[assignment.Run.Tool], WorkDir: record.WorkDir, Prompt: prompt, Role: assignment.Run.Kind, AllowedTools: []string{"Read", "Edit", "Write", "Glob", "Grep", "Bash"}, Model: assignment.Run.Model, ReasoningEffort: assignment.Run.ReasoningEffort}
	nativeIntent := assignment.GoalContext != nil && assignment.Run.Kind == "implement"
	if nativeIntent {
		const schemaName = "execution.schema.json"
		schema := executionOutputSchema
		if outcomeEnabled {
			schema, err = outcomeOutputSchema(true)
			if err != nil {
				finish(err)
				return
			}
		}
		schemaPath := filepath.Join(dir, schemaName)
		if err = os.WriteFile(schemaPath, schema, 0600); err != nil {
			finish(err)
			return
		}
		if definition.Protocol == agent.ProtocolCodex {
			// The schema is beside the clone. Keep the private parent path out
			// of the Windows shim's argv; Codex opens this from WorkDir.
			request.OutputSchemaPath = filepath.Join("..", schemaName)
		} else {
			// Development uses an exact terminal JSON contract for Claude/RPC
			// tools. A native --json-schema output tool is not available on all
			// Claude backends. ParseExecutionIntent remains authoritative; this
			// is selected before launch, never a fallback from a failed schema.
			request.Prompt += "\nReturn exactly one JSON object matching this schema, without Markdown or extra prose:\n" + string(schema)
		}
		if outcomeEnabled {
			prompt := strings.Replace(strings.Replace(nativeIntentPrompt, "summary (nonempty string).", "summary (nonempty string), and delivery_outcome (object matching supplied schema).", 1), "When implementation and relevant checks are finished within current scope,", "When handing back authorized changes, including partial work that can be preserved,", 1)
			prompt = strings.Replace(prompt, "For major changes or other blockers, leave the fixed workspace unchanged", "For major changes or other blockers, retain only your already authorized changes without editing outside the approved scope; never discard work merely to report a blocker", 1)
			request.Prompt += prompt + deliveryOutcomePrompt
		} else {
			request.Prompt += nativeIntentPrompt
		}
	} else if outcomeEnabled && assignment.Run.Kind == "implement" {
		schema, schemaErr := outcomeOutputSchema(false)
		if schemaErr != nil {
			finish(schemaErr)
			return
		}
		request.Prompt += deliveryOutcomePrompt
		if definition.Protocol == agent.ProtocolCodex {
			const name = "delivery.schema.json"
			if err = os.WriteFile(filepath.Join(dir, name), schema, 0600); err != nil {
				finish(err)
				return
			}
			request.OutputSchemaPath = filepath.Join("..", name)
		} else {
			request.Prompt += "\nReturn exactly one JSON object with this schema, no Markdown or prose outside the object:\n" + string(schema)
		}
	}
	if assignment.Run.Kind == "review" {
		request.AllowedTools = []string{"Read", "Glob", "Grep"}
		if definition.Protocol == agent.ProtocolCodex || definition.Protocol == agent.ProtocolClaude {
			schemaPath := filepath.Join(dir, "review.schema.json")
			if err = os.WriteFile(schemaPath, assignedReviewSchema(assignment), 0600); err != nil {
				finish(err)
				return
			}
			request.OutputSchemaPath = schemaPath
		}
	}
	started := false
	var persistErr error
	execute := r.execute
	if assignment.Run.Tool == "dsh" && assignment.Run.Kind == "implement" && r.DSHAssignment != nil {
		execute = func(ctx context.Context, request agent.Request, _ func(agent.Event)) (agent.Result, error) {
			return r.DSHAssignment(ctx, assignment, request)
		}
	}
	result, err := execute(ctx, request, func(event agent.Event) {
		progress.record(event)
		if assignment.Run.Kind == "review" && assignment.ReviewEvidence != nil && len(completion.ReviewCommandObservations) < 16 {
			if v, ok := observeReviewCommand(agent.SanitizeEvent(event, r.config.Token), record.WorkDir); ok {
				completion.ReviewCommandObservations = append(completion.ReviewCommandObservations, v)
			}
		}
		evidenceLog.append(event, false)
		if evidenceLog.err != nil {
			persistErr = evidenceLog.err
			stop()
		}
		if event.Type == "process.started" {
			started = true
			observation.step = "Agent 进程已启动"
			var identity struct {
				PID int `json:"pid"`
			}
			if json.Unmarshal(event.Data, &identity) != nil || identity.PID <= 0 {
				persistErr = errors.New("invalid process identity")
				stop()
				return
			}
			record.PID = identity.PID
			if e := writePrivateJSON(r.spoolPath(assignment.Run.ID), record); e != nil {
				persistErr = e
				stop()
			}
		}
	})
	observation.process(started, result, err)
	outputText = result.OutputText
	loggedOutput, outputTruncated := boundedText(result.OutputText, 64<<10)
	evidenceLog.value("runner.result", struct {
		SessionID       string `json:"session_id"`
		OutputText      string `json:"output_text"`
		OutputTruncated bool   `json:"output_truncated"`
		ExitCode        int    `json:"exit_code"`
		TreeStopped     bool   `json:"tree_stopped"`
	}{result.SessionID, loggedOutput, outputTruncated, result.ExitCode, result.TreeStopped}, true)
	completion.SessionID = result.SessionID
	completion.Quiescent = result.TreeStopped || !started && !errors.Is(err, process.ErrTreeNotStopped)
	// A sidecar does not establish that a review process was launched. Keep
	// the same stopped-before-launch and explicit uncertain-tree distinction.
	if reviewSidecar != nil && completion.Quiescent {
		cleanupErr := reviewSidecar.remove()
		reviewSidecar = nil
		if cleanupErr != nil {
			finish(cleanupErr)
			return
		}
	}
	if nativeIntent && err == nil {
		// A successful native outcome needs an affirmative tree-stop receipt;
		// an absent process-start event alone cannot prove it.
		completion.Quiescent = result.TreeStopped
	}
	if persistErr != nil {
		err = errors.Join(err, persistErr)
	}
	if ctx.Err() != nil && completion.Quiescent {
		completion.Status = "stopped"
	}
	if err == nil && ctx.Err() == nil && result.CommandSucceeded && result.TreeStopped && result.ExitCode == 0 && assignment.Run.Tool == "codex" && r.windowsPreflight {
		r.recordCodexRoleSuccess(assignment.Run.Kind, false)
	}
	if err != nil {
		if persist := r.rememberFormalFailure(assignment.Run, err, result); persist != nil {
			err = errors.Join(err, persist)
			// Stop new local admission when the refusal cannot be saved.
			// Preserve the independently measured tree-stop state.
			r.formalHoldWriteFailed.Store(true)
		}
		if assignment.Run.Kind == "implement" && ctx.Err() == nil && errors.Is(err, agent.ErrDSHPromptRejected) {
			completion.Status = domain.CompletionTerminalFailure
		}
		if assignment.Run.Kind == "review" && persistErr == nil && agent.ExecutionFailureCode(err) == "" && errors.Is(err, agent.ErrProtocol) {
			err = r.reviewProtocolFailure(ctx, record.WorkDir, base, result, &completion, err)
		}
		finish(err)
		return
	}
	if !completion.Quiescent {
		finish(errors.New("managed process tree is not confirmed stopped"))
		return
	}
	if ctx.Err() != nil {
		completion.Status = "stopped"
		finish(ctx.Err())
		return
	}
	if nativeIntent {
		if !result.TreeStopped || result.ExitCode != 0 {
			finish(errors.New("native execution lacks a successful stopped protocol result"))
			return
		}
		var intent domain.ExecutionIntent
		var parseErr error
		if outcomeEnabled {
			intent, observation.hint, parseErr = parseNativeDeliveryHint(result.OutputText)
		} else {
			intent, parseErr = domain.ParseExecutionIntent(result.OutputText)
		}
		if parseErr != nil {
			finish(parseErr)
			return
		}
		if outcomeEnabled && intent.Status == "blocked" {
			// Negotiated technical blockers have a typed business outcome,
			// not a generic Owner decision. Preserve a stopped, fully scoped
			// snapshot using the ordinary managed bundle/ACK path below.
			// No legacy Block mutation, no scope grant and no new Run.
			observation.nativeBlocked = true
			completion.Status = "stopped"
			if observation.hint == nil || observation.hint.Outcome != "blocked" {
				observation.hint = &deliveryHint{Outcome: "blocked", Remaining: []string{"acceptance"}, Diagnostic: "unknown"}
			}
		} else if intent.Status != "completed" {
			// Never convert a scope/block intent to an ordinary repair failure.
			completion.Status = "stopped"
			completion.IntentStatus = intent.Status
			var preservation *domain.ScopePreservationReceipt
			if intent.Status == "scope_requested" {
				if _, err = gitops.NewScope(intent.RequestedPaths, nil); err != nil {
					finish(err)
					return
				}
				// Never read a changing workspace while its Agent process is running.
				// The actual stopped-tree proof above gates the bounded private capture.
				preservation, err = r.preserveScope(ctx, record)
				if err != nil {
					finish(scopeSafeFailure("原工作区保留；范围保全校验失败，未申请额外授权", err))
					return
				}
				if preservation.State == "partial" {
					if len(preservation.Changes) > 0 {
						observation.count(len(preservation.Changes))
						observation.artifactState = "local"
						observation.step = "已准备本地交付材料"
					}
					finish(errors.New("合规差异已本地保全；存在未核对的异常或越权路径，未申请额外授权"))
					return
				}
				completion.ScopePreservation = preservation
				observation.count(len(preservation.Changes))
				if preservation.State == "preserved" {
					observation.artifactState = "local"
					observation.step = "已准备本地交付材料"
				}
			}
			if ctx.Err() != nil {
				finish(ctx.Err())
				return
			}
			completion.Detail = "native " + intent.Status + " intent; process stopped; verified original authorized differences preserved locally"
			if intent.Status == "blocked" {
				completion.Detail = "native blocked intent; actual process tree stopped; workspace preserved without snapshot"
			}
			completion.ElapsedSeconds = int64(time.Since(record.StartedAt) / time.Second)
			setOutcome(nil)
			record.Intent = &intentHandoff{Intent: intent, Key: intentKey(assignment.Run), Completion: completion, Preservation: preservation}
			if err = writePrivateJSON(r.spoolPath(assignment.Run.ID), record); err != nil {
				finish(err)
				return
			}
			err = r.attemptIntent(ctx, &record)
			finish(err)
			return
		}
	}
	if outcomeEnabled && !nativeIntent && assignment.Run.Kind == "implement" {
		observation.hint = parseOrdinaryDeliveryHint(result.OutputText)
	}
	var head gitops.OID
	if assignment.Run.Kind == "implement" && definition.CommitMode == "runner" {
		scope, scopeErr := gitops.NewScope(assignment.Task.AllowedPaths, assignment.Project.ProtectedPaths)
		if scopeErr != nil {
			finish(scopeErr)
			return
		}
		head, err = r.git.CommitScoped(ctx, record.WorkDir, base, scope, "Coordica: Runner snapshot "+assignment.Run.ID, gitops.Identity{Name: "Coordica Runner", Email: "runner@coordica.local"})
	} else {
		head, err = r.git.Head(ctx, record.WorkDir)
	}
	if errors.Is(err, gitops.ErrNoChanges) && deliveryBase != base && assignment.Run.Kind == "implement" {
		// The exact restored snapshot is not an empty task result: retain H
		// without manufacturing a commit. VerifyClean and cumulative scope
		// below still reject dirty/ignored/unauthorized workspace changes.
		head, err = r.git.Head(ctx, record.WorkDir)
		if err == nil && head != base {
			err = gitops.ErrCAS
		}
	}
	if err != nil {
		if errors.Is(err, gitops.ErrNoChanges) {
			observation.count(0)
		}
		finish(err)
		return
	}
	if err = r.git.VerifyClean(ctx, record.WorkDir, head); err != nil {
		finish(fmt.Errorf("agent left uncommitted or unexpected workspace changes: %w", err))
		return
	}
	if assignment.Run.Kind == "review" {
		if head != base {
			finish(errors.New("reviewer changed the fixed candidate"))
			return
		}
		review, err := parseReview(result.OutputText, assignment.Run.Base)
		if err == nil && assignment.Run.ReviewContractVersion == domain.ReviewContractVersion {
			err = validateAssignedReview(assignment, review)
		} else if err == nil && (review.RulesDigest != "" || len(review.Issues) > 0 || len(review.Resolutions) > 0) {
			err = errors.New("structured review was not negotiated")
		}
		if err == nil && assignedReviewRecoveryVersion(assignment) != 1 && review.Recovery != nil {
			err = errors.New("center has not enabled review recovery hints")
		}
		if err != nil {
			finish(r.reviewProtocolFailure(ctx, record.WorkDir, base, result, &completion, err))
			return
		}
		observation.step = "已核验审查回执"
		completion.Review = &review
		completion.Review.Summary = r.safeText(completion.Review.Summary)
		if completion.Review.Recovery != nil {
			completion.Review.Recovery.Reason = r.safeText(completion.Review.Recovery.Reason)
		}
		for i, finding := range completion.Review.Findings {
			completion.Review.Findings[i] = r.safeText(finding)
		}
		for i := range completion.Review.Issues {
			issue := &completion.Review.Issues[i]
			issue.Title, issue.Trigger, issue.Evidence, issue.Impact = r.safeText(issue.Title), r.safeText(issue.Trigger), r.safeText(issue.Evidence), r.safeText(issue.Impact)
			issue.Path = r.safeText(issue.Path)
		}
		for i := range completion.Review.Resolutions {
			completion.Review.Resolutions[i].Reason = r.safeText(completion.Review.Resolutions[i].Reason)
		}
	} else {
		if head == deliveryBase {
			observation.count(0)
			finish(gitops.ErrNoChanges)
			return
		}
		if outcomeEnabled {
			scope, scopeErr := gitops.NewScope(assignment.Task.AllowedPaths, assignment.Project.ProtectedPaths)
			if scopeErr != nil {
				finish(scopeErr)
				return
			}
			diff, diffErr := r.git.CheckScope(ctx, record.WorkDir, deliveryBase, head, scope)
			if diffErr != nil {
				finish(diffErr)
				return
			}
			paths := make(map[string]bool)
			for _, change := range diff.Changes {
				for _, path := range change.Paths() {
					paths[path] = true
				}
			}
			observation.count(len(paths))
			if len(paths) == 0 {
				finish(gitops.ErrNoChanges)
				return
			}
			observation.step = "已核验工作区差异"
		}
		bundlePath := filepath.Join(dir, "result.bundle")
		if _, err = r.git.CreateBundle(ctx, record.WorkDir, deliveryBase, head, bundlePath); err != nil {
			finish(err)
			return
		}
		observation.artifactState = "local"
		observation.step = "已准备本地交付材料"
		// Freeze the latest confirmed window at delivery start; later heartbeats
		// cannot extend this upload's finite retry deadline.
		artifact, err := uploadArtifact(ctx, r, assignment.Run.ID, record.Key+"-artifact", bundlePath, permissionUntil())
		if err != nil {
			finish(err)
			return
		}
		completion.Head, completion.ArtifactID = head.String(), artifact.ID
		observation.artifactState = "uploaded"
		observation.step = "已收到产物回执"
	}
	if ctx.Err() != nil {
		finish(ctx.Err())
		return
	}
	if observation.nativeBlocked {
		completion.Status = "stopped"
		completion.Detail = "stopped blocked implementation; fixed authorized material retained"
	} else {
		completion.Status = "succeeded"
		completion.Detail = "structured tool result and fixed workspace verified"
	}
	finish(nil)
}

const nativeIntentPrompt = `
Native execution intent protocol v1: return ONLY a JSON object matching the supplied output schema with EXACT fields version=1, status, requested_paths (non-null string array), reason (string), summary (nonempty string). No Markdown or prose outside JSON.
If task paths are insufficient, STOP before editing outside the original approved paths and return status="scope_requested", the exact additional repository paths in requested_paths, and a nonempty reason. Retain your already authorized edits in the workspace; do not delete them or edit requested files. The Runner will preserve only verified authorized changes after your process tree stops, then submit the request. It grants no permission. Wait for an explicitly authorized continuation on the original node. Do not call HTTP or configure MCP yourself.
For major changes or other blockers, leave the fixed workspace unchanged and return status="blocked", requested_paths=[], and a nonempty reason. Never approve or carry out a major change yourself.
When implementation and relevant checks are finished within current scope, return status="completed", requested_paths=[], reason="", and a summary. This is intent only: Runner still verifies actual changes, scope, fixed base, and process quiescence before snapshotting.
`

func parseReview(text, candidate string) (domain.Review, error) {
	var review domain.Review
	decoder := json.NewDecoder(bytes.NewBufferString(text))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&review); err != nil {
		return review, fmt.Errorf("review is not strict JSON: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return review, errors.New("review has trailing or invalid content")
	}
	if review.Candidate != candidate || review.Summary == "" || review.Findings == nil {
		return review, errors.New("review is missing fields or names another candidate")
	}
	if review.Verdict != "approve" && review.Verdict != "changes_requested" && review.Verdict != "blocked" {
		return review, errors.New("unknown review verdict")
	}
	if review.RunID != "" {
		return review, errors.New("review cannot assert a Run identity")
	}
	if err := domain.ValidateRecoveryHint(review.Recovery, review.Verdict); err != nil {
		return review, err
	}
	return review, nil
}
