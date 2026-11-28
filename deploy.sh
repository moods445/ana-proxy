#!/usr/bin/env bash
# 部署已构建的 ana-proxy 到 OpenWrt（请先运行 ./build.sh）。
# 可用环境变量覆盖：DEPLOY_HOST（默认 openwrt）、DEPLOY_DIR（默认 /root/xray）。
set -euo pipefail

HOST="${DEPLOY_HOST:-openwrt}"
DEST="${DEPLOY_DIR:-/root/xray}"
NAME="ana-proxy"

cd "$(dirname "$0")/src"
if [ ! -f "${NAME}" ]; then
	echo "未找到 ${NAME}，请先运行 ./build.sh" >&2
	exit 1
fi

echo "==> 上传到 ${HOST}:${DEST}/"
# 先上传临时文件再原子替换，避免覆盖正在运行的二进制时报 Text file busy。
TMP=".${NAME}.new"
scp "${NAME}" "${HOST}:${DEST}/${TMP}"

echo "==> 校验远端版本"
ssh "${HOST}" "chmod +x ${DEST}/${TMP} && mv ${DEST}/${TMP} ${DEST}/${NAME} && ${DEST}/${NAME} version"

echo "完成：${HOST}:${DEST}/${NAME}"
if ssh "${HOST}" "test -x /etc/init.d/ana-proxy"; then
	echo "提示：服务已安装，重启后生效：ssh ${HOST} /etc/init.d/ana-proxy restart"
fi
