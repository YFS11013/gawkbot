package computer

import (
	"strconv"
	"strings"
)

// EnsureDesktopCommand is the idempotent revive script for a sandbox desktop
// whose process tree did not survive a stop/start. It runs as the desktop
// user (ExecShell) and is cheap when everything is healthy:
//
//   - relaunch the supervisor that owns X, VNC and noVNC,
//   - wait for the X socket and resolve the display,
//   - make sure the pinned driver binary is installed: a fresh sandbox only
//     ships the base image's older driver in the venv, so a missing or
//     wrong-version binary downloads the pinned wheel (resumable, SHA-256
//     verified), falling back to the venv copy only if the download fails,
//   - run the driver daemon under the supervisor so a crash is restarted,
//     falling back to a direct start when the config cannot be edited.
//
// Paths come from CuaExecutable/CuaSocket so the script can never drift from
// what the inspector and the MCP bridge actually use.
// SupervisorLaunchCommand relaunches the desktop supervisor when a resumed
// sandbox lost it. It runs as a DETACHED msb exec job (see ensureDesktop):
// a plain exec-session launch dies with the session even under setsid/sudo
// (verified live), while a runtime-owned job survives. The 5s grace lets a
// cold-resume guest init settle first — launching into that window gets
// swept away when init completes, and msb start never reruns the entrypoint.
//
// The command MUST be a single line. Verified live via `msb jobs`: a
// detached job submitted with a multi-line -lc script is truncated at
// the first newline (only "sleep 5" reaches the guest), so the
// supervisord exec never runs while the submission still exits 0. The
// interactive exec path does not truncate, which is why the multi-line
// EnsureDesktopCommand is fine there but this one is not.
func SupervisorLaunchCommand() string {
	return "sleep 5; pgrep -x supervisord >/dev/null 2>&1 && exit 0; " +
		"[ -x /usr/bin/supervisord ] && [ -f /etc/supervisor/supervisord.conf ] || exit 0; " +
		"rm -f /tmp/.X11-unix/X*; " +
		"exec /usr/bin/supervisord -c /etc/supervisor/supervisord.conf"
}

// joinShellStatements joins script lines into a single line. Multi-line
// scripts sent through the one-shot (non-stream) msb exec path are
// truncated at the first newline — verified live 2026-12-13: the broker
// exec of this ensure script returned exit 0 in 0.2s having run only
// the first loop — so the ensure must be one line like the supervisor
// launch. Statement separators: a newline after then/do/else/in or
// after a case `;;` becomes a space; every other line boundary becomes
// "; ". A stray "; " after then/do/else/;; would be a syntax error.
func joinShellStatements(lines []string) string {
	var b strings.Builder
	prev := ""
	for _, ln := range lines {
		s := strings.TrimSpace(ln)
		if s == "" {
			continue
		}
		if prev != "" {
			if strings.HasSuffix(prev, "then") || strings.HasSuffix(prev, "do") ||
				strings.HasSuffix(prev, "else") || strings.HasSuffix(prev, " in") ||
				strings.HasSuffix(prev, ";;") || strings.HasSuffix(prev, "&") {
				b.WriteString(" ")
			} else {
				b.WriteString("; ")
			}
		}
		b.WriteString(s)
		prev = s
	}
	return b.String()
}

func EnsureDesktopCommand() string {
	return EnsureInstallCommand() + "; " + EnsureDaemonCommand()
}

// EnsureDesktopParts splits the ensure into the driver-install half and
// the daemon-register/start half. The broker runs them as two execs:
// the full single-line script is ~3.9k chars and hits the msb guest
// command channel's ~4k limit (3598 chars runs, 3953 fails instantly
// with a host-side path error — verified live 2026-12-13), while each
// half is ~2k and safely under it. EnsureDesktopCommand remains the
// joined whole for inspection/tests; no caller sends it in one exec.
func EnsureDesktopParts() []string {
	return []string{EnsureInstallCommand(), EnsureDaemonCommand()}
}

func EnsureInstallCommand() string {
	return joinShellStatements([]string{
		// Require the X server process too: a stale socket file alone is not
		// readiness (it survives across stop/start in /tmp).
		"for i in $(seq 20); do ls /tmp/.X11-unix/X* >/dev/null 2>&1 && pgrep -x Xtigervnc >/dev/null 2>&1 && break; sleep 0.5; done",
		`display=${DISPLAY:-$(find /tmp/.X11-unix -maxdepth 1 -name "X*" -printf ":%f\n" 2>/dev/null | sed "s/:X/:/" | head -1)}`,
		"display=${display:-:0}",
		// Fresh sandboxes ship only the base image's older driver in the venv;
		// the probe pins CuaDriverVersion, so a missing OR wrong-version
		// binary triggers a resumable download of the pinned wheel (SHA-256
		// verified) instead of copying the stale venv binary. Healthy-path
		// cost is one --version call. Download order: Aliyun PyPI mirror
		// first (measured ~9x the official host's throughput from inside
		// the sandbox, 2026-12-13), official as fallback; the pinned
		// size+SHA-256 verify either source. Resume is real: a partial
		// wheel is kept across mirrors and across ensure rounds (only a
		// complete-but-corrupt file is deleted), and a stalled source is
		// abandoned by curl's speed guard instead of eating the whole
		// ensure budget before the venv fallback can run.
		`have=$("` + CuaExecutable + `" --version 2>/dev/null)`,
		`if [ "$have" != "cua-driver ` + CuaDriverVersion + `" ]; then`,
		`  case $(uname -m) in`,
		`    x86_64) wu='` + linuxWheels["x86_64"].URL + `'; ws='` + linuxWheels["x86_64"].SHA256 + `'; wz=` + strconv.FormatInt(linuxWheels["x86_64"].Size, 10) + `; wp='/tmp/cw.whl' ;;`,
		`    aarch64|arm64) wu='` + linuxWheels["aarch64"].URL + `'; ws='` + linuxWheels["aarch64"].SHA256 + `'; wz=` + strconv.FormatInt(linuxWheels["aarch64"].Size, 10) + `; wp='/tmp/cwa.whl' ;;`,
		`    *) wu='' ;;`,
		`  esac`,
		`  co='--speed-time 20 --speed-limit 10240 --retry 2'; wm=$(printf %s "$wu" | sed 's|files.pythonhosted.org|mirrors.aliyun.com/pypi|')`,
		`  ok=''; [ -f "$wp" ] && [ "$(stat -c%s "$wp")" = "$wz" ] && echo "$ws  $wp" | sha256sum -c - >/dev/null 2>&1 && ok=1`,
		`  if [ -z "$ok" ] && [ -n "$wu" ]; then`,
		`    for url in "$wm" "$wu"; do`,
		`      curl -fsSL -C - $co -o "$wp" "$url" >/dev/null 2>&1 || curl -fsSL $co -o "$wp" "$url" >/dev/null 2>&1 || continue`,
		// NOTE: never put a redirect inside a double-quoted command
		// substitution ("$(... 2>/dev/null)") — the one-shot msb exec
		// host side rejects it with a path error (verified live
		// 2026-12-13). Assign unquoted first, then compare.
		`      sz=$(stat -c%s "$wp" 2>/dev/null); if [ "$sz" = "$wz" ] && echo "$ws  $wp" | sha256sum -c - >/dev/null 2>&1; then ok=1; break; fi`,
		`      [ "$sz" = "$wz" ] && rm -f "$wp"`,
		`    done`,
		`  fi`,
		`  if [ -n "$ok" ]; then`,
		`    d=$(mktemp -d /tmp/cw.XXXXXX); python3 -m zipfile -e "$wp" "$d"`,
		`    if [ -f "$d"/cua_driver/bin/cua-driver ]; then`,
		`      sudo -n install -D -m 0755 "$d"/cua_driver/bin/cua-driver ` + CuaExecutable + ` 2>/dev/null || install -D -m 0755 "$d"/cua_driver/bin/cua-driver ` + CuaExecutable + ` 2>/dev/null || true`,
		// pkill by exact process name, never -f: the ensure shell's own
		// cmdline embeds the daemon launch text ("cua-driver serve
		// --socket ..." in the program definition below), so a -f pattern
		// matches and kills the ensure script itself mid-run — verified
		// live (script dies at the pkill line, program never registers,
		// fresh sandboxes never get a driver). -x matches comm only.
		`      pkill -x cua-driver 2>/dev/null; sleep 2; installed=1`,
		`    fi`,
		`  fi`,
		`  if [ -z "$installed" ] && [ ! -x ` + CuaExecutable + ` ]; then`,
		`    src=$(ls /opt/venv/lib/python*/site-packages/cua_driver/bin/cua-driver 2>/dev/null|head -1);[ -n "$src" ]&&sudo -n install -D -m 0755 "$src" ` + CuaExecutable + ` 2>/dev/null;true`,
		`  fi`,
		`fi`,
	})
}

func EnsureDaemonCommand() string {
	dir := CuaSocket[:strings.LastIndex(CuaSocket, "/")]
	program := strings.Join([]string{
		`[program:cua-driver]`,
		`user=cua`,
		`environment=HOME="/home/cua",DISPLAY="%s",DBUS_SESSION_BUS_ADDRESS="unix:path=` + dir + `/bus",CUA_DRIVER_INSTALL_CHANNEL="python_package",CUA_DRIVER_RS_TELEMETRY_ENABLED="0"`,
		`command=/bin/bash -c "rm -f ` + CuaSocket + `; exec ` + CuaExecutable + ` serve --socket ` + CuaSocket + ` --permission-mode standard"`,
		`autostart=true`,
		`autorestart=true`,
		`redirect_stderr=true`,
		`stdout_logfile=/tmp/gawkbot-cua-driver.log`,
	}, `\n`)
	return joinShellStatements([]string{
		`display=${DISPLAY:-$(find /tmp/.X11-unix -maxdepth 1 -name "X*" -printf ":%f\n" 2>/dev/null | sed "s/:X/:/" | head -1)}`,
		"display=${display:-:0}",
		"if [ -x " + CuaExecutable + " ]; then",
		"  mkdir -p " + dir,
		"  if ! " + CuaExecutable + " status --socket " + CuaSocket + " >/dev/null 2>&1; then",
		"    conf=/etc/supervisor/supervisord.conf",
		`    if [ -f "$conf" ]; then`,
		`      if ! grep -q '^\[program:cua-driver\]' "$conf" 2>/dev/null; then`,
		`        printf '` + program + `\n' "$display" | sudo -n tee -a "$conf" >/dev/null 2>&1 && sudo -n supervisorctl reread >/dev/null 2>&1 && sudo -n supervisorctl update >/dev/null 2>&1`,
		`      else`,
		`        sudo -n supervisorctl restart cua-driver >/dev/null 2>&1`,
		`      fi`,
		`    fi`,
		"    if ! " + CuaExecutable + " status --socket " + CuaSocket + " >/dev/null 2>&1; then",
		"      rm -f " + CuaSocket,
		`      setsid nohup env HOME="$HOME" DISPLAY="$display" CUA_DRIVER_INSTALL_CHANNEL=python_package CUA_DRIVER_RS_TELEMETRY_ENABLED=0 ` + CuaExecutable + " serve --socket " + CuaSocket + " --permission-mode standard > /tmp/gawkbot-cua-driver.log 2>&1 </dev/null &",
		"    fi",
		"    for i in $(seq 20); do " + CuaExecutable + " status --socket " + CuaSocket + " >/dev/null 2>&1 && break; sleep 0.5; done",
		"  fi",
		"fi",
	})
}
