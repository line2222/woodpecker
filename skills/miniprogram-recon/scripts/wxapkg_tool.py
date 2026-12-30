#!/usr/bin/env python3
"""WeChat mini-program (.wxapkg) scanner / decryptor / unpacker.

Stdlib only. Supports:
  - plain wxapkg (0xBE ... 0xED header)
  - PC / Mac WeChat encrypted wxapkg (V1MMWX header, PBKDF2 + AES-256-CBC + XOR)
  - Android single-byte XOR encrypted wxapkg (last byte is the XOR key)

Usage:
  python3 wxapkg_tool.py scan [--root PATH ...] [--json]
  python3 wxapkg_tool.py unpack <file-or-dir> -o <outdir> [--appid wx...] [--force]

Examples:
  python3 wxapkg_tool.py scan
  python3 wxapkg_tool.py unpack /mnt/c/Users/me/AppData/Roaming/Tencent/xwechat/radium/Applet/packages/wx1234abcd1234abcd/123/__APP__.wxapkg -o ./unpacked
  python3 wxapkg_tool.py unpack ./all_packages -o ./unpacked
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import re
import shutil
import struct
import sys
import tempfile
import zipfile
from pathlib import Path

# ──────────────────────────────────────────────────────────────────────────────
# Pure-python AES-256-CBC (decrypt only) — avoids external dependencies.
# ──────────────────────────────────────────────────────────────────────────────


def _gmul(a: int, b: int) -> int:
    p = 0
    for _ in range(8):
        if b & 1:
            p ^= a
        hi = a & 0x80
        a = (a << 1) & 0xFF
        if hi:
            a ^= 0x1B
        b >>= 1
    return p


def _gpow(a: int, e: int) -> int:
    r = 1
    while e:
        if e & 1:
            r = _gmul(r, a)
        a = _gmul(a, a)
        e >>= 1
    return r


def _make_sboxes():
    inv = [0] * 256
    for i in range(1, 256):
        inv[i] = _gpow(i, 254)
    sbox = [0] * 256
    for i in range(256):
        x = inv[i]
        s = x
        for r in (1, 2, 3, 4):
            s ^= ((x << r) | (x >> (8 - r))) & 0xFF
        sbox[i] = s ^ 0x63
    inv_sbox = [0] * 256
    for i, v in enumerate(sbox):
        inv_sbox[v] = i
    return sbox, inv_sbox


_SBOX, _INV_SBOX = _make_sboxes()
_RCON = [0x01, 0x02, 0x04, 0x08, 0x10, 0x20, 0x40, 0x80, 0x1B, 0x36, 0x6C, 0xD8, 0xAB, 0x4D]


def _expand_key(key: bytes):
    nk, nr = 8, 14  # AES-256
    w = [list(key[4 * i : 4 * i + 4]) for i in range(nk)]
    for i in range(nk, 4 * (nr + 1)):
        temp = w[i - 1][:]
        if i % nk == 0:
            temp = temp[1:] + temp[:1]
            temp = [_SBOX[b] for b in temp]
            temp[0] ^= _RCON[i // nk - 1]
        elif i % nk == 4:
            temp = [_SBOX[b] for b in temp]
        w.append([w[i - nk][j] ^ temp[j] for j in range(4)])
    return w


def _decrypt_block(block: bytes, w) -> bytes:
    s = list(block)

    def add_round_key(rnd: int) -> None:
        for c in range(4):
            for r in range(4):
                s[c * 4 + r] ^= w[rnd * 4 + c][r]

    def inv_shift_rows() -> None:
        for r in range(1, 4):
            row = [s[c * 4 + r] for c in range(4)]
            row = row[-r:] + row[:-r]
            for c in range(4):
                s[c * 4 + r] = row[c]

    def inv_sub_bytes() -> None:
        for i in range(16):
            s[i] = _INV_SBOX[s[i]]

    def inv_mix_columns() -> None:
        for c in range(4):
            a = [s[c * 4 + r] for r in range(4)]
            s[c * 4 + 0] = _gmul(a[0], 14) ^ _gmul(a[1], 11) ^ _gmul(a[2], 13) ^ _gmul(a[3], 9)
            s[c * 4 + 1] = _gmul(a[0], 9) ^ _gmul(a[1], 14) ^ _gmul(a[2], 11) ^ _gmul(a[3], 13)
            s[c * 4 + 2] = _gmul(a[0], 13) ^ _gmul(a[1], 9) ^ _gmul(a[2], 14) ^ _gmul(a[3], 11)
            s[c * 4 + 3] = _gmul(a[0], 11) ^ _gmul(a[1], 13) ^ _gmul(a[2], 9) ^ _gmul(a[3], 14)

    add_round_key(14)
    for rnd in range(13, 0, -1):
        inv_shift_rows()
        inv_sub_bytes()
        add_round_key(rnd)
        inv_mix_columns()
    inv_shift_rows()
    inv_sub_bytes()
    add_round_key(0)
    return bytes(s)


def aes256_cbc_decrypt(ciphertext: bytes, key: bytes, iv: bytes) -> bytes:
    if len(ciphertext) % 16:
        raise ValueError("ciphertext length must be a multiple of 16")
    w = _expand_key(key)
    out = bytearray()
    prev = iv
    for i in range(0, len(ciphertext), 16):
        blk = ciphertext[i : i + 16]
        dec = _decrypt_block(blk, w)
        out.extend(a ^ b for a, b in zip(dec, prev))
        prev = blk
    return bytes(out)


# ──────────────────────────────────────────────────────────────────────────────
# wxapkg format helpers
# ──────────────────────────────────────────────────────────────────────────────

APPID_RE = re.compile(r"wx[0-9a-f]{16}")
PC_MAGIC = b"V1MMWX"
PC_SALT = b"saltiest"
PC_IV = b"the iv: 16 bytes"


def looks_like_plain_wxapkg(data: bytes) -> bool:
    return len(data) >= 14 and data[0] == 0xBE and data[13] == 0xED


def find_appid_in_path(path: str) -> str | None:
    for part in Path(path).parts:
        m = APPID_RE.search(part)
        if m:
            return m.group(0)
    return None


def decrypt_pc_wxapkg(data: bytes, appid: str) -> bytes:
    """Decrypt PC/Mac WeChat (V1MMWX) wxapkg."""
    if not data.startswith(PC_MAGIC):
        raise ValueError("not a V1MMWX package")
    if len(data) < 6 + 1024:
        raise ValueError("package too short")
    dk = hashlib.pbkdf2_hmac("sha1", appid.encode(), PC_SALT, 1000, 32)
    dec_head = aes256_cbc_decrypt(data[6 : 6 + 1024], dk, PC_IV)
    xor_key = ord(appid[-2]) if len(appid) >= 2 else 0x66
    tail = bytes(b ^ xor_key for b in data[6 + 1024 :])
    return dec_head[:1023] + tail


def decrypt_android_xor(data: bytes) -> bytes | None:
    """Android wxapkg is sometimes XOR'ed with its last byte as key."""
    if not data:
        return None
    key = data[-1]
    cand = bytes(b ^ key for b in data)
    return cand if looks_like_plain_wxapkg(cand) else None


def decrypt_wxapkg(data: bytes, appid: str | None) -> tuple[bytes, str]:
    """Return (plain_wxapkg_bytes, method_used)."""
    if looks_like_plain_wxapkg(data):
        return data, "plain"
    if data.startswith(PC_MAGIC):
        if not appid:
            raise ValueError(
                "PC/Mac 微信加密包（V1MMWX）需要 appid 作为解密口令；"
                "请把包放在以 appid（wx+16位十六进制）命名的目录下，或传 --appid wx..."
            )
        plain = decrypt_pc_wxapkg(data, appid)
        if not looks_like_plain_wxapkg(plain):
            raise ValueError(f"PC 解密后头部校验失败（appid={appid} 可能不对）")
        return plain, "pc-aes"
    cand = decrypt_android_xor(data)
    if cand is not None:
        return cand, "android-xor"
    raise ValueError(
        "无法识别的 wxapkg 格式（可能已加密且需要正确 appid，或文件损坏）。"
        "如果文件来自 PC 微信，请确认路径中含 wx 开头的 appid，或用 --appid 指定。"
    )


def parse_index(data: bytes):
    """Parse plain wxapkg file table -> (files, data_start)."""
    if len(data) < 18:
        raise ValueError("wxapkg too short")
    first = data[0]
    info1 = struct.unpack_from(">I", data, 1)[0]
    info_list_len = struct.unpack_from(">I", data, 5)[0]
    data_len = struct.unpack_from(">I", data, 9)[0]
    mark = data[13]
    if first != 0xBE or mark != 0xED:
        raise ValueError(f"bad header magic: first=0x{first:02x} mark=0x{mark:02x}")
    file_count = struct.unpack_from(">I", data, 14)[0]
    if file_count > 500000:
        raise ValueError(f"unreasonable file count: {file_count}")
    data_start = 14 + info_list_len
    if data_start + data_len > len(data):
        # some packages pad/shrink; don't hard fail, just warn in caller
        pass
    pos = 18
    files = []
    for _ in range(file_count):
        if pos + 4 > len(data):
            raise ValueError("truncated file table")
        name_len = struct.unpack_from(">I", data, pos)[0]
        pos += 4
        if name_len == 0 or name_len > 4096 or pos + name_len + 8 > len(data):
            raise ValueError(f"bad name length {name_len}")
        name = data[pos : pos + name_len].decode("utf-8", "replace")
        pos += name_len
        off = struct.unpack_from(">I", data, pos)[0]
        pos += 4
        size = struct.unpack_from(">I", data, pos)[0]
        pos += 4
        if off + size > len(data):
            raise ValueError(f"file entry out of bounds: {name} off={off} size={size} len={len(data)}")
        files.append({"name": name, "offset": off, "size": size})
    return files, (info1, info_list_len, data_len)


def safe_rel_path(name: str) -> Path:
    """Normalize an archive member name into a safe relative path (reject traversal)."""
    n = name.replace("\\", "/").lstrip("/")
    parts = [p for p in n.split("/") if p not in ("", ".")]
    if not parts or any(p == ".." for p in parts):
        raise ValueError(f"unsafe archive path: {name!r}")
    if re.match(r"^[A-Za-z]:", parts[0]):
        raise ValueError(f"unsafe archive path: {name!r}")
    return Path(*parts)


def unpack_one(path: Path, outdir: Path, appid: str | None = None, force: bool = False) -> dict:
    data = path.read_bytes()
    appid = appid or find_appid_in_path(str(path))
    plain, method = decrypt_wxapkg(data, appid)
    files, header_info = parse_index(plain)
    if outdir.exists() and any(outdir.iterdir()) and not force:
        raise FileExistsError(f"output dir not empty: {outdir} (use --force to overwrite)")
    outdir.mkdir(parents=True, exist_ok=True)
    written = []
    skipped = []
    for f in files:
        rel = safe_rel_path(f["name"])
        dst = outdir / rel
        dst.parent.mkdir(parents=True, exist_ok=True)
        dst.write_bytes(plain[f["offset"] : f["offset"] + f["size"]])
        written.append({"name": f["name"], "path": str(rel), "size": f["size"]})
    return {
        "source": str(path),
        "appid": appid or "",
        "decrypt": method,
        "header": {"info1": header_info[0], "index_len": header_info[1], "data_len": header_info[2]},
        "file_count": len(written),
        "files": written,
        "skipped": skipped,
    }


# ──────────────────────────────────────────────────────────────────────────────
# scan: locate local wxapkg packages
# ──────────────────────────────────────────────────────────────────────────────


def default_scan_roots() -> list[Path]:
    roots: list[Path] = []
    if sys.platform.startswith("win"):
        appdata = Path(os.environ.get("APPDATA", ""))
        userprofile = Path(os.environ.get("USERPROFILE", ""))
        if appdata:
            roots += [
                appdata / "Tencent" / "xwechat" / "radium" / "Applet" / "packages",
                appdata / "Tencent" / "xwechat" / "radium" / "users",
                appdata / "Tencent" / "WeChat" / "Applet",
            ]
        if userprofile:
            roots += [
                userprofile / "Documents" / "WeChat Files" / "Applet",
            ]
    else:
        # WSL / Linux: Windows drives are usually mounted under /mnt/c
        home = Path.home()
        # macOS
        roots.append(home / "Library" / "Containers" / "com.tencent.xinWeChat")
        roots.append(home / "Library" / "Application Support" / "com.tencent.xinWeChat")
        for users_dir in [Path("/mnt/c/Users")]:
            if users_dir.is_dir():
                try:
                    for u in users_dir.iterdir():
                        if not u.is_dir():
                            continue
                        roots += [
                            u / "AppData" / "Roaming" / "Tencent" / "xwechat" / "radium" / "Applet" / "packages",
                            u / "AppData" / "Roaming" / "Tencent" / "xwechat" / "radium" / "users",
                            u / "AppData" / "Roaming" / "Tencent" / "WeChat" / "Applet",
                            u / "Documents" / "WeChat Files" / "Applet",
                        ]
                except OSError:
                    pass
    return [r for r in roots if r.exists()]


def scan_packages(roots: list[Path], max_depth: int = 8) -> list[dict]:
    found = []
    seen = set()
    for root in roots:
        if not root.exists():
            continue
        if root.is_file():
            candidates = [root] if root.suffix.lower() == ".wxapkg" else []
        else:
            candidates = []
            base_depth = len(root.parts)
            for dirpath, dirnames, filenames in os.walk(root):
                if len(Path(dirpath).parts) - base_depth >= max_depth:
                    dirnames[:] = []
                for fn in filenames:
                    if fn.lower().endswith(".wxapkg"):
                        candidates.append(Path(dirpath) / fn)
        for p in candidates:
            rp = str(p.resolve())
            if rp in seen:
                continue
            seen.add(rp)
            try:
                st = p.stat()
                data = p.read_bytes()[:16]
                fmt = (
                    "pc-encrypted"
                    if data.startswith(PC_MAGIC)
                    else ("plain" if len(data) >= 14 and data[0] == 0xBE and data[13] == 0xED else "android-xor/unknown")
                )
                found.append(
                    {
                        "path": rp,
                        "appid": find_appid_in_path(rp) or "",
                        "name": p.name,
                        "size": st.st_size,
                        "mtime": int(st.st_mtime),
                        "format": fmt,
                        "guess": "main" if p.name == "__APP__.wxapkg" else "sub/pkg",
                    }
                )
            except OSError:
                continue
    found.sort(key=lambda x: (-x["mtime"], x["path"]))
    return found


def cmd_scan(args) -> int:
    roots = [Path(r) for r in args.root] if args.root else default_scan_roots()
    if not roots:
        print("未找到默认的微信小程序缓存目录；请用 --root 指定目录。", file=sys.stderr)
        return 1
    found = scan_packages(roots)
    if args.json:
        print(json.dumps(found, ensure_ascii=False, indent=2))
        return 0
    if not found:
        print("未发现 .wxapkg 文件。尝试的目录：")
        for r in roots:
            print(f"  - {r}")
        return 0
    print(f"发现 {len(found)} 个 .wxapkg：")
    for f in found:
        print(
            f"  [{f['format']}] appid={f['appid'] or '?'} {f['name']} "
            f"{f['size']} bytes mtime={f['mtime']}\n    {f['path']}"
        )
    return 0


def extract_wxapkg_from_zip(zip_path: Path, dest_dir: Path) -> int:
    """Safely extract .wxapkg members of an uploaded zip into dest_dir. Returns count."""
    MAX_TOTAL = 1024 * 1024 * 1024  # 1 GiB uncompressed cap
    MAX_ONE = 256 * 1024 * 1024
    total = 0
    count = 0
    with zipfile.ZipFile(zip_path) as zf:
        for zi in zf.infolist():
            if zi.is_dir() or not zi.filename.lower().endswith(".wxapkg"):
                continue
            rel = safe_rel_path(zi.filename)
            if zi.file_size > MAX_ONE or total + zi.file_size > MAX_TOTAL:
                print(f"[!] skip oversized zip member: {zi.filename} ({zi.file_size} bytes)", file=sys.stderr)
                continue
            dst = dest_dir / rel
            dst.parent.mkdir(parents=True, exist_ok=True)
            with zf.open(zi) as src, dst.open("wb") as out:
                shutil.copyfileobj(src, out)
            total += zi.file_size
            count += 1
    return count


def cmd_unpack(args) -> int:
    inp = Path(args.input)
    if not inp.exists():
        print(f"输入不存在：{inp}", file=sys.stderr)
        return 1
    outroot = Path(args.output)
    tmp: tempfile.TemporaryDirectory | None = None
    try:
        if inp.is_file() and inp.suffix.lower() == ".zip":
            tmp = tempfile.TemporaryDirectory(prefix="mp-zip-")
            tmpdir = Path(tmp.name)
            n = extract_wxapkg_from_zip(inp, tmpdir)
            if n == 0:
                print(f"zip 中没有 .wxapkg：{inp}", file=sys.stderr)
                return 1
            targets = sorted(tmpdir.rglob("*.wxapkg"))
            base = tmpdir
        elif inp.is_file():
            targets = [inp]
            base = inp
        else:
            targets = sorted(p for p in inp.rglob("*.wxapkg"))
            base = inp
            if not targets:
                print(f"目录中没有 .wxapkg：{inp}", file=sys.stderr)
                return 1
        appid_override = args.appid or None
        reports = []
        failed = []
        for t in targets:
            rel = t.name if base.is_file() else str(t.relative_to(base))
            dest = outroot if len(targets) == 1 else outroot / Path(rel).with_suffix("")
            try:
                rep = unpack_one(t, dest, appid=appid_override, force=args.force)
                rep["output_dir"] = str(dest)
                rep["source"] = str(inp) if inp.is_file() and inp.suffix.lower() == ".zip" else str(t)
                reports.append(rep)
                print(
                    f"[+] {t} -> {dest} (decrypt={rep['decrypt']}, files={rep['file_count']}, appid={rep['appid'] or '?'})"
                )
            except Exception as e:  # noqa: BLE001
                failed.append({"source": str(t), "error": str(e)})
                print(f"[x] {t}: {e}", file=sys.stderr)
        manifest = {"packages": reports, "failed": failed}
        outroot.mkdir(parents=True, exist_ok=True)
        (outroot / "unpack_manifest.json").write_text(
            json.dumps(manifest, ensure_ascii=False, indent=2), encoding="utf-8"
        )
        print(f"manifest: {outroot / 'unpack_manifest.json'}")
        return 0 if reports else 1
    finally:
        if tmp is not None:
            tmp.cleanup()


def main() -> int:
    ap = argparse.ArgumentParser(description="WeChat mini-program wxapkg scan/decrypt/unpack")
    sub = ap.add_subparsers(dest="cmd", required=True)

    p_scan = sub.add_parser("scan", help="扫描本机微信小程序缓存目录中的 .wxapkg")
    p_scan.add_argument("--root", action="append", help="指定扫描根目录（可重复）")
    p_scan.add_argument("--json", action="store_true", help="JSON 输出")
    p_scan.set_defaults(func=cmd_scan)

    p_unpack = sub.add_parser("unpack", help="解密并解包 .wxapkg（文件或目录）")
    p_unpack.add_argument("input", help="wxapkg 文件或包含 wxapkg 的目录")
    p_unpack.add_argument("-o", "--output", required=True, help="输出目录")
    p_unpack.add_argument("--appid", help="加密包所需 appid（wx+16位十六进制）")
    p_unpack.add_argument("--force", action="store_true", help="允许写入非空输出目录")
    p_unpack.set_defaults(func=cmd_unpack)

    args = ap.parse_args()
    return args.func(args)


if __name__ == "__main__":
    sys.exit(main())
