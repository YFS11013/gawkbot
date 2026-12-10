package team

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/nex-crm/wuphf/internal/config"
	"github.com/nex-crm/wuphf/internal/provider"
	"github.com/nex-crm/wuphf/internal/runtimebin"
)

// Opencode-specific test hooks. Kept separate from the codex hooks so test
// setups can stub one runtime without colliding with the other.
var (
	headlessOpencodeLookPath       = runtimebin.LookPath
	headlessOpencodeCommandContext = exec.CommandContext
	headlessOpencodeExecutablePath = os.Executable
)

// headlessOpencodeSecretEnvVars lists WUPHF-managed secrets that must NOT flow
// into the outer opencode process. Opencode is a third-party binary that
// routes to user-configured LLM backends (OpenAI, Ollama, any OpenAI-
// compatible endpoint) and can load plugins; leaking these broader-than-Codex
// tokens into that process is a credential-exfiltration surface we would not
// trust. These secrets are still available to the WUPHF MCP subprocess via
// opencode.json's per-server `environment` block, where they are scoped to the
// wuphf-office MCP server and never reach the model backend.
var headlessOpencodeSecretEnvVars = []string{
	"WUPHF_BROKER_TOKEN",
	"WUPHF_API_KEY",
	"WUPHF_OPENAI_API_KEY",
	"NEX_API_KEY",
	"ONE_SECRET",
}

// isolateOpencodeDataHome points opencode's session store at this office's own
// runtime home instead of the user-wide ~/.local/share/opencode.
//
// Two offices running at the same time used to share one SQLite file
// (opencode.db). Under concurrency that file reports "database is locked" and
// kills turns; in Journey 2 it had grown to 6.6 GB of sessions belonging to
// every workspace at once. The data dir also holds auth.json, so the office's
// copy is hard-linked from the user's when the volume allows it (same file, no
// second credential copy on disk) and copied when it does not.
//
// Fail-open: if the office's data dir cannot be prepared, the env is returned
// untouched and opencode keeps using the shared store. A turned-off isolation
// is better than an office that cannot authenticate.
func (l *Launcher) isolateOpencodeDataHome(env []string, slug string) []string {
	userHome, herr := os.UserHomeDir()
	runtimeHome := strings.TrimSpace(config.RuntimeHomeDir())
	if herr != nil || strings.TrimSpace(userHome) == "" || runtimeHome == "" {
		return env
	}
	dataHome := filepath.Join(runtimeHome, ".local", "share")
	if err := seedOpencodeAuth(filepath.Join(userHome, ".local", "share", "opencode", "auth.json"),
		filepath.Join(dataHome, "opencode", "auth.json")); err != nil {
		appendHeadlessCodexLog(slug, "opencode_datahome_shared: "+err.Error())
		return env
	}
	return setEnvValue(env, "XDG_DATA_HOME", dataHome)
}

// seedOpencodeAuth makes sure dst exists, linking or copying src. A dst that
// already exists is left alone — it is this office's own copy. A missing src
// is not an error: opencode may be configured through environment keys, and
// the caller still wants the isolated data dir.
//
// Caveat: a hard link pins the inode. If the user deletes and recreates their
// auth.json (key rotation), the office keeps reading the old file. Deleting
// the office's copy re-links it on the next turn; nothing here detects the
// rotation, because a stale credential and a deliberately separate one look
// identical on disk.
func seedOpencodeAuth(src, dst string) error {
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return fmt.Errorf("mkdir opencode data home: %w", err)
	}
	srcInfo, err := os.Stat(src)
	if err != nil {
		return nil
	}
	if err := os.Link(src, dst); err == nil {
		return nil
	}
	raw, err := os.ReadFile(src)
	if err != nil {
		return fmt.Errorf("read opencode auth: %w", err)
	}
	if err := os.WriteFile(dst, raw, srcInfo.Mode().Perm()); err != nil {
		return fmt.Errorf("copy opencode auth: %w", err)
	}
	return nil
}

// opencodeUsageToTokenUsage maps opencode's step_finish payload to the
// runner-agnostic envelope attached to headless events.
func opencodeUsageToTokenUsage(u provider.OpencodeTokenUsage) *headlessTokenUsage {
	if u.InputTokens == 0 && u.OutputTokens == 0 && u.ReasoningTokens == 0 {
		return nil
	}
	// Opencode reports reasoning separately; other runners fold it into output.
	return &headlessTokenUsage{InputTokens: u.InputTokens, OutputTokens: u.OutputTokens + u.ReasoningTokens}
}

func opencodeUsageToClaudeUsage(u provider.OpencodeTokenUsage) provider.ClaudeUsage {
	return provider.ClaudeUsage{
		InputTokens:         u.InputTokens,
		OutputTokens:        u.OutputTokens,
		CacheReadTokens:     u.CacheReadTokens,
		CacheCreationTokens: u.CacheCreationTokens,
		CostUSD:             u.CostUSD,
	}
}

func opencodeUsageRecorded(u provider.OpencodeTokenUsage) bool {
	return u.InputTokens != 0 || u.OutputTokens != 0 || u.ReasoningTokens != 0 ||
		u.CacheReadTokens != 0 || u.CacheCreationTokens != 0 || u.CostUSD != 0
}

// runHeadlessOpencodeTurn executes a single Opencode turn for slug, posting the
// final text to channel (if any) via the same broker/progress machinery used
// by the Codex runtime. Opencode emits structured JSONL with step_finish usage
// events; this path mirrors runHeadlessCodexTurn's telemetry plumbing.

func (l *Launcher) runHeadlessOpencodeTurn(ctx context.Context, slug string, notification string, channel ...string) error {
	if _, err := headlessOpencodeLookPath("opencode"); err != nil {
		return fmt.Errorf("opencode not found: %w", err)
	}
	if l == nil || l.broker == nil {
		return fmt.Errorf("broker is not running")
	}

	// Workspace isolation (V3-N5): task worktree when this turn's task has
	// one, else the bot's scratch dir inside the office runtime home.
	// NEVER the broker process launch cwd.
	workspaceDir, isTaskWorktree := l.headlessTurnWorkspace(slug, headlessTurnTaskID(ctx))

	// Same computer contract as the Claude and Codex runners: mount before the
	// prompt is built (the hint tells the model it has hands) and release when
	// the turn ends. Safe on nil when the bot has no computer.
	mount := l.mountComputerForTurn(ctx, slug)
	defer l.releaseComputerForTurn(mount)

	promptText := buildHeadlessOpencodePrompt(l.buildPrompt(slug)+mount.promptHint(), notification)
	// The prompt travels on stdin, never as a positional argv element:
	// Windows CreateProcess caps the command line at 32,767 chars and the
	// office system prompt alone exceeds it (same class of bug as the
	// claude --append-system-prompt argv overflow, upstream issue #1240).
	// `opencode run` with no positional prompt reads from stdin.
	// A fallback retry carries its model on the context; the env only names the
	// primary. See headless_model_fallback.go.
	model := firstNonEmpty(headlessModelOverride(ctx), config.ResolveOpencodeModel())
	args := buildHeadlessOpencodeArgs(model)
	cmd := headlessOpencodeCommandContext(ctx, "opencode", args...)
	cmd.Stdin = strings.NewReader(promptText)
	cmd.Dir = workspaceDir
	// Belt-and-braces for the same failure mode terminateHeadlessProcessPID
	// fixes: if anything the turn started still holds the pane's pipes, Wait
	// must not block past the turn budget. Without this a timed-out turn sat
	// 8.5 hours on 2026-10-30 waiting for an orphaned Bun child to die.
	cmd.WaitDelay = 30 * time.Second

	// Start from the Codex env builder (broker/workspace/identity plumbing),
	// then apply the Opencode-specific fixups: restore the user's real HOME so
	// opencode finds ~/.local/share/opencode/auth.json, strip secrets that
	// should never reach the third-party opencode process, overlay WUPHF's MCP
	// config so bots can claim tasks / post status / update wiki, and flip
	// the provider tag + NO_COLOR.
	env := l.buildHeadlessCodexEnv(slug, workspaceDir, firstNonEmpty(channel...))
	env = setEnvValue(env, "WUPHF_HEADLESS_PROVIDER", "opencode")
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		env = setEnvValue(env, "HOME", home)
	}
	env = l.isolateOpencodeDataHome(env, slug)
	env = stripEnvKeys(env, []string{"CODEX_HOME"})
	env = stripEnvKeys(env, headlessOpencodeSecretEnvVars)
	// The repo's pre-push hook refuses even explicit refspecs unless this is
	// set. Only coding roles have git push in their bash allowlist, so this
	// does not widen the other bots' capabilities.
	env = setEnvValue(env, "WUPHF_ALLOW_PUSH", "1")
	env = setEnvValue(env, "NO_COLOR", "1")
	if isTaskWorktree {
		env = append(env, "WUPHF_WORKTREE_PATH="+workspaceDir)
	}
	opencodeConfigPath, err := l.writeHeadlessOpencodeMCPConfig(slug, mount)
	if err != nil {
		// MCP failure is loud but non-fatal — opencode will still run, just
		// without the wuphf-office tools. Log so the user can debug.
		appendHeadlessCodexLog(slug, "opencode_mcp-config-failed: "+err.Error())
	} else {
		env = setEnvValue(env, "OPENCODE_CONFIG", opencodeConfigPath)
	}
	cmd.Env = env

	configureHeadlessProcess(cmd)
	dumpHeadlessCodexInvocation(slug, workspaceDir, args, cmd.Env, promptText)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("attach opencode stdout: %w", err)
	}

	var botStream *botStreamBuffer
	taskID := l.turnTaskIDForCtx(ctx, slug)
	if l.broker != nil {
		botStream = l.broker.BotStream(slug)
	}
	// Plan posture (task in LifecycleStatePlanning): the owner explores and
	// writes its plan, then the turn ends awaiting human approval. Opencode has
	// no plan/read-only flag to pass (unlike Claude's --permission-mode plan or
	// Codex's -s read-only), so the posture changes only what we do with the
	// RESULT: surface the final message as a plan card and raise the
	// plan-approval human_interview. Without this the task sits in Planning
	// forever — sub-task creation and completion are both refused (see
	// broker_tasks_subissue_guards.go, broker_tasks_mutation_service.go) and no
	// card exists for the human to click. Journey 3 lost 36 min to exactly that.
	planning := l.resolveTurnPosture(ctx, slug) == posturePlan

	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := startHeadlessProcess(cmd); err != nil {
		return err
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			terminateHeadlessProcess(cmd)
			_ = stdout.Close()
		case <-done:
		}
	}()

	startedAt := time.Now()
	metrics := headlessProgressMetrics{
		TotalMs:      -1,
		FirstEventMs: -1,
		FirstTextMs:  -1,
		FirstToolMs:  -1,
	}
	l.updateHeadlessProgress(slug, "active", "thinking", "reviewing work packet", metrics)

	// Live-chat relay surfaces the model's user-facing text to the
	// channel at sentence/paragraph boundaries during the turn. Opencode
	// emits one `text` event type for the assistant's spoken output;
	// piping it through the relay is what turns the bot's reply from
	// a single end-of-turn post into a visible live conversation.
	target := firstNonEmpty(channel...)
	relay := newHeadlessLiveChatRelay(l, slug, target, notification, func(line string) {
		appendHeadlessCodexLog(slug, line)
	})
	// Defer the flush so error/scanErr exit paths still surface the
	// trailing buffered sentence. The explicit Flush before the final
	// post stays — once the buffer is empty, the deferred call is a
	// no-op.
	defer relay.Flush()

	var firstEventAt, firstTextAt, firstToolAt time.Time
	textStarted := false
	var lastError string
	turnID := newHeadlessTurnID()
	var turnToolNames []string
	var turnTextLen int
	pushStream := func(line string) {
		if botStream != nil && strings.TrimSpace(line) != "" {
			botStream.PushTask(taskID, line)
		}
	}

	streamRes, scanErr := provider.ReadOpencodeJSONStream(stdout, func(ev provider.OpencodeStreamEvent) {
		if firstEventAt.IsZero() {
			firstEventAt = time.Now()
			metrics.FirstEventMs = durationMillis(startedAt, firstEventAt)
		}
		switch ev.Type {
		case "text":
			if strings.TrimSpace(ev.Text) == "" {
				return
			}
			if firstTextAt.IsZero() {
				firstTextAt = time.Now()
				metrics.FirstTextMs = durationMillis(startedAt, firstTextAt)
			}
			if !textStarted {
				textStarted = true
				l.updateHeadlessProgress(slug, "active", "text", "drafting response", metrics)
			}
			pushStream(ev.Text)
			relay.OnText(ev.Text)
			turnTextLen += len(ev.Text)
			emitHeadlessText(botStream, turnID, HeadlessProviderOpencode, slug, taskID, ev.Text, "opencode.text")
		case "tool_use":
			relay.Flush()
			if firstToolAt.IsZero() {
				firstToolAt = time.Now()
				metrics.FirstToolMs = durationMillis(startedAt, firstToolAt)
			}
			detail := strings.TrimSpace(ev.ToolName)
			if detail == "" {
				detail = "tool"
			}
			l.updateHeadlessProgress(slug, "active", "tool", "running "+detail, metrics)
			pushStream("[tool] " + detail)
			// opencode exposes no tool input, so the proxy action_id cannot be
			// unwrapped here; manifestToolToken falls back to the raw name.
			turnToolNames = append(turnToolNames, manifestToolToken(detail, ""))
			emitHeadlessToolUse(botStream, turnID, HeadlessProviderOpencode, slug, taskID, ev.ToolName, "", "opencode.tool_use")
		case "tool_result":
			if d := strings.TrimSpace(ev.Detail); d != "" {
				pushStream("[tool_result] " + truncate(d, 240))
				emitHeadlessToolResult(botStream, turnID, HeadlessProviderOpencode, slug, taskID, ev.ToolName, d, "opencode.tool_result")
			}
		case "error":
			if msg := strings.TrimSpace(ev.Detail); msg != "" {
				lastError = msg
				pushStream("[error] " + msg)
			}
		}
	})
	// step_finish events are summed by the provider stream reader; attach the
	// same totals to terminal/manifest events so per-task telemetry works.
	usage := opencodeUsageToTokenUsage(streamRes.Usage)
	// provider.ReadOpencodeJSONStream now uses a reader-based drain, so a
	// single oversized output line cannot wedge cmd.Wait on backpressure.
	// The previous SIGKILL fallback for bufio.ErrTooLong is therefore gone.

	if err := cmd.Wait(); err != nil {
		// A turn cancelled for newer work (human preempt) kills the opencode
		// subprocess mid-write — its stderr EPIPE is the kill succeeding,
		// not a provider failure. Suppress the misleading stderr record;
		// the queue's canceled branch already logs the preempt honestly.
		if ctx.Err() == context.Canceled {
			return err
		}
		detail := strings.TrimSpace(stderr.String())
		metrics.TotalMs = time.Since(startedAt).Milliseconds()
		if detail != "" {
			appendHeadlessCodexLatency(slug, fmt.Sprintf("status=error provider=opencode total_ms=%d first_event_ms=%d first_text_ms=%d detail=%q",
				metrics.TotalMs,
				durationMillis(startedAt, firstEventAt),
				durationMillis(startedAt, firstTextAt),
				detail,
			))
			appendHeadlessCodexLog(slug, "opencode_stderr: "+detail)
			l.updateHeadlessProgress(slug, "error", "error", truncate(detail, 180), metrics)
			emitHeadlessTerminalWithTurn(botStream, turnID, HeadlessProviderOpencode, slug, taskID, "", detail, metrics, usage)
			emitHeadlessManifest(botStream, turnID, HeadlessProviderOpencode, slug, taskID, detail, turnToolNames, turnTextLen, metrics, usage)
			if isOpencodeAuthError(detail) && l.broker != nil {
				sysTarget := target
				if strings.TrimSpace(sysTarget) == "" {
					// The bot's own DM; see the codex runner for the rule.
					sysTarget = DMSlugFor(slug)
				}
				l.broker.PostSystemMessage(sysTarget,
					fmt.Sprintf("@%s hit an auth error talking to the model (%s). Configure your Opencode provider credentials and retry.", slug, truncate(detail, 180)),
					"error",
				)
			}
			return fmt.Errorf("%w: %s", err, detail)
		}
		appendHeadlessCodexLatency(slug, fmt.Sprintf("status=error provider=opencode total_ms=%d first_event_ms=%d first_text_ms=%d detail=%q",
			metrics.TotalMs,
			durationMillis(startedAt, firstEventAt),
			durationMillis(startedAt, firstTextAt),
			err.Error(),
		))
		emitHeadlessTerminalWithTurn(botStream, turnID, HeadlessProviderOpencode, slug, taskID, "", err.Error(), metrics, usage)
		emitHeadlessManifest(botStream, turnID, HeadlessProviderOpencode, slug, taskID, err.Error(), turnToolNames, turnTextLen, metrics, usage)
		return err
	}
	if scanErr != nil {
		metrics.TotalMs = time.Since(startedAt).Milliseconds()
		l.updateHeadlessProgress(slug, "error", "error", truncate(scanErr.Error(), 180), metrics)
		emitHeadlessTerminalWithTurn(botStream, turnID, HeadlessProviderOpencode, slug, taskID, "", scanErr.Error(), metrics, usage)
		emitHeadlessManifest(botStream, turnID, HeadlessProviderOpencode, slug, taskID, scanErr.Error(), turnToolNames, turnTextLen, metrics, usage)
		return scanErr
	}

	metrics.TotalMs = time.Since(startedAt).Milliseconds()
	text := strings.TrimSpace(streamRes.FinalMessage)
	appendHeadlessCodexLatency(slug, fmt.Sprintf("status=ok provider=opencode total_ms=%d first_event_ms=%d first_text_ms=%d first_tool_ms=%d final_chars=%d last_error=%q",
		metrics.TotalMs,
		durationMillis(startedAt, firstEventAt),
		durationMillis(startedAt, firstTextAt),
		durationMillis(startedAt, firstToolAt),
		len(text),
		strings.TrimSpace(lastError),
	))
	summary := strings.TrimSpace(formatHeadlessLatencySummary(metrics))
	if summary == "" {
		summary = "reply ready"
	} else {
		summary = "reply ready · " + summary
	}
	l.updateHeadlessProgress(slug, "idle", "idle", summary, metrics)
	emitHeadlessTerminalWithTurn(botStream, turnID, HeadlessProviderOpencode, slug, taskID, summary, "", metrics, usage)
	emitHeadlessManifest(botStream, turnID, HeadlessProviderOpencode, slug, taskID, "", turnToolNames, turnTextLen, metrics, usage)
	if l.broker != nil && opencodeUsageRecorded(streamRes.Usage) {
		l.broker.RecordBotUsage(slug, model, opencodeUsageToClaudeUsage(streamRes.Usage))
	}
	relay.Flush()
	if text != "" {
		appendHeadlessCodexLog(slug, "opencode_result: "+text)
		if planning {
			emitHeadlessPlan(botStream, turnID, HeadlessProviderOpencode, slug, taskID, text)
		}
		msg, posted, err := l.postHeadlessFinalMessageIfSilent(slug, target, notification, text, startedAt)
		if err != nil {
			appendHeadlessCodexLog(slug, "opencode_fallback-post-error: "+err.Error())
		} else if posted {
			appendHeadlessCodexLog(slug, fmt.Sprintf("opencode_fallback-post: posted final output to #%s as %s", msg.Channel, msg.ID))
		}
	}
	// A planning turn that produced a plan stops to await human approval — raise
	// the plan-approval human_interview (idempotent; no-op for tasks that are
	// not in Planning or produced no plan).
	if planning {
		l.raisePlanApprovalAfterTurn(taskID, slug, text)
	}
	return nil
}

// buildHeadlessOpencodeArgs mirrors provider.buildOpencodeArgs but is kept
// local so the team package doesn't need to import the provider package just
// for argv construction (and stays consistent with how headless_codex.go
// builds its own argv). Opencode's CLI shape: `opencode run [--format X]
// [--model X] [message..]` — no --cwd, no --quiet, no stdin sentinel.
// Working directory is set via cmd.Dir by the caller.
//
// The prompt is NEVER a positional argument here: it travels on cmd.Stdin
// (set by the caller). Windows CreateProcess caps the command line at 32,767
// chars and the office system prompt alone exceeds it — a positional prompt
// dies at process start with "The filename or extension is too long"
// (same class as the claude --append-system-prompt overflow, #1240).
// `opencode run` with no positional prompt reads the prompt from stdin.
//
// `--format json` opts the headless path into opencode's JSON event stream so
// wuphf can see tool-use / tool-result / error events that opencode otherwise
// renders as TUI-styled stdout (or routes to stderr) and the previous
// bufio.Scanner-based consumer was blind to. See #313 (Finding 1).
func buildHeadlessOpencodeArgs(model string) []string {
	args := []string{"run", "--format", "json", "--pure", "--agent", "wuphf-headless"}
	if strings.TrimSpace(model) != "" {
		args = append(args, "--model", strings.TrimSpace(model))
	}
	return args
}

// buildHeadlessOpencodePrompt concatenates system and user text into a single
// positional argument, escaping literal <system>/</system> tokens inside user
// content so the wrapper cannot be closed from within.
func buildHeadlessOpencodePrompt(systemPrompt string, prompt string) string {
	var parts []string
	if s := strings.TrimSpace(systemPrompt); s != "" {
		parts = append(parts, "<system>\n"+escapeHeadlessOpencodeSystemWrapper(s)+"\n</system>")
	}
	if p := strings.TrimSpace(prompt); p != "" {
		parts = append(parts, escapeHeadlessOpencodeSystemWrapper(p))
	}
	return strings.Join(parts, "\n\n")
}

// escapeHeadlessOpencodeSystemWrapper inserts a zero-width space into literal
// <system>/</system> tokens inside user-provided content so the wrapper the
// prompt builder adds cannot be terminated or reopened from within.
func escapeHeadlessOpencodeSystemWrapper(s string) string {
	s = strings.ReplaceAll(s, "</system>", "</\u200bsystem>")
	s = strings.ReplaceAll(s, "<system>", "<\u200bsystem>")
	return s
}

// isOpencodeAuthError checks stderr detail for the shapes Opencode tends to
// emit when credentials are missing or invalid. Conservative — prefer false
// positives (don't nag) over nagging on every failure.
func isOpencodeAuthError(detail string) bool {
	d := strings.ToLower(strings.TrimSpace(detail))
	if d == "" {
		return false
	}
	return strings.Contains(d, "unauthorized") ||
		strings.Contains(d, "api key") ||
		strings.Contains(d, "authentication") ||
		strings.Contains(d, "invalid token") ||
		strings.Contains(d, "no api key")
}
