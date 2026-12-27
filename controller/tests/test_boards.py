"""em_boards: the model Home Assistant shows for each board."""

import em_boards


def test_biscuit_keeps_the_model_every_existing_device_shows():
    # Changing it would show every existing HA device under a new model.
    assert em_boards.model("biscuit") == "Echo Dot Gen 2 (biscuit)"


def test_firmware_before_boards_and_unidentified_devices_read_as_biscuit():
    # Both run biscuit's layout, which is what the old string said.
    for board in (None, "", "unknown"):
        assert em_boards.model(board) == em_boards.MODELS["biscuit"]
        assert not em_boards.known(board)


def test_radar_is_its_own_model():
    assert em_boards.model("radar") == "Echo Gen 2 (radar)"


def test_rook_is_its_own_model():
    assert em_boards.model("rook") == "Echo Spot Gen 1 (rook)"


def test_doebrite_is_its_own_model():
    assert em_boards.model("doebrite") == "Echo Dot Gen 3 with clock (doebrite)"


def test_a_board_newer_than_the_controller_is_not_called_biscuit():
    assert em_boards.model("crown") == "Echo (crown)"
    assert em_boards.known("crown")


def test_every_model_survives_project_name_split():
    # HA splits project_name on "." and shows the second part as the Model.
    for m in em_boards.MODELS.values():
        assert "." not in m


def test_every_board_the_firmware_knows_has_a_model():
    import re
    from pathlib import Path
    src = (Path(__file__).resolve().parents[2] / "device/pkg/board/board.go").read_text()
    ids = set(re.findall(r'\bID:\s*"([a-z0-9_]+)"', src))
    assert ids, "no board ids found in board.go"
    assert ids <= set(em_boards.MODELS), ids - set(em_boards.MODELS)


def test_record_writes_only_when_a_board_changes():
    boards = {}
    stored = em_boards.record(boards, "035T", "radar")
    assert em_boards.decode(stored) == {"035T": "radar"}
    assert em_boards.record(boards, "035T", "radar") is None
    assert em_boards.record(boards, "VVV", "unknown") is None
    assert em_boards.record(boards, "VVV", None) is None
    assert boards == {"035T": "radar"}


def test_an_unreadable_store_reads_as_nothing_known():
    for raw in (None, "", "{", "[]", "3", '{"a": 1}'):
        assert em_boards.decode(raw) == {}


# ── A firmware build and the board it is for ────────────────────────────────

_BUILD_WITH_ALL = b"\x00".join(i.encode() for i in em_boards.TYPE_IDS.values())
_BUILD_UPSTREAM = b"junk A3S5BH2HU6VAYF A7WXQPH584YP A32DOYMUN6DTXA junk"
_BUILD_BEFORE_BOARDS = b"no ids in here at all"


def test_type_ids_match_the_firmware():
    """Every board the firmware in this tree matches has the same id here.
    The controller may know more: it also serves builds from other trees."""
    import pathlib
    import re
    go = (pathlib.Path(__file__).resolve().parents[2]
          / "device" / "pkg" / "board" / "board.go").read_text()
    pairs = dict(re.findall(
        r'ID:\s+"(\w+)",\s+DeviceTypeID:\s+"(\w+)"', go))
    assert len(pairs) >= 3
    assert pairs.items() <= em_boards.TYPE_IDS.items()


def test_every_board_with_an_id_has_a_model():
    assert set(em_boards.TYPE_IDS) == set(em_boards.MODELS)


def test_a_build_knows_the_boards_whose_ids_it_carries():
    for board in em_boards.TYPE_IDS:
        assert em_boards.build_knows(_BUILD_WITH_ALL, board) is True
    assert em_boards.build_knows(_BUILD_UPSTREAM, "donut") is True
    assert em_boards.build_knows(_BUILD_UPSTREAM, "rook") is False
    assert em_boards.build_knows(_BUILD_UPSTREAM, "doebrite") is False


def test_biscuit_takes_any_build():
    """Firmware from before boards has no ids and is right on a biscuit."""
    assert em_boards.build_knows(_BUILD_BEFORE_BOARDS, "biscuit") is True
    assert em_boards.build_refusal(_BUILD_BEFORE_BOARDS, "biscuit") is None


def test_what_cannot_be_told_is_not_refused():
    for board in (None, "", "unknown", "crown"):
        assert em_boards.build_knows(_BUILD_UPSTREAM, board) is None
        assert em_boards.build_refusal(_BUILD_UPSTREAM, board) is None


def test_a_build_without_the_board_is_refused_by_name():
    reason = em_boards.build_refusal(_BUILD_UPSTREAM, "doebrite")
    assert reason and "Echo Dot Gen 3 with clock (doebrite)" in reason
    assert em_boards.build_refusal(_BUILD_WITH_ALL, "doebrite") is None
    assert em_boards.build_refusal(_BUILD_BEFORE_BOARDS, "donut")


def test_an_id_that_is_a_prefix_of_another_string_still_counts_once_whole():
    assert em_boards.build_knows(b"A10A33FOX2NUB", "rook") is False


def test_the_emos_update_gate_holds_crumpet_and_refuses_it(monkeypatch):
    # crumpet's emOS network update is implemented (it reuses doebrite's proven
    # em-slot A/B path and init binary) but not yet run on physical crumpet
    # hardware, so it ships dark: refused here until a supervised first run
    # confirms it. doebrite and rook are verified, so they are NOT in the gate.
    assert em_boards.EMOS_OTA_UNVERIFIED == {"crumpet"}
    crumpet_reason = em_boards.emos_update_refusal("crumpet")
    assert crumpet_reason and "crumpet" in crumpet_reason and "not yet verified" in crumpet_reason
    for board in ("biscuit", "radar", "donut", "doebrite", "rook", None, "unknown"):
        assert em_boards.emos_update_refusal(board) is None
    # The mechanism is general: any board put in the set is refused, with a
    # reason naming the model and why.
    monkeypatch.setattr(em_boards, "EMOS_OTA_UNVERIFIED", {"rook"})
    reason = em_boards.emos_update_refusal("rook")
    assert reason and "Echo Spot" in reason and "not yet verified" in reason


def test_the_firmware_gate_runs_before_the_device_is_touched():
    import _sources
    fn = _sources.def_source("em_ota._run_update_locked")
    fetch = fn.index("await _binary_for(device_id, release, binary_override)")
    assert fetch < fn.index("db.set_firmware_previous")
    assert fetch < fn.index("em_shell.run(")
    # Every binary leaves _binary_for through the gate: one return of it,
    # after the refusal, for a release and an upload alike.
    helper = _sources.def_source("em_ota._binary_for")
    gate = helper.index("em_boards.build_refusal(binary, em_state.boards.get(device_id))")
    assert helper.count("return binary") == 1
    assert gate < helper.index("return binary")
    assert helper.index("binary_override") < gate
    assert helper.index("em_releases.download(") < gate


def test_the_emos_route_refuses_before_it_fetches_anything():
    import _sources
    fn = _sources.def_source("em_routes_updates._post_device_emos_update")
    gate = fn.index("em_boards.emos_update_refusal(")
    assert gate < fn.index("em_releases.fetch_emos(")
    assert gate < fn.index("_pending_emos_uploads.get(")
