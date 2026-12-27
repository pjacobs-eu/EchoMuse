"""emOS update over the network for the Dot 3 with clock (doebrite).

This is the NAND/em-slot counterpart to em_emos_update.py, which updates the
amonet boards by reading and rewriting mmcblk0p10 with dd. doebrite cannot use
that path: its boot slots are raw NAND behind Devily0204's LK container, so the
image is built, wrapped and written with em-slot (emos/doebrite/emslot.c) into
the slot that is NOT running, A/B.

The flow, like em_emos_update.run_update, is pure async over an `io` contract
so it is testable without a device (tests/test_emos_doebrite_flow.py). The real
io is em_emos_ota's; this module decides, it does not touch aiohttp or a socket.

What makes this board different from the amonet path:

  - The build reference is NOT the running slot (that is wrapped, not a plain
    boot image). It is `/data/emos/boot-ref.img`, the un-wrapped emOS boot
    image, kept on the device from the install that first built emOS. Absent
    it, an OTA is refused and the wizard is the way in — we do not reconstruct
    a reference by un-wrapping a slot, because getting that wrong feeds a bad
    build straight into a boot slot.
  - The wrap restores a slice of THIS unit's `lk`, so lk is read off the
    device each time (em-slot dump) rather than carried.
  - The way back is the OTHER slot, kept as it was. There is no boot-good.img
    and no dd restore: a failed trial is the bootloader and init falling back
    to the slot that is still good (em-slot expire / the bootloader's own
    attempt count). So this module never writes the running slot.
"""
from __future__ import annotations

import base64
import hashlib
import importlib.util
import re
from pathlib import Path

import em_emos_build as build
from em_emos_update import (
    Refused, UNCHANGED, OK, init_supports_trial, _VERSION_SAFE,
    parse_os_release, running_emos,
)

# The bootchain is Devily0204's, under emos/doebrite/bootchain, outside the
# controller package; load it by path the way emos/build.sh loads this packer
# from the other direction.
def _bootchain_path() -> Path:
    # The controller image's Docker build context is controller/, which cannot
    # reach ../emos, so the image carries a byte-identical mirror beside this
    # module (controller/doebrite_bootchain, kept in step by
    # tests/test_doebrite_bootchain_mirror.py). Prefer it; fall back to the
    # canonical emos/doebrite/bootchain when running from a source checkout.
    here = Path(__file__).resolve().parent
    local = here / "doebrite_bootchain" / "bootchain.py"
    if local.exists():
        return local
    return here.parent / "emos" / "doebrite" / "bootchain" / "bootchain.py"


_BOOTCHAIN = _bootchain_path()


def _load_bootchain():
    # bootchain imports its FDT helpers as `from . import fdt`, so load it as a
    # module of a real package whose directory holds those files.
    import sys
    pkg_dir = _BOOTCHAIN.parent
    pkg_name = "em_doebrite_bootchain"
    if pkg_name not in sys.modules:
        pkg_spec = importlib.util.spec_from_file_location(
            pkg_name, pkg_dir / "__init__.py",
            submodule_search_locations=[str(pkg_dir)])
        pkg = importlib.util.module_from_spec(pkg_spec)
        sys.modules[pkg_name] = pkg
        pkg_spec.loader.exec_module(pkg)
    mod_name = pkg_name + ".bootchain"
    if mod_name not in sys.modules:
        spec = importlib.util.spec_from_file_location(mod_name, _BOOTCHAIN)
        mod = importlib.util.module_from_spec(spec)
        sys.modules[mod_name] = mod
        spec.loader.exec_module(mod)
    return sys.modules[mod_name]


# ── Paths on the device ─────────────────────────────────────────────────────

EMOS_DIR = "/data/emos"
BOOT_REF = f"{EMOS_DIR}/boot-ref.img"       # the un-wrapped build reference
LK_DUMP = f"{EMOS_DIR}/lk.read"             # where em-slot dump writes lk
NEW_SLOT = f"{EMOS_DIR}/new-slot.img"       # the wrapped image, before writing
SLOTMARK = f"{EMOS_DIR}/slot.pending"       # init's trial mark (init.c slot_trial)
EMSLOT = "/sbin/em-slot"
BLOCK = 0x40000
SLOT_BYTES = 0xF40000


# ── em-slot on the device: command strings and the parsing of their output ──

def status_cmd() -> str:
    # The OK sentinel ends the command: _emos_sh waits the whole timeout for a
    # reply without it, so every standalone command must print it. (The settle
    # probe runs em-slot status inline and prints OK once, at the very end.)
    return f"{EMSLOT} status; echo {OK}"


def parse_status(out: str) -> dict:
    """`running=a active=a slot_a=8f slot_b=8e record_block=0` -> a dict.

    running/active are 'a', 'b' or None (unknown); the slot bytes are ints or
    None. A line that does not parse gives all-None, so nothing downstream
    mistakes an empty read for a known state."""
    d = {"running": None, "active": None, "slot_a": None, "slot_b": None}
    m = re.search(r"running=(\w) active=(\w) slot_a=([0-9a-f]{2}) "
                  r"slot_b=([0-9a-f]{2})", out or "")
    if not m:
        return d
    run, act, a, b = m.groups()
    d["running"] = run if run in ("a", "b") else None
    d["active"] = act if act in ("a", "b") else None
    d["slot_a"] = int(a, 16)
    d["slot_b"] = int(b, 16)
    return d


def inactive_slot(status: dict) -> str | None:
    """The slot to write: the one that is NOT running. None if unknown."""
    run = status.get("running")
    if run == "a":
        return "b"
    if run == "b":
        return "a"
    return None


LK_NODE = "/dev/.em-lkread"             # throwaway mtd char node for the read


def dump_lk_cmd() -> str:
    """Read this unit's lk out to a file so it can be fetched. lk_a and lk_b
    are byte-for-byte identical on this board, so lk_a is enough.

    emOS keeps no /dev/mtd* nodes and the installed em-slot has no read path, so
    lk_a is found BY NAME in /proc/mtd and a throwaway char node is made for it
    exactly as em-slot's own open_mtd does — major 90, minor 2*number (the
    whole-device mtd char node). The node is removed whether or not the read
    worked; only a clean read prints OK, so a failure refuses upstream."""
    num = ("$(busybox grep '\"lk_a\"' /proc/mtd | busybox cut -d: -f1 "
           "| busybox tr -d 'mtd')")
    return (f"n={num}; busybox rm -f {LK_DUMP} {LK_NODE}; "
            f"busybox mknod {LK_NODE} c 90 $((n*2)) && "
            f"busybox dd if={LK_NODE} of={LK_DUMP} 2>/dev/null; "
            f"busybox rm -f {LK_NODE}; "
            f"busybox test -s {LK_DUMP} && echo {OK}")


# A read pulls the file one block at a time, each block ONE dd read
# (bs=READ_BLOCK, count=1) — never bs=1, which is a read() syscall per byte and
# turns a 9 MB reference into millions of them on the device.
READ_BLOCK = BLOCK * 2            # 512 KiB per round trip


def chunks(length: int):
    """Block index, and the bytes expected in that block, covering `length`."""
    index, off = 0, 0
    while off < length:
        yield index, min(READ_BLOCK, length - off)
        index += 1
        off += READ_BLOCK


def file_size_cmd(path: str) -> str:
    return f"busybox stat -c %s {path} 2>/dev/null || echo MISSING; echo {OK}"


def parse_size(out: str) -> int | None:
    # The size is the one all-digit line; MISSING and the OK sentinel are not.
    for line in (out or "").splitlines():
        s = line.strip()
        if s.isdigit():
            return int(s)
    return None


def read_chunk_cmd(path: str, index: int) -> str:
    # One dd read of a whole block, base64 on the wire. The last block is
    # short; dd returns the remainder at EOF (one read() of a regular file is
    # full-length until then), and parse_chunk checks the length.
    dd = (f"busybox dd if={path} bs={READ_BLOCK} skip={int(index)} count=1 "
          f"2>/dev/null | busybox base64")
    return f"echo CHUNK_BEGIN; {dd}; echo CHUNK_END; echo {OK}"


def parse_chunk(out: str, count: int) -> bytes | None:
    b64 = _between(out, "CHUNK_BEGIN", "CHUNK_END")
    if b64 is None:
        return None
    try:
        data = base64.b64decode(b64, validate=False)
    except Exception:
        return None
    return data if len(data) == count else None


def write_slot_cmd(slot: str) -> str:
    return (f"{EMSLOT} write {slot} {NEW_SLOT} && {EMSLOT} verify {slot} "
            f"{NEW_SLOT} && echo {OK}")


def activate_cmd(slot: str) -> str:
    return f"{EMSLOT} activate {slot} && echo {OK}"


def confirm_cmd() -> str:
    return f"{EMSLOT} confirm && echo {OK}"


OS_RELEASE = "/etc/os-release"


def settle_probe_cmd() -> str:
    """One read of everything the reconnect handler needs: the slot record,
    the running version, the trial mark, whether a pushed image is still on
    /data (an update started and did not finish), and whether the build
    reference is present (so the dashboard can say why an update is not ready)."""
    # em-slot status runs inline here WITHOUT its own OK — the probe prints the
    # sentinel once, at the very end, or _emos_sh would stop reading after the
    # status block and miss the rest.
    return (
        f"echo STATUS_BEGIN; {EMSLOT} status; echo STATUS_END; "
        f"echo OSR_BEGIN; busybox cat {OS_RELEASE} 2>/dev/null; echo OSR_END; "
        f"echo MARK_BEGIN; busybox cat {SLOTMARK} 2>/dev/null; echo MARK_END; "
        f"echo LEFT:$(busybox test -f {NEW_SLOT} && echo yes || echo no); "
        f"echo REF:$(busybox test -f {BOOT_REF} && echo yes || echo no); "
        f"echo {OK}")


def parse_settle(out: str) -> dict:
    """The settle probe's output. Empty running+version means it did not
    answer (shell plane not up), so the caller can retry rather than act."""
    status = parse_status(_between(out, "STATUS_BEGIN", "STATUS_END") or "")
    osr = parse_os_release(_between(out, "OSR_BEGIN", "OSR_END") or "")
    version, build = running_emos(osr)
    mark = parse_mark(_between(out, "MARK_BEGIN", "MARK_END") or "")
    return {
        "running": status["running"],
        "version": version,
        "build": build,
        "mark": mark,
        "rollback": None,               # this board keeps no rollback record
        "leftover": "LEFT:yes" in (out or ""),
        "ref_present": "REF:yes" in (out or ""),
    }


# The boards whose emOS lives in raw NAND behind the LK container and updates
# through em-slot rather than an mmcblk image. The dashboard asks this to know
# whether the network update needs em-slot and a build reference on the device.
BOARDS = frozenset({"doebrite", "crumpet"})


def uses_slot_update(board) -> bool:
    return board in BOARDS


def slot_update_ready(st: dict):
    """Whether a connected slot-update device can be updated over the network,
    and a reason when it cannot. From the settle probe, so it costs no extra
    round trip. em-slot must report a boot slot (so it is on the image and
    runs) and a build reference must be on /data to build from."""
    if not st or st.get("running") is None:
        return False, ("this emOS image's em-slot did not report a boot slot, "
                       "so it cannot update its boot slots over the network")
    if not st.get("ref_present"):
        return False, ("this Echo has no emOS build reference on it yet, so an "
                       "update cannot be built — reinstall emOS once to seed it")
    return True, None


def mark_cmd(image_id: str, build_id: str, version: str, slot: str) -> str:
    rec = f"id={image_id}\nbuild={build_id}\nversion={version}\nslot={slot}\n"
    b64 = base64.b64encode(rec.encode()).decode()
    return (f"echo {b64} | busybox base64 -d > {SLOTMARK} && busybox sync && "
            f"echo MARK_BEGIN; busybox cat {SLOTMARK}; echo MARK_END; "
            f"echo {OK}")


def parse_mark(text: str) -> dict:
    d = {}
    for line in (text or "").splitlines():
        if "=" in line:
            k, v = line.split("=", 1)
            d[k.strip()] = v.strip()
    return d


def clear_mark_cmd() -> str:
    return f"busybox rm -f {SLOTMARK}; busybox sync; echo {OK}"


def cleanup_cmd() -> str:
    return f"busybox rm -f {NEW_SLOT} {LK_DUMP}; echo {OK}"


REBOOT_CMD = "busybox sync; busybox reboot -f"


def _between(out: str, a: str, b: str) -> str | None:
    if not out:
        return None
    i = out.find(a)
    j = out.find(b, i + len(a)) if i >= 0 else -1
    if i < 0 or j < 0:
        return None
    return out[i + len(a):j].strip()


# ── The build: reference + lk + init -> the wrapped slot image ──────────────

def build_slot_image(reference: bytes, lk: bytes, init_binary: bytes,
                     version: str, slot: str, sbin: dict = None,
                     build_id: str = "", board: str = "doebrite") -> dict:
    """Build the emOS boot image for `slot` and wrap it for this board's LK.

    `board` picks em_emos_build's recipe and initramfs handling. The crumpet is
    the clockless doebrite on the same NAND and LK; both are slot-update boards
    (BOARDS), so both reach here, and their recipes are identical.

    The pre-wrap image is returned too (`ref` for the device to keep as the
    next build's reference). Raises build.BuildError on any build refusal and
    ValueError on a wrap refusal."""
    bc = _load_bootchain()
    info = build.build_emos_image(reference, init_binary, version, build_id,
                                  sbin, None, board)
    image = info["image"]
    wrapped, manifest = bc.wrap_boot_image(image, lk, slot)
    return {
        "image": image,                 # un-wrapped, the next boot-ref
        "wrapped": wrapped,             # what goes into the slot
        "wrapped_md5": hashlib.md5(wrapped).hexdigest(),
        "image_md5": hashlib.md5(image).hexdigest(),
        "manifest": manifest,
        "version": version,
        "build_id": info.get("build_id", build_id),
    }


# ── Reading a file off the device, verified by size ─────────────────────────

async def _read_file(io, path: str, max_len: int) -> bytes | None:
    """Pull a file off the device over base64, in chunks. None if it is
    missing, too big, or a chunk did not come back intact."""
    length = parse_size(await io.sh(file_size_cmd(path), 30.0))
    if length is None or length == 0 or length > max_len:
        return None
    parts = []
    for index, n in chunks(length):
        data = parse_chunk(await io.sh(read_chunk_cmd(path, index), 120.0), n)
        if data is None or io.relink() != "same":
            return None
        parts.append(data)
    out = b"".join(parts)
    return out if len(out) == length else None


# ── The update ──────────────────────────────────────────────────────────────

async def run_update(io) -> str:
    """Update the device `io` is connected to. Returns the version installed;
    raises Refused with the reason otherwise. Never writes the running slot."""
    # 1. Which slot runs, which slot takes the image.
    await io.step("Checking the device")
    status = parse_status(await io.sh(status_cmd(), 30.0))
    target = inactive_slot(status)
    if target is None:
        raise Refused("could not tell which boot slot is running" + UNCHANGED)

    # 2. The build reference and this unit's lk, off the device.
    await io.step("Reading the build reference")
    reference = await _read_file(io, BOOT_REF, 32 * 1024 * 1024)
    if reference is None:
        raise Refused(
            "this Echo has no emOS build reference on it, so an update cannot "
            "be built without one; reinstall emOS from the wizard" + UNCHANGED)
    # Dump lk to a file, then read it back.
    out = await io.sh(dump_lk_cmd(), 60.0)
    if OK not in (out or ""):
        raise Refused("could not read this Echo's bootloader to wrap the "
                      "image against" + UNCHANGED)
    lk = await _read_file(io, LK_DUMP, 4 * 1024 * 1024)
    if lk is None:
        raise Refused("could not read this Echo's bootloader intact"
                      + UNCHANGED)

    # 3. The payload for this kernel's architecture.
    arch = build.reference_kernel_arch(reference)
    init_bin, sbin, version = await io.payload(arch)
    if not _VERSION_SAFE.fullmatch(version or ""):
        raise Refused(f"{version!r} is not a usable version string" + UNCHANGED)
    if not init_supports_trial(init_bin):
        raise Refused(
            f"emOS {version}'s init cannot roll a failed update back by "
            f"itself, so it is not installed over the network" + UNCHANGED)

    # 4. Build for the INACTIVE slot and wrap.
    await io.step(f"Building emOS {version} for slot {target}")
    try:
        info = await io.offload(build_slot_image, reference, lk, init_bin,
                                version, target, sbin, "", io.board)
    except (build.BuildError, ValueError) as e:
        raise Refused(f"{e}" + UNCHANGED)
    wrapped = info["wrapped"]

    # 5. Push the wrapped image to /data, verified.
    await io.step(f"Sending the image ({len(wrapped):,} bytes)")
    why = await io.send(wrapped, NEW_SLOT)
    if why:
        await io.sh(cleanup_cmd(), 20.0)
        raise Refused(f"sending the image failed: {why}" + UNCHANGED)
    if io.relink() != "same":
        await io.sh(cleanup_cmd(), 20.0)
        raise Refused("the device reconnected during the transfer"
                      + UNCHANGED + "; try again")

    # 6. Write the inactive slot and verify. The running slot is untouched, so
    # a failure here needs no restore: the device still boots what it boots.
    await io.step(f"Writing slot {target} — do not unplug the Echo")
    out = await io.sh(write_slot_cmd(target), 180.0)
    if OK not in (out or ""):
        await io.sh(cleanup_cmd(), 20.0)
        raise Refused("the image did not write to the slot and verify; the "
                      "running slot is untouched" + UNCHANGED)

    # 7. Mark the trial, then point the bootloader at the new slot.
    out = await io.sh(mark_cmd(info["image_md5"], info["build_id"], version,
                               target), 30.0)
    mark = parse_mark(_between(out, "MARK_BEGIN", "MARK_END") or "")
    if mark.get("version") != version or mark.get("slot") != target:
        await io.sh(cleanup_cmd(), 20.0)
        raise Refused("could not write the trial mark" + UNCHANGED)

    out = await io.sh(activate_cmd(target), 30.0)
    if OK not in (out or ""):
        # The slot is written but not selected; clearing the mark leaves the
        # device exactly as it was, still booting the running slot.
        await io.sh(clear_mark_cmd(), 20.0)
        await io.sh(cleanup_cmd(), 20.0)
        raise Refused("could not select the new slot; it was not activated"
                      + UNCHANGED)

    # 7b. Keep the build reference current. info["image"] is the un-wrapped
    # image just built; it carries this device's own kernel and DTBs (the
    # packer keeps them from the old reference), so it is a valid reference for
    # the next update regardless of which slot ends up booting. Best effort:
    # the old reference is still valid, so a failed refresh must not fail the
    # update. The first reference is seeded at install (docs/doebrite.md).
    why = await io.send(info["image"], BOOT_REF)
    if why:
        await io.step(f"(could not refresh the build reference: {why})")

    # 8. Restart into it. Confirmation is the reconnect handler clearing the
    # mark; init's slot_trial() then records the slot good, or rolls back to
    # the other slot after its deadline.
    await io.step(f"Restarting into emOS {version}")
    await io.record(version, info["build_id"])
    await io.sh(REBOOT_CMD, 20.0)
    return version


async def settle_on_connect(sh, board=None):
    """A freshly connected doebrite device: record its emOS, and settle a
    trial mark the update task is no longer around to settle.

    `board` is accepted for one shared call site with the amonet path and
    unused here: doebrite settles from its NAND slot record, not a partition
    image, so there is no boot device to resolve.

    The counterpart to em_emos_update.settle_on_connect. Stateless: the mark
    names the slot and version it was written for, so "the device booted that,
    on that slot, and reached us" is decidable from the device alone. Returns
    (status, verdict) with the same vocabulary the reconnect handler shares:
    confirm, rolled_back, incomplete, none.

      - mark present, running slot and version match it -> confirm: clear the
        mark (which lets init record the slot good) and record the slot good
        directly too, then tidy up.
      - mark present, they do not match -> the bootloader or init fell back to
        the other slot: rolled_back. Clear the stale mark and tidy up.
      - no mark but a pushed image is still on /data -> incomplete. Tidy up.
      - otherwise none.
    """
    st = parse_settle(await sh(settle_probe_cmd(), 30.0))
    if st["running"] is None and not st["version"]:
        return {}, "none"
    mark = st["mark"]
    if mark:
        booted = (st["running"] == mark.get("slot")
                  and st["version"] == mark.get("version"))
        verdict = "confirm" if booted else "rolled_back"
    else:
        verdict = "incomplete" if st["leftover"] else "none"

    if verdict == "confirm":
        await sh(clear_mark_cmd(), 20.0)
        await sh(confirm_cmd(), 30.0)
    elif verdict in ("rolled_back", "incomplete"):
        await sh(clear_mark_cmd(), 20.0)
    if verdict != "none":
        await sh(cleanup_cmd(), 20.0)
    return st, verdict
