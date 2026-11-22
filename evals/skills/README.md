# evals/skills — 技能行为回归测试

把"技能里的规则"变成可重放的输入/期望对，检测 prompt 漂移或技能改写后行为是否退化。
这里评的是**技能的规则正文**（`~/.wuphf/wiki/team/playbooks/<slug>.md`），不是运行时包装器；
包装器只负责读正文并交给 MCP 工具。

## 布局

```
evals/skills/
  README.md                       — 本文件
  meeting-prep/
    001_full_structure.json       — 四小节 + 3 问 + 1 分支
  reports/                        — 运行产物（gitignored）
```

## Case 格式

```jsonc
{
  "id": "meeting-prep_001_full_structure",
  "skill": "meeting-prep",
  "description": "这条 case 防什么",
  "input": "给模型的对象/日期/上下文",
  "expect": {
    "must_include": ["必须出现的片段"],
    "must_not_include": ["禁止出现的片段"],
    "min_question_lines": 3,   // 形如 "1. ..." 的行
    "min_branch_lines": 1,     // 含 "→" 的行
    "notes": "口径说明"
  }
}
```

## 运行

```bash
python scripts/office/run-skill-eval.py \
  --skill meeting-prep \
  --cases evals/skills/meeting-prep \
  --model opencode-go/hy4-flash-free \
  --judge-model opencode-go/iceman-contributor-free
```

- 执行者按技能正文 + case input 产出交付物；
- 确定性断言先跑（must_include / must_not_include / 行数）；
- 可选 judge 用**另一个模型**、只看交付物和验收标准再判一次，降低自评偏差；
- 报告写到 `evals/skills/reports/<timestamp>.jsonl`，含每个 case 的 pass/fail、token 数和 judge 理由。

退出码：全部通过 0，否则 1。

## 与 Lauren 那套的对应关系

对应"eval playbook"的最小版：盲测（执行者不看期望）、跨模型 judge、可重放 case。
暂未实现的是 `/loop` 爬山——那需要自动修改技能正文并重跑，风险高，等有稳定基线再做。
