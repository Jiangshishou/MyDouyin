#!/usr/bin/env bash
set -euo pipefail

UPSTREAM_URL="https://github.com/margbug01/MyDouyin.git"

if ! git rev-parse --show-toplevel >/dev/null 2>&1; then
  echo "请在 Git 仓库目录中运行此脚本。" >&2
  exit 1
fi

if ! git remote get-url upstream >/dev/null 2>&1; then
  git remote add upstream "$UPSTREAM_URL"
fi

echo "正在拉取上游更新 (upstream/main)..."
git fetch upstream main --prune

if [ -n "$(git status --porcelain)" ]; then
  echo "当前工作区有未提交修改，请先 commit 或 stash 后再同步上游。" >&2
  exit 1
fi

ahead=$(git rev-list --count HEAD..upstream/main)
if [ "$ahead" -eq 0 ]; then
  echo "当前已是最新，与 upstream/main 同步。"
  exit 0
fi

echo "发现 $ahead 个上游新提交，开始合并..."
if git merge --no-edit upstream/main; then
  echo "合并成功！可执行 git push origin main 推送到你的 Fork 仓库。"
else
  echo "合并发生冲突，请解决冲突后执行 git commit，再执行 git push origin main。" >&2
  echo "如需放弃本次合并，可执行：git merge --abort" >&2
  exit 1
fi
