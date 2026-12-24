# 破雾 DeFog · SRC 资产收集工具包 v1.0

面向 SRC（安全应急响应中心）/ 授权项目的**自动化资产收集管道**。给定一个目标的官网或
授权说明，按六步流程产出资产汇总大表，全程只读信息收集（模式三含主动子域爆破，需授权确认）。

## 流程与模式

```
①资产范围解读 → ②公司名称(股权穿透+分支机构) → ③备案资产(根域名/APP/小程序/公众号)
→ ④Web资产(测绘引擎+证书/DNS/历史/JS扩展通道) → ⑤指纹识别 → ⑥汇总大表
```

| 模式 | 内容 | 适用 |
|---|---|---|
| 标准档 | 六步基线 + 公众号通道 | 快速摸底, 积分消耗最少 |
| 增强档 | 标准 + 证书反查/DNS解析/历史站点/JS提取 | 常规深度收集 |
| 全域档 | 增强 + OneForAll子域名枚举(字典档位灵活) | 最全覆盖 |

模式**层层递进**（高档=低档全部内容+新增通道），中途可升档补跑，断点设计不重复消费。

## 首次使用

### 1) 环境依赖

```bash
py -m pip install playwright requests openpyxl dnspython pywin32 uiautomation comtypes Pillow
```

### 2) 外部工具（按需）

- **TscanPlus**（⑤指纹识别必需）：自行获取 v3.5.0+，放行 PATH 或脚本目录
- **ICP 查询（③，已内置）**：`脚本/ICP查询/`（Rainbow_ICP，本地 OpenCV 过工信部滑块，**无需代理**），由 `icp_recon.py` 调用
- **OneForAll**（模式三用）：
  下载 `https://gh-proxy.com/https://github.com/shmilylty/OneForAll/archive/refs/heads/master.zip`
  解压到 `工具/OneForAll`，`py -m pip install -r 工具/OneForAll/requirements.txt`
- 浏览器内核（②股权穿透/③备案用）：`py -m playwright install chromium`

### 3) 凭证配置

见《首次配置_凭证说明.md》。要点：
- FOFA API Key（必需）→ 工作区根目录 `fofa_key.txt`，一行 `邮箱:Key`（**不要提交到任何仓库**）
- 工信部备案采集的代理 API（可选；③ 默认走内置 Rainbow_ICP 本地OCR，无需代理；仅 beian_recon 备选通道需要）
- **公众号通道（★需先自行注册一个公众号，约10分钟）**：`https://mp.weixin.qq.com` →「立即注册」→
  **订阅号 / 个人主体**（免费，需未用过的邮箱+手机+身份证实名；建议专门注册一个可弃小号，不用主力号）。
  注册后用该号登录后台一次，再生成登录态：见 脚本/公众号通道/ `mp_searchbiz.py login`（扫码）或
  `ff-cookie`（从Firefox提取）；登录态文件 `mp_session.json` 属敏感凭证，勿随包分发。
  未配置仅跳过步骤③B公众号采集，其余不受影响

### 4) 快速开始

> 解压后建议将目录重命名为 `SRC资产收集工具包`（文档中的命令都以此相对路径书写，
> 保留 `_v1.0` 后缀也可，把命令里的路径前缀对应替换即可）。

```bash
# 工作区根目录下:
py -X utf8 SRC资产收集工具包/脚本/00_检查凭证.py          # 凭证自检
py -X utf8 SRC资产收集工具包/脚本/run_all.py --src <名称> --mode 1|2|3
# 模式三需授权确认: 追加 --confirm-active
```

每一步也可单独执行，编排逻辑与决策规则见 `SKILL.md` 与 `提示词/` 下各步骤设计文档。
（建议配合支持 SKILL 的 AI 编排器使用，提示词即编排指令。）

## 目录结构

```
SKILL.md                     管道总编排规则(触发/模式选择/环境法则)
提示词/
  步骤①~⑥_*.md              各步骤设计文档+可复用提示词
脚本/
  00_检查凭证.py             凭证自检
  equity_recon/              ②股权穿透(爱企查)
  beian_recon_final/         ③工信部备案采集(代理+滑块自解+双遍合并; 备选通道)
  icp_recon.py               ③ICP备案查询(默认通道; 内置Rainbow_ICP本地OCR, 免代理)
  ICP查询/                   ③内置 Rainbow_ICP(main.py + slider_captcha.py)
  step3_merge.py             ③合并出④种子
  公众号通道/                ③B公众号: searchbiz API主通道+客户端复核(可选)
  fofa_full_sweep.py        ④A测绘引擎采集(FOFA版)
  cert_recon.py / dns_probe.py / hist_recon.py / js_recon.py   ④B/C/D/E扩展通道
  全域档/oneforall_run.py    ④C+子域名全渠道枚举(字典档位/混用/泛解析甄别)
  make_tscan_chunks.py / step5_aggregate.py                   ⑤切块与白名单聚合
  step6_build_master.py      ⑥汇总大表(配置驱动)
  run_all.py                 一键编排(模式1/2/3)
首次配置_凭证说明.md
```

## 产出物

| 步骤 | 产物 |
|---|---|
| ② | 步骤②输出/{src}_单位名称清单.xlsx |
| ③ | 步骤③输出/{src}_备案资产清单.xlsx / {src}_公众号清单.xlsx / 步骤④种子 |
| ④ | 步骤④输出/{src}_Web资产URL.csv|.json（累积断点） |
| ⑤ | 步骤⑤输出/{src}_指纹识别结果.xlsx |
| ⑥ | 步骤⑥输出/{src}_SRC资产汇总大表.xlsx（总览+①~⑤多sheet） |

## 使用纪律（内置约束）

1. **仅用于授权测试**；模式三（子域爆破）需明确确认授权范围
2. 额度保护：FOFA查询按返回行扣F点/额度，脚本内置F点底线（FLOOR=100）+余额不足即停，启动前先查余额（/api/v1/info/my 免费）
3. 低频原则：所有通道内置请求间隔；备案采集走代理池
4. 公众号通道必须使用可弃小号；登录态/Key 等凭证文件不入库不分发
5. Windows 环境注意：中文文本文件一律 UTF-8 无 BOM；延时用 `ping -n`；`py -X utf8` 运行

## 已知边界与经验

- 测绘 SaaS 长尾：大根域先探总量再决定全量/采样（FOFA响应 size 字段免费给总量；避免额度浪费）
- 泛解析域：随机前缀探测+IP集中度兜底自动降权；被动源背书的子域仍真实
- 备案官网返回有随机漏检：大名单跑双遍合并
- 微信公众号归属判定：searchbiz 返回账号名/微信号/类型/认证标志，认证主体全称
  可用客户端直搜通道复核（见 ③ 提示词）
- IP 端口扫描已从设计中移除（对家用宽带扰网严重）；高位端口由测绘引擎 ip 查询与
  历史通道间接覆盖

---
版本 v1.0 ｜ 仅供授权安全测试使用，请遵守目标方规则与当地法律法规。
