package computer

import "strings"

// EnsureDesktopCommand is the idempotent revive script for a sandbox desktop
// whose process tree did not survive a stop/start. It runs as the desktop
// user (ExecShell) and is cheap when everything is healthy:
//
//   - relaunch the supervisor that owns X, VNC and noVNC,
//   - wait for the X socket and resolve the display,
//   - make sure the driver binary exists (the base Cua image ships it in the
//     venv; the first-run bootstrap installs the pinned wheel instead),
//   - run the driver daemon under the supervisor so a crash is restarted,
//     falling back to a direct start when the config cannot be edited.
//
// Paths come from CuaExecutable/CuaSocket so the script can never drift from
// what the inspector and the MCP bridge actually use.
func EnsureDesktopCommand() string {
	dir := CuaSocket[:strings.LastIndex(CuaSocket, "/")]
	exeDir := CuaExecutable[:strings.LastIndex(CuaExecutable, "/")]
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
	return strings.Join([]string{
		"if ! pgrep -x supervisord >/dev/null 2>&1 && [ -x /usr/bin/supervisord ] && [ -f /etc/supervisor/supervisord.conf ]; then",
		"  sudo -n /usr/bin/supervisord -c /etc/supervisor/supervisord.conf >/tmp/supervisord.log 2>&1 &",
		"fi",
		"for i in 1 2 3 4 5 6 7 8 9 10; do ls /tmp/.X11-unix/X* >/dev/null 2>&1 && break; sleep 0.3; done",
		`display=${DISPLAY:-$(find /tmp/.X11-unix -maxdepth 1 -name "X*" -printf ":%f\n" 2>/dev/null | sed "s/:X/:/" | head -1)}`,
		"display=${display:-:0}",
		"if [ ! -x " + CuaExecutable + " ]; then",
		`  src=$(ls /opt/venv/lib/python*/site-packages/cua_driver/bin/cua-driver 2>/dev/null | head -1)`,
		`  if [ -n "$src" ]; then`,
		"    sudo -n mkdir -p " + exeDir + " 2>/dev/null || true",
		`    sudo -n install -D -m 0755 "$src" ` + CuaExecutable + ` 2>/dev/null || true`,
		"  fi",
		"fi",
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
		`      nohup env HOME="$HOME" DISPLAY="$display" CUA_DRIVER_INSTALL_CHANNEL=python_package CUA_DRIVER_RS_TELEMETRY_ENABLED=0 ` + CuaExecutable + " serve --socket " + CuaSocket + " --permission-mode standard > /tmp/gawkbot-cua-driver.log 2>&1 &",
		"    fi",
		"    for i in 1 2 3 4 5 6 7 8 9 10; do " + CuaExecutable + " status --socket " + CuaSocket + " >/dev/null 2>&1 && break; sleep 0.3; done",
		"  fi",
		"fi",
	}, "\n")
}
