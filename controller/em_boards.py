"""
Which Echo a device is, as Home Assistant shows it.

The firmware identifies its board (device/pkg/board) and reports the id on
registration as "board". Home Assistant reads the model once, from the
satellite's DeviceInfo and its mDNS TXT record, so the id is also stored, for
the satellites started before their Echo connects: one JSON map in
system_config under CONFIG_KEY, read at startup and written when a device's
board first arrives (no schema change for a fact that changes once a life).

Pure, so the suite imports it.
"""

import json

CONFIG_KEY = "device_boards"

# HA shows the part of project_name after the dot as the Model. Biscuit's
# string is the one every device has shown since the add-on existed; it must
# not change, or every existing HA device shows a new model.
MODELS = {
    "biscuit": "Echo Dot Gen 2 (biscuit)",
    "radar": "Echo Gen 2 (radar)",
    "donut": "Echo Dot Gen 3 (donut)",
    "rook": "Echo Spot Gen 1 (rook)",
    "doebrite": "Echo Dot Gen 3 with clock (doebrite)",
    "crumpet": "Echo Dot Gen 3 (crumpet)",
}

# Amazon's product id for each board, as the firmware matches it
# (device/pkg/board/board.go). A firmware build that can identify a board
# carries its id as a string, which is how build_knows reads a binary.
TYPE_IDS = {
    "biscuit": "A3S5BH2HU6VAYF",
    "radar": "A7WXQPH584YP",
    "donut": "A32DOYMUN6DTXA",
    "rook": "A10A33FOX2NUBK",
    "doebrite": "A30YDR2MK8HMRV",
    "crumpet": "A1RABVCI4QCIKC",
}

# Boards whose emOS network update is IMPLEMENTED but not yet verified on
# physical hardware. Such a board's update is built and fail-safe but refused
# here until a supervised first run on real hardware, with a cable and TWRP
# ready, has confirmed it — putting a board in this set is how a new layout
# ships dark, and taking it OUT is the single edit that turns its update on.
#
# rook was verified on hardware (02ET, 2026-12-25): a supervised over-the-network
# update wrote p9 (never the p10 TWRP), the Spot booted, brought up WiFi and
# re-registered to confirm. rook's boot resolves to p9 and its init unlinks the
# p10 node under emOS, so neither the controller nor the device's rollback can
# touch the recovery (em_emos_update.boot_dev_for, emos/init/init.c).
#
# crumpet (the clockless doebrite) is here because its emOS network update is
# IMPLEMENTED — it reuses doebrite's proven em-slot A/B path and init binary —
# but has NOT yet run against physical crumpet hardware. The first install goes
# through the installer (fastboot), which seeds em-slot and the build reference;
# only after a supervised OTA has confirmed on a real crumpet does this entry
# come out. doebrite's network update is already verified (03K9), so it is not
# here: a crumpet device can register and take its server firmware now; only its
# emOS *update* is withheld.
EMOS_OTA_UNVERIFIED: set[str] = {"crumpet"}

# No board reported is firmware from before boards (biscuit only), and
# "unknown" is a device nothing identified, which runs biscuit's layout.
DEFAULT_MODEL = MODELS["biscuit"]


def known(board: str | None) -> bool:
    """Whether a reported id names a board, worth remembering."""
    return bool(board) and board != "unknown"


def model(board: str | None) -> str:
    """The model to show for a reported board id."""
    if not known(board):
        return DEFAULT_MODEL
    # A board newer than this controller still gets its own name rather than
    # biscuit's, which would be a wrong answer about the hardware.
    return MODELS.get(board, f"Echo ({board})")


def build_knows(binary: bytes, board: str | None) -> bool | None:
    """
    Whether a firmware binary can identify this board. None when that cannot
    be told: no board reported, or one this controller has no id for.

    Biscuit is always True. Firmware from before boards carries no id and
    runs biscuit's layout on everything, which is right on a biscuit and
    nowhere else: on the Dot 3's board that layout exports a GPIO that is the
    amplifier's clock.
    """
    if not known(board):
        return None
    if board == "biscuit":
        return True
    type_id = TYPE_IDS.get(board)
    if type_id is None:
        return None
    return type_id.encode("ascii") in binary


def build_refusal(binary: bytes, board: str | None) -> str | None:
    """Why this binary must not be installed on this board, or None."""
    if build_knows(binary, board) is False:
        return (f"This firmware build does not know the {model(board)} board. "
                f"It would run the Echo Dot 2's layout on it. Install a build "
                f"that includes the board: set the release repository to one "
                f"that publishes it, or upload the binary.")
    return None


def emos_update_refusal(board: str | None) -> str | None:
    """Why the emOS update must not run on this board, or None."""
    if board in EMOS_OTA_UNVERIFIED:
        return (f"The emOS network update for the {model(board)} is built but "
                f"not yet verified on hardware. This board has no second boot "
                f"slot — its recovery is the only way back — so the first "
                f"update must be run supervised, with TWRP and a USB cable "
                f"ready. It is enabled once that has been done.")
    return None


def decode(raw: str | None) -> dict[str, str]:
    """The stored map. Anything unreadable reads as nothing known."""
    try:
        boards = json.loads(raw) if raw else {}
    except (json.JSONDecodeError, TypeError):
        return {}
    if not isinstance(boards, dict):
        return {}
    return {k: v for k, v in boards.items() if isinstance(k, str) and isinstance(v, str)}


def record(boards: dict[str, str], device_id: str, board: str | None) -> str | None:
    """
    Note a device's reported board in the live map. Returns the map to store
    when it changed, None when there is nothing to write.
    """
    if not known(board) or boards.get(device_id) == board:
        return None
    boards[device_id] = board
    return json.dumps(boards, sort_keys=True)
