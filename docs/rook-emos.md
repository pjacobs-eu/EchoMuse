# Echo Spot 1st gen (rook) under emOS: overlay

This branch is one person's working state, published so others can read it,
build on it or take parts of it. It is not an install guide and it is not
upstream EchoMuse. It runs on one unit: serial ending 02ET, FireOS 5.5.6.9,
kaeru-patched LK, rooted, TWRP on the recovery partition.

What works on that unit, as a Home Assistant satellite: wake word on the
device, voice turns, volume keys, the mute button with the privacy driver,
WiFi set up from the touch screen, and the ring states drawn on the screen.

## What is on this branch

On top of upstream `main` at fd8c9d7:

| Part | Where | Upstream |
|---|---|---|
| Board profile: key codes, privacy state path, fixture, controller model name | `device/pkg/board`, `device/internal/bindings`, `controller/em_boards.py` | PR #1406 |
| emOS for the Spot's partitions and WiFi | `emos/init/init.c`, `emos/build.sh` | not sent, see #991 |
| Ring on the screen: the profile points the ring at `/dev/emring` | `device/pkg/board/hardware.go` | not sent, design question in #991 |
| `rookdisplay`: clock, ring, touch settings | `emos/rookdisplay/` | not sent |

The maintainer's own draft for the board profile is PR #1373. It has measured
microphone positions and stock audio paths that this branch does not.

## Do not

- **Do not use the controller's emOS update or firmware update on a Spot.**
  The Spot's `boot` is `mmcblk0p9` and `recovery` is `mmcblk0p10`. Upstream
  assumes the Dot 2 layout, where p10 is `boot`, so the emOS update writes a
  boot image over the Spot's recovery. Official firmware builds do not know
  the board either.
- **Do not give up the recovery partition.** `fastboot boot` fails on this
  unit, so TWRP on p10 is the way back. The init built here removes the p10
  device node at boot so that a stray write fails.
- **Do not `read()` `/dev/fb0`.** It panics this kernel. `mmap` is fine.

## emOS changes

`init.c`, built with `-DEMOS_ROOK`:

- Partitions: boot p9, system p11, cache p12, userdata p13.
- The p10 node is unlinked at boot (see above).
- Board detection by the idme device type `A10A33FOX2NUBK`.
- WiFi: BCM43569 on USB. Stock `/system/lib/modules/bcmdhd.ko` is loaded with
  no parameters and finds its firmware through `firmware_class.path`.
  Amazon's `wpa_supplicant` exits silently under emOS, so the image carries
  emOS's own (`emos/tools/build-wpa-supplicant.sh`), with busybox for DHCP.
- Bluetooth is not brought up.
- A `display` service runs `/data/local/bin/rookdisplay`. It lives on `/data`
  because the ramdisk must end below the kernel's log area at 0x44400000,
  4 MB above where it loads; the 3.4 MB display binary does not fit beside
  the rest.

`build.sh` passes `$EMOS_CFLAGS` to the compiler. The image is built from the
unit's own stock boot partition, which is not published:

```sh
EMOS_CFLAGS=-DEMOS_ROOK EMOS_SYSTEM_PART=11 EMOS_VERSION=rook-0.3 \
    ./build.sh boot-p9.img emos-rook-boot.img
```

It goes to p9 with `dd`, from rooted FireOS or TWRP. Getting back to TWRP
from emOS: a `boot-recovery` bootloader message in MISC (p8), which the
settings page writes; TWRP clears it.

Under emOS there is no adb, only the USB serial console
(`emos/tools/emconsole.py`).

## rookdisplay

A static arm64 Go program, no cgo.

```sh
cd emos/rookdisplay
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags="-s -w" -o rookdisplay .
```

- Draws a clock on the framebuffer (480x480, round).
- Creates `/dev/emring/frame` as a FIFO and reads the same 72 hex bytes the
  firmware writes to the i2c ring driver, then draws the twelve LEDs at the
  edge of the screen. The firmware needs no change beyond the path in the
  board profile.
- Touch (`mtk-tpd`, multitouch evdev): swipe down or long press on the clock
  opens settings. WiFi scan and join with an on-screen keyboard (writes
  `/data/emos/wpa.conf` and restarts the supplicant), IP address, brightness,
  restart, and reboot to recovery.
- `-shots <dir>` renders every screen to PNG on any machine, for layout work
  without the device.

The interface text is German and the time zone defaults to Europe/Berlin
(`-tz`).

## Controller

On this unit the controller is pinned in
`/data/local/etc/echomuse/controller.json` rather than left to mDNS:

```json
{"endpoints":[{"host":"<controller ip>","port":8767,"tls_port":8770}]}
```

A pulsing red or orange ring and dead keys mean no controller link.

## Not done, not tested

- Microphone angles in this branch are a guess (0/90/180/270). PR #1373 has
  measured ones.
- No speaker voicing: the Spot plays quieter than a Dot 2 at the same level.
- Light sensor, camera and Bluetooth are untouched.
- One spontaneous reboot was seen and not investigated.
- emOS partitions are a compile-time switch here. Upstream would want them
  per board at run time, in init and in the controller's emOS update.

## Credits

EchoMuse and emOS are Wil Bowes's work, MIT licensed, and so is everything
added on this branch. The first Spot profile and the hardware findings it
rests on are in #991.
