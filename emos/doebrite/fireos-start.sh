#!/system/bin/sh
# Echo Dot 3rd gen with clock (doebrite) on rooted Fire OS 6: bring WiFi up,
# start the clock and start EchoMuse.
#
# This is what runs EchoMuse on the board while it still boots Amazon's
# userspace. Nothing here survives a reboot or writes outside /data and /dev.
# Run it as root:
#
#   adb shell /system/bin/sh /data/local/bin/fireos-start.sh
#
# It is not started at boot. Fire OS 6 runs nothing from /data, so a boot
# hook means a line in the boot image's init scripts (docs/doebrite.md).

BIN=/data/local/bin
WPA="wpa_cli -p /data/misc/wifi/sockets -i wlan0"

# ── WiFi ─────────────────────────────────────────────────────────────────────
# There is no Android WiFi framework on this build. wpa_supplicant runs as
# the init service p2p_supplicant from /data/misc/wifi/wpa_supplicant.conf,
# and Amazon's own WiFi service leaves the saved network disabled while the
# device is unregistered (03K9, 2026-12-24: wpa_state=INACTIVE, the network
# flagged DISABLED, twenty minutes after it had been joined by hand).
# Nothing runs DHCP either.
$WPA enable_network all >/dev/null 2>&1
$WPA reassociate >/dev/null 2>&1
i=0
while [ $i -lt 20 ]; do
    case "$($WPA status 2>/dev/null)" in *wpa_state=COMPLETED*) break ;; esac
    sleep 1
    i=$((i + 1))
done
dhcpcd -t 20 wlan0 >/dev/null 2>&1

# ── The controller's tools ───────────────────────────────────────────────────
# start_server.sh puts /data/local/bin on the PATH for this. The root-ADB
# boot image carries a busybox; link it rather than copy it.
[ -e $BIN/busybox ] || ln -s /sbin/root-adb/busybox $BIN/busybox 2>/dev/null

# ── The clock ────────────────────────────────────────────────────────────────
# doebritedisplay stops Amazon's displayd by itself and keeps it stopped.
if [ -x $BIN/doebritedisplay ] && ! ps | grep -q '[d]oebritedisplay'; then
    $BIN/doebritedisplay >/dev/null 2>&1 &
fi

# ── EchoMuse ─────────────────────────────────────────────────────────────────
# The supervisor waits up to two minutes for an Amazon audio service this
# build does not have, then starts the server.
if ! ps | grep -q '[/]data/local/bin/server$'; then
    /system/bin/sh $BIN/start_server.sh >/dev/null 2>&1 &
fi
