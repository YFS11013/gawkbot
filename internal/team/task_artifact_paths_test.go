package team

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestNormalizeTaskDefinitionArtifactPaths(t *testing.T) {
	now := "2026-11-27T00:00:00Z"
	def, err := normalizeTaskDefinition(&TaskDefinition{
		Goal:         "Publish two files",
		ArtifactPath: "team/reviews/primary.md",
		ArtifactPaths: []string{
			"team/reviews/./primary.md",
			"team/reviews/second.md",
			"team/reviews/second.md",
		},
	}, now)
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if def.ArtifactPath != "team/reviews/primary.md" {
		t.Fatalf("primary path = %q", def.ArtifactPath)
	}
	want := []string{"team/reviews/primary.md", "team/reviews/second.md"}
	if !reflect.DeepEqual(def.ArtifactPaths, want) {
		t.Fatalf("artifact_paths = %v, want %v", def.ArtifactPaths, want)
	}

	legacy, err := normalizeTaskDefinition(&TaskDefinition{Goal: "Legacy", ArtifactPath: want[0]}, now)
	if err != nil {
		t.Fatalf("legacy normalize: %v", err)
	}
	if len(legacy.ArtifactPaths) != 0 {
		t.Fatalf("legacy single-path JSON must stay single-path, got %v", legacy.ArtifactPaths)
	}

	if _, err := normalizeTaskDefinition(&TaskDefinition{Goal: "Bad", ArtifactPaths: []string{"secrets/x.md"}}, now); err == nil || !strings.Contains(err.Error(), "artifact_paths[0]") {
		t.Fatalf("out-of-root second scope must be refused with its index, got %v", err)
	}
	if _, err := normalizeTaskDefinition(&TaskDefinition{Goal: "Bad", ArtifactPaths: []string{" "}}, now); err == nil || !strings.Contains(err.Error(), "artifact_paths[0]") {
		t.Fatalf("empty scope must be refused with its index, got %v", err)
	}
}

func TestAuthorizeTaskArtifactWriteMultiplePaths(t *testing.T) {
	b := newTestBroker(t)
	now := time.Now().UTC().Format(time.RFC3339)
	b.mu.Lock()
	b.tasks = append(b.tasks, teamTask{
		ID: "MULTI-1", Owner: "cos", status: "in_progress", LifecycleState: LifecycleStateRunning,
		Definition: &TaskDefinition{Goal: "two files", ArtifactPaths: []string{
			"team/reviews/one.md", "team/reviews/two.md",
		}, DefinedAt: now},
	})
	b.mu.Unlock()

	for _, path := range []string{"team/reviews/one.md", "team/reviews/two.md"} {
		if err := b.authorizeTaskArtifactWrite("cos", "MULTI-1", path); err != nil {
			t.Fatalf("declared path %s must be allowed: %v", path, err)
		}
	}
	if err := b.authorizeTaskArtifactWrite("cos", "MULTI-1", "team/reviews/three.md"); err == nil || !strings.Contains(err.Error(), "declares artifact_path(s)") {
		t.Fatalf("undeclared third path must be refused, got %v", err)
	}

	b.mu.Lock()
	b.taskByIDLocked("MULTI-1").LifecycleState = LifecycleStatePlanning
	b.mu.Unlock()
	if err := b.authorizeTaskArtifactWrite("cos", "MULTI-1", "team/reviews/two.md"); err == nil || !strings.Contains(err.Error(), "plan is not approved") {
		t.Fatalf("planning must refuse every path in the set, got %v", err)
	}
}

func TestWikiWriteTaskPublishesEveryDeclaredPath(t *testing.T) {
	b, _, stop := newKnowledgeBroker(t)
	defer stop()
	now := time.Now().UTC().Format(time.RFC3339)
	paths := []string{"team/reviews/multi-one.md", "team/reviews/multi-two.md"}
	b.mu.Lock()
	b.tasks = append(b.tasks, teamTask{
		ID: "MULTI-2", Channel: "team", Title: "Two files", Owner: "cos", CreatedBy: "cos",
		status: "in_progress", LifecycleState: LifecycleStateRunning,
		Definition: &TaskDefinition{Goal: "two files", ArtifactPaths: paths, DefinedAt: now},
		CreatedAt:  now, UpdatedAt: now,
	})
	b.mu.Unlock()

	for i, path := range paths {
		body := `{"slug":"cos","task_id":"MULTI-2","path":"` + path + `","content":"file ` + string(rune('a'+i)) + `\n","mode":"create"}`
		rec := httptest.NewRecorder()
		b.handleWikiWriteTask(rec, httptest.NewRequest(http.MethodPost, "/wiki/write-task", strings.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("write %s: got %d: %s", path, rec.Code, rec.Body.String())
		}
		if _, err := os.Stat(filepath.Join(b.WikiWorker().Repo().Root(), filepath.FromSlash(path))); err != nil {
			t.Fatalf("write %s did not land: %v", path, err)
		}
	}
	task := b.TaskByID("MULTI-2")
	if len(task.Artifacts) != 2 {
		t.Fatalf("both published paths must be recorded, got %v", task.Artifacts)
	}
}

func TestMultiFileCompletionRequiresEveryDeclaredPath(t *testing.T) {
	b := newCompletionHookBroker(t)
	paths := []string{"team/reviews/complete-one.md", "team/reviews/complete-two.md"}
	created, err := b.MutateTask(TaskPostRequest{
		Action: "create", Channel: "team", Title: "Complete two files", Owner: "eng", CreatedBy: "cos",
		Definition: &TaskDefinition{Goal: "two files", ArtifactPaths: paths},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	startPlanning(t, b, created.Task.ID)
	b.mu.Lock()
	b.taskByIDLocked(created.Task.ID).Artifacts = []string{paths[0]}
	b.mu.Unlock()

	_, err = b.MutateTask(TaskPostRequest{
		Action: "complete", ID: created.Task.ID, Channel: "team", CreatedBy: "human", ArtifactPath: paths[0],
	})
	if err == nil || !strings.Contains(err.Error(), "has not published "+paths[1]) {
		t.Fatalf("one of two files must not close the task, got %v", err)
	}

	b.mu.Lock()
	b.taskByIDLocked(created.Task.ID).Artifacts = append(b.taskByIDLocked(created.Task.ID).Artifacts, paths[1])
	b.mu.Unlock()
	if _, err := b.MutateTask(TaskPostRequest{
		Action: "complete", ID: created.Task.ID, Channel: "team", CreatedBy: "human", ArtifactPath: paths[1],
	}); err != nil {
		t.Fatalf("both declared files must allow completion using either path: %v", err)
	}
}

func TestSiblingLaneMultiPathCollisionIsRefused(t *testing.T) {
	b := newWriteScopeBroker(t)
	parentID := createApprovedParent(t, b)
	if _, err := b.MutateTask(TaskPostRequest{
		Action: "create", Channel: "team", Title: "Two-file lane", Owner: "eng", CreatedBy: "cos", ParentIssueID: parentID,
		Definition: &TaskDefinition{Goal: "two files", ArtifactPaths: []string{"team/reviews/a.md", "team/reviews/shared.md"}},
	}); err != nil {
		t.Fatalf("first lane: %v", err)
	}
	_, err := b.MutateTask(TaskPostRequest{
		Action: "create", Channel: "team", Title: "Colliding lane", Owner: "eng", CreatedBy: "cos", ParentIssueID: parentID,
		Definition: &TaskDefinition{Goal: "shared file", ArtifactPaths: []string{"team/reviews/shared.md"}},
	})
	if err == nil || !strings.Contains(err.Error(), "same write scope") {
		t.Fatalf("overlap on the second path must be refused, got %v", err)
	}
}

func TestDefinePreservesOmittedArtifactPaths(t *testing.T) {
	b := newTestBroker(t)
	const taskID = "MULTI-DEFINE"
	now := time.Now().UTC().Format(time.RFC3339)
	b.mu.Lock()
	b.tasks = append(b.tasks, teamTask{
		ID: taskID, Title: "Two files", Channel: testTeamRoom, Owner: "cos", CreatedBy: "cos",
		status: "in_progress", LifecycleState: LifecycleStateRunning, CreatedAt: now, UpdatedAt: now,
		Definition: &TaskDefinition{Goal: "two files", ArtifactPaths: []string{"team/reviews/keep-one.md", "team/reviews/keep-two.md"}},
	})
	b.mu.Unlock()
	if _, err := b.MutateTask(TaskPostRequest{
		Action: "define", ID: taskID, Channel: testTeamRoom, CreatedBy: "cos",
		Definition: &TaskDefinition{Goal: "same task, clearer criteria", SuccessCriteria: []string{"both files exist"}},
	}); err != nil {
		t.Fatalf("define: %v", err)
	}
	got := declaredArtifactScopes(b.TaskByID(taskID))
	want := []string{"team/reviews/keep-one.md", "team/reviews/keep-two.md"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("omitted scopes must survive redefine, got %v want %v", got, want)
	}
}

func TestTopLevelMultiPathCollisionIsRefused(t *testing.T) {
	b := newWriteScopeBroker(t)
	if _, err := b.MutateTask(TaskPostRequest{
		Action: "create", Channel: "team", Title: "Internal pack", Owner: "eng", CreatedBy: "cos",
		Definition: &TaskDefinition{Goal: "internal pack", ArtifactPaths: []string{"team/reviews/internal.md", "team/reviews/shared.md"}},
	}); err != nil {
		t.Fatalf("first task: %v", err)
	}
	_, err := b.MutateTask(TaskPostRequest{
		Action: "create", Channel: "team", Title: "External note", Owner: "eng", CreatedBy: "cos",
		Definition: &TaskDefinition{Goal: "external note", ArtifactPaths: []string{"team/reviews/shared.md", "team/reviews/external.md"}},
	})
	if err == nil || !strings.Contains(err.Error(), "already holds this work") {
		t.Fatalf("overlap on a non-primary path must trigger top-level exclusivity, got %v", err)
	}
}

func TestContainerCannotDeclareSecondLanePath(t *testing.T) {
	b := newTestBroker(t)
	const parentID, laneID = "MULTI-PARENT", "MULTI-LANE"
	const lanePath = "team/emails/lane-second.md"
	now := time.Now().UTC().Format(time.RFC3339)
	b.mu.Lock()
	b.tasks = append(b.tasks,
		teamTask{ID: parentID, Title: "Issue", Channel: testTeamRoom, Owner: "cos", CreatedBy: "cos",
			status: "in_progress", LifecycleState: LifecycleStateRunning, CreatedAt: now, UpdatedAt: now},
		teamTask{ID: laneID, Title: "Lane", Channel: testTeamRoom, Owner: "cos", CreatedBy: "cos",
			status: "in_progress", ParentIssueID: parentID, CreatedAt: now, UpdatedAt: now,
			Definition: &TaskDefinition{Goal: "lane files", ArtifactPaths: []string{"team/emails/lane-first.md", lanePath}}},
	)
	b.mu.Unlock()
	_, err := b.MutateTask(TaskPostRequest{
		Action: "define", ID: parentID, Channel: testTeamRoom, CreatedBy: "cos",
		Definition: &TaskDefinition{Goal: "aggregate", ArtifactPaths: []string{"team/reviews/parent.md", lanePath}},
	})
	if err == nil || !strings.Contains(err.Error(), "is a container") || !strings.Contains(err.Error(), laneID) {
		t.Fatalf("container must not claim the lane's second path, got %v", err)
	}
}
