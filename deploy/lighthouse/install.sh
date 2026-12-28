#!/bin/sh
# Linux amd64 with systemd. Run as root from the extracted release.
set -eu
cd "$(dirname "$0")"
if [ "$(id -u)" != 0 ]; then echo '请用 sudo 运行安装脚本' >&2; exit 1; fi
if [ "$(uname -m)" != x86_64 ] || ! command -v systemctl >/dev/null; then
 echo '需要 x86_64 Linux 和 systemd' >&2; exit 1
fi
ip=${1:-}
if ! printf '%s\n' "$ip" | awk -F. 'NF!=4 {exit 1} {for(i=1;i<=4;i++)if($i!~/^(0|[1-9][0-9]?[0-9]?)$/||$i>255)exit 1} END{if(NR!=1||$1==0||$1>=224||$1==127)exit 1}'; then
 echo '用法  sudo ./install.sh <公网 IPv4 地址>' >&2; exit 1
fi
sha256sum -c SHA256SUMS
unit=rhyaxon-lighthouse
state=/var/lib/$unit
bin=/usr/local/bin/rhyaxon-lighthouse
if [ ! -e /etc/systemd/system/$unit.service ] && command -v ss >/dev/null && ss -H -lntu | grep -q ':49285 '; then
 echo '49285 已被占用，请先确认是否已有灯塔服务。' >&2; exit 1
fi
if ! id "$unit" >/dev/null 2>&1; then
 useradd --system --user-group --home-dir "$state" --no-create-home --shell /usr/sbin/nologin "$unit"
fi
install -d -m 0700 -o "$unit" -g "$unit" "$state"
install -d /usr/local/bin
install -m 0755 lighthouse "$bin.new"
if [ ! -e "$state/lighthouse.json" ]; then
 runuser -u "$unit" -- "$bin.new" -state "$state" -init "$ip:49285"
fi
if [ -f "$bin" ]; then cp -p "$bin" "$bin.previous"; fi
mv -f "$bin.new" "$bin"
install -m 0644 rhyaxon-lighthouse.service /etc/systemd/system/
install -m 0755 lighthouse-admin /usr/local/bin/
systemctl daemon-reload
systemctl enable "$unit"
if ! (systemctl restart "$unit" && sleep 1 && systemctl is-active --quiet "$unit"); then
 if [ -f "$bin.previous" ]; then mv -f "$bin.previous" "$bin"; systemctl restart "$unit"; fi
 echo '启动失败，请查看 journalctl -u rhyaxon-lighthouse' >&2; exit 1
fi
echo "灯塔已启动。客户端填写 $ip，请确保 49285/TCP 和 UDP 已开放。"
echo '以下灯塔码可供多台设备在 24 小时内重复使用。需要新码时运行 sudo lighthouse-admin invite'
/usr/local/bin/lighthouse-admin invite
