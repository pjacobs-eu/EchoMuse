"""Flattened device-tree helpers for the doebrite bootchain.

Extracted verbatim from Devily0204's echo-mt8167-installer
(build_echo_fastboot.py), included with his permission and credited. Generic
FDT parsing and cmdline patching; no project code. Credit Devily0204.
"""
from __future__ import annotations

import hashlib
import struct

def require(ok, message):
    if not ok:
        raise ValueError(message)


def be32(data, offset):
    return struct.unpack_from(">I", data, offset)[0]


def appended_dtbs(kernel):
    result = []
    offset = 0
    while True:
        offset = kernel.find(b"\xd0\x0d\xfe\xed", offset)
        if offset < 0:
            break
        size = be32(kernel, offset + 4)
        require(0 < size <= len(kernel) - offset, f"Invalid appended FDT at {offset:#x}")
        result.append((offset, kernel[offset:offset + size]))
        offset += size
    require(result, "No FDTs in the recovery kernel")
    return result


def fdt_properties(data):
    require(data[:4] == b"\xd0\x0d\xfe\xed" and be32(data, 4) == len(data), "Invalid FDT size")
    offset, path, nodes = be32(data, 8), [], {}
    strings = be32(data, 12)
    while True:
        require(offset + 4 <= len(data), "Truncated FDT")
        token = be32(data, offset)
        offset += 4
        if token == 1:
            end = data.index(b"\0", offset)
            name = data[offset:end].decode("utf-8")
            offset = (end + 4) & ~3
            if name:
                path.append(name)
            nodes["/" + "/".join(path)] = {}
        elif token == 2:
            if path:
                path.pop()
        elif token == 3:
            length, nameoff = be32(data, offset), be32(data, offset + 4)
            offset += 8
            end = data.index(b"\0", strings + nameoff)
            key = data[strings + nameoff:end].decode("utf-8")
            node = "/" + "/".join(path)
            require(node in nodes and offset + length <= len(data), "Invalid FDT property")
            nodes[node][key] = data[offset:offset + length]
            offset = (offset + length + 3) & ~3
        elif token == 4:
            pass
        elif token == 9:
            return nodes
        else:
            raise ValueError(f"Unknown FDT token {token:#x}")


def recovery_dtb(kernel, board="crumpet"):
    board_specs = {
        "crumpet": (b"amzn,crumpet-pvt\0", b"Amazon Crumpet DVT\0"),
        "doebrite": (b"amzn,doebrite-pvt\0", b"Amazon Doebrite Dvt\0"),
    }
    if board not in board_specs:
        raise ValueError(f"Unsupported board: {board!r}")
    want_compat, want_model = board_specs[board]
    candidates = []
    for offset, fdt in appended_dtbs(kernel):
        root = fdt_properties(fdt).get("/", {})
        compatible = root.get("compatible", b"")
        if want_compat in compatible:
            require(root.get("model") == want_model, f"Unexpected {board} PVT model: {root.get('model')!r}")
            candidates.append((offset, fdt))
    require(len(candidates) == 1, f"Expected exactly one {board} PVT FDT in recovery zImage")
    return candidates[0]


def patch_bootargs(fdt, cmdline):
    nodes = fdt_properties(fdt)
    require("bootargs" in nodes.get("/chosen", {}), "No /chosen/bootargs")
    strings, strings_size = be32(fdt, 12), be32(fdt, 32)
    found = None
    for offset in range(0, len(fdt) - 12, 4):
        if be32(fdt, offset) != 3:
            continue
        length, nameoff = be32(fdt, offset + 4), be32(fdt, offset + 8)
        if not (0 < length <= 0x2000 and nameoff < strings_size):
            continue
        end = fdt.find(b"\0", strings + nameoff)
        if end >= 0 and fdt[strings + nameoff:end] == b"bootargs" and fdt[offset + 12:offset + 12 + length] == nodes["/chosen"]["bootargs"]:
            found = offset
            break
    require(found is not None, "Cannot locate /chosen/bootargs")
    padded = (len(cmdline) + 3) & ~3
    old_padded = (be32(fdt, found + 4) + 3) & ~3
    out = bytearray(fdt[:found + 4])
    out += struct.pack(">II", len(cmdline), be32(fdt, found + 8))
    out += cmdline + bytes(padded - len(cmdline))
    out += fdt[found + 12 + old_padded:]
    shift = padded - old_padded
    struct.pack_into(">I", out, 4, len(out))
    struct.pack_into(">I", out, 12, be32(fdt, 12) + shift)
    struct.pack_into(">I", out, 36, be32(fdt, 36) + shift)
    out = bytes(out)
    require(fdt_properties(out)["/chosen"]["bootargs"] == cmdline, "Bootargs verification failed")
    return out


def android_id(image):
    ks, rs = struct.unpack_from("<I", image, 8)[0], struct.unpack_from("<I", image, 16)[0]
    ss, page, ds = struct.unpack_from("<I", image, 24)[0], struct.unpack_from("<I", image, 36)[0], struct.unpack_from("<I", image, 40)[0]
    offsets = (page, page + ((ks + page - 1) // page * page))
    offsets += (offsets[-1] + ((rs + page - 1) // page * page),)
    offsets += (offsets[-1] + ((ss + page - 1) // page * page),)
    digest = hashlib.sha1()
    for offset, size in zip(offsets, (ks, rs, ss, ds)):
        digest.update(image[offset:offset + size])
        digest.update(struct.pack("<I", size))
    return digest.digest()


def newc_record(name, data, mode):
    encoded = name.encode("utf-8") + b"\0"
    fields = [
        "00000000", f"{mode:08x}", "00000000", "00000000", "00000001",
        "00000000", f"{len(data):08x}", "00000000", "00000000",
        "00000000", "00000000", f"{len(encoded):08x}", "00000000",
    ]
    header = b"070701" + "".join(fields).encode("ascii")
    require(len(header) == 110, "Invalid newc header")
    return header + encoded + bytes((-(110 + len(encoded))) % 4) + data + bytes((-len(data)) % 4)
