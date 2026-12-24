"use client";

import * as React from "react";

import { DownloadIcon, FileTextIcon, RefreshCwIcon, SaveIcon, Trash2Icon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { api } from "@/lib/api";
import type { Finding, ReportJob, ReportRecord, ReportSettings, ReportTemplate, Task } from "@/lib/types";

function fmtSize(n: number) {
  if (!n) return "—";
  if (n > 1024 * 1024) return `${(n / 1024 / 1024).toFixed(1)} MB`;
  if (n > 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${n} B`;
}

function fmtTime(s?: string) {
  if (!s) return "—";
  const d = new Date(s);
  return Number.isNaN(d.getTime()) ? s : d.toLocaleString("zh-CN");
}

export default function ReportsPage() {
  const [settings, setSettings] = React.useState<ReportSettings>({
    company_name: "",
    company_name_en: "",
    logo_path: "",
    personnel: [],
    cvss_version: "3.1",
  });
  const [personnelText, setPersonnelText] = React.useState("");
  const [templates, setTemplates] = React.useState<ReportTemplate[]>([]);
  const [reports, setReports] = React.useState<ReportRecord[]>([]);
  const [tasks, setTasks] = React.useState<Task[]>([]);
  const [savingSettings, setSavingSettings] = React.useState(false);
  const [tmplName, setTmplName] = React.useState("");
  const [tmplLocale, setTmplLocale] = React.useState("zh-CN");

  const [taskId, setTaskId] = React.useState("");
  const [findings, setFindings] = React.useState<Finding[]>([]);
  const [selectedFindings, setSelectedFindings] = React.useState<number[]>([]);
  const [format, setFormat] = React.useState<"docx" | "md">("docx");
  const [templateId, setTemplateId] = React.useState("");
  const [locale, setLocale] = React.useState("zh-CN");
  const [client, setClient] = React.useState("");
  const [project, setProject] = React.useState("");
  const [title, setTitle] = React.useState("");
  const [version, setVersion] = React.useState("V1.0");
  const [job, setJob] = React.useState<ReportJob | null>(null);
  const [generating, setGenerating] = React.useState(false);

  const load = React.useCallback(() => {
    api.reportSettings().then((rs) => {
      setSettings({ ...rs, personnel: rs.personnel ?? [] });
      setPersonnelText(
        (rs.personnel ?? []).map((p) => `${p.name}|${p.role}|${p.contact || ""}`).join("\n"),
      );
    }).catch(() => {});
    api.reportTemplates().then(setTemplates).catch(() => {});
    api.reports().then(setReports).catch(() => {});
    api.tasks().then((r) => setTasks(r.tasks)).catch(() => {});
  }, []);

  React.useEffect(() => {
    load();
  }, [load]);

  React.useEffect(() => {
    if (!taskId) {
      setFindings([]);
      setSelectedFindings([]);
      return;
    }
    api
      .findings(taskId)
      .then((fs) => {
        setFindings(fs);
        setSelectedFindings([]);
      })
      .catch(() => setFindings([]));
  }, [taskId]);

  async function saveSettings() {
    try {
      setSavingSettings(true);
      const personnel = personnelText
        .split("\n")
        .map((line) => line.trim())
        .filter(Boolean)
        .map((line) => {
          const [name = "", role = "", contact = ""] = line.split("|").map((x) => x.trim());
          return { name, role, contact };
        });
      const saved = await api.saveReportSettings({ ...settings, personnel });
      setSettings({ ...saved, personnel: saved.personnel ?? [] });
      toast.success("报告设置已保存");
    } catch (e) {
      toast.error("保存失败：" + (e as Error).message);
    } finally {
      setSavingSettings(false);
    }
  }

  async function createTemplate() {
    if (!tmplName.trim()) {
      toast.error("请输入模版名称");
      return;
    }
    try {
      const personnel = settings.personnel ?? [];
      await api.createReportTemplate({
        name: tmplName.trim(),
        company_name: settings.company_name,
        company_name_en: settings.company_name_en,
        logo_path: settings.logo_path,
        personnel,
        cvss_version: settings.cvss_version,
        locale: tmplLocale,
      });
      setTmplName("");
      toast.success("模版已保存");
      load();
    } catch (e) {
      toast.error("保存失败：" + (e as Error).message);
    }
  }

  async function generate() {
    if (!taskId) {
      toast.error("请选择任务");
      return;
    }
    try {
      setGenerating(true);
      setJob({ status: "generating" });
      const started = await api.generateReport({
        task: taskId,
        format,
        template_id: templateId ? Number(templateId) : undefined,
        locale,
        client,
        project,
        title,
        version,
        finding_ids: selectedFindings.length ? selectedFindings : undefined,
      });
      setJob(started);
    } catch (e) {
      setGenerating(false);
      setJob({ status: "failed", error: (e as Error).message });
      toast.error("生成失败：" + (e as Error).message);
    }
  }

  React.useEffect(() => {
    if (!generating || !taskId) return;
    let alive = true;
    const t = setInterval(() => {
      api
        .reportStatus(taskId)
        .then((j) => {
          if (!alive) return;
          setJob(j);
          if (j.status === "done") {
            setGenerating(false);
            toast.success("报告生成完成");
            load();
          } else if (j.status === "failed") {
            setGenerating(false);
            toast.error("报告生成失败：" + (j.error || ""));
          } else if (j.status === "idle") {
            setGenerating(false);
          }
        })
        .catch(() => {});
    }, 2000);
    return () => {
      alive = false;
      clearInterval(t);
    };
  }, [generating, taskId, load]);

  return (
    <div className="flex flex-1 flex-col gap-4 p-4 lg:p-6">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h1 className="flex items-center gap-2 text-xl font-semibold tracking-tight">
            <FileTextIcon className="size-5" /> 报告管理
          </h1>
          <p className="text-sm text-muted-foreground">按任务生成交付级 .docx / Markdown 报告，支持组织信息、模版与漏洞子集</p>
        </div>
        <Button variant="outline" size="sm" onClick={() => load()}>
          <RefreshCwIcon /> 刷新
        </Button>
      </div>

      <Card>
        <CardHeader className="pb-2">
          <CardTitle className="text-sm">生成报告</CardTitle>
          <CardDescription>选择任务并勾选要收录的漏洞（不勾选默认全部）</CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="grid gap-3 md:grid-cols-4">
            <div className="space-y-1.5 md:col-span-2">
              <Label>任务</Label>
              <select
                className="h-9 w-full rounded-md border bg-background px-2 text-sm"
                value={taskId}
                onChange={(e) => setTaskId(e.target.value)}
              >
                <option value="">选择任务</option>
                {tasks.map((t) => (
                  <option key={t.id} value={t.id}>
                    #{t.id} {t.name || t.description}
                  </option>
                ))}
              </select>
            </div>
            <div className="space-y-1.5">
              <Label>格式</Label>
              <select
                className="h-9 w-full rounded-md border bg-background px-2 text-sm"
                value={format}
                onChange={(e) => setFormat(e.target.value as "docx" | "md")}
              >
                <option value="docx">Word (.docx)</option>
                <option value="md">Markdown (.zip)</option>
              </select>
            </div>
            <div className="space-y-1.5">
              <Label>模版</Label>
              <select
                className="h-9 w-full rounded-md border bg-background px-2 text-sm"
                value={templateId}
                onChange={(e) => setTemplateId(e.target.value)}
              >
                <option value="">使用默认设置</option>
                {templates.map((t) => (
                  <option key={t.id} value={t.id}>
                    {t.name}
                  </option>
                ))}
              </select>
            </div>
            <div className="space-y-1.5">
              <Label>语言</Label>
              <select
                className="h-9 w-full rounded-md border bg-background px-2 text-sm"
                value={locale}
                onChange={(e) => setLocale(e.target.value)}
              >
                <option value="zh-CN">简体中文</option>
                <option value="en-US">English</option>
              </select>
            </div>
            <div className="space-y-1.5">
              <Label>客户名称</Label>
              <Input value={client} onChange={(e) => setClient(e.target.value)} placeholder="可选" />
            </div>
            <div className="space-y-1.5">
              <Label>项目名称</Label>
              <Input value={project} onChange={(e) => setProject(e.target.value)} placeholder="默认取任务名称" />
            </div>
            <div className="space-y-1.5">
              <Label>报告标题</Label>
              <Input value={title} onChange={(e) => setTitle(e.target.value)} placeholder="可选" />
            </div>
            <div className="space-y-1.5">
              <Label>版本</Label>
              <Input value={version} onChange={(e) => setVersion(e.target.value)} />
            </div>
          </div>

          {findings.length > 0 && (
            <div className="rounded-md border p-3">
              <div className="mb-2 text-xs font-medium text-muted-foreground">
                漏洞子集（已选 {selectedFindings.length}/{findings.length}；不选=全部）
              </div>
              <div className="max-h-48 space-y-1 overflow-auto text-sm">
                {findings.map((f) => {
                  const fid = f.finding_id ? Number(f.finding_id) : 0;
                  if (!fid) return null;
                  const checked = selectedFindings.includes(fid);
                  return (
                    <label key={fid} className="flex cursor-pointer items-center gap-2">
                      <input
                        type="checkbox"
                        checked={checked}
                        onChange={(e) =>
                          setSelectedFindings((cur) =>
                            e.target.checked ? [...cur, fid] : cur.filter((x) => x !== fid),
                          )
                        }
                      />
                      <Badge variant="outline">{f.severity}</Badge>
                      <span className="truncate">{f.name || f.vulnclass || f.summary}</span>
                    </label>
                  );
                })}
              </div>
            </div>
          )}

          <div className="flex flex-wrap items-center gap-2">
            <Button onClick={() => void generate()} disabled={generating || !taskId}>
              {generating ? "生成中…" : "生成报告"}
            </Button>
            {job?.status === "done" && (
              <Button variant="outline" onClick={() => void api.downloadReportFile(taskId)}>
                <DownloadIcon /> 下载刚生成的报告
              </Button>
            )}
            {job?.status === "failed" && <span className="text-xs text-destructive">{job.error}</span>}
          </div>
        </CardContent>
      </Card>

      <Card>
        <CardHeader className="pb-2">
          <CardTitle className="text-sm">组织信息与默认设置</CardTitle>
          <CardDescription>用于报告封面 / 测试人员信息（仅管理员可保存）</CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="grid gap-3 md:grid-cols-4">
            <div className="space-y-1.5 md:col-span-2">
              <Label>出具方（中文）</Label>
              <Input value={settings.company_name} onChange={(e) => setSettings({ ...settings, company_name: e.target.value })} />
            </div>
            <div className="space-y-1.5 md:col-span-2">
              <Label>出具方（英文）</Label>
              <Input value={settings.company_name_en} onChange={(e) => setSettings({ ...settings, company_name_en: e.target.value })} />
            </div>
            <div className="space-y-1.5">
              <Label>CVSS 版本</Label>
              <Input value={settings.cvss_version} onChange={(e) => setSettings({ ...settings, cvss_version: e.target.value })} />
            </div>
            <div className="space-y-1.5 md:col-span-3">
              <Label>Logo（上传后自动保存路径到当前表单，点击保存生效）</Label>
              <div className="flex items-center gap-2">
                <Input
                  type="file"
                  accept=".png,.jpg,.jpeg,.svg,.webp"
                  className="max-w-xs"
                  onChange={(e) => {
                    const f = e.target.files?.[0];
                    if (!f) return;
                    api.uploadReportLogo(f)
                      .then((r) => {
                        setSettings((cur) => ({ ...cur, logo_path: r.logo_path }));
                        toast.success("Logo 已上传，记得点击保存");
                      })
                      .catch((err) => toast.error("上传失败：" + (err as Error).message));
                  }}
                />
                <span className="text-xs text-muted-foreground">{settings.logo_path || "未设置"}</span>
              </div>
            </div>
          </div>
          <div className="space-y-1.5">
            <Label>测试人员（每行一个：姓名|角色|联系方式）</Label>
            <textarea
              className="min-h-20 w-full rounded-md border bg-background p-2 text-sm"
              value={personnelText}
              onChange={(e) => setPersonnelText(e.target.value)}
              placeholder="张三|项目负责人 / 安全工程师|"
            />
          </div>
          <Button onClick={() => void saveSettings()} disabled={savingSettings}>
            <SaveIcon /> {savingSettings ? "保存中…" : "保存设置"}
          </Button>
        </CardContent>
      </Card>

      <Card>
        <CardHeader className="pb-2">
          <CardTitle className="text-sm">报告模版</CardTitle>
          <CardDescription>保存常用出具方/人员/语言预设</CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="flex flex-wrap items-end gap-2">
            <Input className="max-w-xs" placeholder="模版名称" value={tmplName} onChange={(e) => setTmplName(e.target.value)} />
            <select
              className="h-9 rounded-md border bg-background px-2 text-sm"
              value={tmplLocale}
              onChange={(e) => setTmplLocale(e.target.value)}
            >
              <option value="zh-CN">简体中文</option>
              <option value="en-US">English</option>
            </select>
            <Button size="sm" onClick={() => void createTemplate()}>
              从当前设置创建模版
            </Button>
          </div>
          {templates.length > 0 && (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>名称</TableHead>
                  <TableHead>出具方</TableHead>
                  <TableHead>语言</TableHead>
                  <TableHead className="text-right">操作</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {templates.map((t) => (
                  <TableRow key={t.id}>
                    <TableCell>{t.name}</TableCell>
                    <TableCell>{t.company_name || "—"}</TableCell>
                    <TableCell>{t.locale}</TableCell>
                    <TableCell className="text-right">
                      <Button
                        size="sm"
                        variant="ghost"
                        onClick={() =>
                          api
                            .deleteReportTemplate(t.id)
                            .then(load)
                            .catch((e) => toast.error((e as Error).message))
                        }
                      >
                        <Trash2Icon />
                      </Button>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>

      <Card className="overflow-hidden py-0">
        <CardHeader className="py-3">
          <CardTitle className="text-sm">已生成报告</CardTitle>
        </CardHeader>
        <CardContent className="px-0">
          {reports.length === 0 ? (
            <div className="p-6 text-center text-sm text-muted-foreground">暂无报告</div>
          ) : (
            <div className="overflow-x-auto">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>文件名</TableHead>
                    <TableHead>任务</TableHead>
                    <TableHead>出具方</TableHead>
                    <TableHead>大小</TableHead>
                    <TableHead>生成时间</TableHead>
                    <TableHead className="text-right">操作</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {reports.map((r) => (
                    <TableRow key={r.id}>
                      <TableCell className="max-w-64 truncate font-mono text-xs">{r.filename}</TableCell>
                      <TableCell className="max-w-56 truncate">{r.task_desc || (r.task_id ? `#${r.task_id}` : "—")}</TableCell>
                      <TableCell>{r.company || "—"}</TableCell>
                      <TableCell>{fmtSize(r.size)}</TableCell>
                      <TableCell>{fmtTime(r.created_at)}</TableCell>
                      <TableCell className="text-right">
                        <Button
                          size="sm"
                          variant="ghost"
                          title="下载"
                          onClick={() =>
                            api.downloadReportByID(r.id, r.filename).catch((e) => toast.error((e as Error).message))
                          }
                        >
                          <DownloadIcon />
                        </Button>
                        <Button
                          size="sm"
                          variant="ghost"
                          title="删除"
                          onClick={() =>
                            api
                              .deleteReportByID(r.id)
                              .then(load)
                              .catch((e) => toast.error((e as Error).message))
                          }
                        >
                          <Trash2Icon />
                        </Button>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
