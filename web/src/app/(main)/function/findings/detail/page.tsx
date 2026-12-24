"use client";

import * as React from "react";

import Link from "next/link";
import { useSearchParams } from "next/navigation";

import { ArrowLeftIcon, ArrowUpRightIcon, ImagePlusIcon, Loader2Icon, ShieldAlertIcon, SparklesIcon, Trash2Icon } from "lucide-react";
import { toast } from "sonner";

import { CopyButton } from "@/components/copy-button";
import { FindingReproduction } from "@/components/finding-reproduction";
import { FindingRetestPanel } from "@/components/finding-retest-panel";
import { Markdown } from "@/components/markdown";
import { StatusBadge } from "@/components/status-badge";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger } from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
import { SidebarTrigger } from "@/components/ui/sidebar";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { api } from "@/lib/api";
import { statusMeta } from "@/lib/status";
import type { Finding, FindingEnrichment, FindingEvidenceEntry, FindingStatus, Severity } from "@/lib/types";

import { FindingLineageView } from "./lineage";

const SEVERITIES: Severity[] = ["critical", "high", "medium", "low"];
const FINDING_STATUSES: FindingStatus[] = [
  "pending",
  "in_progress",
  "confirmed",
  "resolved",
  "fixed",
  "false_positive",
  "ignored",
  "duplicate",
  "risk_accepted",
];

function fmtTime(ts: string) {
  return new Date(ts).toLocaleString("zh-CN");
}

// FieldRow is one label/value line in the right-hand status panel.
function FieldRow({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex items-start justify-between gap-3 py-2.5">
      <span className="shrink-0 pt-0.5 text-xs text-muted-foreground">{label}</span>
      <div className="flex min-w-0 flex-col items-end gap-1 text-right text-sm">{children}</div>
    </div>
  );
}

function FindingDetailInner() {
  const searchParams = useSearchParams();
  const id = searchParams.get("id") ?? "";
  const contextTaskId = searchParams.get("context_task") ?? "";
  const [finding, setFinding] = React.useState<Finding | null>(null);
  const [loaded, setLoaded] = React.useState(false);
  const [tab, setTab] = React.useState("overview");
  const [enr, setEnr] = React.useState<FindingEnrichment | null>(null);
  const [analyzing, setAnalyzing] = React.useState(false);
  const [evidences, setEvidences] = React.useState<FindingEvidenceEntry[]>([]);
  const [evCaption, setEvCaption] = React.useState("");
  const [evStep, setEvStep] = React.useState(0);
  const [evUploading, setEvUploading] = React.useState(false);
  const evFileRef = React.useRef<HTMLInputElement | null>(null);

  const loadAux = React.useCallback(() => {
    if (!id) return;
    api.getFindingEnrichment(id).then((r) => setEnr(r.enrichment)).catch(() => {});
    api.findingEvidence(id).then(setEvidences).catch(() => {});
  }, [id]);

  React.useEffect(() => {
    loadAux();
    if (!id) return;
    api
      .findingEnrichStatus(id)
      .then((j) => {
        if (j.status === "analyzing") setAnalyzing(true);
        else if (j.enrichment) setEnr(j.enrichment);
      })
      .catch(() => {});
  }, [id, loadAux]);

  React.useEffect(() => {
    if (!analyzing || !id) return;
    let alive = true;
    const iv = setInterval(() => {
      api
        .findingEnrichStatus(id)
        .then((j) => {
          if (!alive) return;
          if (j.status === "done") {
            setEnr(j.enrichment ?? null);
            setAnalyzing(false);
            toast.success("AI 分析完成");
          } else if (j.status === "failed") {
            setAnalyzing(false);
            toast.error("AI 分析失败：" + (j.error || "模型未返回有效内容"));
          } else if (j.status === "idle") {
            setAnalyzing(false);
          }
        })
        .catch(() => {});
    }, 2500);
    return () => {
      alive = false;
      clearInterval(iv);
    };
  }, [analyzing, id]);

  async function startEnrich() {
    try {
      setAnalyzing(true);
      await api.enrichFinding(id);
    } catch (e) {
      setAnalyzing(false);
      toast.error("AI 分析启动失败：" + (e as Error).message);
    }
  }

  async function uploadEvidence(file: File) {
    try {
      setEvUploading(true);
      await api.uploadFindingEvidence(id, file, evCaption, evStep);
      toast.success("证据截图已上传");
      setEvCaption("");
      loadAux();
    } catch (e) {
      toast.error("上传失败：" + (e as Error).message);
    } finally {
      setEvUploading(false);
      if (evFileRef.current) evFileRef.current.value = "";
    }
  }

  async function deleteEvidence(eid: string) {
    try {
      await api.deleteFindingEvidence(id, eid);
      setEvidences((prev) => prev.filter((x) => x.evidence.id !== eid));
      toast.success("已删除证据截图");
    } catch (e) {
      toast.error("删除失败：" + (e as Error).message);
    }
  }

  const load = React.useCallback(() => {
    if (!id) {
      setLoaded(true);
      return;
    }
    api
      .getFinding(id, contextTaskId || undefined)
      .then((f) => setFinding(f))
      .catch(() => setFinding(null))
      .finally(() => setLoaded(true));
  }, [contextTaskId, id]);
  React.useEffect(() => {
    load();
  }, [load]);

  const changeSeverity = React.useCallback(
    async (next: Severity) => {
      if (!finding || finding.inherited || next === finding.severity) return;
      const prev = finding.severity;
      setFinding({ ...finding, severity: next });
      try {
        const updated = await api.setFindingSeverity(id, next);
        setFinding(updated);
        toast.success(`严重等级已改为「${statusMeta("severity", next).label}」`);
      } catch (e) {
        setFinding((cur) => (cur ? { ...cur, severity: prev } : cur));
        toast.error("更新失败：" + (e as Error).message);
      }
    },
    [finding, id],
  );

  const changeStatus = React.useCallback(
    async (next: FindingStatus) => {
      if (!finding || finding.inherited || next === finding.status) return;
      const prev = finding.status;
      setFinding({ ...finding, status: next });
      try {
        const updated = await api.setFindingStatus(id, next);
        setFinding(updated);
        toast.success(`处理状态已改为「${statusMeta("finding", next).label}」`);
      } catch (e) {
        setFinding((cur) => (cur ? { ...cur, status: prev } : cur));
        toast.error("更新失败：" + (e as Error).message);
      }
    },
    [finding, id],
  );

  if (!finding) {
    return (
      <div className="flex flex-1 flex-col items-center justify-center gap-3 p-10 text-center">
        <p className="text-muted-foreground">{loaded ? `未找到发现 ${id}` : "加载中…"}</p>
        {loaded && (
          <Button asChild variant="outline">
            <Link href="/function/findings">
              <ArrowLeftIcon /> 返回发现列表
            </Link>
          </Button>
        )}
      </div>
    );
  }

  const title = enr?.name || finding.name || finding.vulnclass || "未分类";

  return (
    <Tabs value={tab} onValueChange={setTab} className="flex flex-1 flex-col gap-0">
      {/* Sticky header */}
      <header className="sticky top-0 z-10 flex flex-col gap-2 border-b bg-background/95 px-4 py-2.5 backdrop-blur lg:px-6">
        <div className="flex flex-wrap items-center gap-2">
          <SidebarTrigger className="-ml-1" />
          <Button asChild variant="ghost" size="icon" className="size-7">
            <Link href="/function/findings">
              <ArrowLeftIcon />
            </Link>
          </Button>
          <ShieldAlertIcon className="size-4 text-muted-foreground" />
          <h1 className="max-w-md truncate text-sm font-semibold" title={title}>
            {title}
          </h1>
          <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-xs text-muted-foreground">#{finding.id}</code>
          <Separator orientation="vertical" className="mx-1 h-4" />
          <StatusBadge domain="severity" value={finding.severity} dot />
          <StatusBadge domain="finding" value={finding.status} dot />
          {finding.inherited && finding.source_task_id && (
            <Badge variant="outline">来源任务 #{finding.source_task_id} · 只读</Badge>
          )}
        </div>
        <TabsList>
          <TabsTrigger value="overview">概览</TabsTrigger>
          <TabsTrigger value="lineage">链路图</TabsTrigger>
        </TabsList>
      </header>

      {/* Tab content */}
      <div className="flex-1 p-4 lg:p-6">
        {/* 概览：左（摘要 + 证据）/ 右（状态区） */}
        <TabsContent value="overview" className="mt-0">
          <div className="grid gap-4 lg:grid-cols-3">
            {/* 左栏 */}
            <div className="flex flex-col gap-4 lg:col-span-2">
              <Card>
                <CardHeader>
                  <CardTitle className="text-sm">摘要</CardTitle>
                </CardHeader>
                <CardContent>
                  <p className="text-sm leading-relaxed whitespace-pre-wrap">{finding.summary || "（无摘要）"}</p>
                </CardContent>
              </Card>
              <Card>
                <CardHeader className="flex-row items-center justify-between">
                  <CardTitle className="text-sm">AI 漏洞分析</CardTitle>
                  <Button size="sm" variant="outline" onClick={startEnrich} disabled={analyzing || finding.inherited}>
                    {analyzing ? <Loader2Icon className="animate-spin" /> : <SparklesIcon />}
                    {analyzing ? "分析中…" : enr ? "重新分析" : "AI 分析"}
                  </Button>
                </CardHeader>
                <CardContent>
                  {analyzing && !enr ? (
                    <p className="text-sm text-muted-foreground">正在结合真实证据生成结构化分析，请稍候…</p>
                  ) : enr ? (
                    <div className="space-y-3 text-sm">
                      <div className="flex flex-wrap gap-2 text-xs text-muted-foreground">
                        {enr.target && <Badge variant="outline">目标：{enr.target}</Badge>}
                        {enr.module && <Badge variant="outline">模块：{enr.module}</Badge>}
                        {enr.cvss_score > 0 && (
                          <Badge variant="outline">
                            CVSS {enr.cvss_score.toFixed(1)} {enr.cvss_vector}
                          </Badge>
                        )}
                        {enr.source === "manual" && <Badge variant="secondary">人工编辑</Badge>}
                      </div>
                      {(enr.description?.length ?? 0) > 0 && (
                        <div>
                          <div className="mb-1 text-xs font-medium text-muted-foreground">漏洞描述</div>
                          <ul className="list-disc space-y-1 pl-5 text-sm leading-relaxed">
                            {enr.description!.map((x, i) => (
                              <li key={i}>{x}</li>
                            ))}
                          </ul>
                        </div>
                      )}
                      {(enr.risk_analysis?.length ?? 0) > 0 && (
                        <div>
                          <div className="mb-1 text-xs font-medium text-muted-foreground">风险分析</div>
                          <ul className="list-disc space-y-1 pl-5 text-sm leading-relaxed">
                            {enr.risk_analysis!.map((x, i) => (
                              <li key={i}>{x}</li>
                            ))}
                          </ul>
                        </div>
                      )}
                      {(enr.remediation?.length ?? 0) > 0 && (
                        <div>
                          <div className="mb-1 text-xs font-medium text-muted-foreground">修复建议</div>
                          <ul className="list-disc space-y-1 pl-5 text-sm leading-relaxed">
                            {enr.remediation!.map((x, i) => (
                              <li key={i}>{x}</li>
                            ))}
                          </ul>
                        </div>
                      )}
                      {enr.exploit_script?.trim() && (
                        <div>
                          <div className="mb-1 text-xs font-medium text-muted-foreground">一键利用脚本</div>
                          <pre className="max-h-80 overflow-auto rounded-md bg-muted px-3 py-2 font-mono text-xs whitespace-pre-wrap">
                            {enr.exploit_script}
                          </pre>
                        </div>
                      )}
                    </div>
                  ) : (
                    <p className="text-sm text-muted-foreground">
                      尚未进行 AI 分析。点击「AI 分析」结合真实证据与复现过程生成结构化漏洞描述、风险与修复建议。
                    </p>
                  )}
                </CardContent>
              </Card>
              <Card>
                <CardHeader className="flex-row flex-wrap items-center justify-between gap-2">
                  <CardTitle className="text-sm">证据截图</CardTitle>
                  <div className="flex flex-wrap items-center gap-2">
                    <select
                      value={evStep}
                      onChange={(e) => setEvStep(Number(e.target.value))}
                      className="h-7 rounded-md border bg-background px-2 text-xs"
                      title="关联复现步骤"
                    >
                      <option value={0}>概览</option>
                      {(finding.reproduction?.steps ?? []).map((_, i) => (
                        <option key={i} value={i + 1}>
                          步骤 {i + 1}
                        </option>
                      ))}
                    </select>
                    <Input
                      value={evCaption}
                      onChange={(e) => setEvCaption(e.target.value)}
                      placeholder="图注（可选）"
                      className="h-7 w-40 text-xs"
                    />
                    <input
                      ref={evFileRef}
                      type="file"
                      accept="image/png,image/jpeg,image/gif"
                      className="hidden"
                      onChange={(e) => {
                        const f = e.target.files?.[0];
                        if (f) void uploadEvidence(f);
                      }}
                    />
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={evUploading || finding.inherited}
                      onClick={() => evFileRef.current?.click()}
                    >
                      {evUploading ? <Loader2Icon className="animate-spin" /> : <ImagePlusIcon />}
                      上传截图
                    </Button>
                  </div>
                </CardHeader>
                <CardContent>
                  {evidences.length === 0 ? (
                    <p className="text-sm text-muted-foreground">暂无证据截图。</p>
                  ) : (
                    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-3">
                      {evidences.map(({ evidence, url }) => (
                        <figure key={evidence.id} className="overflow-hidden rounded-md border bg-background">
                          {/* eslint-disable-next-line @next/next/no-img-element */}
                          <img src={url} alt={evidence.caption || evidence.filename} className="max-h-64 w-full bg-muted object-contain" />
                          <figcaption className="flex items-start justify-between gap-2 border-t px-2 py-1.5 text-xs">
                            <div className="min-w-0">
                              {evidence.step_index > 0 && (
                                <span className="mr-1 rounded bg-primary/10 px-1 text-primary">步骤 {evidence.step_index}</span>
                              )}
                              <span className="text-muted-foreground">{evidence.caption || "（无图注）"}</span>
                            </div>
                            {!finding.inherited && (
                              <button
                                type="button"
                                className="shrink-0 text-muted-foreground hover:text-destructive"
                                title="删除截图"
                                onClick={() => void deleteEvidence(evidence.id)}
                              >
                                <Trash2Icon className="size-3.5" />
                              </button>
                            )}
                          </figcaption>
                        </figure>
                      ))}
                    </div>
                  )}
                </CardContent>
              </Card>
              {finding.reproduction && (
                <Card>
                  <CardHeader>
                    <CardTitle className="text-sm">复现过程（利用链）</CardTitle>
                  </CardHeader>
                  <CardContent>
                    <FindingReproduction
                      reproduction={finding.reproduction}
                      findingId={finding.finding_id || finding.id}
                      onEvidenceSaved={loadAux}
                    />
                  </CardContent>
                </Card>
              )}
              <FindingRetestPanel key={id} findingId={id} readOnly={finding.inherited} onCompleted={load} />
              <Card>
                <CardHeader>
                  <CardTitle className="text-sm">证据 / PoC</CardTitle>
                </CardHeader>
                <CardContent>
                  {finding.evidence ? (
                    <pre className="max-h-[46vh] overflow-auto rounded-md bg-muted px-3 py-2 font-mono text-xs whitespace-pre-wrap">
                      {finding.evidence}
                    </pre>
                  ) : (
                    <p className="text-sm text-muted-foreground">（无证据）</p>
                  )}
                </CardContent>
              </Card>
              {/* 证据下方：详细报告(Markdown 渲染) */}
              <Card>
                <CardHeader className="flex-row items-center justify-between">
                  <CardTitle className="text-sm">详细报告</CardTitle>
                  {finding.report && <CopyButton text={finding.report} successMessage="已复制详细报告" />}
                </CardHeader>
                <CardContent>
                  {finding.report ? (
                    <Markdown text={finding.report} />
                  ) : (
                    <p className="text-sm text-muted-foreground">暂无详细报告。</p>
                  )}
                </CardContent>
              </Card>
            </div>

            {/* 右栏：状态区 */}
            <Card className="h-fit lg:sticky lg:top-24">
              <CardHeader>
                <CardTitle className="text-sm">状态</CardTitle>
              </CardHeader>
              <CardContent className="divide-y">
                {/* 漏洞 ID */}
                <FieldRow label="漏洞 ID">
                  <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-xs text-muted-foreground">
                    #{finding.id}
                  </code>
                </FieldRow>

                {/* 严重等级 */}
                <FieldRow label="严重等级">
                  {finding.inherited ? (
                    <StatusBadge domain="severity" value={finding.severity} dot />
                  ) : (
                    <Select value={finding.severity} onValueChange={(v) => changeSeverity(v as Severity)}>
                      <SelectTrigger size="sm" className="h-7 w-auto border-none px-1 shadow-none focus-visible:ring-0">
                        <StatusBadge domain="severity" value={finding.severity} dot />
                      </SelectTrigger>
                      <SelectContent position="popper" align="end">
                        <SelectGroup>
                          {SEVERITIES.map((sv) => (
                            <SelectItem key={sv} value={sv}>
                              {statusMeta("severity", sv).label}
                            </SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  )}
                </FieldRow>

                {/* 处理状态 */}
                <FieldRow label="处理状态">
                  {finding.inherited ? (
                    <StatusBadge domain="finding" value={finding.status} dot />
                  ) : (
                    <Select value={finding.status} onValueChange={(v) => changeStatus(v as FindingStatus)}>
                      <SelectTrigger size="sm" className="h-7 w-auto border-none px-1 shadow-none focus-visible:ring-0">
                        <StatusBadge domain="finding" value={finding.status} dot />
                      </SelectTrigger>
                      <SelectContent position="popper" align="end">
                        <SelectGroup>
                          {FINDING_STATUSES.map((st) => (
                            <SelectItem key={st} value={st}>
                              {statusMeta("finding", st).label}
                            </SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  )}
                </FieldRow>

                {/* 漏洞类型 */}
                <FieldRow label="漏洞类型">
                  {finding.vulnclass ? (
                    <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-xs">{finding.vulnclass}</code>
                  ) : (
                    <span className="text-muted-foreground">—</span>
                  )}
                </FieldRow>

                {/* 涉及资产 */}
                <FieldRow label="涉及资产">
                  {finding.assets && finding.assets.length > 0 ? (
                    <div className="flex flex-wrap justify-end gap-1">
                      {finding.assets.map((a) => (
                        <code
                          key={a.id}
                          className="max-w-[16rem] truncate rounded bg-muted px-1.5 py-0.5 font-mono text-xs"
                          title={`${a.type} · ${a.label}`}
                        >
                          {a.label}
                        </code>
                      ))}
                    </div>
                  ) : (
                    <span className="text-muted-foreground">—</span>
                  )}
                </FieldRow>

                {/* 所属任务 */}
                <FieldRow label="所属任务">
                  {finding.task_id ? (
                    <Link
                      href={`/function/tasks/detail?id=${finding.task_id}`}
                      className="inline-flex max-w-[16rem] items-center gap-1 text-primary hover:underline"
                      title={finding.task_description}
                    >
                      <span className="truncate">{finding.task_description || `#${finding.task_id}`}</span>
                      <ArrowUpRightIcon className="size-3 shrink-0" />
                    </Link>
                  ) : (
                    <span className="text-muted-foreground">—（任务已删除）</span>
                  )}
                </FieldRow>

                {/* 发现时间 */}
                <FieldRow label="发现时间">
                  <span className="tabular-nums">{fmtTime(finding.ts)}</span>
                </FieldRow>
              </CardContent>
            </Card>
          </div>
        </TabsContent>

        {/* 链路图：从任务初始节点回溯到本漏洞节点的攻击链路 */}
        <TabsContent value="lineage" className="mt-0">
          <FindingLineageView findingId={finding.id} />
        </TabsContent>
      </div>
    </Tabs>
  );
}

// useSearchParams must sit under a Suspense boundary for static export.
export default function FindingDetailPage() {
  return (
    <React.Suspense fallback={null}>
      <FindingDetailInner />
    </React.Suspense>
  );
}
