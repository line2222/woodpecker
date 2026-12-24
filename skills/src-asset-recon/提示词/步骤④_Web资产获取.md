# 步骤④ Web资产获取（FOFA测绘）— 编排提示词

> 输入：`步骤③输出/{src}_步骤④种子域名.txt`（每行一个根域名或备案IP）
> 输出：`步骤④输出/{src}_Web资产URL.csv|.json`（URL/主机名/IP/端口/状态码/标题/服务/ORG/城市/ICP备案号）
> 凭证：`fofa_key.txt`（工作区根目录，一行 `邮箱:Key`，见《首次配置_凭证说明.md》）
> 引擎：FOFA（fofa.info），由 Quake 移植（2026-11）

## 硬约束（用户长期要求，必须遵守）

1. **不浪费额度**：FOFA 按返回行数扣 F点/额度。启动前查余额（`GET /api/v1/info/my`，免费），
   脚本内置 FLOOR=100 底线保护；"余额不足/401"错误立即全局停止。
2. **优先根域名**：查询以 `domain="根域名"` 为单位，不做泛子域猜测。
3. **最新数据**：FOFA 默认（full=false）只检索近一年数据；查询加 `&& after="<今天-6个月>"`
   （脚本 --after auto 默认今天-183天；`--after none` 关闭）。
4. **去除无效请求**：结果按状态码过滤——FOFA status_code 常为 "0"/空（未探测，实测
   baidu.com/163.com 记录 100% 为 0）→ **视为未知保留**，存活由⑤ TscanPlus 复核；
   仅剔除已确认无效的状态码（404/502/503 等不在白名单的）。
5. **排除CDN**：FOFA 无蜜罐标记（Quake exclude_honeypot 不可用）→ 客户端过滤 org/asn
   含 cloudflare/akamai/fastly/cloudfront/网宿/cdn 等；蜜罐残留靠⑤存活复核+人工甄别兜底。

## 执行

### 主采集（④A FOFA当前）

```bash
py -X utf8 SRC资产收集工具包/脚本/fofa_full_sweep.py --src {src}
# 可选: --floor F点底线 / --after YYYY-MM-DD|auto|none / --size 每页行数
#       --max 单查询行数上限(默认1万) / --rate 常规请求间隔秒(默认1.2)
```

### 三扩展通道（④A后依次跑，产出并入④资产池）

```bash
# ④B 证书反查(FOFA cert语法 cert="根域", 按返回行扣额度): 挖未公示的dev/stg/uat子域, 标注通配符域
#    cert="根域" 是子串匹配(会命中 根域.com.cn 等), 脚本已按根域后缀客户端过滤
#    cert.domain 字段直接返回证书域名列表 + cert.subject.cn, 无需解析PEM
py -X utf8 SRC资产收集工具包/脚本/cert_recon.py --src {src}

# ④C DNS解析探测(免费, 需dnspython): 泛解析检测→字典暴力(自学习前缀+证书新主机)→HTTP存活
# 边界保护: 只暴力"种子=可注册根域"的域; 主机级种子的父根域(如ln.10086.cn→10086.cn)严禁外推
py -X utf8 SRC资产收集工具包/脚本/dns_probe.py --src {src}

# ④D 历史探测(FOFA full=true 翻一年以上全量存量): 泛解析租户域自动跳过 + 噪音/收益率双早停
#    语义差异: FOFA无Quake式时间序列快照, last_time 留空; 结果按数据更新时间排序(前页=最近)
#    实测某省级运营商: 原版1480积分→新版681积分(-54%), 复活名单从50个噪音降到16个真资产
py -X utf8 SRC资产收集工具包/脚本/hist_recon.py --src {src}   # 默认cap=150, 泛解析域跳过
```

- 新发现主机自动并入 `{src}_Web资产URL.json`（ORG列标注来源），之后重跑⑤增量块+白名单聚合
- 历史资产独立存 `{src}_历史资产.jsonl`，**不入在册资产表**（可能已下线），复活候选需人工复核转正
- 已砍通道：crt.sh（限流严重，FOFA cert替代）、Wayback（需境外代理，不做）

- 种子文件必须放在 `步骤③输出/{src}_步骤④种子域名.txt`（step3_merge 自动生成）。
- 断点：`步骤④输出/{src}_Web资产URL.json` 为累积断点，中断重跑只补增量（**按 URL 去重**；
  FOFA 同一 ip:port 常挂多个主机名/vhost，按 ip:port 去重会丢资产）。
- 限频：请求间 1.2s；HTTP 429 / `[45012] 请求速度过快` 自动退避 6s×n（连发必触发，勿并发放大）。

## 模式三（全域档）：OneForAll子域名枚举

> 前置授权：主动扫描（子域爆破），必须用户确认授权范围后执行（run_all 需 `--confirm-active`）。
> 工具安装（一次性）：
> - OneForAll：下载 `https://gh-proxy.com/https://github.com/shmilylty/OneForAll/archive/refs/heads/master.zip` 解压到 `工具/OneForAll` + `py -m pip install -r requirements.txt`

```bash
# ④C+ OneForAll 全渠道子域名枚举（被动聚合+爆破+解析存活, ~3-10分钟/域名）
#   自动做根域名白名单归属过滤(边界保护: ln.10086.cn种子不会外推到10086.cn集团域)
#   结果与④已有主机名对比标"新发现", 输出 步骤④输出/{src}_全域子域名.xlsx
#   字典档位 --dict: default(95k)/medium(88万)/big/自定义路径, 可逗号分隔混用, 'all'=三档全用
#   ★字典选择不严格执行——任务开展前询问使用者: 时间充裕/经销商多租户型目标用大档, 时间紧用默认档
#   ★混用自动按优先级排序: subnames.txt > subnames_medium.txt > subnames_big(自定义路径随后)
#   [实测某车企] 95k:38子域/12分钟; medium:341子域/75分钟(+223经销商+39非生产+dxf源站14条)
#   泛解析自动降权: 随机前缀探测+IP集中度兜底; 泛解析域中被动源(HackerTarget/MySSL/RapidDNS/IP138)背书的子域仍是真实资产
py -X utf8 SRC资产收集工具包/脚本/全域档/oneforall_run.py --src {src}
#   断点: OneForAll自身按域名落盘results/*.csv, 重跑只补缺
#   大种子量(如某物流集团74域)建议分批: --seeds 批次.txt
```

> ⚠️ **IP端口扫描已从设计中移除**（2026-10-30 用户决定）：nmap全端口即使降到800pps仍会拖垮家用宽带
> （SYN打到65535个端口=路由器NAT表爆表，全家断流；与DNS查询集中少数解析器IP不同，无法通过降速根治）。
> 高位端口/非Web服务的覆盖改由被动通道间接完成：④A FOFA的 `ip="x.x.x.x"` 查询、④D历史资产。
> 脚本存档于 `工具/nmap_run_已弃用.py`，若日后部署VPS扫描机可复用。

**回灌规则**（模式三产物并入资产池）：
1. `{src}_全域子域名.xlsx` 的"新发现"子域 → 按④规则验证存活/标题/归属 → 并入 `_Web资产URL.json`（ORG=OneForAll）
2. 回灌后重跑⑤增量块 + `step5_aggregate.py --urls`（白名单聚合防跨目标污染）

## 已训出来的经验（必读）

| 情况 | 处置 |
|---|---|
| **SaaS多租户长尾**（库总几万条，host 多为 `shop{数字}.域名`、ip:port 大量重复） | 不要全量翻页！FOFA 响应 `size` 字段免费给出库总量——先 size=1 探各根域总量；小根域（<1000）全量，大根域采样 300-500 行验证"0新增"即停（某电商SaaS案例：example-shop.com 1.7万条采样300行0新增）。SRC规则"同漏洞多店铺合并"，店铺页无独立测试价值 |
| **CNAME解析漂移** | 返回 host 的根域不在种子清单内（PTR名/CDN域/云商域）→ 客户端按"根域白名单"过滤 |
| **安全厂商SaaS域污染** | 若目标为安全厂商，其SaaS产品域会有百万级客户资产，必须 `domain=` + `icp=` 联合过滤（见脚本内某安全厂商示例） |
| **网络抖动**（RemoteDisconnected/Timeout） | 请求级重试（脚本内置4次退避）+ **每个查询标签完成即落盘**（标签级断点），不要只在最后保存 |
| **余额接口** | FOFA 是 `GET /api/v1/info/my`（key 必传，email 可省；旧 `info/all` 已 404）。返回 fofa_point + remain_free_point 为可用F点 |
| **protocol= 查询字段失效** | ★实测某大型域 `domain="某域"` 8318 条，加 `protocol="https"` 仅 3 条（全局 protocol="https" 却有 1 亿条）——该字段与 domain 组合几乎不交集。④A 查询**只用 domain=**，web 过滤在客户端按返回 protocol 字段（http/https）做 |
| `NOT domain:/正则/` 类语法 | FOFA 不支持正则排除，排除一律靠客户端过滤 |
| host 字段形态 | FOFA host 可能带 scheme（`https://x.com`）或带端口（`x.com:2053`），脚本已归一化；domain 字段干净优先用 |
| **429 / [45012] 请求速度过快** | 限频错误，脚本自动退避 6s×n 重试；人工连续调试时注意隔 1s+ |
| **F点底线估算** | 用响应 `consumed_fpoint` 累计判断余额底线，**不要按返回行数估算**（基本字段查询 consumed_fpoint=0，按行数估算会在 5000 行时误停；实测某域 8668 条资产 0 消耗） |

## 完成后

1. 统计：`{src}` 有效URL数、剔除分类计数（重复/无效状态/CDN/漂移）、F点消耗（info/my 起点-终点）。
2. 导出 ⑤ 输入：从 CSV 提取 URL 列 → `步骤⑤工作/urls_{src}_full.txt`。
3. 向用户汇报要点：资产数、F点余额、SaaS长尾的采样决策及依据。
