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
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("EnsureDesktopCommand missing %q:\n%s", want, script)
		}
	}
	if strings.Contains(script, "/opt/gawkbot/run/cua.sock") {
		t.Fatalf("the revive script must dial CuaSocket, not a stale path:\n%s", script)
	}
	if len(script) > MaxCommandLength {
		t.Fatalf("revive script is %d chars, over the %d exec cap", len(script), MaxCommandLength)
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
