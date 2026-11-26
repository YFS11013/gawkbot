package teammcp

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestHandleTeamWikiWriteRequiresHumanRequestByDefault(t *testing.T) {
	t.Setenv("WUPHF_ENABLE_AGENT_WIKI_WRITE", "")

	res, _, err := handleTeamWikiWrite(context.Background(), nil, TeamWikiWriteArgs{
		MySlug:      "pm",
		ArticlePath: "team/decisions/direct.md",
		Mode:        "create",
		Content:     "# Direct\n",
	})
	if err != nil {
		t.Fatalf("handler returned transport error: %v", err)
	}
	if !isToolError(res) || !strings.Contains(toolErrorText(res), "human_request") {
		t.Fatalf("expected missing-human-request tool error, got %#v text=%q", res, toolErrorText(res))
	}
	// Human-boundary copy guard (ten-out-of-ten E1b): the gate's wording must
	// be safe for a bot to relay — no "broker message ID" jargon leading
	// the message (ICP-eval v3 [18:07]).
	if !strings.Contains(toolErrorText(res), "direct go-ahead") {
		t.Fatalf("gate error lost its human wording: %q", toolErrorText(res))
	}
	if strings.Contains(toolErrorText(res), "broker message ID") {
		t.Fatalf("gate error leads with broker jargon again: %q", toolErrorText(res))
	}
}

func TestHandleTeamWikiWriteLibrarianWritesDirectlyWithoutHumanRequest(t *testing.T) {
	// Phase 4: the Librarian owns the wiki, so it writes canonical articles
	// directly — no human_request gate (unlike every other bot, see
	// TestHandleTeamWikiWriteRequiresHumanRequestByDefault).
	srv, auth := stubBroker(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/wiki/write":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"path":          "team/runbooks/onboarding.md",
				"commit_sha":    "def5678",
				"bytes_written": 12,
			})
		default:
			http.NotFound(w, r)
		}
	})
	defer srv.Close()
	withBrokerURL(t, srv.URL)
	t.Setenv("WUPHF_ENABLE_AGENT_WIKI_WRITE", "") // admin bypass OFF
	t.Setenv("WUPHF_AGENT_SLUG", "librarian")

	res, _, err := handleTeamWikiWrite(context.Background(), nil, TeamWikiWriteArgs{
		ArticlePath: "team/runbooks/onboarding.md",
		Mode:        "create",
		Content:     "# Onboarding\n",
		CommitMsg:   "wiki: organize onboarding runbook",
		// No HumanRequest — the Librarian does not need one.
	})
	if err != nil {
		t.Fatalf("handler returned transport error: %v", err)
	}
	if isToolError(res) {
		t.Fatalf("librarian direct write should bypass the human-request gate, got tool error: %s", toolErrorText(res))
	}
	if auth.lastPath != "/wiki/write" {
		t.Fatalf("posted path = %q, want /wiki/write", auth.lastPath)
	}
}

func TestHandleTeamWikiWriteHumanRequestedPostsToBroker(t *testing.T) {
	srv, auth := stubBroker(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/channels":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"channels": []map[string]any{{"slug": "general", "members": []string{"pm"}}},
			})
		case "/messages":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"messages": []map[string]any{{
					"id":        "msg-42",
					"from":      "human:team-member",
					"channel":   "general",
					"content":   "Please write this playbook directly to the wiki.",
					"timestamp": time.Now().UTC().Format(time.RFC3339),
				}},
			})
		case "/wiki/write":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"path":          "team/decisions/direct.md",
				"commit_sha":    "abc1234",
				"bytes_written": 9,
			})
		default:
			http.NotFound(w, r)
		}
	})
	defer srv.Close()
	withBrokerURL(t, srv.URL)
	t.Setenv("WUPHF_ENABLE_AGENT_WIKI_WRITE", "")
	t.Setenv("WUPHF_AGENT_SLUG", "pm")

	res, _, err := handleTeamWikiWrite(context.Background(), nil, TeamWikiWriteArgs{
		ArticlePath:  "team/decisions/direct.md",
		Mode:         "create",
		Content:      "# Direct\n",
		CommitMsg:    "wiki: add requested playbook",
		HumanRequest: "msg-42",
	})
	if err != nil {
		t.Fatalf("handler returned transport error: %v", err)
	}
	if isToolError(res) {
		t.Fatalf("unexpected tool error: %s", toolErrorText(res))
	}
	if auth.lastPath != "/wiki/write" {
		t.Fatalf("posted path = %q, want /wiki/write", auth.lastPath)
	}
	if !strings.Contains(auth.lastBody, `"path":"team/decisions/direct.md"`) {
		t.Fatalf("broker body missing wiki path: %s", auth.lastBody)
	}
}

func TestHandleTeamWikiWriteRejectsUnverifiedHumanRequest(t *testing.T) {
	srv, _ := stubBroker(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/channels":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"channels": []map[string]any{{"slug": "general", "members": []string{"pm"}}},
			})
		case "/messages":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"messages": []map[string]any{{
					"id":        "msg-42",
					"from":      "pm",
					"channel":   "general",
					"content":   "Please write this directly to the wiki.",
					"timestamp": time.Now().UTC().Format(time.RFC3339),
				}},
			})
		default:
			http.NotFound(w, r)
		}
	})
	defer srv.Close()
	withBrokerURL(t, srv.URL)
	t.Setenv("WUPHF_ENABLE_AGENT_WIKI_WRITE", "")
	t.Setenv("WUPHF_AGENT_SLUG", "pm")

	res, _, err := handleTeamWikiWrite(context.Background(), nil, TeamWikiWriteArgs{
		ArticlePath:  "team/decisions/direct.md",
		Mode:         "create",
		Content:      "# Direct\n",
		CommitMsg:    "wiki: add requested playbook",
		HumanRequest: "msg-42",
	})
	if err != nil {
		t.Fatalf("handler returned transport error: %v", err)
	}
	if !isToolError(res) || !strings.Contains(toolErrorText(res), "not a human-authored message") {
		t.Fatalf("expected unverified-human-request tool error, got %#v text=%q", res, toolErrorText(res))
	}
}

func TestHandleTeamWikiWriteRejectsExpiredHumanRequest(t *testing.T) {
	srv, _ := stubBroker(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/channels":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"channels": []map[string]any{{"slug": "general", "members": []string{"pm"}}},
			})
		case "/messages":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"messages": []map[string]any{{
					"id":        "msg-42",
					"from":      "human:team-member",
					"channel":   "general",
					"content":   "Please write this directly to the wiki.",
					"timestamp": time.Now().Add(-2 * humanWikiDelegationMaxAge).UTC().Format(time.RFC3339),
				}},
			})
		default:
			http.NotFound(w, r)
		}
	})
	defer srv.Close()
	withBrokerURL(t, srv.URL)
	t.Setenv("WUPHF_ENABLE_AGENT_WIKI_WRITE", "")
	t.Setenv("WUPHF_AGENT_SLUG", "pm")

	res, _, err := handleTeamWikiWrite(context.Background(), nil, TeamWikiWriteArgs{
		ArticlePath:  "team/decisions/direct.md",
		Mode:         "create",
		Content:      "# Direct\n",
		CommitMsg:    "wiki: add requested playbook",
		HumanRequest: "msg-42",
	})
	if err != nil {
		t.Fatalf("handler returned transport error: %v", err)
	}
	if !isToolError(res) || !strings.Contains(toolErrorText(res), "is expired") {
		t.Fatalf("expected expired-human-request tool error, got %#v text=%q", res, toolErrorText(res))
	}
}

func TestHasDirectWikiWriteIntentUsesWholeWordsAndLocalNegation(t *testing.T) {
	tests := []struct {
		name string
		text string
		want bool
	}{
		{
			name: "human direct wiki request",
			text: "Please write this playbook directly to the wiki.",
			want: true,
		},
		{
			name: "wiki target before verb",
			text: "Wiki this launch checklist and update it for the team.",
			want: true,
		},
		{
			name: "knowledge base phrase",
			text: "Save the onboarding decision to the knowledge base.",
			want: true,
		},
		{
			name: "does not match verb inside another word",
			text: "This additional context mentions the wiki.",
			want: false,
		},
		{
			name: "nearby negation blocks intent",
			text: "Do not write this to the wiki.",
			want: false,
		},
		{
			name: "distant negation does not block later direct request",
			text: "Do not write the old draft to the wiki. Instead, save this final playbook to the wiki.",
			want: true,
		},
		{
			name: "following negation does not block direct request",
			text: "Write this playbook to the wiki, not the old draft.",
			want: true,
		},
		{
			name: "target and verb must be close",
			text: "Write the full operating memo after reviewing the implementation details, edge cases, rollout risks, owner list, and wiki index.",
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hasDirectWikiWriteIntent(tt.text); got != tt.want {
				t.Fatalf("hasDirectWikiWriteIntent(%q) = %v, want %v", tt.text, got, tt.want)
			}
		})
	}
}

func TestHandleTeamWikiWriteAdminBypassPostsToBroker(t *testing.T) {
	srv, auth := stubBroker(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"path":          "team/decisions/direct.md",
			"commit_sha":    "abc1234",
			"bytes_written": 9,
		})
	})
	defer srv.Close()
	withBrokerURL(t, srv.URL)
	t.Setenv("WUPHF_ENABLE_AGENT_WIKI_WRITE", "true")
	t.Setenv("WUPHF_AGENT_SLUG", "pm")

	res, _, err := handleTeamWikiWrite(context.Background(), nil, TeamWikiWriteArgs{
		ArticlePath: "team/decisions/direct.md",
		Mode:        "create",
		Content:     "# Direct\n",
		CommitMsg:   "admin: direct wiki write",
	})
	if err != nil {
		t.Fatalf("handler returned transport error: %v", err)
	}
	if isToolError(res) {
		t.Fatalf("unexpected tool error: %s", toolErrorText(res))
	}
	if auth.lastPath != "/wiki/write" {
		t.Fatalf("posted path = %q, want /wiki/write", auth.lastPath)
	}
}

// Journey 18: the office asked the human twice for "another message that says
// write to the wiki" while its own lane tasks had already declared exactly the
// paths it was trying to write. The task door is the one the bot owns, so the
// broker — not the model's memory — has to find it.
func TestHandleTeamWikiWriteResolvesTheTaskThatDeclaredThePath(t *testing.T) {
	srv, auth := stubBroker(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tasks":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tasks": []map[string]any{
					// Someone else's task declaring the same path: not ours.
					{"id": "OFFICE-9", "owner": "pm", "status": "in_progress",
						"definition": map[string]any{"artifact_path": "team/reviews/j18-public.md"}},
					// Ours, but a different path.
					{"id": "OFFICE-22", "owner": "cos", "status": "in_progress",
						"definition": map[string]any{"artifact_path": "team/reviews/j18-internal.md"}},
					// Ours and matching, with a path spelled the ugly way.
					{"id": "OFFICE-24", "owner": "cos", "status": "in_progress",
						"definition": map[string]any{"artifact_path": "./team/reviews/j18-public.md"}},
				},
			})
		case "/wiki/write-task":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"path": "team/reviews/j18-public.md", "commit_sha": "abc1234", "bytes_written": 9,
			})
		default:
			http.NotFound(w, r)
		}
	})
	defer srv.Close()
	withBrokerURL(t, srv.URL)
	t.Setenv("WUPHF_ENABLE_AGENT_WIKI_WRITE", "")
	t.Setenv("WUPHF_AGENT_SLUG", "cos")

	res, _, err := handleTeamWikiWrite(context.Background(), nil, TeamWikiWriteArgs{
		ArticlePath: "team/reviews/j18-public.md",
		Mode:        "replace",
		Content:     "- four\n",
		CommitMsg:   "reviews: drop the unsourced bullet",
	})
	if err != nil {
		t.Fatalf("handler returned transport error: %v", err)
	}
	if isToolError(res) {
		t.Fatalf("a task that declared the path authorizes the write; got %s", toolErrorText(res))
	}
	if auth.lastPath != "/wiki/write-task" {
		t.Fatalf("posted path = %q, want /wiki/write-task", auth.lastPath)
	}
	if !strings.Contains(auth.lastBody, `"task_id":"OFFICE-24"`) {
		t.Fatalf("must write under the matching task, body=%s", auth.lastBody)
	}
}

// A planning task still resolves to the task-scoped door. It must not fall back
// to /wiki/write just because a human_request is present: the broker rejects
// that task write until the plan is approved.
func TestHandleTeamWikiWritePlanningTaskDoesNotFallBackToHumanGate(t *testing.T) {
	srv, auth := stubBroker(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tasks":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tasks": []map[string]any{
					{"id": "JOURN-PLAN", "owner": "cos", "status": "in_progress", "lifecycle_state": "planning",
						"definition": map[string]any{"artifact_path": "team/reviews/plan.md"}},
				},
			})
		case "/wiki/write-task":
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "task plan is not approved: JOURN-PLAN is in planning"})
		case "/wiki/write":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"path": "team/reviews/plan.md", "commit_sha": "abc1234", "bytes_written": 9,
			})
		default:
			http.NotFound(w, r)
		}
	})
	defer srv.Close()
	withBrokerURL(t, srv.URL)
	t.Setenv("WUPHF_ENABLE_AGENT_WIKI_WRITE", "")
	t.Setenv("WUPHF_AGENT_SLUG", "cos")

	res, _, err := handleTeamWikiWrite(context.Background(), nil, TeamWikiWriteArgs{
		ArticlePath:  "team/reviews/plan.md",
		Mode:         "create",
		Content:      "# Too early\n",
		CommitMsg:    "reviews: before plan approval",
		HumanRequest: "msg-human",
	})
	if err != nil {
		t.Fatalf("handler returned transport error: %v", err)
	}
	if !isToolError(res) || !strings.Contains(toolErrorText(res), "plan is not approved") {
		t.Fatalf("planning task must surface the broker refusal, got %q", toolErrorText(res))
	}
	if auth.lastPath != "/wiki/write-task" {
		t.Fatalf("planning task must not fall back to the human gate, last path=%q", auth.lastPath)
	}
}

// No task of yours declares it, so the human-request gate still applies — the
// lookup must not turn into a blanket authorization.
func TestHandleTeamWikiWriteStaysGatedWhenNoTaskDeclaredThePath(t *testing.T) {
	srv, auth := stubBroker(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tasks" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tasks": []map[string]any{
					{"id": "OFFICE-9", "owner": "cos", "status": "in_progress",
						"definition": map[string]any{"artifact_path": "team/reviews/other.md"}},
				},
			})
			return
		}
		http.NotFound(w, r)
	})
	defer srv.Close()
	withBrokerURL(t, srv.URL)
	t.Setenv("WUPHF_ENABLE_AGENT_WIKI_WRITE", "")
	t.Setenv("WUPHF_AGENT_SLUG", "cos")

	res, _, err := handleTeamWikiWrite(context.Background(), nil, TeamWikiWriteArgs{
		ArticlePath: "team/decisions/unasked.md",
		Mode:        "create",
		Content:     "# Unasked\n",
		CommitMsg:   "decisions: unasked",
	})
	if err != nil {
		t.Fatalf("handler returned transport error: %v", err)
	}
	if !isToolError(res) || !strings.Contains(toolErrorText(res), "direct go-ahead") {
		t.Fatalf("an undeclared path must still ask the human; got %q", toolErrorText(res))
	}
	if auth.lastPath != "/tasks" {
		t.Fatalf("nothing should have been written, last path=%q", auth.lastPath)
	}
}

// A cancelled task's declared path must stop authorizing writes the moment the
// task closes. Journey 19's in-situ probe found the resolver picks the task from
// a live broker listing, so "still open" is the only thing standing between a
// finished task and a permanent write grant on its path.
func TestHandleTeamWikiWriteIgnoresTheScopeOfAClosedTask(t *testing.T) {
	srv, auth := stubBroker(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tasks" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tasks": []map[string]any{
					{"id": "OFFICE-7", "owner": "cos", "status": "canceled",
						"definition": map[string]any{"artifact_path": "team/reviews/closed.md"}},
				},
			})
			return
		}
		http.NotFound(w, r)
	})
	defer srv.Close()
	withBrokerURL(t, srv.URL)
	t.Setenv("WUPHF_ENABLE_AGENT_WIKI_WRITE", "")
	t.Setenv("WUPHF_AGENT_SLUG", "cos")

	res, _, err := handleTeamWikiWrite(context.Background(), nil, TeamWikiWriteArgs{
		ArticlePath: "team/reviews/closed.md",
		Mode:        "create",
		Content:     "# Closed\n",
		CommitMsg:   "reviews: closed",
	})
	if err != nil {
		t.Fatalf("handler returned transport error: %v", err)
	}
	if !isToolError(res) || !strings.Contains(toolErrorText(res), "direct go-ahead") {
		t.Fatalf("a closed task must not authorize its path; got %q", toolErrorText(res))
	}
	if auth.lastPath == "/wiki/write-task" || auth.lastPath == "/wiki/write" {
		t.Fatalf("nothing should have been written, last path=%q", auth.lastPath)
	}
}
