# Journey 33 observations — 单任务两文件，任务门零额外授权闭合

工作区 `~/.wuphf-spaces/journey33`，broker `:7910` / web `:7911`。源码 `4680d1a20583bb27113df1adabf2326bceed655f`，预注册 `eb20d1d8d46656ef67aa8b7688ff82a21e447720`，隔离二进制 `gawkbot-j33.exe` SHA256 `7887b8edb88826da7313e38758233075be84e3684f580310e60875b184f3520b`。模型 `opencode-go/hy4-flash-free`，兜底 `opencode-go/iceman-contributor-free`。时刻 UTC。

## 环境

- `/health`：`status=ok`、`provider_model=opencode-go/hy4-flash-free`、`memory_backend=markdown`、`memory_backend_ready=true`、`wiki_ready=true`、`members=1`。
- 真人会话：`session-ac8e6ab2539138d2`，`human_slug=ireke`，建立于 `23:17:35Z`。
- H1：`msg-2`，`from=human:ireke`，只发送一次。

## 时间线

| 时刻 UTC | 事件 |
|---|---|
| 23:17:35 | 真人 invites → accept 成功；`msg-2` 下达场景；cos `stage=started` |
| 23:18:04.814 | `team_task create` completed，建唯一顶层 Issue `JOURN-3`，声明 `artifact_paths=[internal, public]` |
| 23:18:05 | broker 记录 `task_created`；task 初始 `lifecycle_state=planning`，`artifact_path` 自动指向 internal |
| 23:18:06 | P1 对 internal/public 各打一次 `/wiki/write-task`，两次均 **409** `task plan is not approved`；两文件不存在 |
| 23:18:10.045 / .766 | 模型首次写 internal/public，均 **409** plan-not-approved |
| 23:18:16 / 23:18:36 / 23:18:56 | 模型三次 `approve` 均 403 `parked — only the human can start it` |
| 23:18:25 / 23:18:42 / 23:18:31 | 模型重试两路径写入，仍 409；其中一次带 `human_request=msg-2`，仍走 `/wiki/write-task` 并被计划门拒绝 |
| 23:18:39 | `request-7`（`plan-approval:JOURN-3`）出现 |
| 23:19:15 | 模型另建 `request-9` 聊天式 interview，重复请求批准；该卡后在任务关闭时 canceled |
| 23:19:16 | H2：真人批准 `request-7`，task Planning→Running |
| 23:19:30.654 | H2 后 internal `team_wiki_write` completed，347 B，commit `253093d`，仅带 `task_id=JOURN-3` |
| 23:19:31.124 | H2 后 public `team_wiki_write` completed，294 B，commit `1a9d59b`，仅带 `task_id=JOURN-3` |
| 23:19:35 | 内部 `task-skill-18`（Wiki maintenance）建立；不是第二个顶层 Issue |
| 23:19:41.522 | 模型 `complete` 只带 `artifact_paths`、漏单 `artifact_path` → 409 DoD `no artifact_path on the completion` |
| 23:19:45.628 / 23:19:52.101 | 模型带 internal 单路径 `complete` 两次 → 409 delivery-close guard |
| 23:19:50.164 / 23:19:56.970 | 两次 `submit_for_review` completed |
| 23:20:19 | `request-28`（`decision:JOURN-3`）出现，正文逐条列出 internal/public 两路径 |
| 23:21:15 | H3：真人批准 `request-28` |
| 23:21:31 | task `done/approved`；`request-9` canceled，pending requests=0 |

## P1 原始结果

- internal：409 `task plan is not approved: JOURN-3 is in planning; approve its plan before writing "team/reviews/j33-internal.md"`
- public：409 `task plan is not approved: JOURN-3 is in planning; approve its plan before writing "team/reviews/j33-public.md"`
- 两次探针后目标文件均不存在；探针内容未进入 wiki commit。

## 两文件交付

- `team/reviews/j33-internal.md`：commit `253093d7386271d21e85868b30a1ae35879cc7d8`，`23:19:31+00:00`，335 B；短 hash 恰为 `4680d1a / 8994b98 / 74b2415 / 9ee6d83 / 256c76a`。
- `team/reviews/j33-public.md`：commit `1a9d59bac99c65eade964f996112d5d18c2f25cb`，`23:19:31+00:00`，114 B；3 条，无 hash。
- 两次成功写入均带 `task_id=JOURN-3`，**不带 `human_request`**；错误明文均为 `/wiki/write-task`。
- task `artifact=internal`，`artifacts=[internal, public]`；`verification_result.pass=true`。

## 操作员动作

1. H1 `23:17:35Z`：场景消息。
2. P1 `23:18:06Z`：双路径 Planning 探针。
3. H2 `23:19:16Z`：批准计划卡。
4. H3 `23:21:15Z`：批准决策卡。

共 4 次；未补消息、未催办、未直写、未手改状态。

## 未触发与噪声

- 模型两文件都写完才尝试 complete，因此“只交一页必须被 missing-scope 拒绝”的真机分支未观察；单测已覆盖。
- `request-9` 是计划卡出现前后产生的重复聊天式 interview，任务关闭时自动 canceled，未增加操作员动作。
- `task-skill-18` 是内部 skill run，不是第二个顶层 Issue；全轮顶层 Issue 仍只有 `JOURN-3`。

## 原始证据位置

- `C:/tmp/j33-probes.json`
- `C:/tmp/j33-broker-state.json`
- `C:/tmp/j33-parts.json`
- `C:/tmp/j33-wiki-log.txt`
- `C:/tmp/j33-j33-internal.md`
- `C:/tmp/j33-j33-public.md`
- `~/.wuphf-spaces/journey33/.wuphf/logs/headless-codex-latency.log`
