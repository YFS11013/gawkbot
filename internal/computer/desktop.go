package computer

import "strings"

// EnsureDesktopCommand is the idempotent revive script for a sandbox desktop
// whose process tree did not survive a stop/start. It runs as the desktop
// user (ExecShell) and is cheap when everything is healthy:
//
//   - relaunch the supervisor that owns X, VNC and noVNC,
//   - wait for the X socket,
//   - make sure the driver binary exists (the base Cua image ships it in the
//     venv; the first-run bootstrap installs the pinned wheel instead),
//   - start the driver daemon on the socket the MCP bridge dials.
//
// Paths come from CuaExecutable/CuaSocket so the script can never drift from
// what the inspector and the bridge actually use.
func EnsureDesktopCommand() string {
	dir := CuaSocket[:strings.LastIndex(CuaSocket, "/")]
	return strings.Join([]string{
		"if ! pgrep -x supervisord >/dev/null 2>&1 && [ -x /usr/bin/supervisord ] && [ -f /etc/supervisor/supervisord.conf ]; then",
		"  sudo -n /usr/bin/supervisord -c /etc/supervisor/supervisord.conf >/tmp/supervisord.log 2>&1 &",
		"fi",
		"for i in 1 2 3 4 5 6 7 8 9 10; do ls /tmp/.X11-unix/X* >/dev/null 2>&1 && break; sleep 0.3; done",
		"if [ ! -x " + CuaExecutable + " ]; then",
		`  src=$(ls /opt/venv/lib/python*/site-packages/cua_driver/bin/cua-driver 2>/dev/null | head -1)`,
		`  if [ -n "$src" ]; then`,
		"    sudo -n mkdir -p " + CuaExecutable[:strings.LastIndex(CuaExecutable, "/")] + " 2>/dev/null || true",
		`    sudo -n install -D -m 0755 "$src" ` + CuaExecutable + ` 2>/dev/null || true`,
		"  fi",
		"fi",
		"if [ -x " + CuaExecutable + " ]; then",
		"  mkdir -p " + dir,
		"  if ! " + CuaExecutable + " status --socket " + CuaSocket + " >/dev/null 2>&1; then",
		"    rm -f " + CuaSocket,
		`    display=${DISPLAY:-$(find /tmp/.X11-unix -maxdepth 1 -name "X*" -printf ":%f\n" 2>/dev/null | sed "s/:X/:/" | head -1)}`,
		"    display=${display:-:0}",
		`    nohup env HOME="$HOME" DISPLAY="$display" CUA_DRIVER_INSTALL_CHANNEL=python_package CUA_DRIVER_RS_TELEMETRY_ENABLED=0 ` + CuaExecutable + " serve --socket " + CuaSocket + " --permission-mode standard > /tmp/gawkbot-cua-driver.log 2>&1 &",
		"    for i in 1 2 3 4 5 6 7 8 9 10; do " + CuaExecutable + " status --socket " + CuaSocket + " >/dev/null 2>&1 && break; sleep 0.3; done",
		"  fi",
		"fi",
	}, "\n")
}
