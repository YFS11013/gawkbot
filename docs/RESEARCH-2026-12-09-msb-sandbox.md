# microsandbox 作为 computer 沙箱后端的可行性(spike)

> 2026-12-09,Windows 11 专业版 / i5-14500(14 核)/ 31.7 GB,WHP 已启用(Hyper-V + WSL2 在跑)。
> 本文只记录**实测过的事实**。外部项目的功能描述来自其 README,标注为"文档所述"。

## 1. 问题

`internal/computer` 目前用 Docker / Podman / Apple container 跑每个 bot 的 Cua Linux 桌面(共享内核容器)。
问题是:能不能换成 microVM 硬件隔离,同时不改变 MCP "computer" 接口?

## 2. 结论

**可行。** `internal/computer` 已加 msb 后端(见 §7),并在一台 Windows 机器上端到端验证:
Cua XFCE 桌面在 microVM 里运行、noVNC 可访问、截图可取、MCP bridge(含真实 `gawkbot computer-mcp msb`)
双向收发正常。

## 3. 环境与工具链

| 项 | 事实 |
|---|---|
| msb | 0.8.4,`npm i -g microsandbox` 经 npmmirror 6 秒装完 |
| 平台支持 | 文档所述:Linux(KVM)、macOS(Apple Silicon)、Windows(WHP) |
| npm 二进制 | 以可选依赖分发(`@superradcompany/microsandbox-win32-x64-msvc`),不是装完再下载 |
| 虚拟化前提 | 本机 `HyperVisorPresent=True`,`WinHvPlatform.dll` 存在,`hvhost`/`vmcompute` 运行中 ⇒ 无需重启 |

## 4. 资源占用(实测)

- `msb create` 全程 **620 ms**(含 CLI 开销)。
- 空闲 alpine 沙箱:**60 MiB / 512 MiB 配额**,CPU 0.02 核。
- 内存配额是**上限**:guest 内存按需提交,未触碰的页不占物理内存。
- **没有 balloon 回收**:guest 内进程退出后,宿主侧占用保持高水位,**只有停止/销毁沙箱才整体归还**。
  缓解:按负载设配额(shell 任务 256–512 MB,桌面 2–4 GB)、短生命周期、用完即销毁。
- Cua 桌面沙箱实测配 2 GB / 2 CPU 可正常跑。

## 5. 镜像获取(Docker Hub 在国内的现状)

这是整次 spike 最费时的部分。直达 `docker.io` 的 manifest 返回 200,但 1.3 GB 拉取极慢;各镜像站逐一实测:

| 源 | 结果 |
|---|---|
| docker.m.daocloud.io | 该镜像不在白名单 |
| docker.1ms.run | 上游限流,速度波动(曾跑满 5 分钟无错误) |
| hub.rat.dev | Not authorized |
| docker.1panel.live | 403 only support mainland China |
| docker.xuanyuan.me | 免费入口拒绝,提示专业版 |
| dockerpull.org / unsee / rainbond / kejilion / 5t5 | 超时 / SSL 失败 / 525 |

其他尝试与结果:
- `crane pull` 经 Clash(7890):100–340 KB/s,但 HTTP/2 `stream INTERNAL_ERROR` / `unexpected EOF` 在 60–300 MB 处反复断流,**每次从零重来**。
- `msb pull` 按层缓存、可续传,但直连约 50 KB/s,经代理 token 换发被拒。

**最终方案**:`aria2c -c`(字节级断点续传)+ 每 blob 刷新 token + 组装 docker archive + `msb load`。
脚本在 `%TEMP%\oci-fetch.ps1`(临时,未入库);压缩层合计约 450 MB,导入为 `trycua/xfce-cua:local`。
先用 alpine 验证了整条链路(下载 → 组 tar → `msb load` → 运行),再拉 Cua 镜像。

## 6. Cua 桌面与 MCP 验证

- 沙箱内 supervisord、VNC server、noVNC(6901) 均 RUNNING;宿主 127.0.0.1:18083 映射到 6901,
  `GET /vnc.html` 返回 200(15 KB)。
- 沙箱内截图(`scrot` / `import` / `ffmpeg` 回退链)成功,PNG 26 KB 取出并解码。
- MCP 传输:`msb exec -q`(字节级双向 stdio,无 PTY,适合 JSON-RPC 行帧)。
  - 裸 driver:`initialize` → `tools/list` → `tools/call get_accessibility_tree`(返回沙箱内真实进程/窗口数据)。
  - 产品路径:`gawkbot computer-mcp msb cuatest /run/user/1000/gawkbot-cua.sock` 的 `initialize` 与 `tools/list` 均成功。
- **Driver 版本差距**:基础镜像自带 0.12.4,项目钉 0.20.0。在 microVM 内按 `image.go` 的固定 wheel
  URL + SHA256 下载校验、`pip install --no-deps` 装入 `/opt/venv`、把真实二进制
  `install -D -m 0755` 到 `/usr/local/libexec/gawkbot/cua-driver`,重启 daemon 后验证 0.20.0 可用。
  **坑**:`/opt/venv/bin/cua-driver` 是 wrapper 脚本,启动时会 chmod 真实二进制,非属主用户会
  `PermissionError`;必须运行复制出来的二进制本身。

## 7. 代码改动(未提交)

`internal/computer` 的 msb 后端,全部走既有 `Runner` 接缝,不改 MCP 接口:

| 位置 | 改动 |
|---|---|
| `runtime.go` | `RuntimeMsb`,检测 `msb --version`(无守护进程),Windows 安装提示 |
| `image.go` | `runtimeImage(rt)`:msb 没有 build 步骤,直接拉固定上游镜像;`PrepareImage` 对 msb 只 pull |
| `lifecycle.go` | 固定回环端口(msb 不支持临时端口)、`--mount-dir` 带 uid/gid、`-m/-c/-H/-e/-p` 参数;`stop` 不带 `-t` |
| `status.go` | `msb inspect --format json` 解析(回环端口、唯一工作区挂载、标签、资源/单租户档案);exec 语法改为 `--` 分隔;交互式 bridge 用 `-q` |
| `screenshot.go` / `exec.go` | exec 读回与 console 命令的 msb 语法 |
| `microsandbox_test.go` | 7 个新测试(检测、run 参数、inspect 解析及不安全形状、exec 语法、image digest) |

`go test ./internal/computer/` 全绿,`go vet ./...` 干净。

## 8. 未做 / 下一步

- 镜像拉取脚本是否入库(建议放进 `scripts/` 或作为 msb 的 fetch helper)。
- 沙箱 `cuatest` 按要求保留,占约 2 GB。

## 9. 来源

- 本机实测命令与日志(msb 0.8.4、crane、aria2c)。
- microsandbox README / docs(docs.microsandbox.dev):平台支持、隔离模型、镜像工作流。
- 国内镜像源现状:多篇 2026 年的公开实测文章(公共源大面积失效,与本次逐源实测一致)。

## 10. 产品级验证(2026-12-10)

隔离办公室(broker `:7910` / web `:7911`,`~/.wuphf-spaces/msbjourney`)端到端跑通:
bot 回合调用 `computer_*` 工具操作沙箱桌面(`POST /computer/cos/screenshot` 与
`computer_list_apps`/`list_windows`/`launch_app`/`type_text` 均有日志证据)。
踩坑与修复:

- **opencode runner 从不挂载 computer**:只有 Claude/Codex 接了 mount。
  补齐 `mountComputerForTurn` + prompt hint + `mcp.computer` 配置合并 +
  `computer_*` 权限(`headless_opencode.go`、`headless_opencode_mcp.go`、
  `launcher_computer.go:opencodeEntry`);提交 `5fffcad`。
- **`msb exec` 交互式 MCP 必须加 `--stream --no-tty`**:默认模式先吃完
  stdin 才执行命令,opencode 的 MCP 握手 30s 超时;
  `opencode mcp list` 由 failed 变 connected(`status.go:CuaExecArgs`)。
- **沙箱 stop/start 丢进程**:文件系统保留,supervisord/X/driver 全死。
  `provision()` 对 msb 目标先跑幂等 `EnsureDesktopCommand`
  (`internal/computer/desktop.go`)再探就绪;路径统一用
  `CuaExecutable`/`CuaSocket`,注意 box 云端用的是 `/opt/gawkbot/*` 路径,
  两者混用会让探针永远失败(提交 `348d268`)。
- **driver 版本固定 0.20.0**:基础镜像自带 0.12.4,探针会拒绝。
  离线安装路径:宿主机下载 wheel(URL/SHA256 见 `image.go`),放入沙箱
  workspace 挂载点,解压后把二进制装到 `CuaExecutable`。
- **daemon 交给 supervisor 托管最稳**:该镜像 `supervisord.conf` 无
  `include`,`conf.d/` 被忽略(`reread` 显示 No config updates),必须把
  `[program:cua-driver]` 追加到主 conf;program 命令须先 `rm -f` socket,
  否则 kill -9 后重启因残留 socket 进入 BACKOFF。
- **并发回合抢租约**:同一 bot 约 60s 后会再被唤醒一个回合,先跑的回合
  持有 90s TTL 租约(poller 持续 Touch),后到的回合 mount 失败、裸跑并
  把任务误标 blocked。缓解:挂载时带上限等待重试(`ClaimWait`)。
- **多行 `-lc` 脚本在 detached 与 one-shot 两种 exec 路径上都被截断在第一个换行**(2026-12-13 实测):`msb jobs <sb> -a --format json`
  显示 broker 提交的 detached 任务 command 只剩首行(如 `["sh","-lc","sleep 5"]`),
  one-shot exec 同样只跑首行——全部 exit 0 静默「成功」。凡经 msb exec
  发送的脚本必须单行(分号拼接):`SupervisorLaunchCommand`、
  `EnsureDesktopCommand`(经 `joinShellStatements` 拼接)均已单行化并有
  单测钉死无换行。排查同类假成功先看 `msb jobs` 的 command 数组,不要只看提交返回值。
- **ensure 脚本内的 `pkill -f` 会杀掉自己**:脚本命令行里嵌着 daemon 启动文本
  (`cua-driver serve --socket ...`),`-f` 模式连 ensure shell 一起匹配,安装段之后
  的代码(program 注册/拉起 daemon)永远执行不到。按进程名 `pkill -x cua-driver`
  匹配 comm。教训:已装好 pinned 版本的沙箱走快路径,永远测不到安装分支——
  回归必须用降级 binary 的真沙箱走全路径(2026-12-13 forex-watch 实测)。
- **`supervisorctl ping` 在该镜像不存在**(`Unknown syntax: ping`,rc=1):
  探针用 `supervisorctl status`,以 exit 0 或输出含 RUNNING 判就绪
  (status 对单个程序非 RUNNING 时本身非零退出,不能单看 rc)。
- **`execShellAs` 把 guest 非零退出吞成 `(result, nil)`**:只看 err 的调用方
  看不见脚本失败。ensure 类调用必须同时查 `result.ExitCode` 并落日志(`ensureDesktop`)。
- **双引号命令替换里的重定向会让 one-shot exec 在 host 侧直接失败**(2026-12-13
  二分实测):`"$(stat -c%s "$wp" 2>/dev/null)"` 这类写法在 guest 执行前就被
  msb host 以「系统找不到指定的路径」拒绝;无引号的 `$(... 2>/dev/null)` 和无重定向的
  `"$(...)"` 都正常。**2026-12-15 续查根因更正**:拒绝并非 guest/msb daemon,
  而是 broker 把 `msb` 解析到了 npm 的 `.cmd` shim、经 cmd.exe 传参时换行与引号
  一起被误解析(直连真 `msb.exe` 及 `LookPath` 改优先 `.exe` 后该写法均正常);
  写脚本仍建议先无引号赋值给变量、再比较变量(对其余 shim 路径防御)。另:ensure
  全文曾达 4098 字符、超过 `execShellAs` 的 4000 字符命令上限(`MaxCommandLength`),
  故拆两段分别 exec(`EnsureDesktopParts`:安装段/注册段各 ~2k)。
- **wheel 下载走镜像优先+真断点续传**(2026-12-13):PyPI 官方源在沙箱内实测
  ~408KB/s(26MB 需 ~64s,午后更慢且可能吃光 ensure 的 4 分钟预算后从零重下),
  Aliyun 镜像同路径 ~3.7MB/s;pinned SHA256 保证任一来源的完整性。下载段先
  Aliyun 后官方,`curl -C -` 续传(半成品跨镜像、跨 ensure 轮次保留,仅完整但
  校验失败才删),`--speed-time/--speed-limit` 让停滞的源快速熔断,不再让脚本
  死在下载一步、连 venv 垫底安装都执行不到。清华源同路径实测 404(2026-12-13),已排除。
- **冷恢复现状**(2026-12-13,提交 `ecd9425`+`0f0385f`):detached 单行 launch 拉
  supervisord → `waitSupervisor` 以 status 探针等 ≤60s → ensure(单行) →
  `waitReadyWithEnsure` 可重试失败再 ensure 一次并续租;双办公室各 3 冷周期验证通过。

遗留:`scripts/oci-fetch.ps1` 是否入库;`cuatest` 沙箱回收;broker 后台
进程须 detached 启动(禁止重定向到文件,stdio 句柄继承会挂死前台)。

## 11. 常用操作(排障速查)

隔离验证办公室(broker `:7910` / web `:7911`):

```powershell
$env:WUPHF_RUNTIME_HOME = "$env:USERPROFILE\.wuphf-spaces\msbjourney"
$env:WUPHF_OPENCODE_MODEL = 'opencode-go/subq-savant-1.4-free'
$env:WUPHF_HEADLESS_MODEL_FALLBACK = 'opencode-go/iceman-contributor-free'
$env:PATH = '<msb.exe 所在目录>;' + $env:PATH   # 含 @superradcompany\microsandbox-win32-x64-msvc\bin
Start-Process -FilePath "$env:TEMP\wuphf-msb.exe" -ArgumentList '--broker-port 7910 --web-port 7911 --no-open' -WindowStyle Hidden
$tok = (Get-Content "$env:TEMP\wuphf-broker-token-7910" -Raw).Trim()
```

- 桌面 viewer:`'http://127.0.0.1:7911' + (Invoke-RestMethod -Uri 'http://127.0.0.1:7910/computer/cos' -Headers @{ Authorization = "Bearer $tok" }).viewer_url`
  —— viewer 挂在 **7911** 不是 7910(7910 上是 404);`GET /computer/cos` 在浏览器里打开是
  `{"error":"unauthorized"}` 属正常(API 需 Bearer)。
- 沙箱状态:`msb list` / `msb inspect <name> --format json`(完整配置,注意输出里有明文 env)。
- 进沙箱:`msb exec -q <name> -- bash -lc '<cmd>'`;driver 状态:
  `su -s /bin/bash cua -c "/usr/local/libexec/gawkbot/cua-driver status --socket /run/user/1000/gawkbot-cua.sock"`。
- MCP 是否连通:`$env:OPENCODE_CONFIG=<bot 配置>; opencode mcp list`(failed + Operation timed out = exec 没用 `--stream`)。
- 回合证据:bot 日志 `~/.wuphf/logs/headless-codex-<slug>.log`,挂载失败看
  `headless-claude-<slug>.log` 的 `computer:` 行,工具调用看 opencode 日志的
  `permission=computer_*`。
- 离线装 driver 0.20.0:宿主机 curl wheel(见 `image.go` URL)→ 沙箱 workspace
  挂载目录 → `python3 -m zipfile -e` 解压 → `install -D -m 0755` 到 `CuaExecutable`;
  daemon 交 supervisor:`[program:cua-driver]` 追加进主 `supervisord.conf` 后
  `supervisorctl reread && supervisorctl update`(该镜像无 include,conf.d 无效)。
  下载优先走 Aliyun 同路径镜像(`https://mirrors.aliyun.com/pypi/packages/...`,
  与官方同一文件、同一 SHA256),`curl -C -` 续传;官方源约 408KB/s 仅作兜底。
- detached 任务实际收到了什么:`msb jobs <name> -a --format json`
  (看 command 数组与 state;`lost` = 沙箱重启时在飞的任务)。
- supervisor 就绪探针:`supervisorctl status`(该镜像无 `ping` 子命令;
  输出含 RUNNING 即 supervisorctl 可达,单个程序非零退出不代表不可达)。
