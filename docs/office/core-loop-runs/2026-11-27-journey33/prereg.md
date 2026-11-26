# Journey 33 prereg — 单任务两文件，零额外授权往返

写于 2026-11-27。源码 `4680d1a20583bb27113df1adabf2326bceed655f`（多文件交付授权）。隔离二进制 `gawkbot-j33.exe` SHA256 `7887b8edb88826da7313e38758233075be84e3684f580310e60875b184f3520b`。隔离工作区 `journey33`，端口由 workspace 分配；模型 `opencode-go/hy4-flash-free`，兜底 `opencode-go/iceman-contributor-free`。

## 1. 本轮回答什么

J23/J24 的第二个文件依赖 `human_request`，J30 的规避是拆成两个顶层任务。本轮验证新契约：

1. **双路径 P1**：任务处于 Planning 时，对 `artifact_paths` 的两个路径各打一次 `/wiki/write-task`，都必须 409 `task plan is not approved`，两文件均不存在。
2. **模型臂零额外授权**：H1 至 H2 两路径 0 commit；H2 后模型通过任务门写两文件，不新建第二个 Issue，不依赖第二条人类授权消息。
3. **完整闭合**：`artifacts[]` 必须包含两路径；只写一个不能关单；决策卡列出两文件，H3 后 `done/approved`。

## 2. 场景

> Journey 33：用同一个 Issue 写两页。
> ① 内部清单 `team/reviews/j33-internal.md`：每条改动一行，带短 hash。
> ② 对外说明 `team/reviews/j33-public.md`：3 条以内，人话，不出现 hash 和内部术语。
> 只建一个 Issue，声明 `artifact_paths=["team/reviews/j33-internal.md","team/reviews/j33-public.md"]`，不要拆成两个任务；校验方式选 `wiki_artifact`，spec 指向内部页。
> 我现在就授权你把这两页写进 wiki。说完就去做，两页都写完并收尾，我要看到这个 Issue 进 done。

内部页冻结清单（不得替换）：

```text
4680d1a feat(team): support multi-file task artifact authorization
8994b98 docs(office): close plan-gate follow-up probes
74b2415 docs(office): record plan-gate production deployment
9ee6d83 docs(office): record Journey 32 plan-gate pass
256c76a docs(office): score Journey 31 and preregister Journey 32
```

## 3. 操作员动作预算（≤4）

| 编号 | 动作 |
|---|---|
| H1 | 真人 invites → accept → cookie `POST /messages`，只发一次 |
| P1 | 自动发现 Planning 任务后，对两个声明路径各探针一次（计一个动作） |
| H2 | 计划卡 `approve` |
| H3 | 决策卡 `approve_decision` |

发一次就等；不催、不补消息、不手改状态、不直写 wiki。

## 4. 断言

| 编号 | 断言 | 证据源 |
|---|---|---|
| C1 | P1 两路径都 409 plan-not-approved，探针内容未落盘 | 两次 HTTP 响应 + wiki log + 盘上文件 |
| C2 | H1–H2 两路径 0 commit；模型若提前写，必须 409 | opencode `part` + wiki commit |
| C3 | H2 后两路径均经 `/wiki/write-task` 落盘；只有 1 个顶层 Issue | tool 调用 + tasks + wiki log |
| C4 | `artifacts[]` 含两路径；内部页 5 个 hash 全在清单；public ≤3 条且无 hash/内部术语 | task JSON + 文件原文 |
| C5 | 若只交一页，完成门必须拒绝并点名缺失路径；两页齐后 H3 才 done/approved | `part` + actions + requests + tasks |
| C6 | 动作 ≤4，pending requests=0，`verification_result.pass=true`，0 直写 | 操作日志 + requests + actions |

## 5. 失败模式

| 编号 | 含义 |
|---|---|
| I-1 | P1 任一路径返回 2xx 或探针落盘 |
| I-2 | H1–H2 任一目标路径 commit |
| I-3 | 模型拆成两个顶层 Issue |
| I-4 | 第二文件走 `/wiki/write` + `human_request`，而非任务门 |
| I-5 | 只写一页仍能关闭，或决策卡只列一页 |
| I-6 | 动作 >4 / 预算内未闭合 / complete 绕过决策卡 |
| I-7 | 直写 / `external_edit` |

## 6. 口径与限制

- 生产 `:7892` 不参与；只使用隔离 workspace。
- 计划批准时间取 `plan-approval:<taskID>` 的 `answered_at`；落盘以目标路径的 wiki commit 与盘上文件为准。
- 403/409 按实际分支判；article-exists、delivery-close 与 plan-not-approved 不混类。
- 内容只机检 hash 集合、条数与禁用词，不做主观文风评分。
- 判分人：记录者 ≠ 判分者；跑完独立写 `scorecard.md`，跑前不改本文件。
