---
name: "orchestrator"
description: "渗透测试编排器。规定完整渗透测试流程：指纹识别→JS分析→凭证获取→API测试→SQL注入→业务逻辑→按上下文触发专项测试（云/K8s/LLM/Web3/移动APP/工控IoT）→深度漏洞挖掘。强制使用Skill调用；意图驱动探索链推进；为目标站点创建结构化文件夹；测试中持续读取反思/经验；测试后将经验沉淀到experience目录。当用户要进行完整渗透测试或安全评估时调用。"
---

# 渗透测试编排器

渗透测试唯一入口。**流程纪律（阶段推进）+ 意图驱动（探索链）+ 打法手册（落盘手册）三件套**，所有渗透测试任务必须遵循本编排器。

---

## ⚠️ 核心铁律（不可违反）

### A. 流程纪律
1. **优先使用 Skill**：有对应 Skill 的测试步骤必须调用 Skill；竞态条件、HTTP走私、SSTI、缓存投毒、反序列化、GraphQL 等先查 `Skill("vuln-digging-advanced")` 的 references 再验证
2. **目标目录先行**：开始测试前必须创建 `.claude/targets/<domain>/` 结构化工作目录
3. **持续读取经验**：测试中反复读取 `reflections/` 和 `work/experience/` 对应分类；每阶段开始前必须读前序所有 reflections/
4. **闭环沉淀**：测试结束后经验写入 `work/experience/` 对应分类
5. **灵活追击**：发现高价值线索（明显注入点/未授权接口/敏感泄露）可立即验证，记录到当前阶段 reflections 后回原流程
6. **Skill 只增强不封顶**：本编排器与各 Skill 是质量闸门不是能力天花板；文档没写的攻击面/新技术照样想照样挖，文档与现场证据冲突时以现场为准

### B. 验证完备性铁律
1. **接口清单逐条匿名验证**：提取到的每个端点都要以无凭证态至少测一次（401/404/数据 三分法），禁止从抽样归纳"域级全拦/全通"
2. **同产品多入口独立测**：CAS/自有登录/API/扫码/APP 等每个认证入口各自走完整认证流程，禁止"同代码所以同结论"
3. **禁说"测完了"**：只许说"本轮覆盖清单 X，未覆盖 Y"
4. **一次性值生命周期**：验证码/票据/key 类值，测试记录必须注明其生命周期（单次/限时/会话绑定）及复测刷新方法
5. **多构建多部署分别验证**：同产品多期/多实例部署，每个独立验证（配置漂移高发）
6. **力气先砸高价值面**（不删类型，只排序）：未授权出他人数据/名单/附件 → 认证接管（发会话/重置/改绑）→ 低权到平台管理员提权链 → 注入出他主体 → 其余类型照挖。"管理员"语义=官方/平台级管理员是否可到；租户ADMIN只是跳板视角（用本租户基线对比注入/越权后的数据量变化）

### C. 数据安全红线

**授权豁免原则（最高优先）**：以下为默认红线；**用户在会话中明确授权的动作即可执行**（如客户授权实弹验证、注册闭环、重置测试账号密码、有限爆破等）。授权须是用户当前会话中明确表达（"可以测/授权你/去做"），不得自行假定；授权范围外的部分仍守红线。授权事实写入 reflections 留痕。

默认红线（无明确授权时）：
1. 禁止增删改目标数据（默认只读）
2. **写越权验证顺序**（最小伤害）：先添加自己名下的对象 → 再删除自己刚加的那条；不改/删他人已有数据；改密/改角色验证通过后**立即改回**，改不回就停在响应包不提交
3. **禁止登出/注销**：拿到登录态后全程严禁调用 logout/signout/revoke 类接口（保持用户会话有效），也不测"退出后会话是否有效"
4. **CORS 类问题默认不挖不报**（SRC 不收）
5. 爆破类（弱口令/验证码/用户枚举）≤5 次，仅验证"是否存在限制缺陷"
6. 短信/邮件发送只用无效号码/保留域邮箱，禁止骚扰真实用户
7. 注册测试账号 ≤2 个（委托方授权范围内按需）

### D. 漏洞分级门槛（强制）
- **finding（漏洞）**：必须有≥1条可复现步骤（Burp 可粘贴的完整数据包/命令序列），否则只是线索
- **fact（事实）**：已确认但不构成漏洞（端点行为/指纹/配置状态）
- **线索（lead）**：未验证的怀疑，写入 reflections 并标注"未验证"
- 报告漏洞表只收 finding；线索单独列表并写明未验证原因（红线/缺账号/缺条件）

---

## 一、意图驱动探索链（贯穿全程的推进方式）

全程按【探索链路】推进并落盘到 `.claude/targets/<domain>/reflections/intent_chain.md`（追加式，每条一行带时间戳）：

```
goal（目标+授权）→ spawns → intent（意图）→ yields → fact（已确认事实）
→ derived_from → intent（由事实推导的新意图）→ proves → finding（漏洞）
```

1. **意图去重**：同一目标+范围+验证方法的意图只保留一个；已等价测过（含失败）不得重复创建；开新意图必须三者至少变其一
2. **事实驱动派生**：每确认一组事实，立即自问"能派生什么新攻击面？"——能则开新意图（如：发现白名单端点→派生"同族端点变体挖掘"；发现独立登录口→派生"该口独立认证流程测试"）
3. **收益递减才停**：只有"新意图派生不出且现有意图全部闭环"才收尾
4. **阶段流程是骨架，意图链是推进器**：阶段0-8 按序执行，但每阶段内/阶段间都靠意图链派生深挖，不做完阶段就停

---

## 二、本地工具链（可用时优先调用）

| 工具 | 接入方式 | 能力映射 |
|---|---|---|
| **Yakit** | MCP：`http://127.0.0.1:11432/sse`（本机常驻） | Web Fuzzer（批量请求/参数爆破/热加载 fuzz 标签）、MITM 抓包改包、端口扫描、爬虫、反连平台（DNSLog/HTTP 回显）、Codec、yak 脚本引擎 |
| Python 脚本 | `vuln-digging-advanced/scripts/` | JS 接口提取、补丁 diff 打分、crash 去重 |
| 打法手册 | `references/vuln-playbook/`（49 个漏洞类型打法，**不进上下文**） | 进站先看 `打穿短表.md` 索引，对得上才开对应文件 |

**使用纪律**：阶段2接口探测、阶段7专项 fuzz、盲注/SSRF 无回显验证等场景优先走 Yakit MCP；MCP 不可达（curl 探测 `/sse` 非 200）回退手写请求并记录。打法手册**禁止每站通读**，对得上才开；与专项 Skill 冲突时以专项 Skill 为准。

---

## 三、目标工作目录（开始测试前必须创建）

```
.claude/targets/<domain>/
├── reflections/          # 反思记录（每阶段后写入）+ intent_chain.md（意图链）
├── test_files/           # 测试产生的文件（截图/请求记录/测试文件）
├── assets.md             # 资产登记（root域/子域/IP/服务/应用/端点，含父子关系，随测随补）
└── reports/              # 渗透测试报告（最终输出）
```

---

## 四、完整测试流程（按顺序执行，每阶段内按意图链推进）

### 阶段0：启动检查（强制执行）

```
0. 模式判定：指定站/URL清单=锁面（不主动出圈，但资产簇内多host/业务子域/同host多path都要挖）；
   只给集团名=自由跳（种子一种一闭环：搜一个→去死去重→挖完→才搜下一个）
1. 创建 .claude/targets/<domain>/{reflections,test_files,reports}/ + assets.md
2. 读取 ~/.agents/work/experience/99_failed/ 全部文件 → 提取失败教训
3. 如目标技术栈已知 → 读取对应经验分类（如Java→04_auth/、01_sqli/）
4. curl.exe -I <目标> → 确认可达 + 初步识别WAF/Server
5. 记录到 reflections/00_startup_check.md（含失败经验摘要、可达性、环境判断）
```

### 阶段1：指纹识别（必须最先执行）

```
Skill("fingerprint-detection")
Skill("fingerprint-detection-database")
Skill("fingerprint-detection-components")
```

**热漏洞比对（指纹产出后立刻执行）**：
```
1. 读取 ~/.agents/work/hot_cves.json（每日 CVE 日报维护，含近45天高危/在野/有PoC）
2. 指纹（组件名+版本）与热清单逐条比对：
   - 关键词命中且版本落在受影响范围 → 【热漏洞优先验证项】
   - kev=true 或有 edb/githubPoc → 最高优先级，直接找 PoC 定向验证
3. 比对结果写入 01_fingerprint_reflection.md "热漏洞比对"小节
4. 命中验证结果沉淀到 work/experience/16_vuln_research/
```

**本地 PoC 库检索（指纹出具体产品后立刻执行）**：
```
1. 对每个识别出的产品/CMS/框架执行：
   python <vuln-digging-advanced>/scripts/poc_search.py <产品名>
   （库：wpoc 2255+ PoC，覆盖泛微/用友/致远/通达等国产产品；支持 CVE 号检索）
2. 命中后先完整阅读 PoC（--show <序号>），确认影响版本/利用条件/无破坏性操作
3. 按 PoC 数据包定向验证（可用 Yakit Web Fuzzer 重放），证据写入当前阶段 reflections
4. 库更新：python poc_search.py --update
```

产出：技术栈清单 + 热漏洞优先验证项 + PoC 命中清单 → `reflections/01_fingerprint_reflection.md`

### 阶段2：JS分析与接口发现

```
Skill("api-testing")     # 提取JS中API + 接口推测Fuzz
Skill("js-pentest")      # JS审计：XSS点/postMessage/WebSocket/JWT/sourcemap
```

产出：接口清单、前端漏洞点 → `reflections/02_api_js_reflection.md`
**读取经验**：`02_xss/`、`03_proto/`、`05_api/`

### 阶段3：凭证获取（如目标有登录/注册）

```
如能自主注册 → 注册测试账号
Skill("auth-bypass")     # 登录/注册/忘记密码绕过测试
```

产出：有效测试账号（含不同权限级别）、认证绕过漏洞清单 → `reflections/03_auth_reflection.md`
**读取经验**：`04_auth/`

### 阶段4：并行深度测试（有注册功能且有账号时启用双Agent）

**触发条件**：目标有注册功能且阶段3成功获取测试账号。

**实现方式**：用 Agent 工具启动两个子代理并行，共享文件互通发现：

```
┌─────────────────────────────────────────────────────────────────┐
│ Sub-Agent A（未登录视角）           │ Sub-Agent B（登录态视角）          │
│ 1. 前端可见页面完整测试              │ 1. 登录后遍历所有功能点           │
│ 2. 未授权接口探测                   │ 2. 逐个功能点安全测试             │
│ 3. JS分析+信息泄露                 │ 3. 越权测试(水平/垂直)            │
│ 4. 从B的接口试未授权访问            │ 4. 新接口/参数写入共享文件         │
│                                   │ 5. 从A的攻击面做登录态验证        │
│ 共享文件: test_files/parallel_findings.md（[AgentX][时间] 内容）  │
└─────────────────────────────────────────────────────────────────┘
```

**委派纪律（强制）**：
1. 子代理 prompt 必须包含：目标 URL、授权范围、待验证任务、相关事实摘要、已知资产/端点清单、数据安全红线
2. 互不依赖的意图拆多个子代理并发；有依赖的等前置事实回来再派
3. 子代理回报只收：结论+证据摘要+计数（明细由子代理写共享文件，主进程不转录）
4. 主进程发起委派后继续自己的事，**禁止轮询等待**
5. 子代理每确认一组发现立即写共享文件（实时检查点），不许攒到任务结束

**Sub-Agent B 功能遍历铁律**：
- 注册后第一步完整遍历所有菜单/页面/按钮，功能清单写入 `test_files/feature_inventory.md`
- 每个功能点都测：输入验证、权限边界、参数篡改、逻辑绕过；不得因"可能没漏洞"跳过

**无注册功能时**：退回单线程，按原流程顺序执行。
**环境不支持并行时**：退回"交替视角"模式——先未登录视角，再登录态视角，共享文件串联。

### 阶段4a：API测试与越权检测

```
Skill("access-control")  # 对已发现接口测越权（水平/垂直/未授权）
若JSON接口 → Skill("json-attack")
```

产出：越权点清单、权限矩阵 → `reflections/04_access_reflection.md`
**读取经验**：`06_access/`、`07_json/`

### 阶段5：SQL注入测试（有数据库场景时）

```
Skill("sql-injection")
```

产出：注入点、数据库信息 → `reflections/05_sqli_reflection.md`
**读取经验**：`01_sqli/`、`03_database/`

### 阶段6：业务逻辑漏洞测试

```
1. 梳理业务流程权限边界（会员/VIP/付费内容/审批流/限制操作）
2. 正常流程验证：先走正常路径确认"确实不能"（对照基线）
3. 绕过尝试：直请求受限接口 / 改参数(userType/vipLevel/role) / 篡改响应 /
   组合利用(IDOR+权限字段) / 流程跳步 / 优惠券积分次数篡改
4. 双重确认：①正常流程确认受限 ②绕过后确实获得 ③两次结果明确差异
```

常见场景：会员功能绕过、付费内容免费获取、次数/配额绕过、优惠折扣滥用、审批跳过、邀请机制滥用
产出：业务逻辑漏洞清单（含对照+绕过证据）→ `reflections/06_logic_reflection.md`

### 阶段7：上下文专项测试（按实际情况触发）

| 触发条件 | 调用 Skill | 读取经验 |
|---------|-----------|---------|
| 热漏洞比对有命中项 | 定向验证该 CVE（联动 `Skill("vuln-digging-advanced")`） | `16_vuln_research/` |
| 存储桶URL(aliyuncs/myqcloud/amazonaws等) | `Skill("bucket-vuln")` | `09_bucket/` |
| 发现XSS注入点 | `Skill("js-pentest")` (XSS部分) | `02_xss/` |
| 发现JSON接口 | `Skill("json-attack")` | `07_json/` |
| SSRF入口(URL参数/数据源/代理/远程加载) | `Skill("ssrf")` → 云环境接续 `Skill("cloud-pentest")` | `10_cloud/` |
| AK/SK泄露、云IAM/云函数/元数据攻击面 | `Skill("cloud-pentest")` | `10_cloud/` |
| 容器/K8s内（.dockerenv、kubepods、6443/10250/2379） | `Skill("k8s-container-security")` | `11_k8s/` |
| AI应用（聊天/RAG/Agent/MCP）或输入进LLM上下文 | `Skill("llm-redteam")` | `12_llm/` |
| 智能合约/DeFi/Web3 DApp | `Skill("smart-contract-audit")` | `13_web3/` |
| 移动APP（APK/IPA）或APP配套API | `Skill("mobile-pentest")` → 协议还原后回 `Skill("api-testing")` | `14_mobile/` |
| 微信小程序（.wxapkg / AppID / 小程序接口） | `Skill("miniprogram-recon")` 解包+提取接口与密钥 → 回 `Skill("api-testing")` | `14_mobile/` |
| 工控/IoT（Modbus 502/S7 102等指纹、固件） | `Skill("ics-iot-security")`（生产工控默认仅被动分析） | `15_ics_iot/` |
| 自有软件/客户端二进制抗逆向评估（安全研究向） | `Skill("reverse-audit")`（仅自有/获授权软件） | `16_vuln_research/` |
| 域内网（LDAP 389/Kerberos 88/SMB 445、域控指纹） | `Skill("ad-pentest")` | `17_ad/` |
| 文件上传/RCE 需 Web 控制通道、绕 Webshell 查杀 | `Skill("webshell-tactics")` | `18_webshell/` |
| 远控基础设施/隐蔽通信/长控 | `Skill("c2-framework")` | `19_c2_evasion/` |
| payload 被 AV/EDR 拦截、绕 AMSI/ETW、免杀加载器 | `Skill("av-edr-evasion")` | `19_c2_evasion/` |
| CMS/产品指纹 | `poc_search.py <产品名>` 检索本地 PoC → 命中审读后定向验证；无命中再 WebSearch "产品名 版本 CVE" | `16_vuln_research/` |
| 不确定的组件/行为 | `Skill("fingerprint-detection")` 深入 + WebSearch | `01_fingerprint/` `08_fingerprint/` |
| 冷门漏洞类型（不在上表） | 查 `references/vuln-playbook/打穿短表.md` 索引 → 开对应打法文件 | — |

**每次专项测试后立即反思** → `reflections/07_context_reflection.md`

### 阶段8：深度漏洞挖掘（有源码/二进制/补丁/深挖线索时触发）

```
触发条件（满足其一即执行）：
- 拿到目标源码（开源组件/源码泄露/反编译）→ 代码审计/CodeQL变体挖掘
- 目标使用有补丁未修复窗口的组件（1day机会）→ 补丁比对分析
- 目标含二进制/协议解析面（客户端/固件/文件解析）→ Fuzzing
- 阶段6发现业务逻辑漏洞线索需系统化深挖（支付/竞态/账号体系）
执行：Skill("vuln-digging-advanced")
```

产出：未知漏洞/深度漏洞发现（含根因分析与PoC）→ `reflections/08_vuln_research_reflection.md`
**读取经验**：`16_vuln_research/`

---

## 五、持续学习与经验沉淀

### 5.1 每阶段完成后
1. 写入该阶段反思到对应 `reflections/` 文件
2. 读取 `work/experience/<分类>/` 同类经验对比当前发现
3. 新技巧/模式/指纹记录到 reflections 待沉淀

### 5.2 每次 Skill 调用前
1. 先读对应经验分类目录已有文件
2. 将经验手法融入当前测试
3. 有失败案例（99_failed/）避免重复错误

### 5.3 测试结束后沉淀
可复用经验写入 `~/.agents/work/experience/<分类>/`（用户级持久，跨项目复用）：

```
work/experience/
├── 01_sqli/ 01_fingerprint/ 02_components/ 02_xss/ 03_database/ 03_proto/
├── 04_auth/ 04_csrf/ 05_api/ 05_csp/ 06_access/ 07_json/ 08_fingerprint/
├── 09_bucket/ 10_cloud/ 11_k8s/ 12_llm/ 13_web3/ 14_mobile/ 15_ics_iot/
├── 16_vuln_research/ 17_ad/ 18_webshell/ 19_c2_evasion/
└── 99_failed/           # 走偏的思路/失败的攻击（FAIL_<日期>_<描述>.md）
```

文件名格式：`<日期>_<简短描述>.md`；失败经验写 `99_failed/`：目标特征+尝试的攻击+为何失败+正确思路

**入库三问门槛**（防经验库注水）：①换一个站/同形态产品还能认到同一套并按它打吗？②认的是不是只有这家特有的接口名/path/字段（是则只当单站备忘，不入库）？③和库内已有条目比有差分吗（无差分只补原条目不新开）？三问都过才入库；现场与库冲突以现场为准

---

## 六、终止与报告

目标达成/收益递减/被打断/受阻时：收敛 intent_chain → 生成报告 → 沉淀经验。

**报告必须含**：
1. **漏洞表**（只收 finding——带可复现数据包的）
2. **线索表**（含未验证原因）
3. **覆盖清单**（测了什么/没测什么——禁写"测完了"）

模板：`~/.agents/work/templates/`（反思模板 + 报告模板）
产出 → `.claude/targets/<domain>/reports/`

---

## 七、快速决策流程图

```
开始测试（goal 落盘 intent_chain.md）
  ├→ 阶段0：读99_failed/ + 创建目录 + curl验证可达 → 00_startup_check.md
  ├→ 阶段1：指纹三件套 + 热漏洞比对 + PoC库检索 → 01_fingerprint_reflection.md
  ├→ 阶段2：api-testing + js-pentest → 02_api_js_reflection.md
  ├→ 阶段3：能注册？→ auth-bypass → 03_auth_reflection.md
  ├→ 阶段4：有注册有账号？→ 双Agent并行（A未登录+B登录态，守委派纪律）
  │         否则 → 单线程继续
  ├→ 阶段4a：access-control + json-attack → 04_access_reflection.md
  ├→ 阶段5：sql-injection → 05_sqli_reflection.md
  ├→ 阶段6：业务逻辑绕过（对照基线+双重确认）→ 06_logic_reflection.md
  ├→ 阶段7：上下文专项（触发表）+ 冷门打法查 vuln-playbook → 07_context_reflection.md
  ├→ 阶段8：有源码/二进制/1day窗口？→ vuln-digging-advanced → 08_vuln_research_reflection.md
  │
  ├→【全程】事实驱动派生新意图（意图链落盘），收益递减才收尾
  └→ 终止：漏洞表(仅finding) + 线索表 + 覆盖清单 → reports/ → 经验沉淀
```
