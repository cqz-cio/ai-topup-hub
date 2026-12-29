"""离线核对交接分支的提交、受版本管理的源码和新文件。"""
import argparse
from pathlib import Path
import re
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]
BRANCH = "codex/handoff-20261229"
BASE = "bfc9ea7651f276a1afc8bd8293e4159463fadbc7"


def git(*args):
    return subprocess.run(
        ["git", "--no-pager", *args], cwd=ROOT, stdin=subprocess.DEVNULL,
        capture_output=True, timeout=35, check=True,
    ).stdout.decode("utf-8", "replace").strip()


def verify():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--commit", help="指定交接时保存的完整 40 位提交号")
    args = parser.parse_args()
    if args.commit and not re.fullmatch("[0-9a-fA-F]{40}", args.commit):
        parser.error("需要完整的 40 位提交号")
    target = args.commit or "refs/remotes/origin/" + BRANCH
    expected = git("rev-parse", "--verify", target + "^{commit}")
    current = git("rev-parse", "--verify", "HEAD")
    if current != expected:
        raise SystemExit(f"当前提交 {current} 与交接目标 {expected} 不一致，未更改工作区。")
    git("merge-base", "--is-ancestor", BASE, current)
    if git("status", "--porcelain=v1", "--untracked-files=all"):
        raise SystemExit("存在本地改动或未跟踪文件，请先用 git status 检查。未更改工作区。")
    for path in (
        "scripts/init-dev.py", "docs/development-handoff.md", "config.yml.example",
        "frontend/admin/pnpm-lock.yaml", "frontend/user/pnpm-lock.yaml",
        "redemption-center/package-lock.json", "internal/modules/coupon/domain/reward.go",
        "redemption-center/server/codex-credits.mjs", "frontend/shared/turnstile.ts",
    ):
        if not (ROOT / path).is_file():
            raise SystemExit("缺少开发文件 " + path)
    print("提交和工作区检查通过，已忽略的本机配置、依赖与运行数据不在检查范围内。")
    print("commit", current)
    print("tree  ", git("rev-parse", "HEAD^{tree}"))


if __name__ == "__main__":
    try:
        verify()
    except (OSError, subprocess.SubprocessError) as exc:
        sys.exit(f"Git 核验未完成，请使用完整克隆并确认已获取交接分支。{exc}")
