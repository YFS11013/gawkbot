#!/usr/bin/env python3
"""Replayable skill-behavior eval: actor output + deterministic checks + cross-model judge.

The skill body is the canonical playbook article (not the compiled MCP wrapper).
No network calls beyond the local `opencode run` CLI; no writes to the wiki.
"""
import shutil

import argparse
import json
import re
import subprocess
import sys
import time
from pathlib import Path

DEFAULT_SKILL_ROOT = Path.home() / ".wuphf" / "wiki" / "team" / "playbooks"


def strip_frontmatter(text: str) -> str:
    lines = text.splitlines()
    if lines and lines[0].strip() == "---":
        for i in range(1, len(lines)):
            if lines[i].strip() == "---":
                return "\n".join(lines[i + 1:]).strip()
    return text.strip()


def load_skill(skill: str, override: str | None) -> str:
    path = Path(override).expanduser() if override else DEFAULT_SKILL_ROOT / f"{skill}.md"
    if not path.exists():
        raise SystemExit(f"skill file not found: {path}")
    return strip_frontmatter(path.read_text(encoding="utf-8", errors="replace"))


def load_cases(case_dir: Path) -> list[dict]:
    files = sorted(case_dir.glob("*.json"))
    if not files:
        raise SystemExit(f"no case files in {case_dir}")
    cases = []
    for f in files:
        data = json.loads(f.read_text(encoding="utf-8"))
        for key in ("id", "input", "expect"):
            if key not in data:
                raise SystemExit(f"case {f.name} missing {key}")
        cases.append(data)
    return cases


def run_opencode(prompt: str, model: str) -> tuple[str, int, str]:
    exe = shutil.which("opencode") or shutil.which("opencode.cmd") or "opencode"
    use_shell = exe.lower().endswith((".cmd", ".bat"))
    try:
        proc = subprocess.run(
            [exe, "run", "--format", "json", "--model", model],
            input=prompt,
            text=True,
            capture_output=True,
            timeout=240,
            shell=use_shell,
        )
    except (OSError, subprocess.TimeoutExpired) as exc:
        return "", 0, f"runner failed: {exc}"
    text_parts: list[str] = []
    tokens = 0
    for line in proc.stdout.splitlines():
        line = line.strip()
        if not line.startswith("{"):
            continue
        try:
            ev = json.loads(line)
        except json.JSONDecodeError:
            continue
        part = ev.get("part") or {}
        if ev.get("type") == "text" and isinstance(part.get("text"), str):
            text_parts.append(part["text"])
        if ev.get("type") == "step_finish":
            tokens += int((part.get("tokens") or {}).get("total") or 0)
    err = (proc.stderr or "").strip()
    if proc.returncode != 0 and not text_parts:
        return "", tokens, err or f"exit {proc.returncode}"
    return "\n".join(text_parts).strip(), tokens, err


def actor_prompt(skill_body: str, case: dict) -> str:
    return (
        "你正在参加一个离线技能回归测试。严格按下面的技能规则完成任务，把交付物正文作为最终回答直接输出。\n"
        "不要调用任何工具，不要写解释性评价，不要输出 frontmatter。\n\n"
        "# 技能规则\n\n" + skill_body + "\n\n"
        "# 本次输入\n\n" + case["input"] + "\n"
    )


def section_lines(text: str, heading: str) -> list[str]:
    out: list[str] = []
    inside = False
    for line in text.splitlines():
        if line.strip().startswith("## "):
            inside = heading in line
            continue
        if inside and line.strip():
            out.append(line)
    return out


def deterministic_check(text: str, expect: dict) -> tuple[bool, list[str]]:
    problems: list[str] = []
    hay = text.lower()
    for frag in expect.get("must_include", []):
        if frag.lower() not in hay:
            problems.append(f"missing: {frag}")
    for i, group in enumerate(expect.get("any_of", [])):
        if not any(frag.lower() in hay for frag in group):
            problems.append(f"any_of[{i}] none matched: {group}")
    for frag in expect.get("must_not_include", []):
        if frag.lower() in hay:
            problems.append(f"forbidden: {frag}")
    questions = sum(1 for line in section_lines(text, "要问的问题")
                    if re.match(r"^\s*(?:\d+[.)]\s*|[-*]\s+)\S", line))
    branches = sum(1 for line in text.splitlines() if "→" in line)
    min_q = int(expect.get("min_question_lines", 0))
    min_b = int(expect.get("min_branch_lines", 0))
    if questions < min_q:
        problems.append(f"question lines {questions} < {min_q}")
    if branches < min_b:
        problems.append(f"branch lines {branches} < {min_b}")
    return not problems, problems


def judge_prompt(text: str, expect: dict) -> str:
    return (
        "你是独立评审，只看交付物正文和验收标准。不要相信作者自述。\n"
        "若交付物满足全部验收标准，输出 {\"pass\": true, \"reason\": \"...\"}；否则输出 {\"pass\": false, \"reason\": \"...\"}。\n"
        "判定规则：must_include / must_not_include 是子串匹配，不要求整行相等；any_of 每组至少匹配一个子串；min_*_lines 按行数统计。\n"
        "# 验收标准\n" + json.dumps(expect, ensure_ascii=False, indent=2) + "\n\n"
        "# 交付物正文\n" + text + "\n"
    )


def parse_judge(raw: str) -> tuple[bool | None, str]:
    m = re.search(r"\{.*\}", raw, flags=re.DOTALL)
    if not m:
        return None, "judge did not return JSON"
    try:
        data = json.loads(m.group(0))
    except json.JSONDecodeError as exc:
        return None, f"judge JSON invalid: {exc}"
    return bool(data.get("pass")), str(data.get("reason") or "")


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--skill", required=True, help="playbook slug, e.g. meeting-prep")
    ap.add_argument("--cases", required=True, help="directory containing case JSON files")
    ap.add_argument("--skill-file", default=None, help="override the canonical playbook path")
    ap.add_argument("--model", default="opencode-go/hy4-flash-free")
    ap.add_argument("--judge-model", default=None, help="second model for cross-model judgement")
    ap.add_argument("--output", default=None, help="report jsonl path")
    ap.add_argument("--dry-run", action="store_true", help="validate cases and print prompt size only")
    args = ap.parse_args()

    skill_body = load_skill(args.skill, args.skill_file)
    cases = load_cases(Path(args.cases).expanduser())
    if args.dry_run:
        for case in cases:
            print(f"{case['id']}: prompt_chars={len(actor_prompt(skill_body, case))}")
        print(f"skill_chars={len(skill_body)} cases={len(cases)}")
        return 0

    out_path = Path(args.output).expanduser() if args.output else (
        Path("evals/skills/reports") / f"{args.skill}-{int(time.time())}.jsonl"
    )
    out_path.parent.mkdir(parents=True, exist_ok=True)
    all_pass = True
    with out_path.open("w", encoding="utf-8") as fh:
        for case in cases:
            text, actor_tokens, err = run_opencode(actor_prompt(skill_body, case), args.model)
            case_out = out_path.parent / f"{case['id']}.md"
            case_out.write_text(text, encoding="utf-8")
            det_pass, det_problems = deterministic_check(text, case["expect"])
            judge_pass, judge_reason = None, "judge disabled"
            judge_tokens = 0
            if args.judge_model and text:
                raw, judge_tokens, jerr = run_opencode(judge_prompt(text, case["expect"]), args.judge_model)
                judge_pass, judge_reason = parse_judge(raw)
                if jerr:
                    judge_reason += f" | {jerr}"
            overall = det_pass and (judge_pass is not False) and bool(text)
            all_pass = all_pass and overall
            row = {
                "id": case["id"],
                "skill": args.skill,
                "model": args.model,
                "judge_model": args.judge_model,
                "deterministic_pass": det_pass,
                "deterministic_problems": det_problems,
                "judge_pass": judge_pass,
                "judge_reason": judge_reason,
                "overall_pass": overall,
                "actor_tokens": actor_tokens,
                "judge_tokens": judge_tokens,
                "output_chars": len(text),
                "output_file": str(case_out),
                "runner_error": err,
                "at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
            }
            fh.write(json.dumps(row, ensure_ascii=False) + "\n")
            print(f"{case['id']}: {'PASS' if overall else 'FAIL'} det={det_pass} judge={judge_pass} tokens={actor_tokens}+{judge_tokens}")
            if det_problems:
                print("  " + "; ".join(det_problems))
    print(f"report: {out_path}")
    return 0 if all_pass else 1


if __name__ == "__main__":
    raise SystemExit(main())
