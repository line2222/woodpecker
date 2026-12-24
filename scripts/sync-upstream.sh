#!/usr/bin/env bash
# 拉取并合并上游，然后自动把 import 路径改回自己的 module。
#
# 用法：
#   scripts/sync-upstream.sh
#
# 如果上游改动与本地冲突，git merge 会停下；解决冲突后执行：
#   scripts/fix-module-path.sh
# 再提交。
set -euo pipefail

cd "$(cd "$(dirname "$0")/.." && pwd)"

UPSTREAM_URL="${UPSTREAM_URL:-https://github.com/Autumn-27/woodpecker.git}"

if ! git remote get-url upstream >/dev/null 2>&1; then
  git remote add upstream "$UPSTREAM_URL"
fi

git fetch upstream
git merge --no-ff upstream/main || {
  echo
  echo "[sync] 合并中断（通常是冲突）。解决冲突后执行："
  echo "  scripts/fix-module-path.sh"
  echo "然后检查并提交。"
  exit 1
}

scripts/fix-module-path.sh
echo "[sync] 上游已合并，module 路径已修正；请检查 diff 后提交。"
