package team

// headless_opencode_mcp.go owns the MCP config-file shape used by the
// opencode CLI: writeHeadlessOpencodeMCPConfig writes the per-bot
// JSON the CLI reads on startup, buildHeadlessOpencodeMCPEntry composes
// the wuphf-office server entry, and the small slug + path helpers
// keep file naming consistent. Mirrors headless_openai_compat_mcp.go's
// shape so the two MCP-config flows are easy to compare.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nex-crm/wuphf/internal/config"
)

// writeHeadlessOpencodeMCPConfig merges WUPHF's MCP server definition into an
// bot-scoped Opencode config derived from the user's normal
// $HOME/.config/opencode/opencode.json. The caller passes the returned path via
// OPENCODE_CONFIG, so concurrent bots do not race to rewrite a shared config
// with different WUPHF_AGENT_SLUG values. Preserves other top-level user keys
// (theme, provider preferences, user-configured MCP servers) and only touches
// the wuphf-office entry under `mcp`. Secrets live in the MCP subprocess's
// `environment` block so they never reach the model backend opencode routes to.
func (l *Launcher) writeHeadlessOpencodeMCPConfig(slug string, mount *computerMount) (string, error) {
	wuphfBinary, err := headlessOpencodeExecutablePath()
	if err != nil {
		return "", fmt.Errorf("resolve wuphf binary: %w", err)
	}
	// user-global; intentionally NOT under WUPHF_RUNTIME_HOME — the base opencode
	// config (~/.config/opencode/opencode.json) is a user-global read; the
	// per-bot write path uses runtimeHome below.
	//
	// os.UserHomeDir failure is non-fatal for the base config read: if HOME is
	// unset the base path is simply skipped and the bot config gets a minimal
	// overlay. Only the write path (runtimeHome) must be non-empty.
	var baseConfigPath string
	if userHome, herr := os.UserHomeDir(); herr == nil && strings.TrimSpace(userHome) != "" {
		baseConfigPath = filepath.Join(userHome, ".config", "opencode", "opencode.json")
	}
	runtimeHome := config.RuntimeHomeDir()
	if runtimeHome == "" {
		if userHome, herr := os.UserHomeDir(); herr == nil && strings.TrimSpace(userHome) != "" {
			runtimeHome = userHome
		}
	}
	if runtimeHome == "" {
		return "", fmt.Errorf("resolve runtime home for opencode config: WUPHF_RUNTIME_HOME unset and os.UserHomeDir failed")
	}
	configPath := headlessOpencodeBotConfigPath(runtimeHome, slug)
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		return "", fmt.Errorf("mkdir opencode config dir: %w", err)
	}

	merged := map[string]any{}
	if raw, err := os.ReadFile(baseConfigPath); err == nil && len(raw) > 0 {
		// Best-effort: if the existing file isn't valid JSON, fall back to
		// writing a minimal overlay so wuphf keeps booting — but surface the
		// parse error in the bot log so the operator can see they have a
		// malformed base config silently dropping their `model`/`provider`
		// blocks from every per-bot merge. (#313 bonus #1)
		if uerr := json.Unmarshal(raw, &merged); uerr != nil {
			merged = map[string]any{}
			appendHeadlessCodexLog(slug, fmt.Sprintf("opencode_base-config-parse-failed: %s: %s — per-bot config will not inherit user model/provider/MCP keys until this is fixed", baseConfigPath, uerr.Error()))
		}
	}

	mcp, _ := merged["mcp"].(map[string]any)
	if mcp == nil {
		mcp = map[string]any{}
	}
	// Same entry under every published key, so a permission granted before a
	// rename keeps matching. See mcp_namespace.go.
	entry := l.buildHeadlessOpencodeMCPEntry(wuphfBinary, slug)
	for _, key := range ServerKeys() {
		mcp[key] = entry
	}
	// The bot's computer rides the same MCP map. Unlike the office server its
	// command is the bridge argv (computer-mcp <runtime> <container> <socket>),
	// so it is one flat command array, and its env carries the control pair.
	if computerEntry := mount.opencodeEntry(); computerEntry != nil {
		mcp["computer"] = computerEntry
	}
	// The local map must go back into the merged config: without this line the
	// entry is written to a map nobody marshals, every bot spawned by this
	// build starts with no MCP server, and its turn reports "no team tools".
	// (2026-10-29: cos/data-keeper/forex-watch/analyst all hit this; only
	// fund-invest — whose file predates the regression — still had wuphf-office.)
	merged["mcp"] = mcp
	// Agent-level permission allowlist for headless runs (C plan): the
	// wuphf-headless agent carries explicit allows so headless turns never
	// stall on permission prompts, while interactive opencode sessions are
	// untouched (no global permission change). MCP tool key uses the
	// hyphenated server key (wuphf-office_*, not wuphf_office_*).
	agents, _ := merged["agent"].(map[string]any)
	if agents == nil {
		agents = map[string]any{}
	}
	// The wiki is the office's canonical store and every page in it is supposed
	// to arrive through the write API, which enforces path authorization,
	// attribution and the index. A bot that hits a refusal there can simply
	// write the same bytes with its own edit tool — Journey 20's public page did
	// exactly that after `human_request` was rejected, and the wiki worker
	// committed it as an "external edit" under a synthetic author, leaving no
	// trace of which bot wrote it (core-loop-runs/2026-11-12-journey20).
	//
	// Two layers, because opencode 1.19.3 only enforces what it actually checks:
	//   - A bot's cwd is its own scratch directory, so the wiki is always an
	//     external path; `external_directory` is the action that gates external
	//     reads AND writes (verified against 1.19.3: the deny fires for `write`
	//     and names `external_directory` in the error).
	//   - `edit` is the action behind `write`, `patch` and `edit` for internal
	//     paths, so a turn whose cwd ever becomes the runtime home is covered
	//     too. There is no `write`/`patch` permission key: opencode checks those
	//     tools against `edit`, and unknown keys are dropped silently.
	//
	// Pattern syntax is V1 glob, last match wins, and a single "*" does NOT
	// cross "/": the wiki denies need "**" for paths and "/*" for the external
	// directory boundary. Ordering relies on encoding/json sorting keys, which
	// puts "*" (0x2A) before both the "." and drive-letter patterns.
	wikiRoot := filepath.ToSlash(filepath.Join(runtimeHome, ".wuphf", "wiki"))
	editPermission := map[string]any{"*": "allow"}
	externalDirectoryPermission := map[string]any{"*": "allow"}
	for _, deny := range []string{wikiRoot + "/**", ".wuphf/wiki/**"} {
		editPermission[deny] = "deny"
	}
	externalDirectoryPermission[wikiRoot+"/*"] = "deny"
	// Coding bots need a shell for tests, git and PR creation. Every other
	// role keeps the global deny from the §9.1 incident. The allowlist stays
	// narrow: no curl / powershell / gh api; push is limited to the fork.
	bashPermission := any("deny")
	if codingBotSlugs[slug] {
		bashPermission = map[string]any{
			"*":                "deny",
			"go test *":        "allow",
			"go build *":       "allow",
			"git status *":     "allow",
			"git diff *":       "allow",
			"git add *":        "allow",
			"git commit *":     "allow",
			"git push mine *":  "allow",
			"gh auth status *": "allow",
			"gh pr create *":   "allow",
			"gh pr list *":     "allow",
		}
	}
	agents["wuphf-headless"] = map[string]any{
		"permission": map[string]any{
			"read": "allow",
			// Per-role shell policy: coding bots get a narrow allowlist above;
			// every other role stays denied so no bot can probe broker auth.
			"bash":               bashPermission,
			"edit":               editPermission,
			"glob":               "allow",
			"grep":               "allow",
			"external_directory": externalDirectoryPermission,
			"doom_loop":          "allow",
			// The digest is the only data source; fetching the web lets a bot
			// invent numbers that the brief cannot cite back.
			"webfetch": "deny",
			// Subagents have no wuphf routing: a model that spawns one stalls
			// the turn on "subagent route unsupported for this slug" instead of
			// answering. Deny at the permission layer — prompt rules alone did
			// not hold (2026-10-29: qwen3.5-122b looped twice on this).
			"task":           "deny",
			"wuphf-office_*": "allow",
			"computer_*":     "allow",
		},
	}
	merged["agent"] = agents
	// Session titles and other small calls resolve separately from the `--model`
	// flag. Left unset, opencode picks its own default for the provider and on
	// openrouter that default is an image model (google/gemini-nano-banana-2.1),
	// so every office turn billed an image model to write a title the operator
	// never asked for. Pin it to the office model so one provider change does not
	// silently reroute the small calls. (2026-11-07: observed in Journey 2 logs
	// right after WUPHF_OPENCODE_MODEL moved to openrouter; opencode-go titles had
	// used opencode-go/glm-5.3, i.e. the same provider as the main turn.)
	if _, ok := merged["small_model"]; !ok {
		if model := strings.TrimSpace(config.ResolveOpencodeModel()); model != "" {
			merged["small_model"] = model
		}
	}
	if _, ok := merged["$schema"]; !ok {
		merged["$schema"] = "https://opencode.ai/config.json"
	}

	data, err := json.MarshalIndent(merged, "", "  ")
	if err != nil {
		return "", fmt.Errorf("marshal opencode config: %w", err)
	}
	// os.Rename on the same filesystem is atomic (POSIX), so readers always see
	// either the old complete file or the new complete file — never a half-write.
	tmp, err := os.CreateTemp(filepath.Dir(configPath), ".opencode-*.json")
	if err != nil {
		return "", fmt.Errorf("create temp opencode config: %w", err)
	}
	tmpPath := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("chmod temp opencode config: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("write temp opencode config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("close temp opencode config: %w", err)
	}
	if err := replaceFile(tmpPath, configPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("install opencode config: %w", err)
	}
	return configPath, nil
}

func headlessOpencodeBotConfigPath(home string, slug string) string {
	return filepath.Join(home, ".config", "opencode", "opencode."+safeHeadlessOpencodeConfigSlug(slug)+".json")
}

func safeHeadlessOpencodeConfigSlug(slug string) string {
	slug = normalizeActorSlug(slug)
	if slug == "" {
		slug = "agent"
	}
	var b strings.Builder
	for _, r := range slug {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r)
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-' || r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	if b.Len() == 0 {
		return "agent"
	}
	return b.String()
}

// buildHeadlessOpencodeMCPEntry constructs the `mcp.wuphf-office` block for
// opencode.json. The WUPHF-managed secrets (broker token, identity, Nex API
// key) live inside the MCP `environment` map — opencode forwards these only
// to the MCP subprocess, not to the model backend. This scoping is the
// security boundary that makes it safe to add a third-party provider like
// opencode, which can route to arbitrary user-configured endpoints.
func (l *Launcher) buildHeadlessOpencodeMCPEntry(wuphfBinary string, slug string) map[string]any {
	entry := map[string]any{
		"type":    "local",
		"command": []string{wuphfBinary, "mcp-team"},
		"enabled": true,
	}
	envMap := map[string]string{
		"WUPHF_AGENT_SLUG":      slug,
		"WUPHF_BROKER_BASE_URL": l.BrokerBaseURL(),
	}
	if l != nil && l.broker != nil {
		envMap["WUPHF_BROKER_TOKEN"] = l.broker.Token()
	}
	if l != nil && l.isOneOnOne() {
		envMap["WUPHF_ONE_ON_ONE"] = "1"
		if v := strings.TrimSpace(l.oneOnOneBot()); v != "" {
			envMap["WUPHF_ONE_ON_ONE_AGENT"] = v
		}
	}
	if secret := strings.TrimSpace(config.ResolveOneSecret()); secret != "" {
		envMap["ONE_SECRET"] = secret
	}
	if identity := strings.TrimSpace(config.ResolveOneIdentity()); identity != "" {
		envMap["ONE_IDENTITY"] = identity
		if identityType := strings.TrimSpace(config.ResolveOneIdentityType()); identityType != "" {
			envMap["ONE_IDENTITY_TYPE"] = identityType
		}
	}
	entry["environment"] = envMap
	return entry
}
