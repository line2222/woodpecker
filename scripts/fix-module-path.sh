#!/usr/bin/env bash
# 把仓库内的 Go import / go.mod module 路径统一回自己的仓库。
#
# 用途：合并 upstream 后，上游代码里的 import 仍指向
#   github.com/Autumn-27/woodpecker
# 本脚本把它们改成
#   github.com/line2222/woodpecker
# 然后执行一次完整编译。
#
# 只改 *.go，不动 github.com/Autumn-27/norma 等第三方依赖。
set -euo pipefail

cd "$(cd "$(dirname "$0")/.." && pwd)"

MODULE="github.com/line2222/woodpecker"
UPSTREAM_MODULE="github.com/Autumn-27/woodpecker"

go mod edit -module "$MODULE"

# go.mod 已由 go mod edit 处理；这里只处理 Go 源码 import。
grep -rlZ --include='*.go' -- "$UPSTREAM_MODULE" . 2>/dev/null \
  | xargs -0 -r sed -i "s|${UPSTREAM_MODULE}|${MODULE}|g" || true

echo "[module] 已统一为 ${MODULE}"
go build ./...
echo "[module] go build ./... 通过"
