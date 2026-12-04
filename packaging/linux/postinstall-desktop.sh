#!/bin/sh
# HS-PRX 安装 / 升级后脚本。
#   deb：configure <旧版本>（全新安装时旧版本为空）
#   rpm：$1 = 1 全新安装，>= 2 升级
# 不会自动 enable 服务：装完执行 systemctl enable --now hs-prx 即可。
set -e

if command -v update-desktop-database >/dev/null 2>&1; then
  update-desktop-database -q /usr/share/applications >/dev/null 2>&1 || true
fi
if command -v gtk-update-icon-cache >/dev/null 2>&1; then
  gtk-update-icon-cache -q -t -f /usr/share/icons/hicolor >/dev/null 2>&1 || true
fi

is_upgrade=0
case "${1:-}" in
  configure)
    if [ -n "${2:-}" ]; then is_upgrade=1; fi
    ;;
  1) ;;
  [2-9] | [1-9][0-9]*) is_upgrade=1 ;;
  *) exit 0 ;;
esac

# 系统级服务的固定目录（包内已登记，这里兜底并收紧权限）。
mkdir -p /etc/hs-prx /var/lib/hs-prx
chmod 0700 /etc/hs-prx /var/lib/hs-prx

have_systemd=0
if command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
  have_systemd=1
fi

was_active=0
if [ "$have_systemd" = 1 ] && systemctl is-active --quiet hs-prx.service; then
  was_active=1
fi
if [ "$have_systemd" = 1 ]; then
  systemctl daemon-reload >/dev/null 2>&1 || true
fi

# 把旧版（root 主目录 /root/.config/hs-prx、/root/.local/share/hs-prx）迁移到 /etc/hs-prx 与
# /var/lib/hs-prx。需要迁移且服务在运行时，migrate 会先停止服务；旧目录保留用于回滚。
migrate_ok=1
if migrate_out="$(/usr/bin/hs-prx daemon migrate --no-restart 2>&1)"; then
  case "$migrate_out" in
    *已迁移* | *跳过迁移*) echo "HS-PRX：$(printf '%s\n' "$migrate_out" | head -n 1)" ;;
  esac
else
  migrate_ok=0
  echo "HS-PRX：$migrate_out" >&2
  echo "HS-PRX：旧配置迁移失败，hs-prx 服务保持停止（旧目录未改动）。排查后请执行：sudo hs-prx daemon migrate && sudo systemctl start hs-prx" >&2
fi

# 升级时让运行中的服务换上新程序；迁移停止过的服务也在这里统一重新启动（只重启一次）。
if [ "$have_systemd" = 1 ] && [ "$was_active" = 1 ] && [ "$migrate_ok" = 1 ]; then
  if [ "$is_upgrade" = 1 ] || ! systemctl is-active --quiet hs-prx.service; then
    systemctl restart hs-prx.service >/dev/null 2>&1 ||
      echo "HS-PRX：hs-prx 服务重启失败，请执行 systemctl status hs-prx 查看原因" >&2
  fi
fi
exit 0
