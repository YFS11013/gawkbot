package team

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
)

type TaskMutationErrorKind string

const (
	TaskMutationInvalid        TaskMutationErrorKind = "invalid"
	TaskMutationForbidden      TaskMutationErrorKind = "forbidden"
	TaskMutationNotFound       TaskMutationErrorKind = "not_found"
	TaskMutationConflict       TaskMutationErrorKind = "conflict"
	TaskMutationWorktreeFailed TaskMutationErrorKind = "worktree_failed"
	TaskMutationPersistFailed  TaskMutationErrorKind = "persist_failed"
	// TaskMutationVerificationFailed marks a complete/approve blocked by a
	// failing definition-of-done check (task_verification.go, U1.1).
	TaskMutationVerificationFailed TaskMutationErrorKind = "verification_failed"
	// TaskMutationArtifactRequired marks a mutation that would land a task
	// with a Definition in done without a delivered artifact on record
	// (core-loop B1, task_completion_hook.go). Pass artifact_path on the
	// completing call to clear it.
	TaskMutationArtifactRequired TaskMutationErrorKind = "artifact_required"
)

type TaskMutationError struct {
	Kind    TaskMutationErrorKind
	Message string
	Cause   error
}

func (e *TaskMutationError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

func (e *TaskMutationError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

func taskMutationError(kind TaskMutationErrorKind, message string, cause error) error {
	return &TaskMutationError{Kind: kind, Message: message, Cause: cause}
}

// ErrHumanObjectionOpen marks an approve blocked by an open human
// request-changes objection on the decision-endpoint path
// (recordTaskDecisionInternal). The HTTP handler maps it to 409.
var ErrHumanObjectionOpen = errors.New("human objection open")

// taskObjectionActor normalizes the attribution slug stored on a
// TaskReviewObjection. An empty actor is the local operator (the same
// convention checkTaskActionAuthLocked uses), attributed as "human".
func taskObjectionActor(actor string) string {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return "human"
	}
	return actor
}

// isInternalTaskActor reports whether the actor slug is one of the broker's
// internal recovery identities (auto-resolve safety net, self-heal, intake
// driver, migrations). These are exempt from the pre-start gates: they own
// legacy fold-in paths that must be able to park state. The empty slug is
// the local operator convention (same as checkTaskActionAuthLocked).
func isInternalTaskActor(actor string) bool {
	switch strings.ToLower(strings.TrimSpace(actor)) {
	case "", "system", "broker", "nex":
		return true
	}
	return false
}

// humanObjectionOpenMessage names the open objection in the forbidden
// error so the blocked bot knows exactly whose "no" stands and how to
// proceed (revise + resubmit, then wait for the human).
func humanObjectionOpenMessage(taskID, action string, obj *TaskReviewObjection) string {
	excerpt := strings.TrimSpace(obj.Body)
	if len(excerpt) > 280 {
		excerpt = excerpt[:277] + "..."
	}
	msg := fmt.Sprintf("cannot %s %s: an open human objection stands — @%s requested changes at %s", action, taskID, obj.Actor, obj.At)
	if excerpt != "" {
		msg += fmt.Sprintf(": %q", excerpt)
	}
	msg += ". Only the human can approve or complete this task while their objection is open. Address the feedback, resubmit with team_task action=submit_for_review, and wait for the human's decision."
	return msg
}

// checkTaskActionAuthLocked enforces the hybrid CEO-managed Issues
// model. Returns nil when the actor may perform the action on the
// (optional) target task, or a TaskMutationForbidden error with a
// human-readable steer when not.
//
// Actor classes:
//   - humanActors: "human", "you", "" (system) — the operator. Always allowed.
//   - "system" / "broker": internal recovery (auto-resolve safety net,
//     self-heal, intake driver) — always allowed.
//   - leadActor: whoever holds the lead/CEO slug. Always allowed.
//   - taskOwner: the current Owner of the target task. Allowed for
//     status-transition actions on their own task.
//   - everyone else: specialist — only `comment` is open.
//
// Caller holds b.mu.
// checkTaskActionAuthLocked gates task mutations.
//
// intendedOwner is the owner the CALLER is asking for (body.Owner). It only
// matters for `create`, where there is no existing task to read ownership
// from: a bot may file its OWN work, but handing work to somebody else is
// reassignment wearing a different hat and stays a CEO/human decision.
func (b *Broker) checkTaskActionAuthLocked(action, actor, targetTaskID, intendedOwner string) error {
	a := strings.ToLower(strings.TrimSpace(action))
	actorSlug := strings.ToLower(strings.TrimSpace(actor))

	// Comment is open to all — every bot should be able to leave a
	// note on any Issue they can see.
	if a == "comment" {
		return nil
	}

	// Human + internal recovery actors are unrestricted.
	switch actorSlug {
	case "", "human", "you", "system", "broker", "nex":
		return nil
	}

	leadSlug := strings.ToLower(strings.TrimSpace(officeLeadSlugFrom(b.members)))
	// Pre-onboarding / test fixtures have no members → no lead. In
	// that state the office isn't managed yet, so don't block — the
	// gate only kicks in once a CEO/lead is in place.
	if leadSlug == "" {
		return nil
	}
	if actorSlug == leadSlug {
		return nil
	}
	// The gate ONLY blocks slugs that are registered as specialist
	// bots in this office. Unregistered actors (test slugs, CLI
	// scripts, external callers that pass an arbitrary created_by)
	// fall through — we have no basis to treat them as a specialist
	// being managed by CEO. This keeps tests + ad-hoc tooling working
	// while still blocking actual specialist bots from scope-editing
	// Issues that should go through CEO.
	if b.findMemberLocked(actorSlug) == nil {
		return nil
	}

	// A bot files its OWN work.
	//
	// This used to route through the CEO, which made sense when the whole
	// office shared one channel: the CEO saw all the work, so the hop bought
	// dedup and prioritisation for free. Under DM-first the CEO is not in the
	// conversation — when the human asks the designer directly, going via the
	// CEO is three async bot turns to authorise something the human already
	// asked for, and every hop is a place a wake can silently fail.
	//
	// What is NOT widened here: reassign, approve, reject, and reopening
	// somebody else's task all fall through to the CEO/human path below.
	// Those are decisions about another bot's work.
	//
	// The dedup argument for the old gate did not need a manager: an open
	// task covering the same ground is found by findReusableTaskLocked on the
	// create path — fuzzy title match, regardless of who is filing — so a
	// near-duplicate collapses onto the existing task rather than spawning a
	// second one.
	if a == "create" {
		owner := normalizeActorSlug(intendedOwner)
		// Empty owner is the unassigned case, not work put on someone else;
		// RULE ZERO tells bots to set an owner, and refusing here would add
		// a failure mode nobody asked for.
		if owner == "" || owner == actorSlug {
			return nil
		}
		return taskMutationError(
			TaskMutationForbidden,
			fmt.Sprintf(
				"you can create Issues for your own work, but not assign them to @%s. File it with owner=@%s (yourself), or ask @%s to scope it for someone else.",
				owner, actorSlug, leadSlug,
			),
			nil,
		)
	}

	// Owner-allowed actions: the task's current owner can move their
	// own work through status transitions without going through CEO.
	// Requires a target task id to check ownership.
	ownerAllowed := map[string]bool{
		"submit_for_review": true,
		"review":            true,
		"complete":          true,
		"resume":            true,
		"release":           true,
		"claim":             true,
		"assign":            true,
		// block is the owner saying "I can't move because of <reason>"
		// (sets blocked=true). Allowed for owner so they can pause
		// their own work without going through CEO.
		"block": true,
		// cancel kills a task. Owner can cancel their own work; CEO
		// can cancel anything via the lead path above. Specialists
		// can't cancel work they don't own.
		"cancel": true,
		// reopen lets the owner pick their own delivered task back up —
		// the post-done follow-up packet ("FOLLOW-UP ON DELIVERED TASK")
		// instructs the owner to reopen when the human's post is a
		// revision request, and an owner-scoped reopen on their own work
		// is a status transition, not a scope edit. Reopening someone
		// ELSE's task stays CEO/human-only.
		"reopen": true,
	}
	// Reviewer-allowed actions: a bot assigned as a reviewer on the
	// task can bounce work back with request_changes and (in PR-loop
	// usage) approve/reject the submission. These are not "scope" edits
	// — they're the reviewer fulfilling their assigned role.
	reviewerAllowed := map[string]bool{
		"request_changes": true,
		"approve":         true,
		"reject":          true,
	}
	if targetTaskID != "" {
		if task := b.findTaskByIDLocked(strings.TrimSpace(targetTaskID)); task != nil {
			if ownerAllowed[a] && strings.EqualFold(strings.TrimSpace(task.Owner), actorSlug) {
				return nil
			}
			if reviewerAllowed[a] {
				for _, r := range task.Reviewers {
					if strings.EqualFold(strings.TrimSpace(r), actorSlug) {
						return nil
					}
				}
			}
		}
	}

	// Everything else is CEO-only for specialists. Steer them at the
	// suggestion channel so they know how to escalate scope ideas
	// without being silently blocked.
	return taskMutationError(
		TaskMutationForbidden,
		fmt.Sprintf(
			"only @%s (or the human) can %s an Issue. To propose a change, post team_task action=comment with a [SUGGESTION] prefix on the parent Issue and @-mention %s.",
			leadSlug, a, leadSlug,
		),
		nil,
	)
}

// defaultTaskTypeForCreate is the broker safety net for RULE ZERO. When an
// bot creates a top-level task via team_task action=create, the Tasks
// board only renders rows with task_type="issue" (see web TasksList
// isTaskSpecTask). Pre-fix the team_task tool schema listed example
// values "research, feature, launch, follow_up, bugfix, incident" without
// mentioning "issue", so LLMs picked one of those for human-asked work —
// the task landed in broker state but never reached the user-visible
// Tasks board, defeating RULE ZERO. The prompt was updated to instruct
// task_type="issue", and the schema description rewritten, but we also
// override here so a regressed prompt cannot silently break the surface.
//
// Override scope: empty input and the bare "follow_up" default (the value
// LLMs reach for when the schema example lists it first) become "issue".
// Real pipeline values picked deliberately (feature / research / launch /
// bugfix / incident / custom) pass through — sub-tasks INSIDE an Issue
// are allowed to carry those typed values per the canonical workflow,
// and tests asserting pipeline-specific behaviour rely on explicit types.
// parent_issue_id now ships; callers that set it pass an explicit task_type,
// so the "follow_up" override rarely fires for sub-tasks in practice. The
// override stays as a safety net for bare top-level creates.
func defaultTaskTypeForCreate(in string) string {
	s := strings.ToLower(strings.TrimSpace(in))
	if s == "" {
		return "issue"
	}
	switch s {
	case "follow_up", "follow-up", "followup":
		return "issue"
	}
	return strings.TrimSpace(in)
}

func writeTaskMutationHTTPError(w http.ResponseWriter, err error) {
	var mutationErr *TaskMutationError
	if !errors.As(err, &mutationErr) {
		log.Printf("task mutation: unexpected error: %v", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	status := http.StatusInternalServerError
	switch mutationErr.Kind {
	case TaskMutationInvalid:
		status = http.StatusBadRequest
	case TaskMutationForbidden:
		status = http.StatusForbidden
	case TaskMutationNotFound:
		status = http.StatusNotFound
	case TaskMutationConflict, TaskMutationArtifactRequired, TaskMutationVerificationFailed:
		status = http.StatusConflict
	case TaskMutationWorktreeFailed, TaskMutationPersistFailed:
		status = http.StatusInternalServerError
	}
	http.Error(w, mutationErr.Message, status)
}

func trimTaskDependencies(deps []string) []string {
	if len(deps) == 0 {
		return nil
	}
	trimmedDeps := make([]string, 0, len(deps))
	for _, dep := range deps {
		if trimmed := strings.TrimSpace(dep); trimmed != "" {
			trimmedDeps = append(trimmedDeps, trimmed)
		}
	}
	return trimmedDeps
}

func markTaskDone(task *teamTask, timestamp string) {
	if task == nil {
		return
	}
	if !strings.EqualFold(strings.TrimSpace(task.status), "done") && strings.TrimSpace(task.CompletedAt) == "" {
		task.CompletedAt = timestamp
	}
	task.status = "done"
}

func reconcileTaskReviewState(task *teamTask, action string) {
	if task == nil {
		return
	}
	// PR-style review-loop actions and terminal actions write reviewState
	// directly via applyLifecycleStateLocked; the reconciler must not
	// overwrite their authoritative value with a status-derived guess.
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "request_changes", "submit_for_review", "comment", "reject", "archive", "define", "edit", "reopen":
		// define is a metadata-only mutation (R4 intake contract); it must
		// not nudge reviewState off whatever the lifecycle layer set.
		// reopen writes the full Drafting/Running tuple via
		// applyLifecycleStateLocked; reconciling it back to not_required
		// breaks the inverse migration map (Drafting → Ready drift).
		return
	}
	if !taskNeedsStructuredReview(task) {
		// For new create actions, leave task.reviewState empty so downstream logic
		// can detect an uninitialized state; other actions or pre-set values
		// normalize to not_required when taskNeedsStructuredReview is false.
		if strings.TrimSpace(task.reviewState) != "" || !strings.EqualFold(strings.TrimSpace(action), "create") {
			task.reviewState = "not_required"
		}
		return
	}

	switch strings.ToLower(strings.TrimSpace(task.status)) {
	case "review":
		task.reviewState = "ready_for_review"
	case "done":
		switch {
		case strings.EqualFold(strings.TrimSpace(action), "approve"),
			strings.EqualFold(strings.TrimSpace(action), "complete"),
			strings.EqualFold(strings.TrimSpace(task.reviewState), "approved"):
			task.reviewState = "approved"
		default:
			task.reviewState = "ready_for_review"
		}
	default:
		switch strings.TrimSpace(task.reviewState) {
		case "pending_review", "ready_for_review", "approved":
		default:
			task.reviewState = "pending_review"
		}
	}
}

func (b *Broker) MutateTask(body TaskPostRequest) (TaskResponse, error) {
	action := strings.TrimSpace(body.Action)
	actor := strings.TrimSpace(body.CreatedBy)
	// Live FE payload shim (v3 fix family #2, [17:47→17:50]): the task
	// toolbar's reason-bearing verbs send the typed text as override_reason
	// (web/src/api/tasks.ts updateTaskStatus), NOT as details. Every
	// feedback consumer below reads body.Details, so the human's
	// "What needs to change?" text was dropped on the live path three runs
	// in a row ("No written feedback came through"). Fold the reason into
	// Details for the verbs whose semantics are "feedback text", so the
	// objection stamp, the wake notification, and the packet all carry it.
	if strings.TrimSpace(body.Details) == "" {
		switch action {
		case "request_changes", "reject", "block", "cancel":
			if reason := strings.TrimSpace(body.OverrideReason); reason != "" {
				body.Details = reason
			}
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	// Raw emptiness first: normalizeChannelSlug("") is "general". Unchanged while
	// #general is enabled.
	//
	// MutateTask returns an error rather than writing a response, so the refusal
	// is a typed TaskMutationInvalid naming the field — the caller turns it into
	// whatever its surface needs. homeChannelFor is the lock-TAKING variant and
	// is correct here: b.mu is not taken until further down this function.
	channel := ""
	if raw := strings.TrimSpace(body.Channel); raw != "" {
		channel = normalizeChannelSlug(raw)
	}
	// Resolve a home ONLY for create, and resolve it from the OWNER before the
	// creator.
	//
	// Both halves of that were wrong before and each broke a real flow:
	//
	//   - Demanding a channel for every action broke every non-create mutation
	//     the web sends. Reject / resume / status / edit all address a task by
	//     id and legitimately carry no channel, because the task already knows
	//     where it lives — the else branch below reads task.Channel and treats
	//     a homeless task as legal. This gate errored out ~400 lines before
	//     that code could run, so "omit the channel and let the broker resolve
	//     it" (the documented pattern in web/src/api/tasks.ts) returned
	//     "channel is required" every time.
	//
	//   - Resolving from CreatedBy alone fails for exactly the caller that
	//     matters. The web creates tasks as created_by="human", and "human" is
	//     not a roster member, so homeChannelFor could never resolve it. The
	//     owner is the bot that will actually do the work and is on the
	//     roster by construction, which makes its DM the task's natural home.
	//
	// Order is owner, then creator, then a loud refusal naming the field. The
	// creator is also the WRITER, so a candidate it cannot post in is skipped —
	// otherwise a CEO-created, planner-owned task would route into the
	// planner's private DM and be refused by the access check. No "" fallback:
	// an empty slug is laundered back into the retired #general by
	// normalizeChannelSlug downstream, which is the leak this retirement closes.
	if channel == "" && strings.EqualFold(strings.TrimSpace(action), "create") {
		home, err := b.homeChannelForWriter(actor, body.Owner, body.CreatedBy)
		if err != nil {
			return TaskResponse{}, taskMutationError(TaskMutationInvalid,
				"channel is required: there is no default room to fall back to. Name a channel, or set a member slug so the message can go to that bot's DM.", nil)
		}
		channel = home
	}

	// Permission preflight must run before any gate with external side
	// effects. The locked auth check below still runs again after these
	// pre-phases, so a task whose owner/reviewer changes while a verification
	// command runs is rechecked before mutation.
	b.mu.Lock()
	if err := b.checkTaskActionAuthLocked(action, actor, body.ID, body.Owner); err != nil {
		b.mu.Unlock()
		return TaskResponse{}, err
	}
	b.mu.Unlock()

	// Pre-scaffold a new App Builder app (outside b.mu — the app store has its
	// own lock) so its live preview boots a running scaffold in seconds. This
	// also appends the pre-created app id to the task brief so the bot
	// publishes onto the same app. No-op for every non-app create. Runs AFTER the
	// auth check above: the scaffold writes ~a dozen files to disk, so an
	// unauthorized create must not leave an orphan draft behind.
	body = b.maybePrescaffoldAppForCreate(action, channel, body)

	// Resubmission artifact-delta gate (done-integrity): a bot re-landing
	// changes-requested work must have actually changed the delivered
	// artifact. Runs BEFORE the lock below because it reads artifact files
	// (lock discipline in task_verification.go), and before the verification
	// gate so a blocked resubmission never pays for a command check.
	if err := b.gateTaskResubmissionArtifactDelta(body); err != nil {
		return TaskResponse{}, err
	}

	// U1.1 verification gate: a complete/approve on a task with a required
	// definition-of-done check must pass that check first. Runs BEFORE the
	// lock below because checks execute external commands (lock discipline
	// in task_verification.go).
	if err := b.gateTaskCompletionVerification(body); err != nil {
		return TaskResponse{}, err
	}

	// Artifact-hash capture for request_changes (done-integrity): hash the
	// delivered artifact NOW, outside the lock, so the objection stamped
	// below can carry it. Empty when the task has no artifact or the file
	// is unreadable — the resubmission gate then degrades to an audit stamp.
	var requestChangesArtifact, requestChangesArtifactHash string
	if action == "request_changes" {
		requestChangesArtifact, requestChangesArtifactHash = b.computeTaskArtifactHash(body.ID)
	}

	// B5 done-artifact existence pre-phase: stat the artifact this mutation
	// would land done with OUTSIDE the lock (file I/O discipline), so the
	// reachedDone gate below can reject phantom paths without holding b.mu
	// across an os.Stat. The locked gate compares the checked reference
	// against the task's artifact at gate time to stay race-safe.
	var doneArtifactRef string
	doneArtifactExists := true
	switch action {
	case "complete", "approve":
		doneArtifactRef, doneArtifactExists = b.peekTaskDoneArtifact(body)
	}

	// A canceled task must stop spending tokens at once: the turn already
	// running on it and anything queued behind it are work nobody wants. The
	// hook is registered BEFORE the unlock defer so LIFO ordering runs it
	// after b.mu is released — the launcher takes its own lock and, on the
	// wake path, reads broker state back, so calling it under b.mu would
	// invert the lock order.
	var canceledTaskID string
	defer func() {
		if canceledTaskID != "" {
			b.cancelHeadlessTurnsForTask(canceledTaskID)
		}
	}()

	b.mu.Lock()
	defer b.mu.Unlock()

	// Issues gate. Split on WHERE THE WORK CAME FROM, not on who may file:
	//   - create is open to any bot FOR ITS OWN WORK (owner = itself or
	//     unassigned). The human asking a bot directly in its DM is the
	//     authorization; routing that through the CEO is three async turns
	//     for permission the human already gave.
	//   - decisions about SOMEBODY ELSE's work (reassign / approve / reject /
	//     reopen another's, and create with a different owner) stay CEO +
	//     human. They change WHAT the Issue is or WHO carries it.
	//   - owner status-transition actions (submit_for_review / complete /
	//     request_changes / resume / release / claim / assign / block /
	//     cancel) are allowed for CEO + human OR the task's current owner.
	//     They report WHERE the owner's own work is.
	//   - comment is always open — every bot can leave a note.
	//
	// Specialists who try to act on another bot's work get a clear error
	// naming the CEO. The auto-resolve / broker-internal create path passes
	// actor="system" or the broker's own slug, which the gate allow-lists so
	// safety-net Issue creation keeps working.
	if err := b.checkTaskActionAuthLocked(action, actor, body.ID, body.Owner); err != nil {
		return TaskResponse{}, err
	}

	if action == "create" {
		// A create with no resolved channel is legal once tasks can be
		// homeless; nothing to look up. `channel` is A_lobby-sourced upstream
		// and deliberately left alone — this only stops the lookup 404ing on
		// an empty value.
		if channel != "" && b.findChannelLocked(channel) == nil {
			return TaskResponse{}, taskMutationError(TaskMutationNotFound, "channel not found", nil)
		}
		if strings.TrimSpace(body.Title) == "" || actor == "" {
			return TaskResponse{}, taskMutationError(TaskMutationInvalid, "title and created_by required", nil)
		}
		// A task one bot opens for another must not keep the human 1:1 DM it
		// was created from: the owner would be a write-only third party in it,
		// and the human's private thread would carry another bot's work
		// (broker_channel_access.go, ensureTaskOwnerChannelMembershipLocked).
		// Move it to the creator⇄owner pair DM, which both can post in. A task
		// the creator owns, or one created in a shared room, stays put.
		//
		// Journey 1: JOURN-24 was created inside #cos__human with owner=ae;
		// ae could not comment, block or complete it (403 channel access
		// denied), so its findings and blockers lived only in the headless log.
		if owner := strings.TrimSpace(body.Owner); owner != "" && channel != "" {
			channel = b.reHomeTaskOutOfHumanDMLocked(channel, owner)
		}
		if channel != "" && !b.canAccessChannelLocked(actor, channel) {
			return TaskResponse{}, taskMutationError(TaskMutationForbidden, "channel access denied", nil)
		}

		mutationSnapshot := snapshotBrokerTaskMutationLocked(b)
		rollbackTask := func() {
			mutationSnapshot.restore(b)
		}
		// Sub-issue creates skip the channel-agnostic reuse-merge: with fuzzy
		// title matching it could otherwise merge a sub-issue into its own
		// (similarly-titled) parent or a sibling, silently dropping the
		// parent_issue_id. Sub-issue dedup is owned by the sibling / shallow
		// guards below, which return a clear rejection instead of a silent merge.
		var existing *teamTask
		if strings.TrimSpace(body.ParentIssueID) == "" {
			existing = b.findReusableTaskLocked(taskReuseMatch{
				Channel:          channel,
				Title:            strings.TrimSpace(body.Title),
				ThreadID:         strings.TrimSpace(body.ThreadID),
				Owner:            strings.TrimSpace(body.Owner),
				PipelineID:       strings.TrimSpace(body.PipelineID),
				SourceSignalID:   strings.TrimSpace(body.SourceSignalID),
				SourceDecisionID: strings.TrimSpace(body.SourceDecisionID),
			})
		}
		if existing != nil {
			beforeStatus := existing.status
			if details := strings.TrimSpace(body.Details); details != "" {
				existing.Details = details
			}
			if owner := strings.TrimSpace(body.Owner); owner != "" {
				// TODO(#general-flip): reassignment must MOVE the task's home,
				// not widen it. Once a task's channel is a 1:1 DM slug (see
				// preferredTaskChannelLocked), handing this task from designer
				// to engineer and then running the owner promotion below adds
				// engineer to the human<->designer DM — reconstructing the
				// three-participant room that retiring group DMs exists to
				// prevent, and putting the new owner in front of a
				// conversation history they were never party to.
				//
				// Decided shape: on reassign the task's home becomes the NEW
				// owner's DM; the old conversation stays where it is, with its
				// two original participants, as history. Deliberately NOT
				// built here — it is downstream of the flip and needs an
				// answer for what happens to the existing conversation when a
				// task's home moves. Do not flip #general without resolving it.
				existing.Owner = owner
				existing.status = "in_progress"
			}
			if taskType := strings.TrimSpace(body.TaskType); taskType != "" {
				existing.TaskType = defaultTaskTypeForCreate(taskType)
			}
			if pipelineID := strings.TrimSpace(body.PipelineID); pipelineID != "" {
				existing.PipelineID = pipelineID
			}
			if executionMode := strings.TrimSpace(body.ExecutionMode); executionMode != "" {
				existing.ExecutionMode = executionMode
			}
			if reviewState := strings.TrimSpace(body.ReviewState); reviewState != "" {
				existing.reviewState = reviewState
			}
			if sourceSignalID := strings.TrimSpace(body.SourceSignalID); sourceSignalID != "" {
				existing.SourceSignalID = sourceSignalID
			}
			if sourceDecisionID := strings.TrimSpace(body.SourceDecisionID); sourceDecisionID != "" {
				existing.SourceDecisionID = sourceDecisionID
			}
			if worktreePath := strings.TrimSpace(body.WorktreePath); worktreePath != "" {
				existing.WorktreePath = worktreePath
			}
			if worktreeBranch := strings.TrimSpace(body.WorktreeBranch); worktreeBranch != "" {
				existing.WorktreeBranch = worktreeBranch
			}
			if existing.ThreadID == "" && strings.TrimSpace(body.ThreadID) != "" {
				existing.ThreadID = strings.TrimSpace(body.ThreadID)
			}
			reconcileTaskReviewState(existing, action)
			b.reindexTaskLifecycleFromLegacyLocked(existing)
			syncTaskMemoryWorkflow(existing, now)
			b.ensureTaskOwnerChannelMembershipLocked(channel, existing.Owner)
			existing.UpdatedAt = now
			if err := rejectTheaterTaskForLiveBusiness(existing); err != nil {
				rollbackTask()
				return TaskResponse{}, taskMutationError(TaskMutationConflict, err.Error(), err)
			}
			b.scheduleTaskLifecycleLocked(existing)
			if err := b.syncTaskWorktreeLocked(existing); err != nil {
				rollbackTask()
				return TaskResponse{}, taskMutationError(TaskMutationWorktreeFailed, "failed to manage task worktree", err)
			}
			b.appendActionLocked("task_updated", "office", channel, actor, truncateSummary(existing.Title+" ["+existing.status+"]", 140), existing.ID)
			if err := b.saveLocked(); err != nil {
				rollbackTask()
				return TaskResponse{}, taskMutationError(TaskMutationPersistFailed, "failed to persist broker state", err)
			}
			b.emitTaskTransitionAutoNotebook(existing, beforeStatus, actor)
			return TaskResponse{Task: *existing}, nil
		}
		// Delivered-duplicate guard (Journey 2 J2-6). The reuse lookup above
		// answers nil for every terminal row, so re-issuing work that already
		// shipped created a fresh task and the office redid it (NEX-100/102
		// done → NEX-148/150 re-created). Refuse instead of merging: merging
		// would silently swallow the new request, and the delivered task is
		// reopenable if the work really needs another pass. Sub-issues get the
		// same treatment from applySubIssueCreateRulesLocked, which can name
		// the done sibling.
		//
		// Scoped to BOT-authored creates on purpose. Humans (the new-task form,
		// an app edit session) and internal actors (routines fire the same
		// title every slot; self-heal/incident lanes repeat too) re-create the
		// same title by design — blocking them would break scheduled work. The
		// defect this guards against is autonomous re-planning, which is bot
		// authored.
		if !body.AllowDuplicate &&
			strings.TrimSpace(body.ParentIssueID) == "" &&
			!isInternalTaskActor(actor) &&
			!isHumanMessageSender(actor) {
			if delivered := b.findDeliveredTaskLocked(taskReuseMatch{
				Channel: channel,
				Title:   strings.TrimSpace(body.Title),
				Owner:   strings.TrimSpace(body.Owner),
			}); delivered != nil {
				rollbackTask()
				return TaskResponse{}, taskMutationError(
					TaskMutationConflict,
					fmt.Sprintf(
						"task %q already shipped as %s (%s, owner %s) — reopen %s instead of re-creating it, or pass allow_duplicate=true if this is genuinely new work",
						strings.TrimSpace(body.Title),
						delivered.ID,
						delivered.status,
						strings.TrimSpace(delivered.Owner),
						delivered.ID,
					),
					nil,
				)
			}
		}
		// Allocate the task ID before choosing the channel so we can
		// name the per-task channel "task-<id>" deterministically.
		b.counter++
		taskID := b.allocateIssueIDLocked()
		// Mint a dedicated task-<id> channel so each goal runs in isolation.
		// This fires when the task defaulted to "general" AND when it was
		// created from inside another task's chat (channelOwnedByAnotherTask) —
		// otherwise a new Issue spun up from an existing Issue's chat would
		// silently share that chat. System / incident tasks stay in "general"
		// (shouldMintPerTaskChannel guards all that).
		if shouldMintPerTaskChannel(channel, b.channelOwnedByAnotherTaskLocked(channel), &teamTask{
			Title:         strings.TrimSpace(body.Title),
			Details:       strings.TrimSpace(body.Details),
			Owner:         strings.TrimSpace(body.Owner),
			TaskType:      defaultTaskTypeForCreate(body.TaskType),
			PipelineID:    strings.TrimSpace(body.PipelineID),
			ExecutionMode: strings.TrimSpace(body.ExecutionMode),
			ParentIssueID: strings.TrimSpace(body.ParentIssueID),
		}) {
			if ch := b.createPerTaskChannelLocked(taskID, strings.TrimSpace(body.Title), strings.TrimSpace(body.Owner), actor); ch != nil {
				channel = ch.Slug
			}
		}
		// Bind the owning app to its own edit thread and MOVE this task there.
		//
		// The binding used to be derived from whatever channel the task already
		// had. Once per-task channels stopped being minted, app builds landed in
		// the shared room, which no app binds — so the App Builder's own task was
		// homeless. That broke more than the edit panel: acceptance evaluation
		// resolves the app FROM the task's channel, found nothing, and logged
		// "no app bound to channel — treating as non-delivery", quietly REOPENING
		// every completed app build. The edit thread also had no task living in
		// it, so a human typing in the app panel woke nobody.
		//
		// So the app id now decides the thread rather than the other way round,
		// and the task follows it. Still a no-op for non-app-builder creates, and
		// still best-effort: a parse miss leaves the channel as it was and never
		// blocks task creation.
		if appCh := b.stampAppEditChannelForTaskLocked(strings.TrimSpace(body.Owner), body.Details); appCh != "" {
			channel = appCh
		}
		verification, verr := normalizeTaskVerification(body.VerificationKind, body.VerificationSpec, body.VerificationRequired)
		if verr != nil {
			rollbackTask()
			return TaskResponse{}, taskMutationError(TaskMutationInvalid, verr.Error(), nil)
		}
		// DoD→verification at intake (done-integrity, task_dod_derive.go):
		// when the creating text states an explicit machine-checkable
		// definition of done and no verification was passed, encode it now —
		// the human's check gates done from the first turn.
		dodDerived := false
		if verification == nil {
			if derived := deriveTaskVerificationFromDetails(body.Details); derived != nil {
				verification = derived
				dodDerived = true
			}
		}
		task := teamTask{
			ID:               taskID,
			Channel:          channel,
			Title:            strings.TrimSpace(body.Title),
			Details:          strings.TrimSpace(body.Details),
			Owner:            strings.TrimSpace(body.Owner),
			status:           "open",
			CreatedBy:        actor,
			ThreadID:         strings.TrimSpace(body.ThreadID),
			TaskType:         defaultTaskTypeForCreate(body.TaskType),
			PipelineID:       strings.TrimSpace(body.PipelineID),
			ExecutionMode:    strings.TrimSpace(body.ExecutionMode),
			reviewState:      strings.TrimSpace(body.ReviewState),
			SourceSignalID:   strings.TrimSpace(body.SourceSignalID),
			SourceDecisionID: strings.TrimSpace(body.SourceDecisionID),
			WorktreePath:     strings.TrimSpace(body.WorktreePath),
			WorktreeBranch:   strings.TrimSpace(body.WorktreeBranch),
			DependsOn:        trimTaskDependencies(body.DependsOn),
			WikiRefs:         dedupePaths(body.WikiRefs),
			ParentIssueID:    strings.TrimSpace(body.ParentIssueID),
			Verification:     verification,
			CreatedAt:        now,
			UpdatedAt:        now,
		}
		// Write scope at creation (J3-3 follow-up, Journey 8). A lane's
		// definition carries the ONE wiki path its owner may publish to, so
		// the planner should be able to declare it in the same call that
		// creates the lane instead of a second define round-trip. Auth
		// mirrors the define action: only the office lead (the same actor
		// checkTaskActionAuthLocked treats as CEO) and a human may scope a
		// task — otherwise any bot could self-authorize a write to
		// team/accounts/… by creating a task that names it.
		if body.Definition != nil {
			if !isHumanMessageSender(actor) && !isInternalTaskActor(actor) {
				leadSlug := strings.ToLower(strings.TrimSpace(officeLeadSlugFrom(b.members)))
				// No lead yet (pre-onboarding, fixtures): the office is not
				// managed, so there is nobody to route a scope decision to.
				// Same stance as checkTaskActionAuthLocked's empty-lead path.
				if leadSlug != "" && !strings.EqualFold(strings.TrimSpace(actor), leadSlug) {
					rollbackTask()
					return TaskResponse{}, taskMutationError(
						TaskMutationForbidden,
						fmt.Sprintf("definition (including artifact_path) is set by the office lead, not by @%s. Create the task without it and ask @%s to declare the write scope.", strings.TrimSpace(actor), leadSlug),
						nil,
					)
				}
			}
			def, derr := normalizeTaskDefinition(body.Definition, now)
			if derr != nil {
				rollbackTask()
				return TaskResponse{}, taskMutationError(TaskMutationInvalid, derr.Error(), nil)
			}
			task.Definition = def
		}
		if reason := strings.TrimSpace(body.ArtifactNotRequiredReason); reason != "" {
			task.ArtifactNotRequired = fmt.Sprintf("not_required: %s (%s, %s)", reason, strings.TrimSpace(actor), now)
		}
		// Sub-issue create rules (force issue type, one-level-deep nesting,
		// plan-gate, shallow + sibling-dedup guards) live in
		// applySubIssueCreateRulesLocked to keep this file under the size budget.
		if err := b.applySubIssueCreateRulesLocked(&task, actor, body.AllowDuplicate); err != nil {
			rollbackTask()
			return TaskResponse{}, err
		}
		// Top-level duplicates split one request into two acceptance surfaces
		// (Journeys 22, 25, 26). Same rule as the sibling guard, one level up.
		if err := b.applyOpenTopLevelExclusivityLocked(&task, actor, body.AllowDuplicate); err != nil {
			rollbackTask()
			return TaskResponse{}, err
		}
		if len(task.DependsOn) > 0 && b.hasUnresolvedDepsLocked(&task) {
			task.blocked = true
		} else if task.Owner != "" {
			task.status = "in_progress"
		}
		reconcileTaskReviewState(&task, action)
		syncTaskMemoryWorkflow(&task, now)
		b.ensureTaskOwnerChannelMembershipLocked(channel, task.Owner)
		b.queueTaskBehindActiveOwnerLaneLocked(&task)
		if err := rejectTheaterTaskForLiveBusiness(&task); err != nil {
			rollbackTask()
			return TaskResponse{}, taskMutationError(TaskMutationConflict, err.Error(), err)
		}
		b.scheduleTaskLifecycleLocked(&task)
		if err := b.syncTaskWorktreeLocked(&task); err != nil {
			rollbackTask()
			return TaskResponse{}, taskMutationError(TaskMutationWorktreeFailed, "failed to manage task worktree", err)
		}
		b.reindexTaskLifecycleFromLegacyLocked(&task)
		b.tasks = append(b.tasks, task)
		// Creating an Issue IS the authorization to work it — there is no
		// start-approval ceremony (founder directive, 2026-06: "the approval
		// layer is still there inside a task which should have been
		// removed"). An Issue with a real owner lands RUNNING and the
		// task_created action below dispatches that owner; an ownerless (or
		// auto-triage) Issue lands READY and dispatches on assignment.
		// Unresolved dependencies park the Issue in QueuedBehindOwner until
		// the unblock cascade releases it (completion of the upstream, never
		// an approval click). The human's controls are the ones that matter
		// mid-flight: interviews, review/decision on completion,
		// request-changes objections, reopen, and stop notes.
		// LifecycleStateDrafting remains ONLY for explicitly parked tasks
		// (the composer's Backlog/park path) — nothing defaults into it.
		if strings.EqualFold(task.TaskType, "issue") {
			created := &b.tasks[len(b.tasks)-1]
			target := LifecycleStateReady
			switch {
			case created.blocked:
				target = LifecycleStateQueuedBehindOwner
			case strings.TrimSpace(created.Owner) != "" && !isAutoOwner(created.Owner):
				// Structured-planning default: a top-level work Issue with a
				// real owner enters Planning so the owner plans (read-only) and
				// the human approves before execution / sub-task creation; only
				// then does it run. Sub-issues and internal recovery actors skip
				// planning (issueShouldPlanFirstLocked) and land Running.
				if b.issueShouldPlanFirstLocked(created, actor) {
					target = LifecycleStatePlanning
				} else {
					target = LifecycleStateRunning
				}
			}
			// Blank the legacy-derived LifecycleState before applying the
			// landing state so the prev=="" guard in applyLifecycleStateLocked
			// suppresses the (otherwise) redundant issue_lifecycle chat
			// card on Issue creation — postIssueCreatedCardLocked below
			// is the one card we want for the create event.
			created.LifecycleState = ""
			_ = b.applyLifecycleStateLocked(created, target)
			task = *created
		}
		b.appendActionLocked("task_created", "office", channel, task.CreatedBy, truncateSummary(task.Title, 140), task.ID)
		if dodDerived {
			b.appendActionLocked("verification_derived", "office", channel, "system",
				truncateSummary("verification auto-derived from DoD: "+verification.Spec, 140), task.ID)
		}
		// Seed a Decision Packet for Issues so the /tasks/{id} read path
		// returns 200 immediately instead of 404 "decision packet not yet
		// available". Pre-fix: tasks created via team_task action=create
		// had no packet until Lane B's intake driver ran SetSpec, so the
		// Issue detail surface failed to load and the user saw "Could not
		// load issue" even though the row was on the board. The packet
		// starts empty; intake fills spec.goal / context / approach /
		// acceptance as CEO streams them. Only seed for task_type=issue
		// so internal types (skill_review_nudge, incident self-heal) keep
		// their legacy no-packet behaviour.
		if strings.EqualFold(task.TaskType, "issue") {
			packet := b.getOrInitPacketLocked(task.ID)
			if packet != nil {
				b.stampLifecycleStateLocked(packet)
				b.persistDecisionPacketLocked(task.ID, *packet)
			}
			// Post the issue card into the channel so the human (and
			// other bots) see the new Issue land in chat with a
			// one-click link to the detail view. Independent of any
			// chat reply the creating bot posts itself.
			b.postIssueCreatedCardLocked(actor, &task)
		}
		if err := b.saveLocked(); err != nil {
			rollbackTask()
			return TaskResponse{}, taskMutationError(TaskMutationPersistFailed, "failed to persist broker state", err)
		}
		// Treat creation as a transition from "" → task.status so the owner's
		// shelf records the moment a task lands in their lane.
		b.emitTaskTransitionAutoNotebook(&task, "", actor)
		return TaskResponse{Task: task}, nil
	}

	requestedID := strings.TrimSpace(body.ID)
	for i := range b.tasks {
		if b.tasks[i].ID != requestedID {
			continue
		}
		task := &b.tasks[i]
		// Shallow copy of the pre-edit task so a human's manual change can be
		// described back to the channel (postHumanTaskChangeLocked). Taken
		// before any mutation runs; slices are shared but the fields diffed
		// (title/status/owner/details) are value types.
		preEditTask := *task
		mutationSnapshot := snapshotBrokerTaskMutationLocked(b)
		rollbackTask := func() {
			mutationSnapshot.restore(b)
		}
		// Raw emptiness first, so the fallback below can actually fire. With
		// the normalise in front of it, a task carrying NO channel arrived
		// here as "general" and this fallback was dead — which is why editing
		// a channel-less task would have returned "channel not found" the
		// moment #general stopped existing, six callers away from the switch.
		// The author's intent (fall back to the request's channel) is
		// preserved; `channel` itself is an A_lobby site and stays untouched.
		taskChannel := ""
		if raw := strings.TrimSpace(task.Channel); raw != "" {
			taskChannel = normalizeChannelSlug(raw)
		}
		if taskChannel == "" {
			taskChannel = channel
		}
		// A task with no home at all is legal; there is nothing to look up or
		// authorize against, so skip rather than 404.
		// Retired-channel tasks (e.g. onboarding-era tasks bound to #general
		// after the DM-first retirement) must remain completable/archiveable:
		// refusing to close them because their room is gone leaves permanent
		// inbox residue. Authorize against the caller's channel instead.
		if taskChannel != "" && b.findChannelLocked(taskChannel) == nil {
			if action == "complete" || action == "approve" {
				taskChannel = channel
			} else {
				return TaskResponse{}, taskMutationError(TaskMutationNotFound, "channel not found", nil)
			}
		}
		// Authorize against the task's actual channel, not caller-supplied body.Channel.
		if taskChannel != "" && !b.canAccessChannelLocked(actor, taskChannel) {
			return TaskResponse{}, taskMutationError(TaskMutationForbidden, "channel access denied", nil)
		}
		// A terminal task is not a work surface. Journey 2 (J2-3) canceled
		// NEX-95 and the same second it came back as in_progress: a queued turn
		// for the still-open task claimed it (or reassigned it) and
		// scheduleTaskLifecycleLocked armed a fresh follow-up — the cancel
		// achieved nothing but a token bill. Only reopen (human/CEO) may revive
		// a canceled task, and only reopen may make a finished task active
		// again.
		if err := rejectTerminalTaskRegressionLocked(task, action); err != nil {
			return TaskResponse{}, err
		}
		appendDetails := false
		reassignPrevOwner := ""
		reassignTriggered := false
		cancelTriggered := false
		cancelPrevOwner := ""
		requestChangesTriggered := false
		rejectTriggered := false
		submitForReviewTriggered := false
		beforeStatus := task.status
		// Human-sovereignty gate (core-loop grader fix family #1): while a
		// human request-changes objection is open on this task, no bot —
		// including the CEO/lead and internal system actors — may land it.
		// Only a human actor can approve/complete, which also clears the
		// objection; a human request_changes below refreshes it. ICP-eval
		// v2 J2: the CEO approved its subordinate's blind revision one
		// message after the human's standing rejection.
		if action == "approve" || action == "complete" {
			if obj := task.HumanObjection; obj != nil {
				if !isHumanMessageSender(actor) {
					return TaskResponse{}, taskMutationError(
						TaskMutationForbidden,
						humanObjectionOpenMessage(task.ID, action, obj),
						nil,
					)
				}
				task.HumanObjection = nil
			}
			// Any actor that legitimately reaches approve/complete also
			// retires the latest request-changes stamp: the rework cycle
			// it described is over, so the next packet must not carry a
			// stale "CHANGES REQUESTED" banner. (Bot-reviewer verdicts
			// have no HumanObjection, so this is the only clear they get.)
			// Rollback safety: the pre-mutation snapshot restores both
			// pointers if a later gate in this mutation fails.
			task.ChangesRequested = nil
		}
		// Parked-task gate: Drafting now means "explicitly parked" — the
		// human filed the task in the backlog on purpose (composer Backlog
		// path, or a legacy persisted draft). Work cannot be completed or
		// submitted from a parked state by any non-internal actor; tasks
		// that should run land RUNNING at creation and never hit this.
		// Internal recovery actors (system/broker/nex, empty) are exempt —
		// they own migration/fold-in paths that park legacy state.
		if action == "complete" || action == "submit_for_review" {
			if task.LifecycleState == LifecycleStateDrafting && !isInternalTaskActor(actor) {
				return TaskResponse{}, taskMutationError(
					TaskMutationConflict,
					fmt.Sprintf("task %s is parked — it has not been started. Work cannot be %sd from a parked state; the human can start it from the task page.", task.ID, strings.ReplaceAll(action, "_", " ")),
					nil,
				)
			}
			// A planning task has produced a plan, not delivered work — it cannot
			// be completed/submitted until its plan is approved and it starts
			// running. Internal actors are exempt (recovery paths).
			if task.LifecycleState == LifecycleStatePlanning && !isInternalTaskActor(actor) {
				return TaskResponse{}, taskMutationError(
					TaskMutationConflict,
					fmt.Sprintf("task %s is still in planning — its plan must be approved before work can be %sd.", task.ID, strings.ReplaceAll(action, "_", " ")),
					nil,
				)
			}
		}
		// Approve on a parked task means "start the work", never "accept
		// delivered work" — there is no work. A HUMAN approve starts the
		// task (Drafting→Running, the one remaining start affordance for
		// parked tasks); a bot approve is refused because un-parking a
		// deliberately parked task belongs to the human (v3 J2 [19:04]:
		// zero-work tasks closed terminally at the click).
		// Planning shares the "approve = start the work" semantics: approving a
		// task's plan is the human's go-ahead to execute (Planning→Running). It
		// is human-only for the same reason parked starts are — a bot must
		// not green-light its own plan. The plan-approval human_interview drives
		// this too (applyPlanApprovalAnswerLocked); this is the direct-action path.
		if action == "approve" && (task.LifecycleState == LifecycleStateDrafting || task.LifecycleState == LifecycleStatePlanning) {
			if !isHumanMessageSender(actor) && !isInternalTaskActor(actor) {
				return TaskResponse{}, taskMutationError(
					TaskMutationForbidden,
					fmt.Sprintf("task %s is parked — only the human can start it.", task.ID),
					nil,
				)
			}
			if err := b.applyLifecycleStateLocked(task, LifecycleStateRunning); err != nil {
				return TaskResponse{}, taskMutationError(TaskMutationConflict, "could not start task", err)
			}
			task.UpdatedAt = now
			b.ensureTaskOwnerChannelMembershipLocked(taskChannel, task.Owner)
			b.queueTaskBehindActiveOwnerLaneLocked(task)
			b.scheduleTaskLifecycleLocked(task)
			if err := b.syncTaskWorktreeLocked(task); err != nil {
				rollbackTask()
				return TaskResponse{}, taskMutationError(TaskMutationWorktreeFailed, "failed to manage task worktree", err)
			}
			// Wake the owner through the same notify path the decision
			// endpoint's Drafting→Running activation uses.
			b.appendActionLocked("task_updated", "office", taskChannel, actor, truncateSummary(task.Title+" [approved]", 140), task.ID)
			if err := b.saveLocked(); err != nil {
				rollbackTask()
				return TaskResponse{}, taskMutationError(TaskMutationPersistFailed, "failed to persist broker state", err)
			}
			b.emitTaskTransitionAutoNotebook(task, beforeStatus, actor)
			return TaskResponse{Task: *task}, nil
		}
		// Stop-order backstop (anti-fabrication fix family #2, ICP-eval v2
		// [00:50]): a human message that led with stop/wait/hold in this
		// task's channel blocks submit_for_review and complete by bots
		// until a packet build has consumed the note — a bot cannot land
		// work past a stop order it never read. A human performing the
		// action clears the note (they know what they said). Non-halt notes
		// never block; they only ride the next packet's top.
		if action == "complete" || action == "submit_for_review" {
			if note := task.HumanNotePending; note != nil {
				if isHumanMessageSender(actor) {
					task.HumanNotePending = nil
				} else if note.Halt {
					return TaskResponse{}, taskMutationError(
						TaskMutationForbidden,
						humanNoteHaltMessage(task.ID, action, note),
						nil,
					)
				}
			}
		}
		switch action {
		// "assign" here is a legacy alias of "claim" — same body, two names. The
		// MCP no longer routes to it: tool-level assign means "hand this to
		// someone else", which is reassign's job (it keeps a done/review task
		// where it is and tells the previous owner). Kept only so a stored or
		// in-flight call using the old spelling still lands somewhere sane.
		case "claim", "assign":
			if strings.TrimSpace(body.Owner) == "" {
				return TaskResponse{}, taskMutationError(TaskMutationInvalid, "owner required", nil)
			}
			task.Owner = strings.TrimSpace(body.Owner)
			task.status = "in_progress"
			if taskNeedsStructuredReview(task) {
				task.reviewState = "pending_review"
			} else {
				task.reviewState = "not_required"
			}
		case "reassign":
			if strings.TrimSpace(body.Owner) == "" {
				return TaskResponse{}, taskMutationError(TaskMutationInvalid, "owner required", nil)
			}
			reassignPrevOwner = strings.TrimSpace(task.Owner)
			newOwner := strings.TrimSpace(body.Owner)
			task.Owner = newOwner
			status := strings.ToLower(strings.TrimSpace(task.status))
			if status != "done" && status != "review" {
				task.status = "in_progress"
			}
			if taskNeedsStructuredReview(task) && strings.TrimSpace(task.reviewState) == "" {
				task.reviewState = "pending_review"
			}
			reassignTriggered = reassignPrevOwner != newOwner
		case "complete":
			if strings.EqualFold(strings.TrimSpace(task.status), "done") {
				if taskNeedsStructuredReview(task) {
					task.reviewState = "approved"
				}
				task.blocked = false
			} else if strings.EqualFold(strings.TrimSpace(task.status), "review") ||
				strings.EqualFold(strings.TrimSpace(task.reviewState), "ready_for_review") {
				markTaskDone(task, now)
				if taskNeedsStructuredReview(task) {
					task.reviewState = "approved"
				}
				task.blocked = false
			} else if taskNeedsStructuredReview(task) {
				task.status = "review"
				task.reviewState = "ready_for_review"
			} else {
				markTaskDone(task, now)
				task.blocked = false
			}
		case "review":
			task.status = "review"
			task.reviewState = "ready_for_review"
		case "approve":
			markTaskDone(task, now)
			task.blocked = false
			if taskNeedsStructuredReview(task) {
				task.reviewState = "approved"
			}
		case "block":
			if err := rejectFalseLocalWorktreeBlock(task, body.Details); err != nil {
				return TaskResponse{}, taskMutationError(TaskMutationConflict, err.Error(), err)
			}
			task.status = "blocked"
			task.blocked = true
		case "resume":
			if task.blocked {
				task.blocked = false
			}
			if strings.EqualFold(strings.TrimSpace(task.status), "blocked") {
				if strings.TrimSpace(task.Owner) != "" {
					task.status = "in_progress"
				} else {
					task.status = "open"
				}
			}
			appendDetails = true
		case "reopen":
			if task.LifecycleState == LifecycleStatePlanning && !isHumanMessageSender(actor) && !isInternalTaskActor(actor) {
				return TaskResponse{}, taskMutationError(
					TaskMutationForbidden,
					fmt.Sprintf("task %s is still in planning — reopen cannot approve a plan. Wait for the human's plan approval; retrying reopen cannot succeed.", task.ID),
					nil,
				)
			}
			// Reopen a closed (rejected/cancelled/approved) Issue. When the
			// task still has a real owner, reopen straight into Running so
			// the owner is RE-ENGAGED through the same wake path a fresh
			// assignment uses: the task_updated action appended below routes
			// through notifyTaskActionsLoop → deliverTaskNotification →
			// enqueueHeadlessCodexTurn, and sendTaskUpdate only dispatches
			// executable lifecycle states. Reopening into Drafting left
			// reopened tasks as conversational dead zones (core-loop B1 /
			// ICP-eval finding) — the human's reopen click IS the restart
			// authorization, and reopen is already CEO/human-scoped.
			// Ownerless (or auto-triage) tasks land Ready and dispatch on
			// assignment — the same landing a fresh ownerless create uses.
			reopenTarget := LifecycleStateReady
			if owner := strings.TrimSpace(task.Owner); owner != "" && !isAutoOwner(owner) {
				reopenTarget = LifecycleStateRunning
			}
			task.CompletedAt = ""
			// Apply with the REAL previous state. The old pre-set
			// (task.LifecycleState = reopenTarget before apply) made
			// prev==new to suppress the lifecycle chat card, but it also
			// broke the inverse index: indexLifecycleLocked never removed
			// the task from its terminal (approved/rejected) bucket, so a
			// reopened task stayed listed as approved on every index-backed
			// surface while its page said running — one more board/page
			// state split (ICP-eval v3 fix family #1). The card a real
			// transition emits is honest signal: the human reopened work.
			if err := b.applyLifecycleStateLocked(task, reopenTarget); err != nil {
				return TaskResponse{}, taskMutationError(TaskMutationConflict, "could not reopen issue", err)
			}
			appendDetails = true
		case "release":
			task.Owner = ""
			task.status = "open"
			task.blocked = false
		case "cancel":
			cancelPrevOwner = strings.TrimSpace(task.Owner)
			canceledTaskID = task.ID
			task.status = "canceled"
			task.blocked = false
			task.FollowUpAt = ""
			task.ReminderAt = ""
			task.RecheckAt = ""
			cancelTriggered = true
		case "request_changes":
			// PR-like revision loop. Reviewer rejects the current
			// submission and bounces the task back to its existing
			// owner with feedback. Owner stays unchanged; status
			// resets so the owner picks up the rework.
			task.status = "in_progress"
			task.reviewState = "changes_requested"
			task.blocked = false
			appendDetails = true
			requestChangesTriggered = true
			// Stamp the feedback TEXT on the task itself so it renders in
			// the owner's next execution packet and wake notification —
			// the Decision Packet feedback log alone is invisible to the
			// reworking bot (ICP-eval v2 J2). A HUMAN reviewer's
			// request additionally arms (or refreshes) the sovereignty
			// gate above. Fresh struct each time: rollback safety.
			objection := &TaskReviewObjection{
				Actor: taskObjectionActor(actor),
				Body:  strings.TrimSpace(body.Details),
				At:    now,
			}
			// Pin the artifact's content hash (computed outside the lock
			// above) so the resubmission gate can require a real delta.
			// Only stamp when the artifact reference is still the one we
			// hashed — a concurrent mutation may have swapped it.
			if requestChangesArtifactHash != "" && strings.TrimSpace(task.Artifact) == requestChangesArtifact {
				objection.ArtifactHash = requestChangesArtifactHash
			}
			task.ChangesRequested = objection
			if isHumanMessageSender(actor) {
				task.HumanObjection = objection
			}
		case "submit_for_review":
			// Explicit "hand off to reviewer" action so executor
			// bots have a verb that matches PR-review intent
			// instead of overloading "complete". The Details field
			// (if present) carries the submitted artifact (code,
			// copy, plan) which we capture below as a FeedbackItem
			// so it shows up in the unified Inbox Discussion thread.
			// appendDetails preserves prior task details (planner
			// spec, earlier submission notes) instead of clobbering
			// them with each resubmit.
			task.status = "review"
			task.reviewState = "ready_for_review"
			appendDetails = true
			submitForReviewTriggered = true
		case "comment":
			// Append-only comment with no state change. Used by both
			// humans and bots to leave PR-style notes on a task
			// before anyone decides to approve / request changes /
			// reject. The actual append happens below via the
			// appendDetails branch.
			appendDetails = true
		case "define":
			// R4 intake contract: the CEO (or human) sets/updates the
			// structured Definition — goal, deliverables (+format),
			// success criteria, access needed — BEFORE the task is
			// staffed. Auth: define is not owner- or reviewer-allowed,
			// so checkTaskActionAuthLocked above already restricted it
			// to CEO + human (same class as the scope-shaping actions).
			// No status change: this is metadata the execution packet
			// renders as the contract the owner works against.
			def, derr := normalizeTaskDefinition(body.Definition, now)
			if derr != nil {
				return TaskResponse{}, taskMutationError(TaskMutationInvalid, derr.Error(), nil)
			}
			// Validate the optional verification BEFORE mutating the
			// task so an invalid spec cannot leave a half-applied define.
			var defVerification *TaskVerification
			if strings.TrimSpace(body.VerificationKind) != "" {
				v, verr := normalizeTaskVerification(body.VerificationKind, body.VerificationSpec, body.VerificationRequired)
				if verr != nil {
					return TaskResponse{}, taskMutationError(TaskMutationInvalid, verr.Error(), nil)
				}
				defVerification = v
			}
			// A re-define replaces the whole definition, and an omitted
			// artifact_path used to clear the task's write scope with it
			// (Journey 14: an operator define that only meant to fix the
			// verification wiped both lanes' declared scope). The scope is an
			// authorization, not part of the goal text: keep the existing one
			// unless the caller declares a new path.
			if def.ArtifactPath == "" && len(def.ArtifactPaths) == 0 && task.Definition != nil {
				scopes := declaredArtifactScopes(&teamTask{Definition: task.Definition})
				if len(scopes) > 0 {
					def.ArtifactPath = scopes[0]
					if len(task.Definition.ArtifactPaths) > 0 || len(scopes) > 1 {
						def.ArtifactPaths = append([]string(nil), scopes...)
					}
				}
			}
			// A container must not be authorized to write a lane's file: the
			// Issue's own artifact may not be one of its lanes' deliverables
			// (Journey 11/12 guard), and the same rule has to cover the write
			// scope it hands its owner — otherwise one define grants the Issue
			// permission to overwrite the very file it is meant to aggregate
			// (Journey 14: JOURN-1's definition.artifact_path was pinned to
			// JOURN-12's deliverable).
			for _, scope := range declaredArtifactScopes(&teamTask{Definition: def}) {
				if lane, owned := b.childOwningArtifactLocked(task, scope); owned {
					b.recordGuardRefusalLocked(task, "container scope", fmt.Sprintf("%s is %s's deliverable", scope, lane))
					return TaskResponse{}, taskMutationError(
						TaskMutationConflict,
						fmt.Sprintf("task %s is a container: %s is %s's deliverable, not a file this Issue writes itself. Leave artifact_path/artifact_paths out of the definition — the decision card names every lane file.", task.ID, scope, lane),
						nil,
					)
				}
			}
			task.Definition = def
			// Machine-checkable success criteria arrive WITH their check in the
			// same call. A gate that has not failed stays put, so the model
			// cannot silently weaken its own DoD by re-defining; when the CEO
			// dropped a human-stated DoD anyway, the conservative deriver
			// (task_dod_derive.go) backstops it from the criteria text.
			//
			// Journey 14 (core-loop-runs/2026-11-10-journey14): a lane was
			// created with verification_kind=artifact and a wiki-relative spec,
			// so its own deliverable could never satisfy the gate — the human's
			// approve 409'd, and the model's diagnosis (「校验卡在 artifact（工作区
			// 文件）上，而交付物是 wiki 文章。改用 define 把校验方式修正为 none」)
			// was silently ignored because a re-define could not touch an
			// established gate. A human always owns the DoD, and a gate that has
			// already FAILED has proven itself wrong about this task's
			// deliverable: both may now be corrected, and the swap is logged.
			verificationReplaceable := task.Verification == nil ||
				(task.VerificationResult != nil && !task.VerificationResult.Pass) ||
				isHumanMessageSender(actor)
			prevVerification := task.Verification
			if verificationReplaceable {
				switch {
				case defVerification != nil:
					task.Verification = defVerification
				case task.Verification == nil:
					// No gate yet: derive one from the criteria, as before.
					if derived := deriveTaskVerificationFromDefinition(def); derived != nil {
						task.Verification = derived
						b.appendActionLocked("verification_derived", "office", taskChannel, "system",
							truncateSummary("verification auto-derived from DoD: "+derived.Spec, 140), task.ID)
					}
				case strings.EqualFold(strings.TrimSpace(body.VerificationKind), taskVerificationKindNone):
					// The caller explicitly opted out (verification_kind=none).
					// A define that sends no kind must never clear a gate.
					task.Verification = nil
				default:
					// A failed gate plus criteria that state a real check:
					// correct the gate rather than leaving the task unclosable.
					if derived := deriveTaskVerificationFromDefinition(def); derived != nil {
						task.Verification = derived
						b.appendActionLocked("verification_derived", "office", taskChannel, "system",
							truncateSummary("verification auto-derived from DoD: "+derived.Spec, 140), task.ID)
					}
				}
			}
			if !sameVerification(prevVerification, task.Verification) {
				b.appendActionLocked("verification_replaced", "office", taskChannel, actor,
					truncateSummary(fmt.Sprintf("verification %s -> %s", verificationLabel(prevVerification), verificationLabel(task.Verification)), 140), task.ID)
			}
			appendDetails = true
		case "reject":
			// Terminal "this work cannot land" outcome. Distinct from
			// block (recoverable, waiting on upstream) and from
			// request_changes (revise + resubmit). LifecycleStateRejected
			// keeps Blocked=true so unblockDependentsLocked treats the
			// upstream as unresolved and downstream tasks STAY blocked.
			//
			// Reject must carry a reason — a terminal "this won't land"
			// without context is hostile to the bot that has to
			// pivot. Enforce that contract at the API boundary so the
			// "@human reviewer rejected without saying why" failure
			// mode can't happen.
			if strings.TrimSpace(body.Details) == "" {
				return TaskResponse{}, taskMutationError(TaskMutationInvalid, "reject reason required", nil)
			}
			if err := b.applyLifecycleStateLocked(task, LifecycleStateRejected); err != nil {
				return TaskResponse{}, taskMutationError(TaskMutationInvalid, err.Error(), err)
			}
			appendDetails = true
			rejectTriggered = true
		case "archive":
			// Move the task off the active board. Archived tasks are
			// terminal (excluded from default active listings, included
			// with include_done=true for the Archive board column). An
			// optional note is captured via appendDetails so the actor
			// can document why the work was archived. Unlike reject,
			// no reason is required — archiving is a housekeeping act,
			// not a quality judgement. The task can be reopened via
			// the reopen action which resets it to Drafting.
			if err := b.applyLifecycleStateLocked(task, LifecycleStateArchived); err != nil {
				return TaskResponse{}, taskMutationError(TaskMutationInvalid, err.Error(), err)
			}
			appendDetails = true
		case "edit":
			// A human editing a task's name or description in the Tasks
			// surface. Until this existed there was no way to do either over
			// the wire: Title was read only on create, and the only verb open
			// to every human (comment) APPENDS to Details, so saving an edited
			// description duplicated the text on every save. Every other verb
			// that replaces Details also moves status, so renaming a task
			// silently restarted it.
			//
			// Form-save semantics, not patch: title and details are both
			// authoritative and carry the complete value the form holds. That
			// is what makes clearing a description expressible — send "" — and
			// it is why Details is assigned here rather than left to the
			// generic append/replace block below, which skips empty strings.
			//
			// No status change. Renaming a task must never move it.
			//
			// Auth: not owner-allowed and not `comment`, so
			// checkTaskActionAuthLocked above already restricted this to the
			// human and the CEO — a specialist calling it is rejected.
			newTitle := strings.TrimSpace(body.Title)
			if newTitle == "" {
				return TaskResponse{}, taskMutationError(TaskMutationInvalid, "title required", nil)
			}
			task.Title = newTitle
			task.Details = strings.TrimSpace(body.Details)
			appendDetails = false
		default:
			return TaskResponse{}, taskMutationError(TaskMutationInvalid, "unknown action", nil)
		}
		if strings.TrimSpace(body.Details) != "" {
			if appendDetails {
				if err := appendTaskDetailLocked(task, body.Details); err != nil {
					rollbackTask()
					return TaskResponse{}, taskMutationError(TaskMutationInvalid, err.Error(), err)
				}
			} else {
				task.Details = strings.TrimSpace(body.Details)
			}
		}
		if taskType := strings.TrimSpace(body.TaskType); taskType != "" {
			task.TaskType = taskType
		}
		if len(body.WikiRefs) > 0 {
			// Wiki links shape a task's wiki-egress boundary, so mutating them is
			// a CURATOR action (CEO / human / Librarian) — the same authority the
			// link_task_wiki tool requires. This generic update path is reachable
			// via the universally-open `comment` action, so without a gate here a
			// specialist could relabel a task's wiki egress by attaching WikiRefs
			// to a note. Non-curators' WikiRefs are ignored (the other optional
			// fields here follow the same silently-skip pattern). Replace
			// semantics: the caller sends the full set; dedupePaths normalizes.
			actorSlug := strings.ToLower(strings.TrimSpace(actor))
			if isHumanMessageSender(actorSlug) || actorSlug == "cos" || isLibrarianSlug(actorSlug) {
				task.WikiRefs = dedupePaths(body.WikiRefs)
			}
		}
		if pipelineID := strings.TrimSpace(body.PipelineID); pipelineID != "" {
			task.PipelineID = pipelineID
		}
		if executionMode := strings.TrimSpace(body.ExecutionMode); executionMode != "" {
			task.ExecutionMode = executionMode
		}
		if reviewState := strings.TrimSpace(body.ReviewState); reviewState != "" {
			task.reviewState = reviewState
		}
		if sourceSignalID := strings.TrimSpace(body.SourceSignalID); sourceSignalID != "" {
			task.SourceSignalID = sourceSignalID
		}
		if sourceDecisionID := strings.TrimSpace(body.SourceDecisionID); sourceDecisionID != "" {
			task.SourceDecisionID = sourceDecisionID
		}
		if worktreePath := strings.TrimSpace(body.WorktreePath); worktreePath != "" {
			task.WorktreePath = worktreePath
		}
		if worktreeBranch := strings.TrimSpace(body.WorktreeBranch); worktreeBranch != "" {
			task.WorktreeBranch = worktreeBranch
		}
		if artifactPath := strings.TrimSpace(body.ArtifactPath); artifactPath != "" {
			if err := validateTaskArtifactPath(artifactPath); err != nil {
				rollbackTask()
				return TaskResponse{}, taskMutationError(TaskMutationInvalid, err.Error(), err)
			}
			// An Issue is a container. Restating one lane's file as the Issue's
			// own artifact makes every reader of that field describe a two-file
			// Issue by one of its files: Journey 11's JOURN-2 carried
			// JOURN-22's quote path from submit_for_review onward, the decision
			// card named only it, and the promotion followed. The lanes already
			// record what they shipped; this field is for files the container
			// itself wrote.
			if childID, ok := b.childOwningArtifactLocked(task, artifactPath); ok {
				rollbackTask()
				b.recordGuardRefusalLocked(task, "container artifact", fmt.Sprintf("%s is %s's deliverable", artifactPath, childID))
				return TaskResponse{}, taskMutationError(TaskMutationConflict,
					fmt.Sprintf("task %s is a container: %s is %s's deliverable, not this Issue's own. Leave artifact_path empty — its lanes' files are already on record and the decision card names every one of them — or pass a file %s wrote itself.",
						task.ID, artifactPath, childID, task.ID), nil)
			}
			task.Artifact = artifactPath
		}
		if !strings.EqualFold(strings.TrimSpace(task.status), "done") {
			task.CompletedAt = ""
		}
		reconcileTaskReviewState(task, action)
		b.reindexTaskLifecycleFromLegacyLocked(task)
		syncTaskMemoryWorkflow(task, now)
		reachedDone := strings.EqualFold(strings.TrimSpace(task.status), "done") &&
			!strings.EqualFold(strings.TrimSpace(beforeStatus), "done")
		// Receipt for the legacy path: a task WITHOUT a Definition may still
		// reach done with nothing to open. Record that instead of pretending it
		// shipped something, so patrols can count these rather than rediscover
		// them one chat thread at a time (ACMER-2757/2764/2785 all had this
		// shape: done, no artifact, the only "answer" was a done-post).
		if reachedDone {
			task.HollowCompletion = strings.TrimSpace(task.Artifact) == "" && len(b.childDeliverablesLocked(task)) == 0
			if !task.HollowCompletion {
				// A later cycle delivered real work: the old "ships nothing"
				// declaration is stale and must not outlive the artifact.
				task.ArtifactNotRequired = ""
			}
		}
		// Artifact gate (core-loop B1, Journey 2 J2-1): no task reaches done
		// with nothing to open. The old gate only bound tasks with a
		// Definition, so the J2 run landed NEX-100/102 as done +
		// hollow_completion=true and left the parent Issue waiting on work that
		// had no artifact at all. A task that genuinely ships nothing (a chat
		// answer, a config flip) says so explicitly: verification=not_required
		// plus a reason, which is recorded on the task instead of being
		// indistinguishable from "forgot".
		// A passed machine check on this completion is delivery evidence of its
		// own (the task declared what done means and met it), so the gate binds
		// only when neither an artifact nor fresh proof exists.
		notArtifactDone := reachedDone && strings.TrimSpace(task.Artifact) == "" && !taskCompletionProvesDelivery(task)
		// A declared write scope is a contract for a FILE (Journey 8, D3). JOURN-17
		// declared team/research/acme-renewal-quote.md at create and then closed
		// with a visual artifact (ra_4904a7a50a981735): the gate above saw a
		// non-empty Artifact and passed, team/research/ stayed empty, and the run's
		// "the shared wiki really gets the files" claim rested on five lanes
		// instead of six. Pinning a scope at create is only worth anything if the
		// landing is checked against it.
		//
		// Journey 9 showed the check was drawn too narrowly on both axes:
		//   - not just visual: JOURN-18 declared team/reviews/acme-renewal-check.md
		//     (never written) and landed JOURN-32's acme-renewal-final-check.md —
		//     a real page, the wrong one. The declared deliverable did not exist.
		//   - not just on the transition: a probe re-sent complete on an already
		//     done lane with artifact_path=ra_... and the artifact was rewritten,
		//     because the gate hung off reachedDone. Recording an artifact is the
		//     event worth checking, whatever the status.
		recorded := reachedDone || strings.TrimSpace(body.ArtifactPath) != ""
		scopes := declaredArtifactScopes(task)
		scopeDeclared := strings.Join(scopes, ", ")
		scopeRecorded := strings.TrimSpace(task.Artifact)
		missingScope := missingDeclaredArtifactPath(task)
		scopeViolation := ""
		if recorded && len(scopes) > 0 && scopeRecorded != "" && !taskCompletionProvesDelivery(task) {
			switch {
			case isVisualArtifactRef(scopeRecorded):
				scopeViolation = "visual"
			case !taskDeclaresArtifactPath(task, scopeRecorded):
				scopeViolation = "foreign"
			case missingScope != "":
				scopeViolation = "missing"
			}
		}
		visualOnlyDelivery := scopeViolation == "visual"
		foreignDelivery := scopeViolation == "foreign"
		missingDelivery := scopeViolation == "missing"
		// A declaration can already sit on the task: internal bookkeeping work
		// (skill runs) stamps one at creation, and a reopened task keeps the
		// one it earned. The request can add or refresh it, never silently
		// replace a recorded reason with none.
		gateApplies := notArtifactDone || visualOnlyDelivery || foreignDelivery || missingDelivery
		declaredNotRequired := gateApplies && strings.TrimSpace(task.ArtifactNotRequired) != ""
		if gateApplies && strings.EqualFold(strings.TrimSpace(body.Verification), verificationNotRequired) {
			reason := strings.TrimSpace(body.VerificationReason)
			if reason == "" {
				rollbackTask()
				return TaskResponse{}, taskMutationError(TaskMutationArtifactRequired,
					fmt.Sprintf("task %s: verification=not_required needs verification_reason — say why this %s ships nothing, so the done-post and the parent Issue can carry that instead of an empty artifact.", task.ID, action),
					nil,
				)
			}
			declaredNotRequired = true
			task.ArtifactNotRequired = fmt.Sprintf("not_required: %s (%s, %s)", reason, strings.TrimSpace(actor), now)
		}
		if notArtifactDone && !declaredNotRequired {
			rollbackTask()
			return TaskResponse{}, taskMutationError(
				TaskMutationArtifactRequired,
				fmt.Sprintf(
					"task %s cannot reach done with no artifact. Publish the deliverable to the wiki, then retry this %s with artifact_path set to the wiki-relative path (e.g. \"team/playbooks/launch.md\") or the visual-artifact id. If this work genuinely ships no file, pass verification=not_required with verification_reason.",
					task.ID, action,
				),
				nil,
			)
		}
		if visualOnlyDelivery && !declaredNotRequired {
			rollbackTask()
			return TaskResponse{}, taskMutationError(
				TaskMutationArtifactRequired,
				fmt.Sprintf(
					"task %s declared the write scope %s, so a visual artifact (%s) does not close it: visual artifacts live under wiki/visual-artifacts/ and never land in team/**, which is where the declared deliverable was supposed to go. Publish the file with /wiki/write-task at that exact path, then retry this %s with artifact_path=%s — or, if this lane genuinely ships no file after all, pass verification=not_required with verification_reason.",
					task.ID, scopeDeclared, scopeRecorded, action, scopeDeclared,
				),
				nil,
			)
		}
		if foreignDelivery && !declaredNotRequired {
			rollbackTask()
			return TaskResponse{}, taskMutationError(
				TaskMutationArtifactRequired,
				fmt.Sprintf(
					"task %s declares the write scope %s but records %s as its artifact. Another page is not that deliverable — the declared path was never written, so the lane's work has no home. Publish it with /wiki/write-task at %s, then retry this %s with artifact_path=%s. If the scope was wrong, have the lead redefine the lane (action=define) instead of delivering somewhere else; if this lane genuinely ships no file, pass verification=not_required with verification_reason.",
					task.ID, scopeDeclared, scopeRecorded, scopeDeclared, action, scopeDeclared,
				),
				nil,
			)
		}
		if missingDelivery && !declaredNotRequired {
			rollbackTask()
			return TaskResponse{}, taskMutationError(
				TaskMutationArtifactRequired,
				fmt.Sprintf(
					"task %s declares multiple write scopes (%s) but has not published %s. Publish every declared file with /wiki/write-task before closing the task; recording only one artifact is not a complete multi-file delivery.",
					task.ID, scopeDeclared, missingScope,
				),
				nil,
			)
		}
		// Journey 12 (core-loop-runs/2026-11-10-journey12): the container guard
		// refused cos's artifact_path, and cos read that correctly ("a container
		// cannot cite a lane's deliverable") — then closed the Issue from here
		// with verification=not_required instead, because this path lets any
		// actor terminalize a task. No decision card was ever raised and the
		// human was never asked; the delivered Issue was recorded
		// hollow_completion=true. An Issue with delivered lanes closes through
		// its decision card (recordTaskDecisionInternal), which is the only
		// route that asks the human and counts aggregate delivery.
		if reachedDone && !isHumanMessageSender(actor) {
			if delivered := len(b.childDeliverablesLocked(task)); delivered > 0 {
				rollbackTask()
				b.recordGuardRefusalLocked(task, "container close", fmt.Sprintf("%s tried to close it with %d delivered lane(s)", actor, delivered))
				return TaskResponse{}, taskMutationError(TaskMutationConflict,
					fmt.Sprintf("task %s is a container with %d delivered lane(s): a bot may not close it from here — that would skip the human. Call submit_for_review on it with no artifact_path; the card names every lane file and the human's approve closes the Issue. verification=not_required does not describe an Issue whose lanes shipped files.", task.ID, delivered),
					nil,
				)
			}
		}
		// Hollow completion must not settle a parent Issue (J2-1): a child that
		// landed done with nothing on record leaves the parent aggregating
		// vapor. Only reachable for legacy rows now — the gate above blocks new
		// ones — so this is the guard that keeps old state from closing a
		// parent on top of it.
		if reachedDone {
			if blocked := b.hollowChildrenBlockingParentLocked(task); blocked != "" {
				rollbackTask()
				return TaskResponse{}, taskMutationError(TaskMutationConflict,
					fmt.Sprintf("task %s cannot reach done while child %s is done with no artifact and no verification=not_required — fix the child (deliver its artifact) or reopen it, then close the parent.", task.ID, blocked),
					nil,
				)
			}
		}
		// B5 knowledge-integrity: the artifact must EXIST, not merely be a
		// non-empty string — phantom paths are how the v3 run shipped
		// chat-only deliverables past the gate (V3-N10). Existence was
		// checked outside the lock in the pre-phase; binding here only when
		// the reference matches what was checked keeps the gate race-safe
		// against concurrent artifact rewrites.
		if reachedDone && strings.TrimSpace(task.Artifact) != "" &&
			strings.TrimSpace(task.Artifact) == doneArtifactRef && !doneArtifactExists {
			rollbackTask()
			return TaskResponse{}, taskMutationError(
				TaskMutationArtifactRequired,
				fmt.Sprintf(
					"task %s cannot reach done: artifact %q does not exist in the wiki (or the task worktree). Publish the deliverable first, then retry this %s with artifact_path pointing at the real file.",
					task.ID, doneArtifactRef, action,
				),
				nil,
			)
		}
		// The leaf close is checked AFTER the existence gate: a phantom path is
		// still a phantom path (it names the wrong problem otherwise), and only a
		// real deliverable is worth sending back to review.
		// Journey 22 (core-loop-runs/2026-11-13-journey22): the leaf twin of the
		// guard above. JOURN-2 was an office task with two real wiki pages; the
		// model called complete after the plan was approved, taskNeedsStructured
		// Review said false (the work is writing, not code), and the Issue went
		// straight to done — no decision card, no human, review_state=not_required.
		// The same run's sibling task DID raise a card, because it happened to
		// say submit_for_review. Whether the human sees a deliverable must not
		// depend on which verb the owner picks: a bot that shipped a file asks
		// the human, and the card is the only surface that asks.
		if reachedDone && !isHumanMessageSender(actor) && !declaredNotRequired {
			if own := strings.TrimSpace(task.Artifact); own != "" && !completionAcceptsTheBytes(task, own) {
				rollbackTask()
				b.recordGuardRefusalLocked(task, "delivery close", fmt.Sprintf("%s tried to close %s without asking", actor, own))
				return TaskResponse{}, taskMutationError(TaskMutationConflict,
					fmt.Sprintf("task %s recorded the deliverable %s: a bot may not close it from here — that would skip the human, and office work is exactly where the bytes are the whole point. Call submit_for_review with artifact_path=%s; the card names the file and the human's approve closes it.", task.ID, own, own),
					nil,
				)
			}
		}
		if strings.EqualFold(strings.TrimSpace(task.status), "done") {
			overrideActor := strings.TrimSpace(body.MemoryWorkflowOverrideActor)
			if overrideActor == "" {
				overrideActor = actor
			}
			overrideReason := strings.TrimSpace(body.MemoryWorkflowOverrideReason)
			if overrideReason == "" {
				overrideReason = strings.TrimSpace(body.OverrideReason)
			}
			if err := applyMemoryWorkflowCompletionGate(task, overrideActor, overrideReason, body.MemoryWorkflowOverride, now); err != nil {
				rollbackTask()
				return TaskResponse{}, taskMutationError(TaskMutationConflict, err.Error(), err)
			}
		}
		b.ensureTaskOwnerChannelMembershipLocked(taskChannel, task.Owner)
		b.queueTaskBehindActiveOwnerLaneLocked(task)
		task.UpdatedAt = now
		if err := rejectTheaterTaskForLiveBusiness(task); err != nil {
			rollbackTask()
			return TaskResponse{}, taskMutationError(TaskMutationConflict, err.Error(), err)
		}
		// Any terminal status releases waiting dependents. isTerminalTeamTaskStatus
		// matches hasUnresolvedDepsLocked so cancelled parents do not orphan dependents.
		var pendingCascade []pendingTaskTransition
		if isTerminalTeamTaskStatus(task.status) {
			pendingCascade = b.unblockDependentsLocked(task.ID)
			// The question a closed task left behind is moot, and a pending card
			// parks its asker's turn. TransitionLifecycle has retired these since
			// Journey 6, but a lane that closes through this path (complete,
			// approve, reject, cancel) never went through it: Journey 15
			// (core-loop-runs/2026-11-10-journey15) closed JOURN-15/JOURN-17 at
			// 14:54:23/25 and their decision cards, raised 38 seconds earlier,
			// stayed pending until the operator clicked them — clicks that landed
			// on already-done lanes and changed nothing.
			b.cancelRequestsForClosedTaskLocked(task, "task closed ("+strings.TrimSpace(task.status)+")")
			// The question a closed task left behind is moot, and a pending card
			// parks its asker's turn. TransitionLifecycle has retired these since
			// Journey 6, but a lane that closes through this path (complete,
			// approve, reject, cancel) never went through it: Journey 15
			// (core-loop-runs/2026-11-10-journey15) closed JOURN-15/JOURN-17 at
			// 14:54:23/25 and their decision cards, raised 38 seconds earlier,
			// stayed pending until the operator clicked them — clicks that landed
			// on already-done lanes and changed nothing.
		}
		b.scheduleTaskLifecycleLocked(task)
		// A lane landing is news to the rest of its issue: pull the parent's and
		// every still-running sibling's next wake forward (Journey 8, D1/D4 —
		// see rearmParentAndSiblingFollowUpsLocked). Without this the only timer
		// anyone under the issue carries is the hourly follow-up.
		if reachedDone {
			b.rearmParentAndSiblingFollowUpsLocked(task)
		}
		if err := b.syncTaskWorktreeLocked(task); err != nil {
			rollbackTask()
			return TaskResponse{}, taskMutationError(TaskMutationWorktreeFailed, "failed to manage task worktree", err)
		}
		b.appendActionLocked("task_updated", "office", taskChannel, actor, truncateSummary(task.Title+" ["+task.status+"]", 140), task.ID)
		// A human editing a task in the Tasks surface is addressing the team:
		// say so in the channel and wake the owner. Skipped for the actions
		// that post their own richer notification just below, so an edit never
		// double-announces.
		if !reassignTriggered && !cancelTriggered && !requestChangesTriggered && !rejectTriggered {
			b.postHumanTaskChangeLocked(actor, task, describeTaskChanges(&preEditTask, task))
		}
		if action == "block" {
			b.requestCapabilitySelfHealingLocked(task, actor, body.Details)
		}
		if reassignTriggered {
			b.postTaskReassignNotificationsLocked(actor, task, reassignPrevOwner)
		}
		if cancelTriggered {
			b.postTaskCancelNotificationsLocked(actor, task, cancelPrevOwner)
		}
		if requestChangesTriggered {
			feedback := strings.TrimSpace(body.Details)
			b.postTaskRequestChangesNotificationsLocked(actor, task, feedback)
			b.AppendPacketFeedbackLocked(task.ID, actor, feedback)
		}
		if action == "comment" {
			b.AppendPacketFeedbackLocked(task.ID, actor, strings.TrimSpace(body.Details))
		}
		if action == "define" {
			// E5 intake gate (ten-out-of-ten): a Definition that lands with
			// placeholder markers or access needs raises the batched human
			// interview deterministically — before any subtask dispatch can
			// write around the holes. Runs before saveLocked so the request
			// persists with the define mutation.
			b.raiseDefinitionGapInterviewLocked(task, actor)
		}
		if submitForReviewTriggered {
			// Capture the submitted artifact (code, copy, plan) into
			// the Decision Packet's feedback thread so reviewers see
			// the exact submission inline in the unified Inbox.
			artifact := strings.TrimSpace(body.Details)
			if artifact != "" {
				b.AppendPacketFeedbackLocked(task.ID, actor, "📤 Submitted for review:\n"+artifact)
			}
		}
		if rejectTriggered {
			feedback := strings.TrimSpace(body.Details)
			b.postTaskRejectedNotificationsLocked(actor, task, feedback)
			b.AppendPacketFeedbackLocked(task.ID, actor, feedback)
		}
		if reachedDone {
			// Self-heal parent attach (ten-out-of-ten A1): a repair lane that
			// lands done with a deliverable routes the artifact + completion
			// back onto the stalled PARENT through the legitimate path
			// (artifact recorded, parent into Review for the human decision).
			// Runs before the done-post so the announcement reflects the
			// final ownership. Same locked section — persisted together.
			b.attachSelfHealCompletionToParentLocked(task)
			// Deterministic done-post (core-loop B1): announce the delivery
			// in the task channel and raise a non-blocking Inbox notice.
			// Runs before saveLocked so the message + notice persist with
			// the completing mutation. No LLM, no I/O — string assembly only.
			b.postTaskDeliveredLocked(task)
		}
		if err := b.saveLocked(); err != nil {
			rollbackTask()
			return TaskResponse{}, taskMutationError(TaskMutationPersistFailed, "failed to persist broker state", err)
		}
		b.emitTaskTransitionAutoNotebook(task, beforeStatus, actor)
		b.flushPendingAutoNotebookTransitionsLocked(pendingCascade, "system")
		// U4.1 auto-distillation + B1 entity extraction: a task that just
		// reached done becomes a learning (when machine-verified) and its
		// entities/associations land in the team knowledge graph. Queued as
		// a goroutine so the learning-log + fact-log writes run after b.mu
		// releases (same hazard class that killed the old auto-notebook-writer).
		if reachedDone {
			b.queueTaskDistillation(task.ID)
			// Clean-context review (task_review.go): a bot that is not the
			// author reads the delivered artifact against the task's success
			// criteria and files findings. Internal quality lane — it never
			// edits the artifact and never reopens this task.
			b.queueTaskReview(task.ID)
			// Post-task App discovery: a deterministic, broker-actuated judge that
			// proposes an App only when the completed work looks repeatable. No-op
			// unless enabled (production web path).
			b.queueWorkflowAppDetection(task.ID)
			// App acceptance gate: for an App Builder build task, verify the built
			// app actually meets the brief (regular checks + an LLM judge) BEFORE
			// "done" sticks; on a shortfall it reopens the task with the gaps for an
			// auto-fix. No-op for non-app-build tasks and when detection is off.
			b.queueAppAcceptanceEval(task.ID)
		}
		return TaskResponse{Task: *task}, nil
	}

	return TaskResponse{}, taskMutationError(TaskMutationNotFound, "task not found", nil)
}
