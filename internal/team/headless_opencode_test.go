package team

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/nex-crm/wuphf/internal/computer"
	"github.com/nex-crm/wuphf/internal/provider"
)

func TestBuildHeadlessOpencodeArgsRequestsJSONFormat(t *testing.T) {
	args := buildHeadlessOpencodeArgs("anthropic/claude-sonnet-4")
	formatIdx := slices.Index(args, "--format")
	if formatIdx == -1 || formatIdx+1 >= len(args) || args[formatIdx+1] != "json" {
		t.Fatalf("expected `--format json` in args, got %v", args)
	}
	// The prompt must NEVER ride the command line (Windows CreateProcess
	// 32,767-char cap, #1240): `opencode run` with no positional prompt
	// reads it from stdin, which the caller wires via cmd.Stdin.
	if !slices.Contains(args, "--pure") {
		t.Fatalf("expected --pure (no plugins) in args, got %v", args)
	}
	agentIdx := slices.Index(args, "--agent")
	if agentIdx == -1 || agentIdx+1 >= len(args) || args[agentIdx+1] != "wuphf-headless" {
		t.Fatalf("expected --agent wuphf-headless in args, got %v", args)
	}
	for _, a := range args {
		if len(a) > 100 {
			t.Fatalf("prompt leaked onto argv: %v", args)
		}
	}
}

func TestBuildHeadlessOpencodeArgsOmitsModelWhenUnset(t *testing.T) {
	args := buildHeadlessOpencodeArgs("")
	if slices.Contains(args, "--model") {
		t.Fatalf("expected no --model flag when model is empty, got %v", args)
	}
	if !slices.Contains(args, "--format") {
		t.Fatalf("expected --format json even without a model, got %v", args)
	}
	if !slices.Contains(args, "--pure") {
		t.Fatalf("expected --pure (no plugins) in args, got %v", args)
	}
}

// TestWriteHeadlessOpencodeMCPConfigConcurrent verifies that concurrent calls
// to writeHeadlessOpencodeMCPConfig (as happen when CEO + planner + reviewer
// all spawn at the same time) write bot-scoped configs with the right MCP
// environment instead of racing to rewrite one shared opencode.json.
func TestWriteHeadlessOpencodeMCPConfigConcurrent(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)
	// Pair WUPHF_RUNTIME_HOME with HOME so the post-Phase-0 opencode race fix
	// (per-bot configs under <runtime_home>/.wuphf/opencode-configs/) lands
	// in the test tempdir and not the worktree_guard_test process-wide pin.
	t.Setenv("WUPHF_RUNTIME_HOME", home)

	configDir := filepath.Join(home, ".config", "opencode")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Seed an existing opencode.json with some user content that should survive
	// the merge (theme key is untouched by WUPHF).
	seed := `{"$schema":"https://opencode.ai/config.json","theme":"dark","ai":{"ollama":{"type":"openai-compatible","url":"http://localhost:11434/v1"}}}`
	configPath := filepath.Join(configDir, "opencode.json")
	if err := os.WriteFile(configPath, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}

	// Point the executable-path hook at a harmless path so the launcher can
	// construct the MCP entry without needing the real wuphf binary.
	orig := headlessOpencodeExecutablePath
	headlessOpencodeExecutablePath = func() (string, error) { return "/usr/local/bin/wuphf", nil }
	defer func() { headlessOpencodeExecutablePath = orig }()

	l := &Launcher{}

	const goroutines = 20
	slugs := []string{"cos", "planner", "reviewer"}
	paths := make(map[string]string)
	var pathsMu sync.Mutex
	var wg sync.WaitGroup
	wg.Add(goroutines)
	for i := 0; i < goroutines; i++ {
		go func(slug string) {
			defer wg.Done()
			path, err := l.writeHeadlessOpencodeMCPConfig(slug, nil)
			if err != nil {
				t.Errorf("writeHeadlessOpencodeMCPConfig(%q): %v", slug, err)
				return
			}
			pathsMu.Lock()
			paths[slug] = path
			pathsMu.Unlock()
		}(slugs[i%len(slugs)])
	}
	wg.Wait()

	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read base opencode.json after concurrent writes: %v", err)
	}
	var base map[string]any
	if err := json.Unmarshal(raw, &base); err != nil {
		t.Fatalf("base opencode.json is not valid JSON after concurrent writes: %v\n\ncontent:\n%s", err, raw)
	}
	if _, ok := base["mcp"]; ok {
		t.Fatal("base opencode.json should not be rewritten with WUPHF's bot-scoped MCP entry")
	}

	for _, slug := range slugs {
		path := paths[slug]
		if path == "" {
			t.Fatalf("missing generated config path for %s", slug)
		}
		if want := headlessOpencodeBotConfigPath(home, slug); path != want {
			t.Fatalf("config path for %s = %q, want %q", slug, path, want)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s config: %v", slug, err)
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("%s config is not valid JSON after concurrent writes: %v\n\ncontent:\n%s", slug, err, raw)
		}
		if out["theme"] != "dark" {
			t.Fatalf("%s config did not preserve theme: %#v", slug, out["theme"])
		}
		mcp, _ := out["mcp"].(map[string]any)
		if mcp == nil {
			t.Fatalf("mcp key missing from %s config", slug)
		}
		wuphfOffice, _ := mcp["wuphf-office"].(map[string]any)
		if wuphfOffice == nil {
			t.Fatalf("mcp.wuphf-office missing from %s config", slug)
		}
		env, _ := wuphfOffice["environment"].(map[string]any)
		if env == nil {
			t.Fatalf("mcp.wuphf-office.environment missing from %s config", slug)
		}
		if env["WUPHF_AGENT_SLUG"] != slug {
			t.Fatalf("%s config has WUPHF_AGENT_SLUG=%#v", slug, env["WUPHF_AGENT_SLUG"])
		}
	}
}

func TestWriteHeadlessOpencodeMCPConfigBashPermissionByRole(t *testing.T) {
	home := t.TempDir()
	t.Setenv("WUPHF_RUNTIME_HOME", home)
	configDir := filepath.Join(home, ".config", "opencode")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatal(err)
	}
	orig := headlessOpencodeExecutablePath
	headlessOpencodeExecutablePath = func() (string, error) { return "/usr/local/bin/wuphf", nil }
	defer func() { headlessOpencodeExecutablePath = orig }()

	l := &Launcher{}
	for _, tc := range []struct {
		slug      string
		wantAllow bool
	}{
		{slug: "eng", wantAllow: true},
		{slug: "cos", wantAllow: false},
	} {
		path, err := l.writeHeadlessOpencodeMCPConfig(tc.slug, nil)
		if err != nil {
			t.Fatalf("%s: write config: %v", tc.slug, err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%s: read config: %v", tc.slug, err)
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("%s: parse config: %v", tc.slug, err)
		}
		agents, _ := out["agent"].(map[string]any)
		headless, _ := agents["wuphf-headless"].(map[string]any)
		permission, _ := headless["permission"].(map[string]any)
		bash, ok := permission["bash"]
		if !ok {
			t.Fatalf("%s: permission.bash missing", tc.slug)
		}
		if !tc.wantAllow {
			if bash != "deny" {
				t.Fatalf("%s: bash = %#v, want deny", tc.slug, bash)
			}
			continue
		}
		rules, ok := bash.(map[string]any)
		if !ok {
			t.Fatalf("%s: bash = %#v, want allowlist object", tc.slug, bash)
		}
		if rules["*"] != "deny" || rules["go test *"] != "allow" || rules["gh pr create *"] != "allow" ||
			rules["gh pr list *"] != "allow" || rules["git push mine *"] != "allow" || rules["gh auth status *"] != "allow" {
			t.Fatalf("%s: unexpected bash allowlist: %#v", tc.slug, rules)
		}
		if _, leaked := rules["git push *"]; leaked {
			t.Fatalf("%s: git push must stay denied", tc.slug)
		}
	}
}

// TestWriteHeadlessOpencodeMCPConfigLogsBaseConfigParseFailure verifies that a
// malformed base ~/.config/opencode/opencode.json (e.g. trailing comma) causes
// writeHeadlessOpencodeMCPConfig to surface the parse error via the bot
// log instead of silently dropping the user's `model`/`provider` blocks. (#313)
func TestWriteHeadlessOpencodeMCPConfigLogsBaseConfigParseFailure(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)
	logDir := t.TempDir()
	prevLogDir := wuphfLogDirOverride.Load()
	wuphfLogDirOverride.Store(&logDir)
	t.Cleanup(func() { wuphfLogDirOverride.Store(prevLogDir) })

	configDir := filepath.Join(home, ".config", "opencode")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Trailing comma — valid Opencode-side JSON5 in some hand-edited configs,
	// but encoding/json rejects it. The legacy code silently swallowed this.
	malformed := `{"theme":"dark","model":"openrouter/foo",}`
	configPath := filepath.Join(configDir, "opencode.json")
	if err := os.WriteFile(configPath, []byte(malformed), 0o600); err != nil {
		t.Fatal(err)
	}

	orig := headlessOpencodeExecutablePath
	headlessOpencodeExecutablePath = func() (string, error) { return "/usr/local/bin/wuphf", nil }
	defer func() { headlessOpencodeExecutablePath = orig }()

	l := &Launcher{}
	if _, err := l.writeHeadlessOpencodeMCPConfig("cos", nil); err != nil {
		t.Fatalf("writeHeadlessOpencodeMCPConfig: %v", err)
	}

	logBytes, err := os.ReadFile(filepath.Join(logDir, "headless-codex-cos.log"))
	if err != nil {
		t.Fatalf("read bot log: %v", err)
	}
	logStr := string(logBytes)
	if !strings.Contains(logStr, "opencode_base-config-parse-failed") {
		t.Fatalf("expected opencode_base-config-parse-failed in bot log, got:\n%s", logStr)
	}
	if !strings.Contains(logStr, configPath) {
		t.Fatalf("expected base config path %q in bot log, got:\n%s", configPath, logStr)
	}
}

// TestWriteHeadlessOpencodeMCPConfigPinsSmallModel verifies that the per-bot
// config pins opencode's `small_model` to the office model. Without it opencode
// resolves small calls (session titles) from its own provider default, and on
// openrouter that default is an image model (google/gemini-nano-banana-2.1) —
// every turn billed an image model to write a title.
func TestWriteHeadlessOpencodeMCPConfigPinsSmallModel(t *testing.T) {
	newLauncherForTest := func(t *testing.T) (*Launcher, string) {
		t.Helper()
		home := t.TempDir()
		setTestHome(t, home)
		t.Setenv("WUPHF_RUNTIME_HOME", home)
		orig := headlessOpencodeExecutablePath
		headlessOpencodeExecutablePath = func() (string, error) { return "/usr/local/bin/wuphf", nil }
		t.Cleanup(func() { headlessOpencodeExecutablePath = orig })
		configDir := filepath.Join(home, ".config", "opencode")
		if err := os.MkdirAll(configDir, 0o755); err != nil {
			t.Fatal(err)
		}
		return &Launcher{}, configDir
	}
	readWritten := func(t *testing.T, configDir string) map[string]any {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(configDir, "opencode.cos.json"))
		if err != nil {
			t.Fatalf("read per-bot config: %v", err)
		}
		var got map[string]any
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatalf("per-bot config is not valid JSON: %v\n%s", err, raw)
		}
		return got
	}

	t.Run("pins office model", func(t *testing.T) {
		l, configDir := newLauncherForTest(t)
		t.Setenv("WUPHF_OPENCODE_MODEL", "openrouter/qwen/qwen3.5-122b-a10b")
		t.Setenv("OPENCODE_MODEL", "")
		if _, err := l.writeHeadlessOpencodeMCPConfig("cos", nil); err != nil {
			t.Fatalf("writeHeadlessOpencodeMCPConfig: %v", err)
		}
		if got := readWritten(t, configDir)["small_model"]; got != "openrouter/qwen/qwen3.5-122b-a10b" {
			t.Fatalf("small_model = %v, want the office model", got)
		}
	})

	t.Run("keeps user small_model", func(t *testing.T) {
		l, configDir := newLauncherForTest(t)
		t.Setenv("WUPHF_OPENCODE_MODEL", "openrouter/qwen/qwen3.5-122b-a10b")
		seed := `{"small_model":"local/keep-me"}`
		if err := os.WriteFile(filepath.Join(configDir, "opencode.json"), []byte(seed), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := l.writeHeadlessOpencodeMCPConfig("cos", nil); err != nil {
			t.Fatalf("writeHeadlessOpencodeMCPConfig: %v", err)
		}
		if got := readWritten(t, configDir)["small_model"]; got != "local/keep-me" {
			t.Fatalf("small_model = %v, want the user value preserved", got)
		}
	})

	t.Run("omits when no model configured", func(t *testing.T) {
		l, configDir := newLauncherForTest(t)
		t.Setenv("WUPHF_OPENCODE_MODEL", "")
		t.Setenv("OPENCODE_MODEL", "")
		if _, err := l.writeHeadlessOpencodeMCPConfig("cos", nil); err != nil {
			t.Fatalf("writeHeadlessOpencodeMCPConfig: %v", err)
		}
		if _, ok := readWritten(t, configDir)["small_model"]; ok {
			t.Fatal("small_model must not be invented when no office model is configured")
		}
	})
}

// Journey 20: after `/wiki/write-task` refused the write, the model wrote the
// same page with its own file tool and the wiki worker committed it as an
// "external edit". Bash is already denied for headless turns, so the file
// tools are the remaining route: the wiki root must be denied at the layer
// opencode actually consults, while edits elsewhere stay allowed.
func TestHeadlessOpencodeConfigDeniesEditsUnderTheWikiRoot(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)
	t.Setenv("WUPHF_RUNTIME_HOME", home)

	orig := headlessOpencodeExecutablePath
	headlessOpencodeExecutablePath = func() (string, error) { return "/usr/local/bin/wuphf", nil }
	defer func() { headlessOpencodeExecutablePath = orig }()

	l := &Launcher{}
	path, err := l.writeHeadlessOpencodeMCPConfig("cos", nil)
	if err != nil {
		t.Fatalf("writeHeadlessOpencodeMCPConfig: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read generated config: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("generated config is not JSON: %v\n%s", err, raw)
	}
	agents, _ := cfg["agent"].(map[string]any)
	headless, _ := agents["wuphf-headless"].(map[string]any)
	perm, _ := headless["permission"].(map[string]any)
	// opencode 1.19.3 enforces path patterns only for the actions it actually
	// checks: `edit` covers the edit/write/patch tools on internal paths, and
	// `external_directory` gates anything outside the turn's cwd — which is the
	// route a bot's absolute-path wiki write takes (its cwd is agent scratch).
	edit, ok := perm["edit"].(map[string]any)
	if !ok {
		t.Fatalf("edit permission must be a per-path map so the wiki can be denied while other files stay editable, got %#v", perm["edit"])
	}
	if edit["*"] != "allow" {
		t.Fatalf("edits outside the wiki must stay allowed, got %#v", edit["*"])
	}
	absDeny := filepath.ToSlash(filepath.Join(home, ".wuphf", "wiki")) + "/**"
	for _, pattern := range []string{absDeny, ".wuphf/wiki/**"} {
		if edit[pattern] != "deny" {
			t.Fatalf("expected edit deny on %q, got %#v", pattern, edit)
		}
	}

	ext, ok := perm["external_directory"].(map[string]any)
	if !ok {
		t.Fatalf("external_directory must be a per-path map so the wiki root can be denied, got %#v", perm["external_directory"])
	}
	if ext["*"] != "allow" {
		t.Fatalf("external access outside the wiki must stay allowed, got %#v", ext["*"])
	}
	absDirDeny := filepath.ToSlash(filepath.Join(home, ".wuphf", "wiki")) + "/*"
	if ext[absDirDeny] != "deny" {
		t.Fatalf("expected external_directory deny on %q, got %#v", absDirDeny, ext)
	}
	// opencode checks write/patch against `edit`; a `write`/`patch` key here
	// would be dropped silently and look like coverage that does not exist.
	for _, bogus := range []string{"write", "patch"} {
		if _, present := perm[bogus]; present {
			t.Fatalf("%q is not a permission key opencode honours; use edit instead", bogus)
		}
	}

	text := string(raw)
	star := strings.Index(text, `"*": "allow"`)
	deny := strings.Index(text, `".wuphf/wiki/**": "deny"`)
	if star < 0 || deny < 0 || star > deny {
		t.Fatalf("the allow-all rule must serialize before the deny rules:\n%s", text)
	}
}

func TestOpencodeUsageMapping(t *testing.T) {
	u := provider.OpencodeTokenUsage{InputTokens: 14862, OutputTokens: 3, ReasoningTokens: 21, CacheReadTokens: 5, CostUSD: 0.25}
	got := opencodeUsageToTokenUsage(u)
	if got == nil || got.InputTokens != 14862 || got.OutputTokens != 24 {
		t.Fatalf("headless usage mapping = %+v", got)
	}
	claude := opencodeUsageToClaudeUsage(u)
	if claude.InputTokens != 14862 || claude.OutputTokens != 3 || claude.CacheReadTokens != 5 || claude.CostUSD != 0.25 {
		t.Fatalf("ledger usage mapping = %+v", claude)
	}
	if !opencodeUsageRecorded(u) || opencodeUsageRecorded(provider.OpencodeTokenUsage{}) {
		t.Fatal("usage presence check must distinguish zero from non-zero")
	}
}

// TestWriteHeadlessOpencodeMCPConfigMountsComputer pins the computer server
// into the per-bot opencode config: one flat command array carrying the
// bridge argv, and the control pair forwarded only to the MCP subprocess.
func TestWriteHeadlessOpencodeMCPConfigMountsComputer(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)
	t.Setenv("WUPHF_RUNTIME_HOME", home)
	orig := headlessOpencodeExecutablePath
	headlessOpencodeExecutablePath = func() (string, error) { return "/usr/local/bin/wuphf", nil }
	defer func() { headlessOpencodeExecutablePath = orig }()

	mount := &computerMount{Launch: computer.MCPLaunch{
		Command: "/usr/local/bin/wuphf",
		Args:    []string{"computer-mcp", "msb", "gawkbot-computer-x", computer.CuaSocket},
		Env: map[string]string{
			"WUPHF_COMPUTER_CONTROL_URL":   "http://127.0.0.1:1/computer-control/cos",
			"WUPHF_COMPUTER_CONTROL_TOKEN": "tok",
		},
	}}
	l := &Launcher{}
	path, err := l.writeHeadlessOpencodeMCPConfig("cos", mount)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		MCP map[string]struct {
			Type        string            `json:"type"`
			Command     []string          `json:"command"`
			Enabled     bool              `json:"enabled"`
			Environment map[string]string `json:"environment"`
		} `json:"mcp"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("generated config is not valid JSON: %v\n%s", err, raw)
	}
	entry, ok := cfg.MCP["computer"]
	if !ok {
		t.Fatalf("computer server missing from mcp map: %s", raw)
	}
	if entry.Type != "local" || !entry.Enabled {
		t.Fatalf("computer entry = %+v, want local+enabled", entry)
	}
	wantCmd := "/usr/local/bin/wuphf computer-mcp msb gawkbot-computer-x " + computer.CuaSocket
	if got := strings.Join(entry.Command, " "); got != wantCmd {
		t.Fatalf("computer command = %q, want %q", got, wantCmd)
	}
	if entry.Environment["WUPHF_COMPUTER_CONTROL_TOKEN"] != "tok" {
		t.Fatalf("control token must ride the MCP environment, got %+v", entry.Environment)
	}
}
