# TODOS

Tracking work that is deliberately deferred from the current branch. Each open item names the trigger that would unblock revisiting it.

Audited against the repository on 2026-11-27. Completed and superseded items moved to `Closed` with current evidence; duplicate numbers from the original list are kept in parentheses for traceability.

## Open

### 0. Capture external broker-state.json snapshots for migration shim test fixture

**What:** Before finalizing the Lane A migration-shim fixture, collect 1–3 anonymized external `broker-state.json` snapshots and extract only the unique `(PipelineStage, ReviewState, Status, Blocked)` tuples. No task content, IDs, channels, or member identifiers.

**Current evidence:** `internal/team/broker_lifecycle_migration_test.go:11-13` still documents the need for real dogfood/external snapshots; the current fixture remains synthetic.

**Trigger to revisit:** Before the production-fixture migration-shim sub-suite is considered complete.

---

### 1. Validate customer signal frequency before it becomes load-bearing in marketing

**What:** Instrument how often users shred an office and rebuild from a different blueprint. The current observation is anecdotal.

**Current evidence:** `web/src/lib/analytics.ts:57-95` has no shred/rebuild event, and `internal/team/broker_workspaces.go:557-560` does not emit telemetry from `Shred`.

**Depends on / blocked by:** Multi-workspace v1 must be in real use long enough to collect a meaningful sample.

**Trigger to revisit:** First marketing copy pass that mentions multi-workspace, or a v1.1 decision that depends on customer-facing rationale.

---

### 2. Decide whether to rip broker auth entirely (separate design pass)

**What:** Evaluate whether local broker bearer-token auth is justified for the single-user, single-machine threat model.

**Current evidence:** Auth remains an explicit contract in `internal/team/broker_auth.go:64-100` and `docs/architecture/broker-contract.md:188-218`; no later decision to remove it was found.

**Trigger to revisit:** When the auth surface feels disproportionate to the threat, or before a hosted/multi-user version changes the threat model.

---

### 3. Post-MVP: shared API keys via `~/.wuphf-spaces/keys.json` symlink

**What:** Evaluate a global key file or fallback so key rotation does not require updating every workspace.

**Current evidence:** `internal/workspaces/orchestrator.go:178-182` intentionally does not inherit keys, and `internal/config/config.go:67-69` still stores provider keys per workspace. No global `keys.json` fallback exists.

**Trigger to revisit:** First real key-rotation complaint across workspaces, or a security incident requiring forced rotation.

---

### 16. wiki_reads.go: in-memory ReadStats cache to replace per-article file scan

**What:** `AllStats()` still scans all of `reads.jsonl` on every article build. Consider an in-memory `map[string]ReadStats` updated by `Append`, while retaining the file as the durable audit log.

**Current evidence:** `internal/team/wiki_reads.go:64-69,81-124,140-160` has no stats map and `AllStats` still uses a full `bufio.Scanner` pass.

**Trigger to revisit:** `reads.jsonl` exceeds roughly 10k lines, or article load latency exceeds 200 ms in production.

---

### 18. Wiki worker queue observability

**What:** Emit queue depth and time-in-queue metrics, warn at 80% of the 64-entry buffer, and surface saturation/dropped-work signals. The original auto-notebook-writer dropped-counter sub-item is obsolete because that writer no longer exists.

**Current evidence:** `internal/team/wiki_worker.go:55,349-358,667-670` defines the 64-entry buffer, returns `ErrQueueSaturated`, and exposes a diagnostic `QueueLength()` getter with no production caller. `internal/team/broker.go:1081-1105` shows the old automatic notebook-write seam was removed.

**Trigger to revisit:** First real wiki-write timeout or saturation incident, or before adding another high-volume wiki producer.

---

### 19. Premise #3 closure design pass: memory workflow gate auto-satisfaction or removal

**What:** Decide whether the memory workflow gate should be auto-satisfied deterministically or removed once notebook/wiki writes are reliable.

**Current evidence:** `internal/team/memory_workflow.go:193-226,532-546` still limits the required gate to `process_research` and prior-context research tasks. `docs/specs/notebook-wiki-promise-pr8-memory-workflow-gate.md:3-7` remains a design-only spec.

**Trigger to revisit:** When the notebook/wiki write path is stable enough to observe real usage, or before expanding the gate to all tasks.

---

### 19 (duplicate in old list). BLOCKING badge WCAG AA in nex-dark

**What:** Re-measure the current `.badge-yellow` foreground/background pairing in `nex-dark`; the original `3.35:1` figure is stale because the dark background tokens changed.

**Current evidence:** BLOCKING still uses `.badge-yellow` (`web/src/components/lifecycle/RequestItem.tsx:48-50`); current color bindings are in `web/src/styles/global.css:836-839` and `web/public/themes/nex.css:105-107`, with dark surfaces mixed in `web/public/themes/nex-dark.css:27-28,46-53`.

**Trigger to revisit:** Next theme/token pass or accessibility sweep. Recompute contrast before choosing a fix.

---

### 20 (approval tests). requireTeamActionApproval timeout + reject branches are untested

**What:** Add deterministic tests for the timeout and human-rejected terminal branches of `requireTeamActionApproval`.

**Current evidence:** The branches remain at `internal/teammcp/actions.go:190-223,269`; direct tests in `internal/teammcp/actions_test.go:132-178` cover bypass cases, not these two outcomes.

**Trigger to revisit:** Next refactor of `requireTeamActionApproval`, a security audit of the approval gate, or an incident where timeout/rejection behavior is unclear.

---

## Deferred

Items with known fixes but out of scope for the current branch. Each names the trigger that would unblock revisiting it.

### 17. Staleness badges need catalog card rendering (article view has a catch-22)

**What:** `StalenessIndicator` is rendered in `WikiArticle.tsx`, but `fetchArticle` sends `&reader=web` and records a human read before the component renders. A human therefore cannot see the unread/bots-only badge in the browser because their own page view clears the state.

**Fix:** Render the badge on wiki catalog cards where browsing does not trigger a read, or add a `stats_only=1` mode to `BuildArticle` that returns stored stats without appending a read event.

**Trigger to revisit:** Next wiki catalog UI pass, or a user report that staleness badges never appear.

---

## Closed

- **4. Two-step create + onboard:** Completed. `CreateWorkspaceModal` always submits `from_scratch: true`, then navigates to the new workspace's `/onboarding?skip_identity=1` URL (`web/src/components/workspaces/CreateWorkspaceModal.tsx:122-129,179-186`).
- **5. Orchestrator errors as 4xx:** Completed. `errorToStatus` maps typed slug, not-found, conflict, and port-pool errors to 4xx/503 (`internal/team/broker_workspaces.go:279-328`).
- **6. Pause proxy replaced by orchestrator:** Completed. `handleWorkspacesPause` delegates to `o.Pause` with a detached bounded context (`internal/team/broker_workspaces.go:451-496`).
- **7. Pause fails closed:** Completed. A broker still bound after the SIGTERM/SIGKILL ladder moves the registry to `StateError` and returns the shutdown error (`internal/workspaces/orchestrator.go:266-272,344-357`).
- **8. snapshotDir content fingerprints:** Completed with an explicit limit. Regular readable files up to 10 MiB are SHA-256 hashed; larger or unreadable files intentionally fall back to size-only (`internal/workspaces/leak_test.go:47-63`).
- **9. ClearRuntime/Shred consolidation:** Completed. `ClearRuntime` delegates to `ResetAt`; `Shred` delegates to `ShredAt` and only removes extra env-overridden paths outside the workspace tree (`internal/workspace/workspace.go:46-77`).
- **10. Trash listing endpoint:** Completed. `GET /workspaces/trash` calls `Orchestrator.Trash` and returns the trash list (`internal/team/broker_workspaces.go:654-678`); the web hook uses it (`web/src/api/workspaces.ts:114-131`).
- **11. StatusPill loading placeholder:** Completed. The pill renders `— tokens today` while usage is loading instead of a misleading zero (`web/src/components/workspaces/StatusPill.tsx:81-100`).
- **12. Cross-workspace token/symlink paths:** Completed. `realHomeDir` explicitly refuses a per-workspace runtime-home fallback, and token/symlink code uses it (`internal/workspaces/paths.go:20-30`; `internal/workspaces/orchestrator.go:788-800`).
- **13. From-scratch wrong-workspace mutation:** Completed by the same create-then-navigate flow as item 4 (`web/src/components/workspaces/CreateWorkspaceModal.tsx:122-129,179-186`).
- **14. TestList_ErrorIsSurfaced inert test:** Completed. The test now calls the real `runWorkspaceList`, captures `printError`, and asserts exit code, error text, and `List` invocation (`cmd/wuphf/workspace_test.go:827-861`).
- **15. SystemSchedulesPanel vi.mock bug:** Obsolete. The referenced test/component no longer exists; the replacement routines UI uses `vi.hoisted` in `web/src/components/apps/RoutinesApp.test.tsx:8-11`.
- **20 (event-log migration).** Obsolete. The per-event notebook auto-writer was removed (`internal/team/broker.go:1081-1105`) and replaced by verified-task learning distillation (`internal/team/task_distill.go:3-15`); the proposed `.events.jsonl` migration no longer applies.
