"""The doebrite emOS update flow, against a simulated device.

em_emos_update_doebrite.run_update is pure async over an `io` contract. This
drives it against a Device that answers the exact command strings the module
emits and holds a small in-memory model of the two slots, the boot control
record and /data. The real build is stubbed through io.offload (it needs a
kernel, an init and GNU gzip; build_slot_image's composition is covered
separately), so these tests are about the ORCHESTRATION: what is read, what is
written, in what order, and that the running slot is never touched.
"""
import asyncio
import base64

import pytest

import em_emos_update_doebrite as d
from em_emos_update import Refused, OK


def run(coro):
    return asyncio.run(coro)


class Device:
    def __init__(self, running="a", ref=b"REFERENCE-IMAGE" * 100,
                 lk=b"LKDATA" * 1000, slot_a=0x8f, slot_b=0x8e):
        self.running = running
        self.slot_a, self.slot_b = slot_a, slot_b
        self.files = {}
        if ref is not None:
            self.files[d.BOOT_REF] = ref
        self.lk = lk
        self.slots = {"a": b"", "b": b""}
        self.reboots = 0
        self.activated = None
        self.lk_dump_fails = False
        self.write_fails = False
        self.activate_fails = False

    def sh(self, cmd):
        if cmd == d.status_cmd():
            return (f"running={self.running} active={self.running} "
                    f"slot_a={self.slot_a:02x} slot_b={self.slot_b:02x} "
                    f"record_block=0\n")
        if cmd == d.dump_lk_cmd():
            if self.lk_dump_fails:
                return "em-slot: cannot open lk_a\n"
            self.files[d.LK_DUMP] = self.lk
            return f"dumped lk_a {len(self.lk)} bytes\n{OK}\n"
        if cmd.startswith("busybox stat -c %s "):
            path = cmd.split()[4]
            return f"{len(self.files[path])}\n" if path in self.files else "MISSING\n"
        if cmd.startswith("echo CHUNK_BEGIN;"):
            # read_chunk_cmd: busybox dd if=PATH bs=READ_BLOCK skip=INDEX count=1
            parts = cmd.split()
            path = next(p[3:] for p in parts if p.startswith("if="))
            bs = int(next(p[3:] for p in parts if p.startswith("bs=")))
            index = int(next(p[5:] for p in parts if p.startswith("skip=")))
            chunk = self.files.get(path, b"")[index * bs:index * bs + bs]
            return "CHUNK_BEGIN\n" + base64.b64encode(chunk).decode() + "\nCHUNK_END\n"
        if cmd.startswith(f"{d.EMSLOT} write "):
            slot = cmd.split()[2]
            assert slot != self.running, "the running slot must never be written"
            if self.write_fails:
                return "em-slot: a block did not read back\n"
            self.slots[slot] = self.files.get(d.NEW_SLOT, b"")
            return f"slot {slot} holds the image (10 blocks changed)\nidentical\n{OK}\n"
        if cmd.startswith("echo ") and d.SLOTMARK in cmd and "base64 -d" in cmd:
            b64 = cmd.split()[1]
            self.files[d.SLOTMARK] = base64.b64decode(b64)
            text = self.files[d.SLOTMARK].decode()
            return f"MARK_BEGIN\n{text}MARK_END\n"
        if cmd.startswith(f"{d.EMSLOT} activate "):
            slot = cmd.split()[2]
            if self.activate_fails:
                return "em-slot: misc has no erased block\n"
            self.activated = slot
            return f"{OK}\n"
        if d.SLOTMARK in cmd and "rm -f" in cmd:
            self.files.pop(d.SLOTMARK, None)
            return f"{OK}\n"
        if cmd.startswith("busybox rm -f"):
            for p in (d.NEW_SLOT, d.LK_DUMP):
                self.files.pop(p, None)
            return f"{OK}\n"
        if cmd == d.REBOOT_CMD:
            self.reboots += 1
            return ""
        raise AssertionError(f"unexpected command: {cmd!r}")


class IO:
    def __init__(self, dev, build_info=None, version="0.12-doebrite.9",
                 relink="same", relink_after_send=None):
        self.dev = dev
        self.version = version
        self._relink = relink
        self._relink_after_send = relink_after_send or relink
        self.steps = []
        self.recorded = None
        self.sent = {}
        self.fail_send_to = None
        self.build_info = build_info or {
            "image": b"UNWRAPPED", "wrapped": b"WRAPPED-IMAGE" * 10,
            "wrapped_md5": "w", "image_md5": "m", "manifest": {},
            "version": version, "build_id": "bid",
        }

    async def sh(self, cmd, timeout):
        return self.dev.sh(cmd)

    async def send(self, data, dest):
        if dest == self.fail_send_to:
            return "no space left on device"
        self.sent[dest] = data
        self.dev.files[dest] = data
        self._relink = self._relink_after_send
        return ""

    async def payload(self, arch):
        return (b"INIT-BINARY-supports-trial", {"busybox": b"x"}, self.version)

    async def offload(self, fn, *args):
        if fn is d.build_slot_image:
            return self.build_info
        return fn(*args)

    async def step(self, msg, log=True):
        self.steps.append(msg)

    async def record(self, version, build):
        self.recorded = (version, build)

    async def sleep(self, s):
        pass

    def now(self):
        return 0.0

    def relink(self):
        return self._relink

    board = "doebrite"


@pytest.fixture(autouse=True)
def _trial_and_arch(monkeypatch):
    # Keep the flow tests off the real build/arch/init checks.
    monkeypatch.setattr(d, "init_supports_trial", lambda b: True)
    monkeypatch.setattr(d.build, "reference_kernel_arch", lambda ref: "arm")
    yield


def test_an_update_writes_the_inactive_slot_marks_and_reboots():
    dev = Device(running="a")
    io = IO(dev)
    version = run(d.run_update(io))
    assert version == "0.12-doebrite.9"
    assert io.sent[d.NEW_SLOT] == io.build_info["wrapped"]
    assert dev.slots["b"] == io.build_info["wrapped"]      # inactive slot written
    assert dev.slots["a"] == b""                           # running slot untouched
    assert dev.activated == "b"
    assert d.parse_mark(dev.files[d.SLOTMARK].decode())["slot"] == "b"
    assert dev.reboots == 1
    assert io.recorded == ("0.12-doebrite.9", "bid")
    # The build reference is refreshed to the un-wrapped image just built.
    assert io.sent[d.BOOT_REF] == io.build_info["image"]


def test_a_failed_reference_refresh_does_not_fail_the_update():
    # The old reference is still valid, so a refresh that cannot be written is
    # best effort: the update still activates the new slot and reboots.
    dev = Device(running="a")
    io = IO(dev)
    io.fail_send_to = d.BOOT_REF
    version = run(d.run_update(io))
    assert version == "0.12-doebrite.9"
    assert dev.activated == "b" and dev.reboots == 1
    assert d.BOOT_REF not in io.sent


def test_running_b_targets_a():
    dev = Device(running="b")
    io = IO(dev)
    run(d.run_update(io))
    assert dev.activated == "a" and dev.slots["a"] == io.build_info["wrapped"]
    assert dev.slots["b"] == b""


def test_no_build_reference_is_refused_and_nothing_written():
    dev = Device(ref=None)
    io = IO(dev)
    with pytest.raises(Refused, match="no emOS build reference"):
        run(d.run_update(io))
    assert dev.slots == {"a": b"", "b": b""} and dev.reboots == 0


def test_unknown_running_slot_is_refused():
    dev = Device(running="a")
    io = IO(dev)
    dev.sh = lambda cmd: "garbage\n" if cmd == d.status_cmd() else Device.sh(dev, cmd)
    with pytest.raises(Refused, match="which boot slot is running"):
        run(d.run_update(io))
    assert dev.reboots == 0


def test_an_unreadable_bootloader_is_refused():
    dev = Device()
    dev.lk_dump_fails = True
    io = IO(dev)
    with pytest.raises(Refused, match="bootloader"):
        run(d.run_update(io))
    assert dev.slots == {"a": b"", "b": b""} and dev.reboots == 0


def test_a_write_that_does_not_verify_leaves_the_running_slot_and_does_not_reboot():
    dev = Device(running="a")
    dev.write_fails = True
    io = IO(dev)
    with pytest.raises(Refused, match="did not write"):
        run(d.run_update(io))
    assert dev.slots["a"] == b"" and dev.activated is None and dev.reboots == 0
    assert d.SLOTMARK not in dev.files


def test_a_failed_activate_clears_the_mark_and_does_not_reboot():
    dev = Device(running="a")
    dev.activate_fails = True
    io = IO(dev)
    with pytest.raises(Refused, match="not activated"):
        run(d.run_update(io))
    assert dev.activated is None and dev.reboots == 0
    assert d.SLOTMARK not in dev.files                     # mark rolled back
    assert dev.slots["b"] == io.build_info["wrapped"]      # slot written, but inert


def test_a_reconnect_during_transfer_is_refused():
    dev = Device(running="a")
    io = IO(dev, relink_after_send="new")
    with pytest.raises(Refused, match="reconnected during the transfer"):
        run(d.run_update(io))
    assert dev.activated is None and dev.reboots == 0


def test_build_slot_image_composes_build_then_wrap(monkeypatch):
    seen = {}

    def fake_build(reference, init, version, build_id, sbin, part, board):
        seen["board"] = board
        seen["part"] = part
        return {"image": b"ANDROID-IMAGE", "build_id": "bid42"}

    class FakeBC:
        @staticmethod
        def wrap_boot_image(image, lk, slot):
            seen["wrap"] = (image, lk, slot)
            return b"WRAPPED" + image, {"payload_end": "0x1"}

    monkeypatch.setattr(d.build, "build_emos_image", fake_build)
    monkeypatch.setattr(d, "_load_bootchain", lambda: FakeBC)
    out = d.build_slot_image(b"REF", b"LK", b"INIT", "0.12-doebrite.9", "b",
                             sbin={"busybox": b"x"})
    assert seen["board"] == "doebrite" and seen["part"] is None
    assert seen["wrap"] == (b"ANDROID-IMAGE", b"LK", "b")
    assert out["wrapped"] == b"WRAPPEDANDROID-IMAGE"
    assert out["image"] == b"ANDROID-IMAGE" and out["build_id"] == "bid42"
    assert out["version"] == "0.12-doebrite.9"


# ── settle_on_connect: the trial a reconnect settles ────────────────────────

class SettleShell:
    """Answers the settle probe from a model, and records what else was run."""
    def __init__(self, running="b", version="0.12-doebrite.9", build="bid",
                 mark=None, leftover=False, answers=True):
        self.running, self.version, self.build = running, version, build
        self.mark = mark                 # dict or None
        self.leftover = leftover
        self.answers = answers
        self.ran = []

    async def __call__(self, cmd, timeout):
        if cmd == d.settle_probe_cmd():
            if not self.answers:
                return ""
            mark_txt = ""
            if self.mark:
                mark_txt = "".join(f"{k}={v}\n" for k, v in self.mark.items())
            run = self.running or "?"
            sa, sb = (0x7f, 0x8e) if run == "a" else (0x8e, 0x7f)
            return (
                f"STATUS_BEGIN\nrunning={run} active={run} "
                f"slot_a={sa:02x} slot_b={sb:02x} record_block=0\nSTATUS_END\n"
                f'OSR_BEGIN\nID=emos\nVERSION_ID="{self.version}"\n'
                f'BUILD_ID="{self.build}"\nOSR_END\n'
                f"MARK_BEGIN\n{mark_txt}MARK_END\n"
                f"LEFT:{'yes' if self.leftover else 'no'}\n")
        self.ran.append(cmd)
        return f"{OK}\n"


def test_settle_confirms_when_the_new_slot_and_version_booted():
    sh = SettleShell(running="b", version="0.12-doebrite.9",
                     mark={"version": "0.12-doebrite.9", "slot": "b"})
    st, verdict = run(d.settle_on_connect(sh))
    assert verdict == "confirm"
    assert any("confirm" in c for c in sh.ran)          # slot recorded good
    assert any(d.SLOTMARK in c and "rm -f" in c for c in sh.ran)   # mark cleared
    assert st["version"] == "0.12-doebrite.9"


def test_settle_reports_rollback_when_the_other_slot_came_up():
    sh = SettleShell(running="a", version="0.12-doebrite.8",
                     mark={"version": "0.12-doebrite.9", "slot": "b"})
    st, verdict = run(d.settle_on_connect(sh))
    assert verdict == "rolled_back"
    assert not any("em-slot confirm" in c for c in sh.ran)   # never confirm a rollback
    assert any(d.SLOTMARK in c and "rm -f" in c for c in sh.ran)
    assert st["rollback"] is None and st["mark"].get("version") == "0.12-doebrite.9"


def test_settle_calls_a_leftover_image_incomplete():
    sh = SettleShell(running="a", mark=None, leftover=True)
    st, verdict = run(d.settle_on_connect(sh))
    assert verdict == "incomplete"
    assert any("rm -f" in c for c in sh.ran)            # cleaned up


def test_settle_with_no_mark_and_no_leftover_is_none_and_writes_nothing():
    sh = SettleShell(running="a", mark=None, leftover=False)
    st, verdict = run(d.settle_on_connect(sh))
    assert verdict == "none" and sh.ran == []


def test_settle_that_gets_no_answer_acts_on_nothing():
    sh = SettleShell(answers=False)
    st, verdict = run(d.settle_on_connect(sh))
    assert st == {} and verdict == "none" and sh.ran == []


# ── readiness: what gates the dashboard's update button for a NAND board ─────

def test_slot_update_ready_reads_the_settle_probe():
    assert d.uses_slot_update("doebrite") is True
    assert d.uses_slot_update("crumpet") is True   # the clockless doebrite, same NAND path
    assert d.uses_slot_update("biscuit") is False
    assert d.uses_slot_update(None) is False

    # No answer, or em-slot reported no slot -> not ready.
    assert d.slot_update_ready({})[0] is False
    assert d.slot_update_ready({"running": None, "ref_present": True})[0] is False
    # em-slot works but no build reference yet -> not ready, says why.
    ready, why = d.slot_update_ready({"running": "a", "ref_present": False})
    assert ready is False and "build reference" in why
    # em-slot works and a reference is present -> ready.
    assert d.slot_update_ready({"running": "a", "ref_present": True}) == (True, None)


def test_the_settle_probe_reports_whether_the_reference_is_present():
    assert "REF:$(" in d.settle_probe_cmd()           # the probe asks for it
    assert d.parse_settle("x REF:yes y")["ref_present"] is True
    assert d.parse_settle("x REF:no y")["ref_present"] is False


def test_emos_update_blocked_reason_only_gates_slot_update_boards():
    import em_emos_ota as ota
    ota.slot_ready.clear()
    try:
        # Not a slot-update board: the mmcblk path is never gated here.
        assert ota.emos_update_blocked_reason("dev", "biscuit") is None
        assert ota.emos_update_blocked_reason("dev", None) is None
        # doebrite, not yet probed: disabled with a checking reason.
        assert "checking" in ota.emos_update_blocked_reason("dev", "doebrite")
        # doebrite, ready: not blocked.
        ota.slot_ready["dev"] = (True, None)
        assert ota.emos_update_blocked_reason("dev", "doebrite") is None
        # doebrite, not ready: the stored reason.
        ota.slot_ready["dev"] = (False, "no em-slot")
        assert ota.emos_update_blocked_reason("dev", "doebrite") == "no em-slot"
    finally:
        ota.slot_ready.clear()


def test_record_slot_readiness_stores_only_for_slot_update_boards():
    import em_emos_ota as ota
    ota.slot_ready.clear()
    try:
        # Not a slot-update board: nothing stored.
        ota.record_slot_readiness("dev", "biscuit", {"running": "a", "ref_present": True})
        assert "dev" not in ota.slot_ready
        # doebrite: the readiness verdict is stored.
        ota.record_slot_readiness("dev", "doebrite", {"running": "a", "ref_present": True})
        assert ota.slot_ready["dev"] == (True, None)
        ota.record_slot_readiness("dev", "doebrite", {"running": None, "ref_present": True})
        assert ota.slot_ready["dev"][0] is False
    finally:
        ota.slot_ready.clear()


# ── Command-string contract (what a real run against 03K9 found) ─────────────
#
# The flow tests above drive run_update against a fake io.sh that answers
# instantly, so they cannot see how a command behaves over the real shell
# plane (em_emos_ota._emos_sh). Three faults got through them to the hardware,
# each cheap to pin here on the command strings themselves.

# Every command _emos_sh runs must END by printing the OK sentinel, or
# _emos_sh waits the whole timeout for a reply that never comes (status 30s,
# every read chunk 120s — a 9 MB reference never finishes). mark_cmd and the
# settle probe print OK last, AFTER their own BEGIN/END markers.
def test_every_shell_command_ends_with_the_ok_sentinel():
    commands = [
        d.status_cmd(),
        d.file_size_cmd("/data/emos/x"),
        d.read_chunk_cmd("/data/emos/x", 0),
        d.dump_lk_cmd(),
        d.write_slot_cmd("b"),
        d.activate_cmd("b"),
        d.confirm_cmd(),
        d.clear_mark_cmd(),
        d.cleanup_cmd(),
        d.mark_cmd("id", "bid", "0.1", "b"),
        d.settle_probe_cmd(),
    ]
    for cmd in commands:
        assert f"echo {OK}" in cmd, f"no OK sentinel: {cmd!r}"
    # Where a command prints its own trailing marker, OK comes after it, so
    # _emos_sh does not stop reading before the marker arrives.
    for cmd in (d.mark_cmd("id", "bid", "0.1", "b"), d.settle_probe_cmd()):
        assert cmd.rstrip().endswith(f"echo {OK}"), f"OK not last: {cmd!r}"
    assert d.read_chunk_cmd("/x", 0).rstrip().endswith(f"echo {OK}")


# A chunk read is ONE dd of a whole block, not bs=1 (a read() per byte — on the
# device, millions of them for a 9 MB file).
def test_read_chunk_reads_a_whole_block_not_one_byte():
    cmd = d.read_chunk_cmd("/data/emos/ref", 3)
    assert "bs=1 " not in cmd and "bs=1;" not in cmd
    assert f"bs={d.READ_BLOCK}" in cmd
    assert "skip=3 count=1" in cmd
    # The block index addresses whole blocks: chunk n covers [n*BLOCK, +BLOCK).
    assert list(d.chunks(d.READ_BLOCK + 10)) == [(0, d.READ_BLOCK), (1, 10)]


# The installed em-slot has no read path (its usage is status/write/verify/
# activate/confirm/expire), so lk is read by resolving lk_a BY NAME in
# /proc/mtd and making a throwaway char node for it — never `em-slot dump`,
# which only a build this very update ships would understand.
def test_lk_is_read_by_name_and_not_through_em_slot():
    cmd = d.dump_lk_cmd()
    assert f"{d.EMSLOT} dump" not in cmd
    assert "/proc/mtd" in cmd and '"lk_a"' in cmd
    assert "mknod" in cmd and "c 90 $((n*2))" in cmd
