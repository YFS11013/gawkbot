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
	if len(script) > MaxCommandLength {
		t.Fatalf("revive script is %d chars, over the %d exec cap", len(script), MaxCommandLength)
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
