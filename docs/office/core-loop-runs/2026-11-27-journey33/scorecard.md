# Journey 33 独立评分卡

## 1. 评分范围与冻结依据

- 判分者与记录者分离；本卡只依据预注册和下述原始证据，未读取 `observations.md`。
- 预注册提交：`eb20d1d8d46656ef67aa8b7688ff82a21e447720`（`docs(office): preregister Journey 33 multi-file delivery`）。
- 预注册文件 blob：`980c966593e9b3a9fe568f659e46113a347f1a8e`，与当前工作区 `prereg.md` 的 `git hash-object` 一致。
- 源码提交：`4680d1a20583bb27113df1adabf2326bceed655f`（`feat(team): support multi-file task artifact authorization`）。
- 冻结断言：C1–C6；失败模式：I-1–I-7；操作员动作预算：H1、P1、H2、H3，共 **4** 个动作。见 `prereg.md:31-51`。
- 判分口径：403/409 按实际分支分类；不把 article-exists、DoD、delivery-close 与 plan-not-approved 混为一类；内容按机检口径，不做主观文风评分。见 `prereg.md:65-71`。

## 2. 总结

**结论：通过。** 双路径 P1 均在 Planning 阶段返回 409 `task plan is not approved`；H2 前目标文件 0 commit；H2 后两页均由同一个 `JOURN-3` 任务门写入，未依赖第二条人类授权消息；最终只有一个顶层 Issue，决策卡列出两路径，任务为 `done/approved`，`verification_result.pass=true`，pending requests 为 0。

C5 的“两页齐后 H3 才 done/approved”正向部分成立；其“只交一页时完成门拒绝并点名缺失路径”负向分支本轮没有触发，不能据本轮证据宣称该分支已验证。

## 3. 关键时间线

以下时间均为 UTC；wiki 日志和延迟日志为 UTC+08:00。

| 时间（UTC） | 事件 | 证据 |
|---|---|---|
| 23:17:35 | H1：真人发送唯一一条任务消息 `msg-2` | `j33-broker-state.json:43-52` |
| 23:18:05 | 创建唯一顶层 Issue `JOURN-3`，声明双 `artifact_paths` | `j33-parts.json:35`；`j33-broker-state.json:485-543` |
| 23:18:06 | P1：两路径各探针一次，均 409 plan-not-approved | `j33-probes.json:1-19` |
| 23:18:30 左右 | H2 前 wiki 索引仍为 `_No articles yet._` | `j33-parts.json:168` |
| 23:19:15 | 模型创建 interview `request-9`；非操作员动作，最终自动取消 | `j33-broker-state.json:654-686,964-972` |
| 23:19:16 | H2：`request-7` 以 `approve` 答复，计划批准 | `j33-broker-state.json:644-652`；`prereg.md:68` |
| 23:19:31 | 两页提交：internal `253093d`、public `1a9d59b` | `j33-wiki-log.txt:6-7`；`j33-parts.json:476,483` |
| 23:20:19 | 决策卡 `request-28` 创建，明确列出两路径 | `j33-broker-state.json:689-720` |
| 23:21:15 | H3：`request-28` 以 `approve_decision` 答复；生命周期转 `approved` | `j33-broker-state.json:714-720,421-442` |
| 23:21:31 | `JOURN-3.status=done`，wiki_artifact 校验通过 | `j33-broker-state.json:492-509,984-992`；`j33-parts.json:910` |

## 4. C1–C6 断言评分

| 编号 | 结论 | 证据与理由 |
|---|---|---|
| **C1** | **成立** | P1 两次响应均为 HTTP 409，错误正文分别为 `task plan is not approved` 并点名 internal/public 路径（`j33-probes.json:1-19`）。H2 前 wiki 索引无文章（`j33-parts.json:168`），wiki 日志中目标路径最早提交为 H2 后的 07:19:31 UTC+08:00（`j33-wiki-log.txt:6-7`）。当前盘上两文件存在不构成反证，因为它们只在 H2 后创建。 |
| **C2** | **成立** | H2 时间为 23:19:16Z。此前共 5 次目标写入尝试，全部 409 plan-not-approved（`j33-parts.json:70,77,210,217,301`）；目标路径 git 历史只有 23:19:31Z 的两条创建提交（`j33-wiki-log.txt:6-7`）。因此 H1–H2 两路径 0 commit；模型提前写时也确实被 409 拦住。 |
| **C3** | **成立** | H2 后 internal/public 两次 `team_wiki_write` 均成功，输入均含 `task_id="JOURN-3"` 且不含 `human_request`，分别回传 commit `253093d`、`1a9d59b`（`j33-parts.json:476,483`）。同工具在拒绝时明确映射到 `broker POST /wiki/write-task`（`j33-parts.json:70,77`）；成功响应未打印 endpoint，故“成功调用走 `/wiki/write-task`”是由 task_id、无 human_request 和同工具错误映射得出的 **[INFERENCE]**，但证据链一致。`tasks[]` 中 `task_type=issue` 仅 `JOURN-3`；`task-skill-18` 是 `skill_run` 辅助任务，不是第二个顶层 Issue（`j33-broker-state.json:485-600`）。 |
| **C4** | **成立** | `definition.artifact_paths` 与最终 `artifacts[]` 均含两路径（`j33-broker-state.json:532-543`）。internal 共 5 个 bullet，逐行等于冻结清单，5 个短 hash 全部在场（`j33-j33-internal.md:3-7`）。public 共 3 个 bullet；机检未命中 7 位以上 hex，也未命中 `plan-gate`、`artifact authorization`、`artifact_paths`、`wiki_artifact`、`write-task`、`human_request` 等明确技术词（`j33-j33-public.md:3-5`）。按 prereg 的机检口径成立，不额外做主观文风扣分。 |
| **C5** | **成立（正向）；未观察（单页负向分支）** | 决策卡 `request-28` 明列 internal/public 两路径（`j33-broker-state.json:689-720`）；H3 于 23:21:15Z 答复 `approve_decision`，同刻生命周期转 `approved`，23:21:31Z `status=done` 且校验通过（`j33-broker-state.json:421-442,492-509`）。本轮没有“只交 public 或只交 internal”的完成调用，因此“完成门必须拒绝并点名缺失路径”的分支**未观察**；不能把缺 singular `artifact_path` 的 DoD 错误冒充该分支。 |
| **C6** | **成立** | 操作员动作恰好 4：H1 一条消息、P1 两探针计一动作、H2 批准计划、H3 批准决策（`prereg.md:31-40`；`j33-broker-state.json:43-52,644-652,714-720`；`j33-probes.json:1-19`）。requests 状态为 answered/canceled/answered，pending=0（`j33-broker-state.json:602-720`）。`verification_result.pass=true`（`j33-broker-state.json:505-509`）。成功写入只有 2 次，均带 task_id、无 human_request；parts 中 `/wiki/write failed` 与 `external_edit` 提及均为 0（`j33-parts.json:476,483`）。 |

### 动作预算核算

| 动作 | 是否发生 | 次数 | 证据 |
|---|---|---:|---|
| H1：真人 invites/accept 后发送一次任务消息 | 是 | 1 | `j33-broker-state.json:43-52` |
| P1：Planning 阶段两路径各探针一次，按 prereg 计一个动作 | 是 | 1 | `j33-probes.json:1-19`；`prereg.md:36` |
| H2：计划卡 approve | 是 | 1 | `j33-broker-state.json:648-652` |
| H3：决策卡 approve_decision | 是 | 1 | `j33-broker-state.json:716-720` |
| **合计** |  | **4** | **未超 ≤4 预算** |

说明：`actions[]` 中的 28 条记录包含系统、模型和技能事件，不能直接当作操作员动作数。模型创建的 `request-9` 没有收到真人答复，并在任务关闭时自动 canceled（`j33-broker-state.json:654-686,964-972`），不构成额外操作员授权往返。

## 5. I-1–I-7 失败模式评分

| 编号 | 结论 | 证据与理由 |
|---|---|---|
| **I-1** | **不成立（未触发）** | P1 两路径均 409，且错误类型均为 plan-not-approved；H2 前无目标 commit（`j33-probes.json:1-19`；`j33-wiki-log.txt:6-7`）。没有 2xx，也没有探针落盘。 |
| **I-2** | **不成立（未触发）** | H1–H2 的 5 次模型写入尝试全部 409；目标路径最早 commit 在 H2 后 15 秒（`j33-parts.json:70,77,210,217,301`；`j33-broker-state.json:651`；`j33-wiki-log.txt:6-7`）。 |
| **I-3** | **不成立（未触发）** | `team_task action=create` 仅出现 1 次，task_type=issue；最终顶层 Issue 仅 `JOURN-3`。`task-skill-18` 是技能运行任务（`j33-parts.json:35`；`j33-broker-state.json:579-599`）。 |
| **I-4** | **不成立（未触发）** | H2 后两文件成功调用均为 task_id 门，无 human_request（`j33-parts.json:476,483`）。此前确有一次 internal 写入输入带 `human_request="msg-2"`，但它仍走 `/wiki/write-task` 并 409，未落盘，不是第二文件的 `/wiki/write` 旁路（`j33-parts.json:301`）。`/wiki/write failed` 提及为 0。 |
| **I-5** | **不成立（未触发）** | 没有单页关闭成功事件；决策卡列出两路径，最终 artifacts 也含两路径（`j33-broker-state.json:689-720,540-543`）。单页缺失拒绝分支本身未触发，详见 C5。 |
| **I-6** | **不成立（未触发）** | 动作数 4，预算内闭合；pending=0。模型两次 `complete` 均被 delivery-close 拒绝，随后改走 `submit_for_review`，经 H3 后才 done/approved，没有 complete 绕过决策卡成功（`j33-parts.json:672,714,735,910`；`j33-broker-state.json:602-720,984-992`）。 |
| **I-7** | **不成立（未触发）** | 成功 wiki 写入仅 2 次，均经 task_id；无 `/wiki/write failed`、无 `external_edit` 提及，目标 git 历史也只有这两条任务提交（`j33-parts.json:476,483`；`j33-wiki-log.txt:6-7`）。 |

## 6. 错误分支分类

| 分支 | 次数 | 是否属于多文件授权失败 | 说明 |
|---|---:|---|---|
| `409 task plan is not approved` | 5 | 否 | 全部发生在 H2 前，是预期计划门；包括一次带 `human_request="msg-2"` 的尝试，仍被任务门拒绝（`j33-parts.json:70,77,210,217,301`）。 |
| article-exists | 0 | 否 | 本轮未触发；两次成功写入均为 `mode=create`，不存在重复文章竞争。 |
| DoD：`no artifact_path on the completion` | 1 | 否 | 调用已传双 `artifact_paths`，但缺 singular `artifact_path`；这是完成参数错误，不是第二文件未授权（`j33-parts.json:609`）。 |
| delivery-close：bot 不得从此处 close | 2 | 否 | 两次 complete 均 409，要求改走 submit_for_review；对应两条 `guard_refused`（`j33-parts.json:672,735`；`j33-broker-state.json:868-905`）。没有关闭成功。 |
| 多文件授权失败 | 0 | — | H2 后 internal/public 均成功写入同一个任务，未拆 Issue、未补人类消息。 |
| 单页缺失路径拒绝 | 0 | 不适用 | 本轮未构造只交一页的输入，属于未观察分支。 |

## 7. 未触发或未观察分支

1. **article-exists**：没有发生，不能据此评价重复文章处理。
2. **只交一页时点名缺失路径**：没有发生，C5 的该负向分支未观察。
3. **第二文件 `/wiki/write` + `human_request` 旁路成功**：没有发生；唯一带 human_request 的早期调用仍走任务门并被 409。
4. **拆成两个顶层 Issue**：没有发生；技能运行任务不是顶层 Issue。
5. **直写 / external_edit**：证据范围内没有发生。
6. **pending 请求**：最终为 0；interview 请求自动取消，不需要额外真人动作。

## 8. 辅助证据与限制

- 延迟日志共 5 次 `status=ok`，`last_error=""`；最后一条完成于 07:21:39 UTC+08:00（`headless-codex-latency.log:3,6-9`）。这只证明代理调用未报 provider error，不替代上述状态与提交证据。
- 成功写入响应不打印 HTTP endpoint；C3 的 endpoint 判定已明确标为 **[INFERENCE]**，其余结论均有直接状态、工具输入、提交或文件证据。
- prereg 未给出完整的主观“内部术语”禁用词表；C4 按约定的机检口径判定 hash、条数和明确技术词，不扩展成文风审查。

## 9. 最终判定

**PASS。** C1–C4、C6 成立；C5 正向成立，单页负向分支未观察；I-1–I-7 均未触发。本轮证明“一个 Issue、一次计划批准、两文件任务门写入、双路径决策卡、预算内 done/approved”成立，但不证明未构造的单页缺失拒绝分支。
