# 交接单 — computer / msb 沙箱落地与验证(2026-12-10)

> 给接手者(含未来的 agent 会话):目标、已完成、怎么验证、还剩什么、坑在哪。
> 排障细节看 `docs/RESEARCH-2026-12-09-msb-sandbox.md` §10–§11;路由见
> `docs/agents/INSTRUCTIONS.md`「先读哪份」表。

## 一句话结论

`internal/computer` 已新增 microsandbox(msb)运行时后端,并在隔离办公室
(`~/.wuphf-spaces/msbjourney`,broker `:7910` / web `:7911`)端到端验证:
bot 的真实回合能挂载沙箱桌面、调用 `computer_*` 工具截图/输入,产品级
provision 能从零拉起桌面到 `state=ready`。

## 已完成(本轮提交,分支 `office-fixes`)

| 提交 | 内容 |
|---|---|
| `be38d27` | msb 运行时后端(detect/run/inspect/exec 语法、固定回环端口、工作区挂载) |
| `5fffcad` | opencode runner 接入 computer MCP(mount + prompt hint + `mcp.computer` + `computer_*` 权限);交互式 `msb exec` 加 `--stream --no-tty` |
| `348d268` | provision 前跑幂等 `EnsureDesktopCommand` 自愈桌面(supervisor/X/driver) |
| (本批) | driver daemon 交 supervisor 托管;桌面租约 `ClaimWait` 有界等待;文档沉淀 |

## 怎么验证(5 分钟)

```powershell
$env:WUPHF_RUNTIME_HOME = "$env:USERPROFILE\.wuphf-spaces\msbjourney"
$env:WUPHF_OPENCODE_MODEL = 'opencode-go/subq-savant-1.4-free'
$env:WUPHF_HEADLESS_MODEL_FALLBACK = 'opencode-go/iceman-contributor-free'
$env:PATH = '<msb.exe 目录>;' + $env:PATH   # @superradcompany\microsandbox-win32-x64-msvc\bin
Start-Process -FilePath "$env:TEMP\wuphf-msb.exe" -ArgumentList '--broker-port 7910 --web-port 7911 --no-open' -WindowStyle Hidden
$tok = (Get-Content "$env:TEMP\wuphf-broker-token-7910" -Raw).Trim()
# 桌面就绪?
(Invoke-RestMethod -Uri 'http://127.0.0.1:7910/computer/cos' -Headers @{ Authorization = "Bearer $tok" }).state   # 期望 ready
# MCP 连通?
$env:OPENCODE_CONFIG = "$env:USERPROFILE\.wuphf-spaces\msbjourney\.config\opencode\opencode.cos.json"; opencode mcp list   # 期望 computer connected
```

桌面 viewer:`'http://127.0.0.1:7911' + viewer_url`(在 7911 不是 7910;链接有时效)。
浏览器直开 `7910/computer/cos` 显示 `unauthorized` 是正常的(API 需 Bearer)。

## 已知坑(详见研究文档 §10)

1. `msb exec` 交互模式必须 `--stream --no-tty`,否则 MCP 握手超时。
2. 沙箱 stop/start 丢全部进程(文件系统保留),靠 `EnsureDesktopCommand` 自愈;
   路径必须用 `CuaExecutable`/`CuaSocket`,box 云端的 `/opt/gawkbot/*` 不能混用。
3. 基础镜像 driver 是 0.12.4,产品固定 0.20.0:离线 wheel 安装路径见 §11。
4. 镜像 `supervisord.conf` 无 include,`conf.d` 无效;`[program:cua-driver]`
   须追加进主 conf 且命令先 `rm -f` socket,否则重启进 BACKOFF。
5. 镜像拉取在本机网络不稳,用 `scripts/oci-fetch.ps1`(aria2 断点续传 + `msb load`)。
6. 后台进程一律 detached 启动(`Start-Process -WindowStyle Hidden` /
   `UseShellExecute=$true`),禁止重定向到文件——stdio 继承会挂死前台。
7. broker token 在 `%TEMP%\wuphf-broker-token-7910`;**永不打印密钥类配置值**。

## 未了事项

- [x] 同 bot 并发回合抢桌面租约:**已根治(调度层)**。有电脑的 bot 在
      `laneForTurn` 一律走默认 lane 串行(`computerEnabledCached` 只读缓存,
      显式 sandbox/cloud 必串行,auto 看最近一次 runtime 探测)。没电脑的 bot
      仍按任务并行,不受影响。`ClaimWait` 保留兜底探测窗口的瞬时重叠。
      临时手段仍在:`POST /tasks/{id}/resume` 可把误标 blocked 的任务拉回 running。
- [ ] `cuatest` 测试沙箱已在本轮销毁(见提交记录);如需复现:`msb run -d --name cuatest -m 2048M -c 2 -p 127.0.0.1:18083:6901 -e VNC_PW=pw trycua/xfce-cua:local`。
- [ ] 正式办公室数据空间是否启用 msb 后端未定;本轮只在隔离空间验证。

## 夜班 v1 实跑(2026-12-11,技术雷达)

双 bot 管线首次完整跑通(隔离办公室):cos 搜集(MSBJO-142)、系统自动审阅
(MSBJO-198)、skeptic 复审(MSBJO-213)。

- **产物**:wiki `team/research/tech-radar-2026-12-11.md`(cos 搜集段 + skeptic
  round-2 裁决段);沙箱证据 `~/workspace/tech-radar/{agy-fast,PiBot,EVIDENCE.txt}`。
- **裁决摘要**:agy-fast 与 PiBot 均判「真实实现 GREEN」;关键声明 YELLOW
  (agy-fast 的 -34%/-31%/-40% 需自有 transcript 复跑;PiBot 的 no-telemetry
  需抓包核验)。skeptic 抓出 cos 引用的 PiBot「约 6,398 文件」与沙箱实测
  **1,285 文件**矛盾(D1–D8 对账表在 wiki 页内)。
- **沙箱镜像没有 git**:bot 在 GUI 终端 clone 全部失败(0 字节证据文件)。已在沙箱内
  `apt-get install git`(2.39.5,文件系统持久化)。可靠取证路径是宿主机直连
  `msb exec` 跑命令;bot 逐字打 GUI 终端在慢模型下不可靠,只能作演示/兜底。
- **三道人审关卡每轮必现**,轮询时必须同时查 `GET /tasks/inbox?channel=` 的
  `decisionRequired` 和 `GET /requests?channel=` 的 pending:
  计划批准 `POST /tasks/{id}/decision {action:approve, created_by:human}`;
  采访答复 `POST /interview/answer {choice_id:answer_directly, custom_text}`;
  wiki promote `POST /interview/answer {id:<request-id>, choice_id:approve}`。
- **wiki promote 不支持追加到已存在页面**("target already exists")。裁决类产物
  先落 `agents/<slug>/notebook/*.md`,合并进既有研究页需宿主机手动追加(保留来源标注)。
- [x] 每周夜班 routine 已建(隔离办公室):slug `tech-radar-weekly`,
      `kind=agent_routine`、`target_type=agent`、`target_id=cos`、
      `schedule_expr="0 9 * * 1"`(周一 09:00 UTC)。payload 是自包含岗位提示词
      (定候选→沙箱取证→按固定格式写 wiki→频道摘要)。手动触发对 agent 类只记
      `triggered` 不立即到期,验证时用一次性 job(`next_run=now` 创建即到期,
      watchdog 约 20s 一 tick)派发——已验证可派发为任务并由 cos 回单(MSBJO-240,
      测试 job 已停用)。注意:真实周跑的取数仍需外部喂入或 bot 自行从公开源取
      并标注来源,bots 的 webfetch 是禁用的。
      **首跑实录(2026-12-11,一次性 job tech-radar-run1 → MSBJO-307)**:
      cos 在沙箱内自己 clone 了 freehand/sculta 并留取证,但单回合 10 分钟预算
      两次耗尽在浏览器核查上,wiki 段由操作员从沙箱证据合并;第三回合 resume 后
      cos 自行提交并通过验证。skeptic 复审(MSBJO-324)抓出多项口径问题
      (D1–D8,含 Rust 项目数 py/ts/js 无意义、6-crate vs 8-crate),
      裁决页经 promote 落盘为 `tech-radar-2026-12-11-verdict2.md`:promote 到
      **新页**路径可成功,追加到已有页仍失败(target exists)。下周一自动首跑前
      建议给 payload 加一条:终端取证优先、浏览器核查限时,避免把预算烧在网页上。

## 夜班周报呈现规范(2026-12-11 定版)

- **选题不限**:与当前工作/环境无关的题目也可以跑,不拿"相关性"当入场券。
- **先讲清是什么**:每个项目先一句话中性介绍(是什么、给谁用),再给证据与建议。
- **不替用户判断**:感兴趣与否、深不深究、用不用,由用户决定;报告只给依据。
- **固定表头**:`项目 | 宣称卖点 | 沙箱实测 | 建议`。实测列附版本/commit 锚点;
  建议列语气自然、只作建议(如"可以翻翻……借鉴一下""值得花时间读……")。
- 范例页:`team/research/tech-radar-2026-12-11.md`(agy-fast & PiBot)。

## 主办公室已启用 msb(2026-12-11)

- 部署:`gawkbot-fix.exe` 已替换为当前 HEAD 构建(旧二进制为 2026-11-27,无 msb 后端;
  备份在 `gawkbot-fix.exe.bak-20261211`),watchdog 任务不变,仍以
  `--broker-port 7892 --provider opencode --no-open` 拉起。
- PATH:msb bin 目录已永久加入用户 PATH(`@superradcompany\microsandbox-win32-x64-msvc\bin`),
  否则 watchdog 拉起的 broker 探测不到 msb。
- 成员:`cos.computer=sandbox`;`GET /computer/runtime` 返回
  `runtime=msb daemon_up=true image=true`;cos 沙箱
  `gawkbot-computer-f7a7c1ba068eac0c` 已 provision 到 `state=ready`。
- **新沙箱首启的 wheel 已全自动**:`EnsureDesktopCommand` 发现二进制缺失或版本不对时,
  自行下载钉版 wheel(大小+SHA-256 双校验,断点不续传以免拼坏,失败从头重下),
  用 `mktemp` 私有目录解压(zipfile 不保留执行位,按普通文件判断后 install),
  `pkill` 旧 daemon 让 supervisor 以新二进制重启。ensure 用 4 分钟预算
  (`computerEnsureTimeout`),且回合挂载时容器在跑但桌面未就绪也会先 ensure。
- **未解决的冷恢复竞态(2026-12-12 主办公室实测)**:`msb start` 只恢复快照、
  不重跑 entrypoint,`supervisord` 在恢复后缺失是常态。产品侧用 detached
  runtime-owned job 拉起 supervisord——手动同参命令可稳定存活,但 broker 在
  provision 中紧接着跑 cua ensure 时仍会竞态失败(daemon not running),
  隔离办公室长运行实例不受影响(入口 supervisord 常在)。手动兜底(已验证):
  `msb exec -d -u root <sb> -- sh -lc 'sleep 5; pgrep -x supervisord >/dev/null || (rm -f /tmp/.X11-unix/X*; exec /usr/bin/supervisord -c /etc/supervisor/supervisord.conf)'`
  后立刻 provision/resume。根治方向:回合挂载路径等待 detached job 就绪
  (supervisorctl ping 轮询)或改由 broker 侧轮询至 daemon 可见再继续。
- **单实例锁已上线**(2026-12-12,`f8126ae`):`Broker.Start()` 在任何初始化前对
  `<state>.lock` sidecar 非阻塞排他上锁,第二个同办公室 broker 直接报错退出
  (`errOfficeAlreadyRunning`);`Stop()` 末尾释放,`RestartBrokerListener` 复用
  同进程持锁。state 路径已实测按办公室隔离(主 `~/.wuphf/team/`、隔离
  `msbjourney/.wuphf/team/`),pid 文件同理;锁防的是同办公室双开覆盖。
  bigpickle 复核有条件通过,高优先级误报已修(真实锁错误不再冒充"已在运行")。
  两办公室当前运行的都是锁版本二进制。
- **主办公室冒烟任务未完成**:ACMER-4536(截图描述桌面)多次卡在挂载
  (daemon not running)与一次 opencode 上游 UnknownError,任务仍挂在
  running/breakdown,续跑前先手动 detached 拉活沙箱再 resume。

## 相关文件

- 代码:`internal/computer/{runtime,image,lifecycle,status,exec,screenshot,bridge,desktop,lease}.go`、
  `internal/computer/box/bootstrap.go`、`internal/team/{broker_computer,broker_computer_turn,headless_opencode,headless_opencode_mcp,launcher_computer}.go`
- 文档:`docs/RESEARCH-2026-12-09-msb-sandbox.md`(§10 验证与坑位、§11 操作速查)、
  `docs/agents/INSTRUCTIONS.md`(路由表)
- 脚本:`scripts/oci-fetch.ps1`
