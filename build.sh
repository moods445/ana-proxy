#!/usr/bin/env bash
# 仅构建 ana-proxy（linux 静态二进制），随后可运行 ./deploy.sh 部署。
# 可用环境变量覆盖：TARGET_ARCH（默认 arm64）。
set -euo pipefail

ARCH="${TARGET_ARCH:-arm64}"
NAME="ana-proxy"

cd "$(dirname "$0")/src"

echo "==> 编译 ${NAME} (linux/${ARCH})"
CGO_ENABLED=0 GOOS=linux GOARCH="${ARCH}" go build -trimpath -ldflags="-s -w" -o "${NAME}" .
ls -lh "${NAME}"
