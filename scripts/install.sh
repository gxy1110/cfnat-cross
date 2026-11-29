#!/usr/bin/env bash
# CFnat Cross 一键安装脚本（Debian / Ubuntu / Raspberry Pi OS）
# 用法:
#   sudo ./scripts/install.sh --bin dist/cfnat_linux_arm64
#   sudo ./scripts/install.sh --bin ./cfnat --data-dir /var/lib/cfnat
set -euo pipefail

BIN=""
DATA_DIR="/var/lib/cfnat"
OPT_DIR="/opt/cfnat"
NO_START=0

while [ $# -gt 0 ]; do
  case "$1" in
    --bin) BIN="$2"; shift 2 ;;
    --data-dir) DATA_DIR="$2"; shift 2 ;;
    --no-start) NO_START=1; shift ;;
    -h|--help)
      sed -n '2,8p' "$0"; exit 0 ;;
    *) echo "未知参数: $1"; exit 2 ;;
  esac
done

if [ "$(id -u)" != "0" ]; then
  echo "请使用 sudo 运行" >&2
  exit 1
fi

arch="$(uname -m)"
case "$arch" in
  x86_64|amd64) goarch="amd64" ;;
  aarch64|arm64) goarch="arm64" ;;
  armv7l|armv7|armhf) goarch="arm" ;;
  armv6l) goarch="arm" ;;
  i386|i686) goarch="386" ;;
  *) echo "不支持的架构: $arch" >&2; exit 1 ;;
esac

if [ -z "$BIN" ]; then
  for candidate in \
    "dist/cfnat_linux_${goarch}" \
    "dist/cfnat-linux-${goarch}" \
    "./cfnat" \
    "/opt/cfnat/cfnat"; do
    if [ -f "$candidate" ]; then BIN="$candidate"; break; fi
  done
fi
if [ -z "$BIN" ] || [ ! -f "$BIN" ]; then
  echo "找不到当前架构（${goarch}）的二进制。" >&2
  echo "请先构建： ./scripts/build.sh  或  GOOS=linux GOARCH=${goarch} go build -o cfnat ." >&2
  echo "然后用 --bin 指定文件。" >&2
  exit 1
fi

echo "==> 安装二进制到 ${OPT_DIR}/cfnat"
mkdir -p "$OPT_DIR" "$DATA_DIR"
install -m 0755 "$BIN" "${OPT_DIR}/cfnat.new"
mv -f "${OPT_DIR}/cfnat.new" "${OPT_DIR}/cfnat"

if [ ! -f "${DATA_DIR}/config.json" ]; then
  echo "==> 生成默认配置 ${DATA_DIR}/config.json"
  "${OPT_DIR}/cfnat" config init -data-dir "$DATA_DIR"
else
  echo "==> 保留已有配置 ${DATA_DIR}/config.json"
fi

if [ "$NO_START" = "1" ]; then
  echo "==> 已跳过服务安装（--no-start）"
  exit 0
fi

echo "==> 安装 systemd 服务"
"${OPT_DIR}/cfnat" service install -data-dir "$DATA_DIR" -bin "${OPT_DIR}/cfnat"

ip="$(hostname -I 2>/dev/null | awk '{print $1}')"
echo
echo "安装完成。"
echo "  管理界面: http://${ip:-127.0.0.1}:8080"
echo "  转发地址: ${ip:-127.0.0.1}:1234"
echo "  数据目录: ${DATA_DIR}"
echo "  查看状态: systemctl status cfnat-cross"
echo "  查看日志: journalctl -u cfnat-cross -f"
echo
echo "提示：优选与转发需要直连网络。树莓派如走旁路由透明代理，请执行： netmode static"
