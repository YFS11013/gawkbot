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

- [ ] 同 bot 并发回合抢桌面租约:同一 bot 约 60s 后会被再次唤醒,先跑的长回合
      持有租约(poller 持续 Touch),后到者等满 90s 仍无电脑裸跑且可能把任务误标
      blocked。`ClaimWait` 只桥接瞬时重叠;根治需调度层同 bot 回合串行化(单独评估)。
- [ ] `cuatest` 测试沙箱已在本轮销毁(见提交记录);如需复现:`msb run -d --name cuatest -m 2048M -c 2 -p 127.0.0.1:18083:6901 -e VNC_PW=pw trycua/xfce-cua:local`。
- [ ] 正式办公室数据空间是否启用 msb 后端未定;本轮只在隔离空间验证。

## 相关文件

- 代码:`internal/computer/{runtime,image,lifecycle,status,exec,screenshot,bridge,desktop,lease}.go`、
  `internal/computer/box/bootstrap.go`、`internal/team/{broker_computer,broker_computer_turn,headless_opencode,headless_opencode_mcp,launcher_computer}.go`
- 文档:`docs/RESEARCH-2026-12-09-msb-sandbox.md`(§10 验证与坑位、§11 操作速查)、
  `docs/agents/INSTRUCTIONS.md`(路由表)
- 脚本:`scripts/oci-fetch.ps1`
