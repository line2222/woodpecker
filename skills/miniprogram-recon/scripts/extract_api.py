#!/usr/bin/env python3
"""Extract API surface / domains / secrets from an unpacked WeChat mini-program.

Runs offline on the directory produced by wxapkg_tool.py unpack (stdlib only).

Usage:
  python3 extract_api.py <unpacked_dir> -o <outdir>

Outputs (in <outdir>):
  summary.md        human-readable overview
  domains.txt       unique hostnames
  urls.txt          unique absolute URLs
  endpoints.json    [{path, method, file, line, snippet, source}]
  wx_calls.json     wx.request/uploadFile/downloadFile/connectSocket call sites
  secrets.txt       hard-coded key/secret candidates (file:line + snippet)
  assets.json       insert_assets-friendly asset items (app / domains / endpoints)
"""

from __future__ import annotations

import argparse
import json
import os
import re
import sys
from collections import OrderedDict, Counter
from pathlib import Path
from urllib.parse import urlparse

TEXT_EXTS = {".js", ".json", ".wxml", ".wxss", ".wxs", ".ts", ".html", ".txt"}
STATIC_EXT_RE = re.compile(
    r"\.(?:js|css|png|jpe?g|gif|svg|ico|webp|bmp|woff2?|ttf|eot|otf|map|wxml|wxss|wxs|json|mp3|mp4|avi|mov|pdf|zip|rar)$",
    re.I,
)
URL_RE = re.compile(r"""https?://[^\s"'`<>)\]}]+""")
QUOTED_PATH_RE = re.compile(r"""["'`](/(?:[A-Za-z0-9_\-./{}$:~%]|\\u[0-9a-fA-F]{4}){1,220})["'`]""")
WX_CALL_RE = re.compile(r"""wx\.(request|uploadFile|downloadFile|connectSocket)\s*\(""")
APPID_RE = re.compile(r"wx[0-9a-f]{16}")
ASSIGN_URL_RE = re.compile(
    r"""(?:baseURL|baseUrl|BASE_URL|apiHost|api_host|apiDomain|api_domain|requestUrl|serverUrl|server_url|host|domain)\s*[:=]\s*["'`]([^"'`\s]{3,200})["'`]"""
)
# secrets / keys candidates
SECRET_PATTERNS = [
    ("private-key", re.compile(r"-----BEGIN (?:RSA |EC |DSA |OPENSSH )?PRIVATE KEY-----")),
    ("aliyun-ak", re.compile(r"\bLTAI[A-Za-z0-9]{12,24}\b")),
    ("tencent-ak", re.compile(r"\bAKID[A-Za-z0-9]{13,40}\b")),
    ("aws-ak", re.compile(r"\bAKIA[0-9A-Z]{16}\b")),
    ("openai-key", re.compile(r"\bsk-[A-Za-z0-9_\-]{20,}\b")),
    ("github-token", re.compile(r"\bgh[pousr]_[A-Za-z0-9]{20,}\b")),
    ("jwt", re.compile(r"\beyJ[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{10,}\.[A-Za-z0-9_\-]{5,}")),
    (
        "hardcoded-secret",
        re.compile(
            r"""(?i)\b(?:appsecret|app_secret|secretkey|secret_key|accesssecret|access_secret|aeskey|aes_key|aesiv|aes_iv|signkey|sign_key|signsecret|sign_secret|encryptkey|encrypt_key|privatekey|private_key|accesskey|access_key|apikey|api_key|password|passwd|pwd|salt|iv)\b\s*[:=]\s*["'`]([^"'`\s]{3,120})["'`]"""
        ),
    ),
    ("appid", APPID_RE),
]
CALL_URL_PATTERNS = []
METHOD_RE = re.compile(r"""method\s*:\s*["'`]([A-Za-z]+)["'`]""")


def line_of(text: str, pos: int) -> int:
    return text.count("\n", 0, pos) + 1


def snippet_text(text: str, pos: int, radius: int = 120) -> str:
    start = max(0, pos - radius)
    end = min(len(text), pos + radius)
    s = text[start:end].replace("\r", " ").replace("\n", " ").strip()
    return re.sub(r"\s+", " ", s)[:260]


def clean_url(u: str) -> str:
    return u.rstrip(".,;:!?)]}'\"`\\")


def extract_call_body(text: str, open_paren: int, max_len: int = 2000) -> str:
    """Return the balanced (...) body starting at text[open_paren] == '(', handling quotes."""
    depth = 0
    quote = ""
    escaped = False
    end = min(len(text), open_paren + max_len)
    i = open_paren
    while i < end:
        ch = text[i]
        if quote:
            if escaped:
                escaped = False
            elif ch == "\\":
                escaped = True
            elif ch == quote:
                quote = ""
        else:
            if ch in "\"'`":
                quote = ch
            elif ch == "(":
                depth += 1
            elif ch == ")":
                depth -= 1
                if depth == 0:
                    return text[open_paren + 1 : i]
        i += 1
    return text[open_paren + 1 : end]


def extract_url_hint(body: str) -> str:
    m = re.search(r"""url\s*:\s*["'`]([^"'`]{1,300})["'`]""", body)
    if m:
        return clean_url(m.group(1))
    m = re.search(r"""url\s*:\s*([^,}\n]{1,300})""", body)
    if m:
        expr = m.group(1)
        q = re.search(r"""["'`]([^"'`\s]{1,300})["'`]""", expr)
        if q:
            return clean_url(q.group(1))
        expr = expr.strip()
        if expr and re.match(r"^[A-Za-z_$][\w$.]*$", expr):
            return "{" + expr + "}"  # variable reference — resolve manually
    m = re.search(r"""["'`](https?://[^"'`]{1,300})["'`]""", body)
    if m:
        return clean_url(m.group(1))
    m = re.search(r"""["'`](/[^"'`\s]{1,200})["'`]""", body)
    if m:
        return clean_url(m.group(1))
    return ""


def normalize_path(p: str) -> str:
    p = p.split("?")[0].split("#")[0]
    if not p.startswith("/") or p.startswith("//"):
        return ""
    if STATIC_EXT_RE.search(p):
        return ""
    if len(p) < 2:
        return ""
    if re.match(r"^/(?:tmp|mnt|home|root|Users|app|var|etc|usr|opt|proc|dev|sys|private)/", p):
        return ""
    return p


def read_text(path: Path, max_bytes: int) -> tuple[str | None, bool]:
    try:
        size = path.stat().st_size
    except OSError:
        return None, False
    truncated = size > max_bytes
    try:
        with path.open("rb") as f:
            raw = f.read(max_bytes if truncated else size)
        return raw.decode("utf-8", "ignore"), truncated
    except OSError:
        return None, False


def main() -> int:
    ap = argparse.ArgumentParser(description="Extract API/domains/secrets from unpacked mini-program")
    ap.add_argument("root", help="unpacked mini-program directory")
    ap.add_argument("-o", "--output", required=True, help="output directory")
    ap.add_argument("--max-file-mb", type=int, default=64, help="per-file read cap (default 64MB)")
    args = ap.parse_args()

    root = Path(args.root)
    outdir = Path(args.output)
    if not root.exists() or not root.is_dir():
        print(f"输入目录不存在：{root}", file=sys.stderr)
        return 1
    outdir.mkdir(parents=True, exist_ok=True)
    max_bytes = args.max_file_mb * 1024 * 1024

    urls: "OrderedDict[str, dict]" = OrderedDict()
    domains: "OrderedDict[str, dict]" = OrderedDict()
    endpoints: "OrderedDict[str, dict]" = OrderedDict()
    wx_calls: list[dict] = []
    secrets_found: "OrderedDict[tuple, dict]" = OrderedDict()
    config_hints: list[dict] = []
    config_json: dict = {}
    appids: Counter = Counter()
    files_scanned = 0
    files_truncated: list[str] = []

    for p in sorted(root.rglob("*")):
        if not p.is_file() or p.suffix.lower() not in TEXT_EXTS:
            continue
        rel = str(p.relative_to(root))
        if "__MACOSX" in rel or p.name == "unpack_manifest.json":
            continue
        text, truncated = read_text(p, max_bytes)
        if text is None:
            continue
        files_scanned += 1
        if truncated:
            files_truncated.append(rel)
        low_name = p.name.lower()

        # config json files (small)
        if p.suffix.lower() == ".json" and len(text) < 2 * 1024 * 1024:
            try:
                obj = json.loads(text)
                if isinstance(obj, dict):
                    key = rel if rel in ("app-config.json", "app.json", "project.config.json", "ext.json") else rel
                    if any(k in obj for k in ("appid", "pages", "subpackages", "subPackages", "miniprogramRoot", "projectname", "envVersion", "setting")):
                        slim = {
                            k: obj[k]
                            for k in (
                                "appid",
                                "projectname",
                                "pages",
                                "subpackages",
                                "subPackages",
                                "miniprogramRoot",
                                "cloudfunctionRoot",
                                "envVersion",
                                "networkTimeout",
                                "urlCheck",
                                "setting",
                                "navigateToMiniProgramAppIdList",
                            )
                            if k in obj
                        }
                        if slim:
                            config_json[rel] = slim
            except Exception:
                pass

        # URLs
        for m in URL_RE.finditer(text):
            u = clean_url(m.group(0))
            if u and u not in urls:
                urls[u] = {"file": rel, "line": line_of(text, m.start())}
            try:
                host = urlparse(u).hostname
            except Exception:
                host = None
            if host:
                host = host.lower()
            if host and host not in domains:
                domains[host] = {"file": rel, "line": line_of(text, m.start())}

        # appid occurrences
        for m in APPID_RE.finditer(text):
            appids[m.group(0)] += 1

        # base url hints
        for m in ASSIGN_URL_RE.finditer(text):
            v = m.group(1).strip()
            if len(v) >= 3:
                config_hints.append({"value": v, "file": rel, "line": line_of(text, m.start())})

        # wx.* call sites
        for m in WX_CALL_RE.finditer(text):
            api = "wx." + m.group(1)
            body = extract_call_body(text, m.end() - 1)
            url_hint = extract_url_hint(body)
            method = ""
            mm = METHOD_RE.search(body)
            if mm:
                method = mm.group(1).upper()
            wx_calls.append(
                {
                    "api": api,
                    "url_hint": url_hint,
                    "method": method,
                    "file": rel,
                    "line": line_of(text, m.start()),
                    "snippet": re.sub(r"\s+", " ", body)[:300],
                }
            )
            if url_hint and not url_hint.startswith("{"):
                if url_hint.startswith("http"):
                    try:
                        pu = urlparse(url_hint)
                        hp = pu.path or "/"
                        if hp and hp != "/":
                            _add_endpoint(endpoints, hp, method or "POST", rel, line_of(text, m.start()), url_hint[:260], "wx-call")
                        if pu.hostname:
                            h = pu.hostname.lower()
                            if h not in domains:
                                domains[h] = {"file": rel, "line": line_of(text, m.start())}
                    except Exception:
                        pass
                else:
                    np = normalize_path(url_hint.split("?")[0])
                    if np:
                        _add_endpoint(endpoints, np, method or "POST", rel, line_of(text, m.start()), url_hint[:260], "wx-call")

        # quoted API paths
        for m in QUOTED_PATH_RE.finditer(text):
            raw = m.group(1)
            np = normalize_path(raw)
            if not np:
                continue
            # skip awkward regex/escaped fragments
            if "\\u" in np or np.count("/") < 1:
                continue
            _add_endpoint(endpoints, np, "", rel, line_of(text, m.start()), snippet_text(text, m.start()), "static")

        # secrets: line-based scan so we don't blow up on minified single-line bundles
        # split long lines into chunks around matches instead
        for kind, pat in SECRET_PATTERNS:
            for m in pat.finditer(text):
                value = m.group(0)
                if kind == "appid":
                    value = m.group(0)
                elif pat.groups:
                    try:
                        value = m.group(1)
                    except Exception:
                        value = m.group(0)
                key = (kind, value[:160], rel)
                if key in secrets_found:
                    continue
                if len(secrets_found) >= 500:
                    break
                secrets_found[key] = {
                    "kind": kind,
                    "value": value[:200],
                    "file": rel,
                    "line": line_of(text, m.start()),
                    "snippet": snippet_text(text, m.start(), 80),
                }

    # choose appid
    appid = ""
    for c in config_json.values():
        if isinstance(c, dict) and c.get("appid"):
            appid = str(c["appid"])
            break
    if not appid and appids:
        appid = appids.most_common(1)[0][0]

    # write files
    (outdir / "urls.txt").write_text("\n".join(urls.keys()) + ("\n" if urls else ""), encoding="utf-8")
    dom_sorted = sorted(domains.keys())
    (outdir / "domains.txt").write_text("\n".join(dom_sorted) + ("\n" if dom_sorted else ""), encoding="utf-8")
    (outdir / "endpoints.json").write_text(
        json.dumps(list(endpoints.values()), ensure_ascii=False, indent=2), encoding="utf-8"
    )
    (outdir / "wx_calls.json").write_text(
        json.dumps(wx_calls, ensure_ascii=False, indent=2), encoding="utf-8"
    )
    secrets_list = list(secrets_found.values())
    (outdir / "secrets.txt").write_text(
        "\n".join(
            f"[{s['kind']}] {s['value']}\n  {s['file']}:{s['line']}\n  {s['snippet']}" for s in secrets_list
        )
        + ("\n" if secrets_list else ""),
        encoding="utf-8",
    )

    # assets.json (insert_assets-friendly)
    assets: list[dict] = []
    if appid:
        assets.append(
            {
                "type": "app",
                "app_name": f"微信小程序 {appid}",
                "bundle_id": appid,
                "category": "微信小程序",
                "description": "由小程序包反编译发现（miniprogram-recon）",
            }
        )
    for d in dom_sorted:
        if re.match(r"^\d+\.\d+\.\d+\.\d+$", d):
            continue
        assets.append({"type": "subdomain", "domain": d})
    for ep in endpoints.values():
        assets.append(
            {
                "type": "endpoint",
                "url": ep["path"],
                "method": ep.get("method") or "GET",
                "params": [{"name": "note", "value": "从客户端反编译提取，host 需结合 baseURL 补全"}],
            }
        )
    (outdir / "assets.json").write_text(
        json.dumps({"assets": assets}, ensure_ascii=False, indent=2), encoding="utf-8"
    )

    # summary.md
    lines = []
    lines.append("# 小程序包反编译提取摘要\n")
    lines.append(f"- 扫描目录：`{root}`")
    lines.append(f"- 扫描文件数：{files_scanned}")
    if files_truncated:
        lines.append(f"- 超限截断文件（>{args.max_file_mb}MB）：{', '.join(files_truncated[:10])}")
    lines.append(f"- AppID：`{appid or '未识别'}`")
    if appids:
        lines.append(f"- 出现的 AppID 候选：{', '.join(k for k, _ in appids.most_common(5))}")
    lines.append(f"- 域名：{len(dom_sorted)} 个；URL：{len(urls)} 条；接口路径：{len(endpoints)} 个；wx.* 调用点：{len(wx_calls)} 个；密钥候选：{len(secrets_list)} 条")
    if config_json:
        lines.append("\n## 配置文件要点\n")
        for f, c in config_json.items():
            lines.append(f"- `{f}`: `{json.dumps(c, ensure_ascii=False)[:400]}`")
    if config_hints:
        seen = set()
        lines.append("\n## baseURL / host 线索\n")
        for h in config_hints[:50]:
            if h["value"] in seen:
                continue
            seen.add(h["value"])
            lines.append(f"- `{h['value']}`  （{h['file']}:{h['line']}）")
    lines.append("\n## 域名\n")
    for d in dom_sorted[:100]:
        lines.append(f"- {d}")
    if len(dom_sorted) > 100:
        lines.append(f"- ... 还有 {len(dom_sorted) - 100} 个，见 domains.txt")
    lines.append("\n## 接口路径（按出现顺序前 200）\n")
    for ep in list(endpoints.values())[:200]:
        meth = ep.get("method") or "?"
        lines.append(f"- `{meth} {ep['path']}`  （{ep['file']}:{ep['line']}）")
    if len(endpoints) > 200:
        lines.append(f"- ... 还有 {len(endpoints) - 200} 个，见 endpoints.json")
    lines.append("\n## 密钥/凭据候选（前 100）\n")
    for s in secrets_list[:100]:
        lines.append(f"- [{s['kind']}] `{s['value']}`  （{s['file']}:{s['line']}）")
    if len(secrets_list) > 100:
        lines.append(f"- ... 还有 {len(secrets_list) - 100} 条，见 secrets.txt")
    lines.append("\n## 下一步\n")
    lines.append("1. 用 baseURL + 接口路径 + 域名补全完整 URL，`insert_assets` 登记 app / subdomain / endpoint。")
    lines.append("2. 按 `skills/miniprogram-recon/SKILL.md` 做运行态抓包补参、鉴权与漏洞测试。")
    (outdir / "summary.md").write_text("\n".join(lines) + "\n", encoding="utf-8")

    print(
        f"[+] 提取完成 -> {outdir}\n"
        f"    appid={appid or '?'} domains={len(dom_sorted)} urls={len(urls)} "
        f"endpoints={len(endpoints)} wx_calls={len(wx_calls)} secrets={len(secrets_list)}"
    )
    print(f"    先读 {outdir / 'summary.md'}")
    return 0


def _add_endpoint(table: "OrderedDict[str, dict]", path: str, method: str, file: str, line: int, snippet: str, source: str):
    key = path
    if key not in table:
        table[key] = {
            "path": path,
            "method": method,
            "file": file,
            "line": line,
            "snippet": snippet,
            "source": source,
        }
    elif method and not table[key].get("method"):
        table[key]["method"] = method


if __name__ == "__main__":
    sys.exit(main())
