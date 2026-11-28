#!/usr/bin/env bash
# 构建 ana-proxy（linux 静态二进制）；-d 同时部署到 OpenWrt 并安装/重启自启动服务。
# 用法: ./build.sh [-d]
# 可覆盖环境变量：TARGET_ARCH（默认 arm64）、DEPLOY_HOST（默认 openwrt）、DEPLOY_DIR（默认 /root/xray）。
set -euo pipefail

DEPLOY=0
while getopts ":d" opt; do
	case "$opt" in
		d) DEPLOY=1 ;;
		*) echo "用法: $0 [-d]" >&2; exit 2 ;;
	esac
done
shift $((OPTIND - 1))
if [ "$#" -gt 0 ]; then
	echo "用法: $0 [-d]" >&2
	exit 2
fi

ARCH="${TARGET_ARCH:-arm64}"
HOST="${DEPLOY_HOST:-openwrt}"
DEST="${DEPLOY_DIR:-/root/xray}"
NAME="ana-proxy"

cd "$(dirname "$0")/src"

echo "==> 编译 ${NAME} (linux/${ARCH})"
CGO_ENABLED=0 GOOS=linux GOARCH="${ARCH}" go build -trimpath -ldflags="-s -w" -o "${NAME}" .
ls -lh "${NAME}"

if [ "${DEPLOY}" -eq 0 ]; then
	echo "完成：src/${NAME}（加 -d 自动部署）"
	exit 0
fi

echo "==> 上传到 ${HOST}:${DEST}/"
# 先上传临时文件再原子替换，避免覆盖正在运行的二进制时报 Text file busy。
TMP=".${NAME}.new"
scp "${NAME}" "${HOST}:${DEST}/${TMP}"

echo "==> 校验远端版本"
ssh "${HOST}" "chmod +x ${DEST}/${TMP} && mv ${DEST}/${TMP} ${DEST}/${NAME} && ${DEST}/${NAME} version"

echo "==> 安装/更新自启动服务（/etc/init.d/${NAME}）"
# 首次安装时在 20000~65535 随机选择端口并固定写入服务脚本；
# 重新部署未指定 -p 时沿用已有端口，访问地址保持不变。
ssh "${HOST}" "${DEST}/${NAME} install"

echo "完成：${HOST}:${DEST}/${NAME}"
