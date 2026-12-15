package computer

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// msbRunner scripts one CLI: calls matching want run reply, everything else
// reports the binary as missing.
func msbRunner(t *testing.T, want func(name string, args []string) (stdout string, ok bool)) Runner {
	t.Helper()
	return func(ctx context.Context, name string, args []string, timeout time.Duration) (string, string, error) {
		if stdout, ok := want(name, args); ok {
			return stdout, "", nil
		}
		return "", "", &CommandError{Name: name, Args: args, Err: exec.ErrNotFound}
	}
}

func TestDetectRuntimeFindsMsb(t *testing.T) {
	run := msbRunner(t, func(name string, args []string) (string, bool) {
		if name == "msb" && strings.Join(args, " ") == "--version" {
			return "msb 0.8.4\n", true
		}
		return "", false
	})
	got := DetectRuntime(context.Background(), run, "windows")
	if got.Runtime != RuntimeMsb || !got.Available || !got.DaemonUp || got.Version != "msb 0.8.4" {
		t.Fatalf("DetectRuntime = %+v, want msb daemon-up", got)
	}
}

func TestMsbRunArgs(t *testing.T) {
	target := TargetFor("cos", `C:\tmp\computers`)
	args, err := ContainerRunArgs(RuntimeMsb, "pw", target, 60001)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"run -d --name " + target.ContainerName,
		"-H " + target.ContainerName,
		"-m 2048m",
		"-c 2",
		"--mount-dir " + target.WorkspaceDir + ":" + WorkspaceGuest + ":uid=1000,gid=1000",
		"-e VNC_PW=pw",
		"-p 127.0.0.1:60001:6901",
		BaseImage,
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("run args missing %q in %s", want, joined)
		}
	}
	if _, err := ContainerRunArgs(RuntimeMsb, "pw", target, 0); err == nil {
		t.Fatal("msb without a host port must fail")
	}
}

func TestMsbCuaExecArgs(t *testing.T) {
	interactive := strings.Join(CuaExecArgs(RuntimeMsb, []string{"mcp", "--socket", CuaSocket}, "sbx", true), " ")
	if !strings.Contains(interactive, "exec -q ") || !strings.Contains(interactive, "sbx -- "+CuaExecutable) {
		t.Fatalf("interactive msb exec = %s, want -q and -- before the command", interactive)
	}
	plain := strings.Join(CuaExecArgs(RuntimeMsb, []string{"--version"}, "sbx", false), " ")
	if strings.Contains(plain, " -q ") || !strings.Contains(plain, "sbx -- ") {
		t.Fatalf("non-interactive msb exec = %s, want no -q and -- before the command", plain)
	}
}

func TestInspectedMsbImageID(t *testing.T) {
	const sample = `{"architecture":"amd64","config":{"labels":null},"digest":"sha256:9a02d613f3a6d99870f9a9dd74a8cd2fe7cd1e61ff8d0b44381464e26b8b8d0d","reference":"alpine"}`
	if got := inspectedMsbImageID(sample); got != "9a02d613f3a6d99870f9a9dd74a8cd2fe7cd1e61ff8d0b44381464e26b8b8d0d" {
		t.Fatalf("inspectedMsbImageID = %q", got)
	}
	if got := inspectedMsbImageID("not json"); got != "" {
		t.Fatalf("inspectedMsbImageID on garbage = %q, want empty", got)
	}
}

// msbInspectJSON mirrors the real `msb inspect --format json` shape captured
// on a sandbox created with a label set, one bind mount, one loopback port,
// and VNC_PW in the environment.
func msbInspectJSON(t *testing.T, target Target, mutate func(m map[string]any)) string {
	t.Helper()
	m := map[string]any{
		"name":       target.ContainerName,
		"status":     "Running",
		"created_at": "2026-12-09T02:41:20.662467700+00:00",
		"updated_at": "2026-12-09T02:41:21.100000000+00:00",
		"config": map[string]any{
			"image": map[string]any{"Oci": map[string]any{"reference": BaseImage}},
			"manifest_digest": "sha256:9a02d613f3a6d99870f9a9dd74a8cd2fe7cd1e61ff8d0b44381464e26b8b8d0d",
			"labels": map[string]any{
				ManagedLabel: "1", DriverLabel: CuaDriverVersion, BaseImageLabel: BaseImageDigest,
				LayerLabel: ImageLayerVersion, WorkspaceLabel: "1", TargetLabel: target.Label,
			},
			"env": []map[string]any{{"key": "VNC_PW", "value": "s3cret"}},
			"mounts": []map[string]any{{
				"type": "Bind", "host": target.WorkspaceDir, "guest": WorkspaceGuest,
				"options": map[string]any{"readonly": false},
			}},
			"network": map[string]any{"ports": []map[string]any{{
				"guest_port": 6901, "host_bind": "127.0.0.1", "host_port": 61234, "protocol": "tcp",
			}}},
			"resources":          map[string]any{"cpus": CPUs, "memory_mib": MemoryBytes / (1024 * 1024)},
			"security_profile":   "default",
			"deployment_profile": "single_tenant",
		},
	}
	if mutate != nil {
		mutate(m)
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestMsbInspectParsing(t *testing.T) {
	target := TargetFor("cos", `C:\tmp\computers`)
	s := Status{ImageID: "9a02d613f3a6d99870f9a9dd74a8cd2fe7cd1e61ff8d0b44381464e26b8b8d0d"}
	applyMsbInspect(&s, msbInspectJSON(t, target, nil), target, "windows", RuntimeMsb)

	if s.Container != ContainerRunning {
		t.Errorf("container = %s", s.Container)
	}
	if s.Network != "loopback" || s.ViewerPort != 61234 {
		t.Errorf("network = %s port = %d", s.Network, s.ViewerPort)
	}
	if !s.Managed || !s.ImageMatches {
		t.Errorf("managed = %v imageMatches = %v", s.Managed, s.ImageMatches)
	}
	if s.Persistence != "durable" || s.Security != "hardened" {
		t.Errorf("persistence = %s security = %s", s.Persistence, s.Security)
	}
	if s.ViewerPassword != "s3cret" {
		t.Errorf("viewer password = %q", s.ViewerPassword)
	}
	if s.StartedAt.IsZero() {
		t.Error("started at must come from updated_at")
	}
}

func TestMsbInspectRejectsUnsafeShapes(t *testing.T) {
	target := TargetFor("cos", `C:\tmp\computers`)
	cases := []struct {
		name   string
		mutate func(m map[string]any)
		check  func(s Status) bool
	}{
		{"non-loopback port", func(m map[string]any) {
			m["config"].(map[string]any)["network"].(map[string]any)["ports"].([]map[string]any)[0]["host_bind"] = "0.0.0.0"
		}, func(s Status) bool { return s.Network == "unsafe" }},
		{"extra mount", func(m map[string]any) {
			c := m["config"].(map[string]any)
			c["mounts"] = append(c["mounts"].([]map[string]any), map[string]any{"type": "Bind", "host": `C:\secrets`, "guest": "/secrets"})
		}, func(s Status) bool { return s.Persistence == "unsafe" }},
		{"starved memory", func(m map[string]any) {
			m["config"].(map[string]any)["resources"].(map[string]any)["memory_mib"] = 256
		}, func(s Status) bool { return s.Security == "unsafe" }},
		{"foreign labels", func(m map[string]any) {
			m["config"].(map[string]any)["labels"] = map[string]any{}
		}, func(s Status) bool { return !s.Managed }},
		{"stale image", func(m map[string]any) {
			m["config"].(map[string]any)["image"].(map[string]any)["Oci"].(map[string]any)["reference"] = "alpine"
			m["config"].(map[string]any)["manifest_digest"] = "sha256:0000"
		}, func(s Status) bool { return !s.ImageMatches }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := Status{ImageID: "9a02d613f3a6d99870f9a9dd74a8cd2fe7cd1e61ff8d0b44381464e26b8b8d0d"}
			applyMsbInspect(&s, msbInspectJSON(t, target, tc.mutate), target, "windows", RuntimeMsb)
			if !tc.check(s) {
				t.Fatalf("check failed for %+v", s)
			}
		})
	}
}

func TestExecShellUsesMsbGrammar(t *testing.T) {
	var got []string
	run := func(ctx context.Context, name string, args []string, timeout time.Duration) (string, string, error) {
		got = append([]string{name}, args...)
		return "ok", "", nil
	}
	target := TargetFor("cos", `C:\tmp\computers`)
	if _, err := ExecShell(context.Background(), run, RuntimeMsb, target, "echo hi"); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(got, " ")
	if !strings.Contains(joined, "msb exec ") || !strings.Contains(joined, target.ContainerName+" -- sh -lc echo hi") {
		t.Fatalf("ExecShell msb argv = %s", joined)
	}
}

// TestExecShellMsbStreamsMultiLine pins the console fix: the one-shot msb exec
// truncates a multi-line script at the first newline and still exits 0, so the
// msb path must run in stream mode with stdin detached and no PTY.
func TestExecShellMsbStreamsMultiLine(t *testing.T) {
	var got []string
	run := func(ctx context.Context, name string, args []string, timeout time.Duration) (string, string, error) {
		got = append([]string{name}, args...)
		return "first\nsecond\n", "", nil
	}
	target := TargetFor("cos", `C:\tmp\computers`)
	if _, err := ExecShell(context.Background(), run, RuntimeMsb, target, "echo first\necho second"); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(got, " ")
	for _, want := range []string{"--stream", "--no-tty", "--no-stdin"} {
		if !strings.Contains(joined, want) {
			t.Errorf("msb exec argv missing %s: %s", want, joined)
		}
	}
	if !strings.Contains(joined, target.ContainerName+" -- sh -lc ") {
		t.Errorf("msb exec argv lost the -- separator: %s", joined)
	}
}

// TestExecShellContainerArgsUnchanged pins that non-msb runtimes keep the
// original argv: no stream flags, no -q, no -- separator.
func TestExecShellContainerArgsUnchanged(t *testing.T) {
	for _, rt := range []Runtime{RuntimeDocker, RuntimeContainer, RuntimePodman} {
		t.Run(string(rt), func(t *testing.T) {
			var got []string
			run := func(ctx context.Context, name string, args []string, timeout time.Duration) (string, string, error) {
				got = append([]string{name}, args...)
				return "ok", "", nil
			}
			target := TargetFor("cos", `C:\tmp\computers`)
			if _, err := ExecShell(context.Background(), run, rt, target, "echo hi"); err != nil {
				t.Fatal(err)
			}
			joined := strings.Join(got, " ")
			if strings.Contains(joined, "--stream") || strings.Contains(joined, "--no-tty") || strings.Contains(joined, "--no-stdin") || strings.Contains(joined, " -q ") {
				t.Errorf("%s exec argv gained msb stream flags: %s", rt, joined)
			}
			want := "exec -u cua -e HOME=/home/cua -e DISPLAY=" + Display + " -w " + WorkspaceGuest + " " + target.ContainerName + " sh -lc echo hi"
			if !strings.Contains(joined, want) {
				t.Errorf("%s exec argv = %s, want %s", rt, joined, want)
			}
		})
	}
}
