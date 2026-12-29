<div align="center">

# Woodpecker · 啄木鸟

Woodpecker（啄木鸟）— AI 自主渗透测试系统（Go 后端 + Next.js 前端），覆盖资产发现、未授权识别、漏洞探索与报告生成。

</div>

---

## 相比原版的增强

- **资产未授权识别**：资产页新增「未授权接口 / 未授权页面」视图；不带 Cookie / Authorization 做只读探测，自动排除登录、验证码、SSO、401/403、系统异常和令牌失效，只把真正返回业务数据的接口计入。
- **SPA 页面二次验证**：纯前端壳不再直接判成未授权页面；用本机 Chromium / Chrome 实际渲染后再判断，登录页和空壳剔除，仍无法确认的列为「疑似」，避免把登录页误报为漏洞。
- **资产导出**：支持 CSV / JSON，一键导出全部资产或当前筛选（标签、DSL 搜索、未授权视图）；覆盖企业、根域名、IP、子域名、应用、服务、接口，并附带未授权判定字段，CSV 可直接用 Excel 打开。
- **识别结果可复核**：每次识别把状态码、内容类型、证据片段、判定级别和识别时间写入资产 `extra.unauth`，支持重复扫描自动更新，不会留下无法解释的标记。
- **只读探测保护**：识别只发 GET / HEAD，POST / PUT / PATCH / DELETE 等写方法自动跳过，避免识别动作本身改变线上数据。
- **去除扫描器特征**：面向目标的 HTTP 请求默认使用常见桌面 Chrome User-Agent，不携带产品名或扫描器标识，降低被目标按 UA 直接识别拦截的概率；可用 `WOODPECKER_USER_AGENT` 按场景覆盖。
- **手工发包与截图**：内置 HTTP Repeater，支持原始请求/响应查看和截图模式，可直接产出报告证据图。
- **报告管理**：漏洞报告集中管理，支持生成、预览、导出与交付文件留存。
- **多用户管理**：用户、角色、RBAC 权限和平台审计日志，支持多人协作与操作追溯。
- **AI 漏洞分析**：结合真实证据和复现过程，一键生成结构化漏洞描述、风险判断与修复建议。
- **证据截图**：漏洞详情支持上传、预览和删除证据截图，可直接作为报告与复核依据。

---

## 截图预览

以下为当前界面截图。

| 仪表盘（总览 / Token 消耗 / 活动流） | 任务列表 |
| :---: | :---: |
| ![仪表盘](screenshots/dashboard.png) | ![任务](screenshots/tasks.png) |

| 任务 · 执行过程（会话 / 工具调用） | 探索链路 |
| :---: | :---: |
| ![执行过程](screenshots/sessions.png) | ![探索链路](screenshots/graph.png) |

| 发现 | 资产 |
| :---: | :---: |
| ![发现](screenshots/findings.png) | ![资产](screenshots/assets.png) |

| 资产覆盖图（力导向布局 · 已测高亮 · 节点折叠展开） |
| :---: |
| ![资产覆盖图](screenshots/assets_test.png) |

| 人在环路对话 |
| :---: |
| ![对话](screenshots/chat.png) |

| Agent 管理 | LLM 配置 |
| :---: | :---: |
| ![Agent](screenshots/agents.png) | ![LLM](screenshots/llm.png) |

| 拦截审批 | 后端日志 |
| :---: | :---: |
| ![拦截](screenshots/intercept.png) | ![日志](screenshots/logs.png) |


---

## 审批记录详情

全局「审批记录」、任务内「拦截审批」及对话中的审批卡片均支持展开查看详情。展示结构参考
[AegisHook 的审批详情组件](https://github.com/RuoJi6/AegisHook/blob/main/web/src/components/CallDetail.vue)，沿用 Woodpecker 的组件和主题：


## 资产同步（ScopeSentry）

支持从 [ScopeSentry](https://github.com/Autumn-27/ScopeSentry) 直接同步资产数据，免去重复收集：

- 在「**资产同步**」页填 ScopeSentry 的地址与 API Key，接入数据源；
- 按**项目**或**任务**维度选择要同步的目标与资产类型（域名 / 子域 / IP / 端口 / 站点 / 端点…）；
- 一键导入并按公司资产范围归并，直接进入 Woodpecker 的资产图供 agent 探索使用。

## 未授权识别与资产导出

资产页在「接口」标签后提供 **未授权接口 / 未授权页面** 两个识别入口：

- 点击右侧识别按钮，会对已登记的 HTTP 接口与页面发起一次**不带 Cookie / Authorization** 的只读探测；POST / PUT / PATCH / DELETE 等写方法自动跳过；
- **接口**：2xx 且返回 JSON/XML 业务数据才计入，并排除登录、验证码、SSO、401/403、系统异常、令牌失效等响应；
- **页面**：优先识别服务端已渲染的受限页面；纯前端 SPA 壳会用本机 Chromium/Chrome 实际渲染一次再判定，登录页与空壳剔除，仍无法判断时列为「疑似」；
- 识别结果写入资产 `extra.unauth`，包含状态码、内容类型、证据片段、判定级别和识别时间，可随时重新识别；
- 无头浏览器自动查找 `chromium` / `google-chrome` / Playwright Chromium / Windows Chrome；也可用 `WOODPECKER_HEADLESS_BROWSER=/path/to/chrome` 指定。

资产页右上角 **导出** 支持：

- **范围**：全部资产（所有类型）或当前筛选（当前标签、DSL 搜索条件、未授权视图）；
- **格式**：CSV（UTF-8 BOM，Excel 可直接打开）或 JSON（完整资产字段）；
- CSV 覆盖企业、根域名、IP、子域名、应用、服务、接口，并包含未授权判定字段 `unauth_kind` / `unauth_confidence` / `unauth_status` / `unauth_evidence`。

---

## 安装

> 依赖数据库 **PostgreSQL**；探索需配置 **LLM**（`ANTHROPIC_API_KEY` 或 `OPENAI_API_KEY`，也可在 UI 里配）。

### 方式一：一键安装脚本（推荐）

```bash
git clone https://github.com/line2222/woodpecker.git
cd woodpecker
./install.sh
```

脚本会：检测 / 自动安装 Docker → 让你选 **① 全部 Docker** 或 **② 本地编译运行**：

- **① 全部 Docker**：填一个 Postgres 密码（可回车随机）→ 自动写 `.env` → `docker compose up -d`。
- **② 本地运行**：选数据库（连已有 / 用 Docker 起一个）→ 生成 `config.json` → `go` 编译内嵌单二进制 → 启动。

装好后打开 **http://localhost:10086**（首次进入 `/setup` 设置管理员密码）。

### 方式二：Docker Compose（手动）

```bash
git clone https://github.com/line2222/woodpecker.git
cd woodpecker
cp .env.example .env          # 填 POSTGRES_PASSWORD、可选 ANTHROPIC_API_KEY
docker compose up -d          # 构建/启动 woodpecker 镜像 + postgres
# → http://localhost:10086
```

镜像已含常用工具（ripgrep/curl/vim/npm/nmap…）；`./skills` 与 `./data` 以绑定挂载持久化。

远程 MCP 可在系统设置中选择 `http`（Streamable HTTP）或 `sse`（旧版 SSE）。
旧版 SSE 服务通常使用 `GET /sse` 建立事件流，再通过服务返回的
`/message?sessionId=...` 接收 JSON-RPC 请求；配置时将 URL 填为 `/sse`，请求头按
`Authorization=Bearer <token>` 填写。

### 方式三：下载预编译二进制（Releases）

到 [Releases](https://github.com/line2222/woodpecker/releases) 下载对应平台的 zip，解压后得到 `woodpecker` + `start.sh`（Windows 为 `start.bat`）+ `skills/` + `config.example.json`：

```bash
cp config.example.json config.json   # 填好 database 连接
./start.sh                           # → http://localhost:10086
```

> 请用 `start.sh` / `start.bat` 启动，而不是直接跑 `./woodpecker`。它是个守护脚本：程序退出后按退出码决定是否重新拉起，**页面上的[一键更新](#方式一页面一键更新推荐)靠它完成换装**。直接运行 `./woodpecker` 时更新完就不会被拉起了。
> 后台常驻：`nohup ./start.sh >woodpecker.log 2>&1 &`。

### 方式四：从源码编译单二进制

```bash
# 1) 前端静态导出
cd web && npm ci && npm run build:static && cd ..
# 2) 拷进内嵌目录
cp -r web/out server/webui/dist
# 3) 编译（-tags embedui 才内嵌前端）
CGO_ENABLED=0 go build -tags embedui -o woodpecker ./cmd/woodpecker
./start.sh
```

### 方式五：构建跨平台 Release 压缩包

`build.sh` 会先构建并嵌入前端，再使用 Go linker 去除调试信息，并将发布文件压缩为 zip。Release 模式默认生成 Linux amd64/arm64、macOS amd64/arm64 和 Windows amd64 的 zip 包：

```bash
./build.sh --release
# 产物：dist/woodpecker-0.3.3-*.zip
```

UPX 自解压二进制可能与部分 Linux 内核、虚拟化环境或安全策略不兼容，因此默认不启用。可用 `WOODPECKER_TARGETS` 自定义目标；确认目标运行环境兼容时，可显式传入 `--upx` 进一步缩小二进制：

```bash
WOODPECKER_TARGETS=linux/amd64,windows/amd64 ./build.sh --release
./build.sh --target linux/amd64 --upx
```
