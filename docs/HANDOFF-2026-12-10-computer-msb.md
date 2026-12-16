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

## 夜班备选题目与取舍(2026-12-11 提出,2026-12-15 补记)

12-11 在 opencode 会话里为夜班列了 **4 个备选**(不是 3 个,此前口头误记为 3):
来源 opencode session `ses_da78bdee9ffezP9pWQbKfIyaCy`(2026-12-11 09:04)。
当时结论:**今晚先跑备选 1,备选 3 放二期**;2、4 未排期。

1. **技术雷达 / 开源验真类** ——《AI Agent / 开发者工具"防踩坑"验真周报》
   (已落地,见上「夜班 v1 实跑」节)。
2. **产品 / 商业情报类** ——《目标竞品 / 核心依赖方的"静默变化"追踪》
   (定价页、Changelog、招聘 JD、条款的快照 Diff;未落地)。
3. **需求挖掘 / 副业与产品灵感类** ——《真实用户"愿意花钱解决的痛点"矿场》
   (扫 Subreddit/GitHub Issues/IndieHackers 等按
   `"is there a tool"`/`"I'd pay for"`/`"frustrated with"`/`"替代方案"`
   抓吐槽,双 bot 对《需求归档库》去伪存真、合并计数;**二期,未落地**。
   前置卡点:取数通道(Reddit/小红书多半 403 或需登录态)、评分标尺)。
   Google Play 评论源:取数脚本已于 2026-12-15 自 fund 项目迁入
   `tools/fetch_google_play_reviews.py`(google-play-scraper==1.4.0,
   fund 侧与本机均实测通过:分页抓 5 条、字段完整、去重正常,
   1 星过滤 2 条评分均为 1)。注意本机网页版 `play.google.com`
   curl 超时不可达,但库内接口通道可达,可作低星差评源接入。
4. **模型与 API 实测类** ——《常用大模型 / API 暗改与性价比巡检》
   (固定微基准夜间跑各家 API,比历史基线;未落地)。

## 需求矿场一期闭环与二期定向深挖(2026-12-15)

- 一期全链已闭环:cos 搜集 MSBJO-518 -> skeptic 自动审阅(结论
  `team/reviews/MSBJO-518.md`)-> cos 二级审阅 MSBJO-604(结论
  `team/reviews/MSBJO-544.md`),三单均 done/approved,无待批。
  人审关卡共四道(计划/交付/审阅结论/二级审阅结论),与技术雷达同形状;
  计划关卡接口与界面各记一次为重复点,无害幂等。
- 产物:报告页 `team/research/demand-mine-2026-12-15.md`(证据附录 A
  E01–E43)、`team/research/demand-archive.md` v0.1(9 条 DM-001..009)。
  结论:DM-002 手动同步/导出自动化为真金(品类级,5 命中)、DM-003
  SaaS 又贵又臃肿找替代为真金但市场拥挤(5),其余 7 条待观察、
  伪需求 0 条;DM-001(订阅疲劳)与 DM-007(远程桌面)经复核改判待观察。
- 取证限制(本期核心教训):cos 沙箱终端能执行但输出不可回读(AT-SPI
  不暴露文本、剪贴板拒绝、无 GUI 编辑器),来源 A 降级为操作员宿主机
  辅助采集并如实标注;`EVIDENCE.txt` 留在 bot 工作目录未共享,附录 A
  是共享可复核副本(二级审阅保留项同因)。后续每期强制附录+来源标注,
  禁造沙箱证据;此通道解决前不建无人值守周 routine。
- Google Play 包(操作员宿主机抓 Todoist/Notion/Duolingo 各 1–3 星
  共 270 条)只有关键词桶计数、无正文喂入,只作主题交叉、不作独立证据。
- 二期已派单 MSBJO-623:只拆 DM-002 四场景(银行同步/聊天备份/
  电商上架/日历任务),逐场景判支付信号、替代失败原因、拥挤度与
  产品切口;证据续编 E44+ 并与一期 URL 去重,归档页加场景子条目。

## 需求矿场二期与修订闭环(2026-12-15)

- 二期 MSBJO-623 已闭环:报告 `team/research/demand-mine-phase2-2026-12-15.md`
  (证据 E44–E71)、档案 v0.2 给 DM-002 加 S1–S4 子条目,累计命中
  27(A)= 一期 5 + 二期新增 22。逐场景判定:S1 银行同步可立项深挖(6)、
  S2 聊天备份待观察(6)、S3 电商上架拥挤红海(7)、S4 日历↔任务
  可立项深挖(7)。产品切口候选为 S1/S4,差异点仍是「便宜+本地凭据」
  (复审 F1 指出此说法的「多家占位」只有 E50 一家证据,措辞待修)。
- 审阅与修订链全收口:skeptic 审阅 MSBJO-651(通过附保留,3 一般
  G1–G3 + 6 提示)-> 修订 MSBJO-678(报告 v1.1/档案 v0.3,G1–G3 与
  P1/P2/P4 六项全修,判定与计数不变,P3/P5/P6 记 carried over)->
  复审 MSBJO-708(通过附保留,六项回查定位、计数复算一致)。四单
  623/651/678/708 均 done/approved,无未结任务、无新审阅套娃。
- 遗留(下轮顺带修):F1 §S1(c)「多家占位」仅 E50 一家证据、F2 E46
  「明确要免费」措辞过强、F3「enterprise 定价」超出 E16 摘录、
  F4 两页 commit SHA 在干净上下文不可核验,均在
  `team/reviews/MSBJO-678.md`。

## computer_exec 回读通道部署(2026-12-15)

- 根因:本地 msb 桥(`internal/computer/bridge.go`)只有 GUI 工具,
  终端文本不在无障碍树里,bot 读不回命令输出(需求矿场一期/二期
  被迫人工辅助采集);云端代理早有 `computer_exec`,本地桥缺位。
- 修复(a19b3fd):桥在 tools/list 注入 `computer_exec`、tools/call
  时本机侧走 `ExecShellTimeout`(msb stream 模式)执行并以文本回读;
  主人持有桌面时与其它工具一样拒绝;无后端时不广告该工具。
  输出沿用 ExecResult 截断(stdout 尾 4000、stderr 尾 2000,命令
  上限 4000 字符),长证据用 head/tail/sed 分页读。
- 双部署:新二进制 SHA256 `EA0F5C4A…`(回滚点主
  `gawkbot-fix.exe.bak-20261215-execbridge`、隔离
  `%TEMP%\wuphf-msb.exe.bak-20261215-execbridge`,旧哈希
  `C43BC337…`)。主办公室按 watchdog Restart-Broker env 配方
  (预写 restart stamp、只停 7892 进程树、logs 重定向同前)重启;
  隔离办公室按手动启动配方重启。两端 /health OK、模型不变、
  msb runtime 探测正常,cos 沙箱冷启 ready。
- 冒烟通过:cos 用 computer_exec 跑
  `echo EXEC-READBACK-OK && date -u +%FT%TZ && hostname`,
  逐字回读 `exit 0 / EXEC-READBACK-OK / 2026-12-15T14:23:08Z /
  gawkbot-computer-61f5a9fec615e5cd`(iso 频道 msg-731)。
  无人值守 routine 的最后一块短板(证据回读)已补齐,后续跑批
  优先用 computer_exec 取证,GUI 终端仅兜底。
- 矿场周 routine 已建(2026-12-16):隔离办公室 slug
  `demand-mine-weekly`,`0 22 * * 2`(周三 06:00 北京,与雷达周一
  错峰),首跑 2026-12-22T22:00Z。payload v2 写死:computer_exec
  取证优先、附录强制(E 续编、URL 全局去重)、归档只追加不改写
  历史、F1–F4 与 P3/P5/P6 遗留纪律每期适用。主办公室老关卡
  ACMER-4457 同日批准收口,两端无待批(仅两张 canceled 终态单)。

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
  自行下载钉版 wheel(大小+SHA-256 双校验,Aliyun 镜像优先+官方兜底、真断点续传——
  2026-12-13 修,见下「冷恢复竞态根治」节),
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
- **主办公室冒烟任务已完成(2026-12-13)**:ACMER-4536 已 done/approved
  (08:21 北京,cos 回合 status=ok 64.5s,截图描述见频道 msg-4776..4779)。
  路径:先根治冷恢复(下节),再把主模型切到 subq(见下节末)。

## 冷恢复竞态根治(2026-12-13)

根因有三层,全部实测确认:

1. **detached 多行命令被截断**:`SupervisorLaunchCommand` 原为多行
   `-lc` 脚本;`msb jobs <sb> -a --format json` 显示 broker 提交的
   detached 任务记录只有 `["sh","-lc","sleep 5"]`——多行脚本在
   detached 提交路径上断在第一个换行,supervisord 那行从未执行,
   而提交本身仍 exit 0(静默失败)。隔离办公室此前「能起」是快照
   恢复带回了旧 supervisord,不是启动命令生效。修法:命令改为单行
   分号形式,并加单测钉死「不得含换行」(`desktop.go`/`desktop_test.go`)。
2. **探针命令不存在**:镜像的 supervisorctl 无 `ping` 子命令
   (`Unknown syntax: ping`)。改探针为 `supervisorctl status`,
   以「exit 0 或输出含 RUNNING」判就绪(`waitSupervisor`,
   `broker_computer.go`)。超时只记日志不失败。
3. **ensure 只跑一次**:`mountForTurn` 改走 `waitReadyWithEnsure`——
   可重试失败(容器在跑/受管/非 unsafe)时再 ensure 一次并 Touch 租约;
   硬失败不重试。另:ensure 错误不再吞掉,打日志。

部署:双办公室均已换 `714CBB0A…` 二进制(隔离
`%TEMP%\wuphf-msb.exe`、主仓库 `gawkbot-fix.exe`,均含单实例锁);
回滚点为主办公室 `gawkbot-fix.exe.bak-20261212-coldresume`、
隔离 `%TEMP%\wuphf-msb.exe.bak-20261212-coldresume`(均为修复前二进制)。
验收:两办公室各 3 个冷周期(msb stop→等 12s 避开 10s 就绪缓存→
broker 自动 provision→`supervisorctl status` 取证)全过,每周期日志
`supervisor ready after 7-8s`、cua-driver RUNNING;provision 响应偶见
HTTP 10054 连接重置,不影响结果(轮询状态为准)。
P0:`tech-radar-weekly` payload 已补「终端取证优先/浏览器限时」段
(1636→1859 字,PATCH 后读回验证);同日按操作员要求改期至北京时间
周一 06:00(`schedule_expr=0 22 * * 0`,next_run 2026-12-13T22:00:00Z),
并补关卡节奏句(清晨无人应答时停在待批、不重试刷屏,操作员醒后集中批)。

ACMER-4536 仍未完成的原因(模型层,与沙箱无关):cos 回合死于主模型
`hy4-flash-free` 上游(`UnknownError: Unexpected server error`;
fallback attempt 死于 `messages[2].reasoning_details: cannot preserve`)。
直调判据:`opencode run --model opencode-go/hy4-flash-free` 同样
UnknownError(ref err_2e54259f);`iceman-contributor-free` 直调 OK。
cos 的 `status=ok` 回合停在 2026-11-27。2026-12-13 已处置:操作员
拍板换 ember 或 subq,两者直测均 OK,选 subq-savant-1.4-free
(隔离办公室在用的主模型,headless 回合有实测记录)。watchdog 脚本
(UTF-16,BOM 保持)与用户级 `WUPHF_OPENCODE_MODEL` 同步改为 subq,
备份 `broker-watchdog.ps1.bak-20261213-modelswitch`;按 Restart-Broker
配方重启主办公室后 `provider_model=opencode-go/subq-savant-1.4-free`,
`DRIFT: none`;操作员消息 msg-4775 唤醒后 cos 回合 status=ok(64.5s),
ACMER-4536 done/approved。回滚:恢复 watchdog 备份+用户 env 改回
hy4-flash-free+按配方重启。

附带观察已处理(2026-12-13,forex-watch 沙箱):driver 二进制缺失的根因
是当时两处静默哑火——ensure 安装段的 `pkill -f '[c]ua-driver serve'`
匹配了 ensure shell 自身命令行(含 daemon 启动文本)而自杀身亡,以及
one-shot exec 同样在首个换行截断多行脚本。修法:`pkill -x cua-driver`
按进程名匹配、ensure 改单行(`joinShellStatements`)、
`ensureDesktop` 开始记录 guest ExitCode(此前被 execShellAs 吞掉)。
双办公室已部署 `0FF7DE38…`(回滚点 `*.bak-20261213-pkillfix`);
回归:forex 沙箱 binary 降回 0.12.4 后走 broker provision 全路径,
自动升级 0.20.0 并 ready(driver RUNNING)。教训:新建沙箱走安装分支
才暴露的路径,cos 这类已装好 pinned 版本的沙箱永远测不到。
同日续完第三层(镜像/续传,已部署 `CD8D0F7E…`,回滚点 `*.bak-20261213-resume`):
wheel 下载改 Aliyun 优先+官方兜底(实测 3.7MB/s vs 408KB/s)+`curl -C -` 真续传+
慢速熔断;且发现双引号命令替换内带 `2>/dev/null` 会让 one-shot exec 在 host 侧
直接被拒(改为无引号赋值先行),ensure 拆两段 exec 避开 4000 字符命令上限。
续查(2026-12-15)根因更正:该拒绝源于 broker 把 `msb` 解析到 npm `.cmd` shim、
经 cmd.exe 传参误解析(非 guest 问题);`runtimebin.LookPath` 已改 Windows 下优先真
`.exe`,双办公室部署 `C43BC337…` 后面板多行 exec 与引号重定向写法均冒烟通过。
回归:binary 降回 0.12.4+wheel 截断至 5MB 后 broker provision 全路径自动续传
补齐、升级 0.20.0 并 ready。细节见 RESEARCH §10 同日新增条目。
技术雷达 F1 补证已全链收口(2026-12-15):MSBJO-459 与 skeptic 复核
MSBJO-491 均 done/approved,复核确认 574/41 与带日期快照同轨、原质疑
不再成立(证据等级 B、未现场复现的保留仍在报告附录中)。

## 相关文件

- 代码:`internal/computer/{runtime,image,lifecycle,status,exec,screenshot,bridge,desktop,lease}.go`、
  `internal/computer/box/bootstrap.go`、`internal/team/{broker_computer,broker_computer_turn,headless_opencode,headless_opencode_mcp,launcher_computer}.go`
- 文档:`docs/RESEARCH-2026-12-09-msb-sandbox.md`(§10 验证与坑位、§11 操作速查)、
  `docs/agents/INSTRUCTIONS.md`(路由表)
- 脚本:`scripts/oci-fetch.ps1`
