package team

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Journey 30 wrote both wiki pages before the human approved either plan. The
// task-scoped door authorized the path but not the lifecycle state, and opencode
// has no native read-only sandbox. Pin the server-side gate on both wiki doors.
func TestWikiWritesRequireAnApprovedPlan(t *testing.T) {
	b, _, stop := newKnowledgeBroker(t)
	defer stop()

	const rel = "team/reviews/plan-gate.md"
	now := time.Now().UTC().Format(time.RFC3339)
	b.mu.Lock()
	b.tasks = append(b.tasks, teamTask{
		ID: "JOURN-PLAN-GATE", Channel: "team", Title: "Plan gate", Owner: "cos", CreatedBy: "cos",
		status: "in_progress", LifecycleState: LifecycleStatePlanning,
		Definition: &TaskDefinition{Goal: "write one page", ArtifactPath: rel, DefinedAt: now},
		CreatedAt:  now, UpdatedAt: now,
	})
	b.mu.Unlock()

	post := func(endpoint, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, endpoint, strings.NewReader(body))
		if endpoint == "/wiki/write-task" {
			b.handleWikiWriteTask(rec, req)
		} else {
			b.handleWikiWrite(rec, req)
		}
		return rec
	}

	taskBody := `{"slug":"cos","task_id":"JOURN-PLAN-GATE","path":"` + rel + `","content":"planned\n","mode":"create"}`
	rec := post("/wiki/write-task", taskBody)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "plan is not approved") {
		t.Fatalf("planning task write must be refused with 409, got %d: %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(filepath.Join(b.WikiWorker().Repo().Root(), filepath.FromSlash(rel))); !os.IsNotExist(err) {
		t.Fatalf("refused planning write must not create the page, stat err=%v", err)
	}

	b.mu.Lock()
	b.taskByIDLocked("JOURN-PLAN-GATE").LifecycleState = LifecycleStateRunning
	b.mu.Unlock()
	rec = post("/wiki/write-task", taskBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("the same task write must land after plan approval, got %d: %s", rec.Code, rec.Body.String())
	}

	b.mu.Lock()
	b.taskByIDLocked("JOURN-PLAN-GATE").LifecycleState = LifecycleStatePlanning
	b.mu.Unlock()
	humanBody := `{"slug":"cos","task_id":"JOURN-PLAN-GATE","path":"` + rel + `","content":"too early\n","mode":"replace"}`
	rec = post("/wiki/write", humanBody)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "plan is not approved") {
		t.Fatalf("human-authorized write attributed to a planning task must be refused, got %d: %s", rec.Code, rec.Body.String())
	}
	got, err := os.ReadFile(filepath.Join(b.WikiWorker().Repo().Root(), filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "planned\n" {
		t.Fatalf("refused human-authorized write must not change the page, got %q", got)
	}

	b.mu.Lock()
	b.taskByIDLocked("JOURN-PLAN-GATE").LifecycleState = LifecycleStateApproved
	b.mu.Unlock()
	rec = post("/wiki/write", humanBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("human-authorized write must land after plan approval, got %d: %s", rec.Code, rec.Body.String())
	}
}
