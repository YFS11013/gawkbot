package teammcp

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestHandleTeamTaskDefineForwardsArtifactPaths(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx := context.Background()
	b := newTestBroker(t)
	if err := b.StartOnPort(0); err != nil {
		t.Fatalf("start broker: %v", err)
	}
	defer b.Stop()
	t.Setenv("WUPHF_TEAM_BROKER_URL", "http://"+b.Addr())
	t.Setenv("WUPHF_BROKER_TOKEN", b.Token())
	ensureBrokerMembers(t, ctx, "cos", "ae")

	created, _, err := handleTeamTask(ctx, nil, TeamTaskArgs{
		Action: "create", Channel: "general", Title: "Publish two Acme files", MySlug: "cos",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	m := regexp.MustCompile(`Task (\S+) in #`).FindStringSubmatch(textFromResult(t, created))
	if m == nil {
		t.Fatalf("no task id in %q", textFromResult(t, created))
	}
	paths := []string{"team/accounts/acme-quote.md", "team/emails/acme-followup.md"}
	if _, _, err := handleTeamTask(ctx, nil, TeamTaskArgs{
		Action: "define", ID: m[1], MySlug: "cos", Goal: "Publish both files", ArtifactPaths: paths,
	}); err != nil {
		t.Fatalf("define: %v", err)
	}
	var got struct {
		Task struct {
			Definition struct {
				ArtifactPath  string   `json:"artifact_path"`
				ArtifactPaths []string `json:"artifact_paths"`
			} `json:"definition"`
		} `json:"task"`
	}
	if err := brokerGetJSON(ctx, "/tasks/"+m[1], &got); err != nil {
		t.Fatalf("GET task: %v", err)
	}
	if got.Task.Definition.ArtifactPath != paths[0] || len(got.Task.Definition.ArtifactPaths) != 2 {
		t.Fatalf("definition scopes = %q / %v, want %v", got.Task.Definition.ArtifactPath, got.Task.Definition.ArtifactPaths, paths)
	}
}

func TestHandleTeamWikiWriteResolvesSecondArtifactPath(t *testing.T) {
	srv, auth := stubBroker(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tasks":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tasks": []map[string]any{
					{"id": "MULTI-7", "owner": "cos", "status": "in_progress",
						"definition": map[string]any{
							"artifact_path":  "team/reviews/one.md",
							"artifact_paths": []string{"team/reviews/one.md", "team/reviews/two.md"},
						}},
				},
			})
		case "/wiki/write-task":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"path": "team/reviews/two.md", "commit_sha": "abc1234", "bytes_written": 9,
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
		ArticlePath: "team/reviews/two.md", Mode: "create", Content: "# Two\n", CommitMsg: "write second file",
	})
	if err != nil {
		t.Fatalf("handler returned transport error: %v", err)
	}
	if isToolError(res) {
		t.Fatalf("second declared path must authorize the write: %s", toolErrorText(res))
	}
	if auth.lastPath != "/wiki/write-task" || !strings.Contains(auth.lastBody, `"task_id":"MULTI-7"`) {
		t.Fatalf("second path must use the task door, path=%q body=%s", auth.lastPath, auth.lastBody)
	}
}

func TestHandleTeamTaskRejectsArtifactPathsOnCompletion(t *testing.T) {
	for _, action := range []string{"complete", "approve"} {
		t.Setenv("WUPHF_AGENT_SLUG", "cos")
		t.Run(action, func(t *testing.T) {
			res, _, err := handleTeamTask(context.Background(), nil, TeamTaskArgs{
				Action: action, ID: "JOURN-1", Channel: "general",
				ArtifactPaths: []string{"team/reviews/one.md", "team/reviews/two.md"},
			})
			if err != nil {
				t.Fatalf("handler returned transport error: %v", err)
			}
			if !isToolError(res) {
				t.Fatalf("completion must refuse artifact_paths instead of silently ignoring it: %+v", res)
			}
			text := toolErrorText(res)
			for _, want := range []string{"only valid on define/create", "complete/approve", "artifact_path", "artifacts[]"} {
				if !strings.Contains(text, want) {
					t.Fatalf("refusal must contain %q, got %q", want, text)
				}
			}
		})
	}
}

func TestArtifactPathsSchemaStatesDefinitionOnly(t *testing.T) {
	field, ok := reflect.TypeOf(TeamTaskArgs{}).FieldByName("ArtifactPaths")
	if !ok {
		t.Fatal("TeamTaskArgs.ArtifactPaths missing")
	}
	schema := field.Tag.Get("jsonschema")
	for _, want := range []string{"define/create only", "Do NOT pass this on complete/approve", "artifact_path"} {
		if !strings.Contains(schema, want) {
			t.Fatalf("artifact_paths schema must state %q, got %q", want, schema)
		}
	}
}
