package computer

import (
	"strings"
	"testing"
)

// TestEnsureDesktopCommandUsesBridgePaths pins the revive script to the same
// paths the inspector and the MCP bridge use. A future edit that hardcodes a
// different socket or binary silently breaks every sandbox turn.
func TestEnsureDesktopCommandUsesBridgePaths(t *testing.T) {
	script := EnsureDesktopCommand()
	for _, want := range []string{
		CuaExecutable + " status --socket " + CuaSocket,
		CuaExecutable + " serve --socket " + CuaSocket + " --permission-mode standard",
		"cua_driver/bin/cua-driver",
		"[program:cua-driver]",
		"supervisorctl reread",
		"supervisorctl update",
		// Wrong-version binaries must self-heal from the pinned wheel, not
		// just from the base image's stale venv copy.
		`"cua-driver ` + CuaDriverVersion + `"`,
		linuxWheels["x86_64"].URL,
		linuxWheels["x86_64"].SHA256,
		linuxWheels["aarch64"].URL,
		"sha256sum -c",
		"python3 -m zipfile -e",
		"pkill -x cua-driver",
		"mirrors.aliyun.com/pypi",
		"curl -fsSL -C -",
		"--speed-limit",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("EnsureDesktopCommand missing %q:\n%s", want, script)
		}
	}
	// pkill -f would match the ensure shell's own cmdline (it embeds the
	// daemon launch text) and kill the script mid-install on fresh
	// sandboxes — verified live 2026-12-13. Match by process name only.
	if strings.Contains(script, "pkill -f") {
		t.Fatalf("ensure script must not pkill -f (matches its own cmdline):\n%s", script)
	}
	// A redirect inside a double-quoted command substitution
	// ("$(... 2>/dev/null)") makes the one-shot msb exec host side fail
	// with a path error before the guest sees anything (verified live
	// 2026-12-13). Assign unquoted first, then compare the variable.
	if strings.Contains(script, `2>/dev/null)"`) {
		t.Fatalf("ensure script must not use 2>/dev/null inside a quoted substitution:\n%s", script)
	}
	// One-shot msb exec truncates multi-line scripts at the first
	// newline (verified live: broker exec of the multi-line ensure
	// returned 0.2s exit 0 having run only the first loop). The ensure
	// must be a single line, joined by joinShellStatements.
	if strings.Contains(script, "\n") {
		t.Fatalf("ensure script must be a single line (one-shot exec truncates at newline):\n%s", script)
	}
	if strings.Contains(script, "/opt/gawkbot/run/cua.sock") {
		t.Fatalf("the revive script must dial CuaSocket, not a stale path:\n%s", script)
	}
	// The joined whole may exceed the exec cap (it is never sent in one
	// exec — the broker sends EnsureDesktopParts); each part must fit.
	for i, part := range EnsureDesktopParts() {
		if len(part) > MaxCommandLength {
			t.Fatalf("revive part %d is %d chars, over the %d exec cap", i, len(part), MaxCommandLength)
		}
	}
}

func TestJoinShellStatements(t *testing.T) {
	got := joinShellStatements([]string{
		"for i in 1 2; do echo $i; done",
		"if [ -f x ]; then",
		"  echo yes",
		"else",
		"  echo no",
		"fi",
		"case $(uname -m) in",
		"x86_64) wu=a ;;",
		"*) wu=b ;;",
		"esac",
		"echo done",
		"sleep 1 &",
		"echo after",
	})
	want := "for i in 1 2; do echo $i; done; if [ -f x ]; then echo yes; else echo no; fi; case $(uname -m) in x86_64) wu=a ;; *) wu=b ;; esac; echo done; sleep 1 & echo after"
	if got != want {
		t.Fatalf("joinShellStatements:\n got %q\nwant %q", got, want)
	}
}

// The full ensure is ~3.9k chars, over the msb guest command channel's
// ~4k practical limit (verified live: 3598 chars runs, 3953 fails
// instantly). The broker must send it as two halves; each half stays
// well under the limit and the halves join back to the whole.
func TestEnsureDesktopPartsStayUnderExecLimit(t *testing.T) {
	parts := EnsureDesktopParts()
	if len(parts) != 2 {
		t.Fatalf("expected 2 ensure parts, got %d", len(parts))
	}
	for i, p := range parts {
		if strings.Contains(p, "\n") {
			t.Fatalf("part %d contains a newline (one-shot exec truncates)", i)
		}
		if len(p) > 3000 {
			t.Fatalf("part %d is %d chars, too close to the guest command limit", i, len(p))
		}
	}
	if joined := parts[0] + "; " + parts[1]; joined != EnsureDesktopCommand() {
		t.Fatal("parts joined with '; ' must equal EnsureDesktopCommand")
	}
	if !strings.Contains(parts[0], "pkill -x cua-driver") || !strings.Contains(parts[1], "serve --socket") {
		t.Fatal("install half must carry the pkill, daemon half the serve registration")
	}
}

// TestSupervisorLaunchCommand pins the detached launch: boot grace first,
// stale X sockets cleared, supervisord exec'd in the foreground (it
// daemonizes itself) as a runtime-owned job. It must never contain a
// sudoPROXY launch — PAM teardown kills those when the exec session ends.
func TestSupervisorLaunchCommand(t *testing.T) {
	script := SupervisorLaunchCommand()
	for _, want := range []string{
		"sleep 5",
		"pgrep -x supervisord",
		"rm -f /tmp/.X11-unix/X*",
		"exec /usr/bin/supervisord -c /etc/supervisor/supervisord.conf",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("SupervisorLaunchCommand missing %q:\n%s", want, script)
		}
	}
	if strings.Contains(script, "sudo") {
		t.Fatalf("launch must run directly as root, not via sudo (PAM teardown kills it):\n%s", script)
	}
	// A multi-line detached job is truncated at the first newline by the
	// msb job submission path (verified live via `msb jobs`: only the
	// first line reaches the guest), so supervisord would never exec
	// while the submission still reports success.
	if strings.Contains(script, "\n") {
		t.Fatalf("launch command must be a single line (detached jobs truncate at newline):\n%s", script)
	}
}
