# 与 Grok Bot 的差距分析（2026-11-22）

> 证据档：`RESEARCH-2026-11-21-lauren-tan.md`（T1–T16）、`PLAN-CODING-OFFICE.md` §19–22、
> `DESIGN-DECISIONS.md` D9、`OFFICE-RULES.md` §3.1。
>
> 本文件只写**差距与取舍**。Grok Bot 的数字与一手/二手分级只在证据档里维护；
> 本文件转引时一律标"自报"，不把对方的自述当成可复现基准。

## 1. 结论

差距不在"会不会让 bot 写代码"，而在**规模、执行环境、验证深度和知识复利机制**。

我们复制了 Grok Bot 的"验证 → 硬约束 → 再放手"骨架：单写手、干净上下文审阅、worktree 隔离、
command 机检、审批闸门、diff 注入、never-started 看门狗、token 归因。
但我们**缺两层**：让 agent 真实运行产品（feature map + runtime verification），以及把纠正变成可评估技能
（skill eval + 跨模型 judge）。剩下的差距来自对方的产品形态和 lab 级资源，不是短期可补的。

## 2. 差距矩阵

| 维度 | Grok Bot（Lauren 自述） | 我们当前 | 差距性质 |
|---|---|---|---|
| 形态 | 产品化 always-on 团队；bot 有身份、登录、独立云电脑 | 本地 broker + 5 成员共享机器；`eng` 只有受限 shell | 架构性，短期不可补 |
| 规模 | 11,000 PR/月、约 227 贡献者、0.5% revert、每日稳定版（均为自报） | 单用户、单编码 bot；验证用 PR 已关闭 | 数量级差距，无直接可比性 |
| 执行环境 | 每台 bot 有云桌面、浏览器、终端；账号级连接器（Gmail/Drive/Slack/GitHub…） | worktree + `go test` + `git/gh` 白名单；无浏览器/CDP/computer use | **关键能力差距** |
| 验证 | feature map + CDP 驱动真实 UI + CPU trace/heap snapshot/模拟器；TLA+/Lean；Bombadil 属性测试；审的是视频/截图/形式化证明 | `command` 机检 + worktree diff 注入审阅 + wiki artifact | **最大可借差距**：我们没在跑真实产品，只验代码层 |
| 知识复利 | 每个失败模式 → skill；eval playbook：盲测 subagent + 跨模型 judge + `/loop` 爬山 | playbook → skill 编译、规则/权限/机制；没有 skill eval，也没有跨模型 judge | 机制差距 |
| 约束密度 | 禁 `useEffect`、禁注释、依赖图 CI、feature 共置；"最短路径=正确路径" | lint/CI/测试、bash 白名单、watchdog；没有那种机械封死 | 程度差距（600+ 重构 PR 的前置投入没做） |
| 自动化闭环 | 发版 → fuzz 全应用 → 自动开修复 PR → 自动合并 | 任务 → 机检 → 人审批 → 人决定 PR，不自动合并 | 部分是风险边界的有意选择，部分是能力差距 |
| 成本 | lab 内 token 近乎无限；自述 70% token 用于验证 | 免费 hy 档；实测验证占比 54.3%（lab 64.7%） | 结论同量级，预算完全不同 |

## 3. 我们同构/不差的部分

- **写单线程 + 干净上下文审阅**：单写手、审阅者不共享作者推理；这正是证据档里三篇工程文共同支持的主干。
- **证据制**：artifact 门、`command` 机检、决策日志、manifest、DRIFT 巡检——对应对方的
  "review verification artifacts, not code"。
- **机械约束优先于 prompt**：权限白名单、CI、watchdog、never-started 检查，都是"落机制不落记忆"
  （`OFFICE-RULES.md` §3 的强度排序）。
- **信任曲线**：审阅、审批、worktree 隔离先建好才放手；没有跳过前置投入直接开并发。
- **运维纪律**：同轮归档、版本化引用、漂移巡检、实测数字只在证据档维护——这些是对方论述里
  "infrastructure matters more than prompt"的同型实践。

## 4. 值得借的（按优先级）

1. **feature map + 运行时验证**：如果我们有可操作的真实产品面（CLI/UI），让 agent 自己跑起来、
   留截图/trace，而不是只验"测试绿了"。这是当前最明显的能力缺口。
2. **skill eval**：把每次纠正变成可回归的 skill，并用盲测/跨模型 judge 验证它真的改变了行为。
   **已有最小实现**（2026-11-22）：`evals/skills/` + `scripts/office/run-skill-eval.py`，
   单次实测 `meeting-prep` case 通过确定性断言与跨模型 judge（actor 20,864 / judge 14,359 tokens）；
   尚未做 `/loop` 自动爬山，也尚未覆盖全部技能。
3. **发版后 fuzz 外环**：自动发现问题 → 开修复 PR。我们目前没有持续运行的"产品自我检查"。
4. **把重复纠正固化成机械检查**：对方 600+ 重构 PR 的本质。我们最便宜可抄的一条：
   每次写"下次别这样"的 review 留言，先问能不能变成 lint/CI/白名单。

## 5. 不建议照搬

| 项 | 理由 |
|---|---|
| 20+ bot 并发 | 单 `eng` 尚未跑满；`OFFICE-RULES.md` §3.1 明令不靠加 bot 提质量 |
| 无条件自动合并 | 我们的风险边界与对方不同；PR 由人按可逆性决定 |
| lab 级无限 token | 我们是免费/低成本档；实测验证已占 54.3%，扩并发先算账 |
| 禁 `useEffect` / 禁注释 | React 场景解药，对 Go 仓库没有直接对应；借方法（封死坏捷径），不借清单 |

## 6. 口径与来源

- Grok Bot 的数字（11,000 PR、0.5% revert、70% verification token 等）全部是对方在演讲/访谈中的
  **自报**，没有第三方复现；分级与出处见 `RESEARCH-2026-11-21-lauren-tan.md` §1–§2。
- 我们的数字来自本地实测：主办公室 coding 76,306 tokens / review 90,525 tokens / 验证占比 54.3%；
  lab 为 68,932 / 126,211 / 64.7%。口径与脚本见 `PLAN-CODING-OFFICE.md` §19、§21。
- 安全边界与启用决策见 `DESIGN-DECISIONS.md` D9；派活规则见 `OFFICE-RULES.md` §3.1。

**结论边界**：这是一次静态对照，不是基准测试。两边任务、模型、代码库和风险模型都不同；
差距的意义在于指出"下一步可以补什么"，不在于证明谁更强。
