---
name: miniprogram-recon
description: 微信小程序测试。拿到 .wxapkg 包、解包目录或 AppID 时使用：解密/解包小程序包，提取接口路径、域名、硬编码密钥与 AppID，登记资产，再做接口测试与漏洞验证。触发词：微信小程序、小程序、wxapkg、appid、小程序反编译、小程序测试。
---

# 微信小程序 Recon 与测试

在**已授权**范围内测试微信小程序：把小程序包变成可分析的接口/域名/密钥清单，登记成资产，然后按 Woodpecker 既有流程做接口验证与漏洞测试。

> 脚本是离线 stdlib Python，直接可用；所有产物写入当前任务工作目录（例如 `mp_recon/`），不要改技能目录。
> 下文的 `scripts/...` 指本 skill 的 `scripts/` 目录（Skill 调用消息里的 `path` 属性 + `/scripts/`）；本地部署通常在 `skills/miniprogram-recon/scripts/`，Docker 镜像在 `/app/skills/miniprogram-recon/scripts/`。

---

## 0. 先判断输入形态

| 用户给了什么 | 走哪条路 |
|---|---|
| `.wxapkg` 文件 / 含多个 wxapkg 的目录 | 直接 Phase 2 解包 |
| 已解包的目录（有 `app.json` / `app-service.js` 等） | 跳过 Phase 2，直接 Phase 3 |
| 只有小程序名称 / AppID | Phase 1 找包（本机缓存 / 让用户上传 / adb 拉取） |
| 只有运行态入口（没有包） | 走「抓包」路线：开发者工具/真机抓包，再拿包或用抓到的流量测接口 |

## Phase 1 — 找包

> **部署在 Linux 服务器 / Docker 时**：Agent 容器里没有 Windows 微信缓存，也跑不了 PC 微信/开发者工具。此时**以任务附件为准**：让用户在新建任务/对话里用附件按钮上传 `.wxapkg`（或打包成 `.zip`，单个上传上限 128 MiB），上传后的绝对路径会自动写进任务描述末尾，直接拿来 `unpack` 即可。`scan` 仅在 Woodpecker 与微信运行在同一台机器（Windows 本机 / WSL / 挂载了 Windows 盘的 Linux）时有用；扫不到属于正常，**不要在这里耗时**。

1. 先看任务描述/附件里有没有已上传的 `.wxapkg`、`.zip` 或解包目录（绝对路径）。
2. 本机部署时再扫描 PC 微信缓存（Linux/WSL 会自动映射 `/mnt/c/Users/*/...`）：

```bash
python3 scripts/wxapkg_tool.py scan
# 或指定目录
python3 scripts/wxapkg_tool.py scan --root /path/to/packages
```

常见路径（`<user>` 换成实际用户名）：

| 环境 | 路径 |
|---|---|
| Windows 微信 4.x（xwechat） | `%APPDATA%\Tencent\xwechat\radium\Applet\packages\<appid>\<version>\__APP__.wxapkg` |
| Windows 微信 4.x 多用户 | `%APPDATA%\Tencent\xwechat\radium\users\<id>\applet\packages\...` |
| Windows 微信 3.x | `%USERPROFILE%\Documents\WeChat Files\Applet\<appid>\<version>\__APP__.wxapkg` |
| WSL 访问 Windows | `/mnt/c/Users/<user>/AppData/Roaming/Tencent/xwechat/...` |
| Android（需 root / 可 adb） | `/data/data/com.tencent.mm/MicroMsg/<32位md5>/appbrand/pkg/*.wxapkg` |

找不到包时：请用户在小程序打开后上传 `.wxapkg`（或解包目录），或用 Android `adb pull` 拉包；不要卡在扫描上，能拿到什么用什么。

## Phase 2 — 解密 + 解包

```bash
python3 scripts/wxapkg_tool.py unpack <wxapkg文件、目录或上传的.zip> -o mp_recon/unpacked
# PC 微信加密包（V1MMWX）需要 appid：
python3 scripts/wxapkg_tool.py unpack <包路径> -o mp_recon/unpacked --appid wx1234567890abcdef
```

脚本自动识别并处理三种格式：明文（`0xBE...0xED`）、PC/Mac 微信加密（`V1MMWX`，PBKDF2+AES-256-CBC+XOR，**需要 appid**）、Android 单字节 XOR 加密。
appid 优先从路径里的 `wx[0-9a-f]{16}` 提取；路径里没有就传 `--appid`，或向用户确认 AppID。解密失败时先核对 appid，再看是不是新格式/其它来源的包（**不要反复瞎试**）。

产物：`mp_recon/unpacked/` 目录树 + `unpack_manifest.json`（文件清单/来源/appid/解密方式）。

## Phase 3 — 提取接口 / 域名 / 密钥

```bash
python3 scripts/extract_api.py mp_recon/unpacked -o mp_recon/extract
```

产物（在 `mp_recon/extract/`）：

| 文件 | 内容 |
|---|---|
| `summary.md` | 一眼看完：appid、配置要点、baseURL 线索、域名、接口前 200、密钥候选 |
| `domains.txt` | 唯一域名（含 urlparse 归一化） |
| `urls.txt` | 绝对 URL |
| `endpoints.json` | `{path, method, file, line, snippet, source}`，来自 `wx.request` 等调用点和代码里的绝对路径字符串 |
| `wx_calls.json` | `wx.request/uploadFile/downloadFile/connectSocket` 调用上下文（url 提示 / method / 代码片段） |
| `secrets.txt` | 硬编码密钥/凭据候选（appsecret、aes key/iv、sign key、云 AK、JWT、私钥等） |
| `assets.json` | 已转成 `insert_assets` 结构的 app / subdomain / endpoint 条目草稿 |

**读法**：先读 `summary.md`，再按需 grep `endpoints.json` / `secrets.txt`；**禁止**把 `app-service.js` 等大文件整份 Read/grep 进上下文，用脚本产物或 `head -20`。

### 人工补全要点

- **baseURL**：`summary.md` 的 baseURL 线索 + `wx_calls.json` 的 url_hint（相对路径要拼 host）。拿不准哪个 host 对应哪个接口时，把候选 host 都当资产，后面用请求验证。
- **请求方式/参数**：静态里 `wx.request` 的 `data`/`header` 只有部分；参数和鉴权头要靠 Phase 4 抓包或响应反推。
- **签名**：搜 `sign` / `signature` / `md5` / `sha1` / `hmac` / `aes` 的生成函数（一般在 app-service.js 里），把盐、拼接顺序、时间戳/token 字段记录下来。
- **appid**：`project.config.json` 的 `appid`；`wx.cloud.init({env})` 的云环境 ID 也记进产物。

## Phase 4 — 登记资产

用 `insert_assets` 把 app、域名、接口登记进资产表（`assets.json` 里的条目可直接作为草稿，但**接口 URL 补完整后再写入**、`endpoint` 必须有 `url` + `method`）：

- app：`{"type":"app","app_name":"...","bundle_id":"wx...","category":"微信小程序"}`
- 域名：`{"type":"subdomain","domain":"api.example.com"}`（根域另记 `root_domain`）
- 接口：`{"type":"endpoint","url":"https://api.example.com/api/user/profile","method":"GET","params":[...]}`

## Phase 5 — 动态测试（接口面）

小程序包只有静态面，登录态和真实参数要靠运行态：

1. **抓包 / HAR 导入**
   - 服务器部署时容器里的 `127.0.0.1:8788` 外部设备访问不到，不要硬连。优先让用户在**自己电脑/手机上**用微信开发者工具、Charles/Reqable/Fiddler/Proxifier 等抓包，导出 `.har` 文件，在 Woodpecker「**流量**」页点「**导入 HAR**」上传（≤256MB，非 http(s) 条目自动跳过）；
   - 导入后的记录与 MITM 录制共用同一流量库，Agent 直接查库（worker 提示词里的 `DataDir` 即数据目录，容器内通常 `/app/data`）：
     ```bash
     python3 scripts/traffic_query.py --data "$DataDir" --host api.example.com --url /api/ --limit 50
     python3 scripts/traffic_query.py --data "$DataDir" --show <exchange-id>   # 看完整请求/响应
     ```
   - 若 Woodpecker 与抓包端在同一台机器，也可把代理指到 Woodpecker 的 MITM 代理（默认 `127.0.0.1:8788`，见 系统 → 设置 的 `traffic_proxy`），并信任 `data/traffic/_ca/mitmproxy-ca-cert.pem`；
   - 抓不到包/流量时，**不要硬耗时**：把静态接口清单 + 用户提供的请求/返回/凭据直接拿来测。
2. **登录态**：小程序常见 `wx.login()` → 后端用 `code` 换 `token/session`，请求头常见 `Authorization: Bearer ...`、`token`、`X-Token`、`Cookie`。把抓到的 token 当会话重放/换 id；没有会话先测未登录面。
3. **测试覆盖**（与 Web 流程一致，按现有类型矩阵打，不要偏科）：
   - 未授权接口 / 缺参仍返回业务数据、空列表与登录闸区分
   - 越权/IDOR：列表 → 详情 → 附件/导出，换邻号/id/他主体字段
   - 注入：有差分面的查询/排序/过滤参数按栈选探针（SQL/NoSQL/HQL/模板）
   - 签名/鉴权逻辑：sign 可伪造、时间戳过期绕过、重放、跳过校验、`code` 复用
   - 硬编码密钥：`secrets.txt` 里的 key/secret 做**假值对照**，确认真实可用的（OSS/云 AK、appsecret、AES key）再按「认钥闸」打只读例
   - 支付/订单/领取/审核等业务逻辑（跳步、改金额/状态、并发）
   - 文件上传/下载、SSRF（URL 类参）、XSS（用户可控写入再读回）
4. 打进结果的按项目既有报告规则落盘；无洞就记录已测项和 N/A 原因，不是停在 half-way。

## 约束

- 只测授权目标与范围内的接口；禁止对线上做破坏性/批量写操作。
- 解包/提取产物只写在工作目录；本技能脚本不改目标，不联网。
- 大文件（`app-service.js` 等）不要整份读入上下文；用脚本产物 + `grep | head -20`。
- 小程序接口域名可能不在原始范围文本里——按授权范围判断；不确定时先向用户确认域名归属，不要擅自扩大到第三方域名。

## 完成定义

- [ ] 包已解密/解包（或说明拿不到包的原因并走抓包路线）
- [ ] `extract/` 产物齐全：`summary.md`、`domains.txt`、`endpoints.json`、`secrets.txt`
- [ ] app / 域名 / 接口已用 `insert_assets` 登记
- [ ] 有会话/流量时已做接口验证与类型矩阵；无会话时未登录面已打并记录 N/A 原因
- [ ] 命中项已把证据/请求/响应落盘；无洞给出已测结论
