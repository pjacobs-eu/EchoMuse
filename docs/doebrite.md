# Echo Dot 3rd gen with clock (doebrite): overlay

This branch is one person's working state, published so others can read it,
build on it or take parts of it. It is not an install guide and it is not
upstream EchoMuse. It runs on one unit: serial ending 03K9, Fire OS 6.5.7.4
(NS65741), rooted with
[echo-mt8167-installer](https://github.com/Devily0204/echo-mt8167-installer)
1.0.3 (boot chain patch, OTA blocker and root ADB on slot B; slot A stock).

What works on that unit, on rooted Fire OS: the firmware finds every part by
name and registers with a controller, the clock shows the time, and the
controller installs new firmware on it over the network.

What does not exist yet: emOS for this board, and anything that starts at
boot. See "Not done".

## The board

The Dot 3's main board (`donut`) with a clock behind the fabric and SLC NAND
where the Dot 3 has eMMC.

| | |
|---|---|
| Amazon product id | `A30YDR2MK8HMRV` |
| SoC | MediaTek MT8167, 32-bit kernel 4.4.22 and userspace |
| Storage | SLC NAND, MTD. A/B slots, no recovery partition |
| Root | squashfs on a UBI block device, read-only. `/data` is UBIFS, 142 MB |
| LED ring | `is31fl3236` at i2c 0-003f, as on the Dot 3 |
| Clock | `lp5036` at i2c 0-0030 |
| Light sensor | `tsl2572` (IIO) |
| WiFi | MT7668 on SDIO, `wlan_mt76x8_sdio` |

Every name the Dot 3's board profile states is on this board under the same
name and number, so the profile is a copy of the Dot 3's. The microphone
angles, the echo canceller's settings and the speaker voicing in it were
measured on a Dot 3 and not on this board.

### Partitions

```
mtd0  brhgptpl_0   mtd6  idme_nand    mtd12 tee1
mtd1  reserve0     mtd7  brhgptpl_2   mtd13 boot_a   64 MB
mtd2  lk_a         mtd8  reserve2     mtd14 tee2
mtd3  lk_b         mtd9  misc         mtd15 boot_b   64 MB
mtd4  brhgptpl_1   mtd10 brhgptpl_3   mtd16 persist
mtd5  reserve1     mtd11 reserve3     mtd17 userdata
```

`persist` and `userdata` are UBI. The root filesystem, `/cache` and `/data`
are volumes inside `userdata`.

## Do not

- **Do not write `lk_a`, `lk_b` or any `brhgptpl_*`.** The way back into this
  board is the bootloader's fastboot (hold the action button while plugging
  in power). There is no BROM access with the bootloader locked, so a broken
  LK or partition table cannot be repaired. Everything else can be restored
  from a backup through fastboot.
- **Do not flash another model's images.** The Dot 3 (`donut`) is the same
  main board with eMMC; its boot images and its emOS do not fit NAND.
- **Do not use the controller's emOS install or emOS update on this board.**
  Both are written for `mmcblk0`. Under Fire OS the update is refused as
  "not running emOS".
- **Do not install firmware that does not know the board.** A build without
  the profile runs the Dot 2's layout, which exports a GPIO that is this
  board's amplifier clock. The controller on this branch refuses such a
  build; an unpatched controller does not.

## What is on this branch

| Part | Where |
|---|---|
| Board profile and fixture | `device/pkg/board` |
| Clock | `emos/doebritedisplay/` |
| Start script for rooted Fire OS | `emos/doebrite/fireos-start.sh` |
| `start_server.sh` and the config report without `/tmp` | `controller/device_payloads/`, `device/internal/config` |
| Controller: model name, firmware board check | `controller/em_boards.py`, `em_ota.py`, `em_routes_updates.py` |

## The clock

The board has no framebuffer. The clock is 34 single-colour LEDs behind an
LP5036, and the kernel's driver takes whole frames through sysfs:

```
/sys/bus/i2c/devices/0-0030/frame        36 bytes as 72 hex digits
/sys/bus/i2c/devices/0-0030/brightness   12 bytes as 24 hex digits
```

One byte per LED, in display order. The driver's device-tree `channel-map`
turns that order into chip outputs.

| LED | |
|---|---|
| 0, 1 | two dots left of the digits |
| 2-8 | digit 1, segments a b c d e f g |
| 9-15 | digit 2 |
| 16, 17 | the colon |
| 18-24 | digit 3 |
| 25-31 | digit 4 |
| 32 | timer indicator |
| 33 | alarm indicator |

Stock holds a lit LED at 155 and moves `brightness` from 5 to 255.

`doebritedisplay` is a static armv7 Go program with no dependencies:

```sh
cd emos/doebritedisplay
CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -ldflags="-s -w" -o doebritedisplay .
```

It draws hours and minutes once a second and follows the light sensor.
`-tz` sets the time zone (default Europe/Berlin), `-12h` the twelve-hour
clock, `-brightness 0-100` a fixed brightness. For the bench: `-show HI`,
`-walk` (each LED in turn, named), `-off`, and `-print`, which draws a frame
as text on any machine.

On Fire OS, Amazon's `displayd` writes the same two files. Stopping it does
not last: init starts it again, and it blanks the display as it comes up.
`doebritedisplay` therefore writes every frame, changed or not, and stops
`displayd` whenever it finds it running.

## Running on rooted Fire OS

Files, all under `/data/local/bin`:

```
server_a, server -> server_a   the firmware (device/compile.sh)
start_server.sh                controller/device_payloads/start_server.sh
doebritedisplay                the clock
fireos-start.sh                emos/doebrite/fireos-start.sh
```

and the controller in `/data/local/etc/echomuse/controller.json`:

```json
{"endpoints":[{"host":"<controller ip>","port":8767,"tls_port":8770}]}
```

Then, as root: `sh /data/local/bin/fireos-start.sh`. It enables the saved
WiFi network and runs DHCP, links the root image's busybox into
`/data/local/bin`, starts the clock and starts the supervisor. The first
start takes two minutes: the supervisor waits for an Amazon audio service
this build does not have.

What Fire OS 6 on this board does differently, each found on 03K9:

- **No `/tmp`, and none can be made**: the root is read-only. The supervisor
  logs to `/dev/echomuse` there, and the firmware's config report goes
  beside them.
- **No busybox in the PATH.** The controller calls it by name, so
  `start_server.sh` appends `/data/local/bin` to the PATH.
- **No Android WiFi framework.** `wpa_supplicant` runs as the init service
  `p2p_supplicant` with its control socket in `/data/misc/wifi/sockets`.
  Amazon's WiFi service disables the saved network on an unregistered
  device, and nothing runs DHCP.
- **Nothing in `/data` is run at boot.**
- **`/data` is 142 MB.** Stock had 39 MB of it free, and the controller
  installs the wake word files (20 MB) only where 50 MB stay free. 71 MB
  were Amazon's downloaded Alexa wake word models in `/data/davs`; with
  that directory emptied the files installed. Whether Amazon's asset
  service fills it again has not been watched for long.

## Updating over the network

The firmware update works on this board as on any other: the controller
writes the inactive slot under `/data/local/bin`, flips the link and
restarts the server. Checked on 03K9 against a controller built from this
branch: an uploaded build went from slot A to slot B and reported its new
version.

The controller on this branch reads a build for the board's product id
before it installs it, and refuses one without it. Checked on 03K9: the
official release was downloaded and refused, and the device kept its
firmware.

To get builds that know the board, point the controller at a repository
that publishes them (`github_repo` in the system settings), or upload the
binary on the Updates tab.

## emOS on NAND

emOS runs from flash on 03K9 in both boot slots (2026-12-24). The init builds
for this board with `-DEMOS_DOEBRITE`
(`EMOS_CFLAGS=-DEMOS_DOEBRITE emos/build.sh ...`, 32-bit init):

- `/system` is the squashfs in the UBI volume `system_a` or `system_b`,
  whichever one the bootloader made a `ubiblock` device for. `/data` is the
  UBIFS volume `userdata`. Both are found by volume name
  (`emos/init/ubicheck.c` is the off-target check). Each slot's kernel needs
  its own system volume's WiFi modules, so neither system volume is changed.
- The bootloader puts `ubi.mtd=persist,4096,4,0 ubi.mtd=userdata,4096,20,1
  ubi.block=1,<slot>` on the kernel's cmdline, so the kernel attaches UBI
  itself.
- The bootloader also appends `skip_initramfs` and a dm-verity root on every
  normal boot, and keeps only the first 199 bytes of the image's own cmdline.
  The packer renames the kernel's parameter (`keep_initramfs`,
  `SKIPS_INITRAMFS`), as for radar and donut. It needs GNU gzip to fit the
  kernel back into its space; Apple's does not.
- To everything init decides by board, this is the donut (WiFi on SDIO,
  FireOS 6 userspace).
- The image still has to be put into the installer's container
  (`doebrite_bootchain.wrap_boot_image`) before it goes into a slot. That
  code has no licence and is not in this repository.

### The boot slots

The patched partition table gives `boot_a` and `boot_b` a 64 MB window each
over a slot that is 0xF40000 bytes on the flash: `boot_a`'s window covers
`tee2`, `boot_b` and `persist`, and `boot_b`'s covers `persist` and the first
41 MB of `userdata`. Every kernel reports the 64 MB, the installer's recovery
included. **Never `dd`, `flash_erase` or `nandwrite` a boot partition.** Init
removes the raw MTD nodes for that reason.

`emos/doebrite/emslot.c` (`/sbin/em-slot`) is the one writer. It stops at
0xF40000, refuses the running slot, refuses a slot with a bad block, and
erases, writes and reads back one block at a time. It also keeps the
bootloader's slot record in `misc` (`emslotcheck.c` runs all of it against a
NAND in memory).

### Updating emOS over the network

**Irreversible territory: this writes a boot slot. The one guard is that it
only ever writes the slot that is NOT running, so a bad image leaves the Echo
booting the slot it already booted — no restore needed, the other slot is the
way back.** A/B, with the previous emOS as that way back:

1. The image for the slot that is not running is built and copied to
   `/data/emos/`.
2. `em-slot write <slot> <image>`, then `em-slot verify`.
3. `/data/emos/slot.pending` is written, then `em-slot activate <slot>`
   (seven boot attempts, not yet good), then a reboot.
4. When the Echo is back, `slot.pending` is removed. Init then records the slot
   as good. If the mark is still there after ten minutes, init selects the
   other slot and reboots.

Run on 03K9 by hand over WiFi, 2026-12-24: slot b written and booted from
slot a; left unconfirmed, it went back to slot a after ten minutes; confirmed,
it was recorded as good; slot a then updated from slot b the same way.

**What drives it.** The controller now builds and writes this update itself
(`controller/em_emos_update_doebrite.py`): `em_emos_ota` routes a doebrite
device's update to it and every other board stays on the mmcblk/dd path, and
the reconnect handler settles the trial (removes `slot.pending` on a matching
boot, reports a rollback otherwise). `em-slot` is built into the emOS image's
`/sbin` for doebrite alone, carried inside the release bundle.

**The build reference.** An update is built from `/data/emos/boot-ref.img`, the
un-wrapped Android boot image kept on the device. It carries this unit's own
kernel and DTBs — which the packer keeps — so only its ramdisk is rebuilt. It
is seeded at the first install (the first image written to a slot is also
written un-wrapped to `boot-ref.img`) and refreshed to the freshly-built image
after each successful update. Without it an update refuses rather than
un-wrapping a live slot to guess one.

Still open: the dashboard button and the capability that gates it. Not
measured: what the bootloader does when an unconfirmed slot runs out of
attempts, so an image that hangs before init is not covered by anything proven.
A reboot issued from the installer's RAM recovery does not boot the flashed
image; a power cycle does.

## Not done

- **No dashboard button yet.** The controller has the update path and the
  reconnect confirmation, but nothing in the UI offers it for this board and no
  capability gates it. It has not been run end to end against the device.
- **The installer's container is still needed** to make an image bootable,
  and it cannot be redistributed.
- **No voice turn has been run.** The wake word runs on the board
  (`listen state: local`), but the board has not been in a Home Assistant
  pipeline.
- Microphone angles, echo canceller and voicing are the Dot 3's.
- Bluetooth, the accelerometer (`lis2dw12`, tap to snooze) and the two left
  dots, timer and alarm indicators are untouched.

## Credits

EchoMuse and emOS are Wil Bowes's work, MIT licensed, and so is everything
added on this branch **except** the bootchain. Root on this board is
Devily0204's installer.

`emos/doebrite/bootchain/` (the LK container that makes an emOS image startable
on this board, its stage-2 loader, the flattened-devicetree helpers and the
tests) is **Devily0204's work**, from echo-mt8167-installer. It is included
with his permission, given to the branch maintainer on 2026-12-24, on the
condition that he is credited. It is **not** under the project's MIT licence:
used by permission, credit Devily0204. The exact licence label is still to be
settled with him before this branch is published.
