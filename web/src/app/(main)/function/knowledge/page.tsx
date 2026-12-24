"use client";

import * as React from "react";

import { BookOpenIcon, RefreshCwIcon, SearchIcon, Trash2Icon, UploadIcon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { api } from "@/lib/api";
import type { KnowledgeConfig, KnowledgeDoc, KnowledgeHit, Task } from "@/lib/types";

export default function KnowledgePage() {
  const [docs, setDocs] = React.useState<KnowledgeDoc[]>([]);
  const [tasks, setTasks] = React.useState<Task[]>([]);
  const [loading, setLoading] = React.useState(true);
  const [query, setQuery] = React.useState("");
  const [hits, setHits] = React.useState<KnowledgeHit[]>([]);
  const [searchMode, setSearchMode] = React.useState("");
  const [searching, setSearching] = React.useState(false);
  const [title, setTitle] = React.useState("");
  const [category, setCategory] = React.useState("");
  const [content, setContent] = React.useState("");
  const [scope, setScope] = React.useState<"global" | "task">("global");
  const [taskId, setTaskId] = React.useState("");
  const [saving, setSaving] = React.useState(false);
  const [cfg, setCfg] = React.useState<KnowledgeConfig | null>(null);
  const [cfgForm, setCfgForm] = React.useState({ enabled: false, base_url: "", model: "", api_key: "", dim: 1024 });
  const [cfgBusy, setCfgBusy] = React.useState(false);

  const load = React.useCallback(() => {
    api.knowledgeDocs().then(setDocs).catch((e) => toast.error("加载知识库失败：" + (e as Error).message));
    api.knowledgeConfig().then((c) => {
      setCfg(c);
      setCfgForm({ enabled: c.enabled, base_url: c.base_url, model: c.model, api_key: "", dim: c.dim || 1024 });
    }).catch(() => {});
    setLoading(false);
  }, []);

  React.useEffect(() => {
    load();
    api.tasks().then((r) => setTasks(r.tasks)).catch(() => {});
  }, [load]);

  async function createDoc() {
    if (!title.trim() || !content.trim()) {
      toast.error("标题和内容不能为空");
      return;
    }
    try {
      setSaving(true);
      await api.createKnowledge({
        scope,
        task_id: scope === "task" ? Number(taskId) : 0,
        category,
        title,
        content,
      });
      toast.success("文档已保存");
      setTitle("");
      setCategory("");
      setContent("");
      load();
    } catch (e) {
      toast.error("保存失败：" + (e as Error).message);
    } finally {
      setSaving(false);
    }
  }

  async function uploadFile(file: File) {
    try {
      await api.uploadKnowledge(file, {
        scope,
        task_id: scope === "task" ? Number(taskId) : 0,
        category,
      });
      toast.success("文档已上传并开始索引");
      load();
    } catch (e) {
      toast.error("上传失败：" + (e as Error).message);
    }
  }

  async function removeDoc(id: number) {
    try {
      await api.deleteKnowledge(id);
      toast.success("文档已删除");
      load();
    } catch (e) {
      toast.error("删除失败：" + (e as Error).message);
    }
  }

  async function runSearch() {
    if (!query.trim()) return;
    try {
      setSearching(true);
      const r = await api.searchKnowledge(query, 0, 5);
      setHits(r.hits ?? []);
      setSearchMode(r.mode);
    } catch (e) {
      toast.error("检索失败：" + (e as Error).message);
    } finally {
      setSearching(false);
    }
  }

  async function saveConfig() {
    try {
      setCfgBusy(true);
      await api.saveKnowledgeConfig(cfgForm);
      toast.success("嵌入配置已保存");
      load();
    } catch (e) {
      toast.error("保存失败：" + (e as Error).message);
    } finally {
      setCfgBusy(false);
    }
  }

  return (
    <div className="flex flex-1 flex-col gap-4 p-4 lg:p-6">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h1 className="text-xl font-semibold tracking-tight">知识库</h1>
          <p className="text-sm text-muted-foreground">两层 RAG：全局知识库 + 任务专属资料，支持语义检索与关键词降级检索</p>
        </div>
        <Button variant="outline" size="sm" onClick={() => load()}>
          <RefreshCwIcon /> 刷新
        </Button>
      </div>

      <Card>
        <CardHeader className="pb-2">
          <CardTitle className="text-sm">检索预览</CardTitle>
          <CardDescription>输入自然语言问题，查看 Agent 能检索到的知识片段</CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="flex flex-wrap gap-2">
            <Input
              className="min-w-64 flex-1"
              placeholder="要检索的问题或主题…"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter") void runSearch();
              }}
            />
            <Button onClick={() => void runSearch()} disabled={searching || !query.trim()}>
              <SearchIcon /> {searching ? "检索中…" : "检索"}
            </Button>
          </div>
          {hits.length > 0 && (
            <div className="space-y-2">
              <div className="text-xs text-muted-foreground">检索模式：{searchMode || "—"}</div>
              {hits.map((h, i) => (
                <div key={`${h.doc_id}-${i}`} className="rounded-md border p-3 text-sm">
                  <div className="mb-1 flex flex-wrap items-center gap-2">
                    <span className="font-medium">{h.title || "（无标题）"}</span>
                    {h.category && <Badge variant="outline">{h.category}</Badge>}
                    <Badge variant="secondary">{h.scope === "task" ? "任务专属" : "全局"}</Badge>
                    <span className="ml-auto text-xs text-muted-foreground">score {h.score.toFixed(2)}</span>
                  </div>
                  <p className="whitespace-pre-wrap text-xs text-muted-foreground">{h.content}</p>
                </div>
              ))}
            </div>
          )}
          {searchMode && hits.length === 0 && <p className="text-sm text-muted-foreground">未找到相关内容。</p>}
        </CardContent>
      </Card>

      <Card>
        <CardHeader className="pb-2">
          <CardTitle className="text-sm">添加文档</CardTitle>
          <CardDescription>手动录入或上传 Markdown / TXT / CSV / JSON / DOCX / PDF 文档</CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="grid gap-3 md:grid-cols-4">
            <div className="space-y-1.5">
              <Label>作用域</Label>
              <select
                className="h-9 w-full rounded-md border bg-background px-2 text-sm"
                value={scope}
                onChange={(e) => setScope(e.target.value as "global" | "task")}
              >
                <option value="global">全局</option>
                <option value="task">任务专属</option>
              </select>
            </div>
            {scope === "task" && (
              <div className="space-y-1.5">
                <Label>所属任务</Label>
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
            )}
            <div className="space-y-1.5">
              <Label>分类</Label>
              <Input value={category} onChange={(e) => setCategory(e.target.value)} placeholder="如：漏洞库 / 方法论 / 授权范围" />
            </div>
            <div className="space-y-1.5 md:col-span-2">
              <Label>标题</Label>
              <Input value={title} onChange={(e) => setTitle(e.target.value)} placeholder="文档标题" />
            </div>
          </div>
          <textarea
            className="min-h-32 w-full rounded-md border bg-background p-2 text-sm"
            placeholder="文档内容（支持 Markdown）"
            value={content}
            onChange={(e) => setContent(e.target.value)}
          />
          <div className="flex flex-wrap items-center gap-2">
            <Button onClick={() => void createDoc()} disabled={saving}>
              {saving ? "保存中…" : "保存文档"}
            </Button>
            <Input
              type="file"
              accept=".md,.markdown,.txt,.text,.csv,.json,.log,.yaml,.yml,.htm,.html,.docx,.pdf"
              className="max-w-xs"
              onChange={(e) => {
                const f = e.target.files?.[0];
                if (f) void uploadFile(f);
                e.target.value = "";
              }}
            />
            <span className="text-xs text-muted-foreground">上传后自动抽取文本并尝试建立向量索引（无 pgvector/embedder 时降级关键词检索）</span>
          </div>
        </CardContent>
      </Card>

      <Card className="overflow-hidden py-0">
        <CardHeader className="py-3">
          <CardTitle className="text-sm">文档列表</CardTitle>
        </CardHeader>
        <CardContent className="px-0">
          {loading ? (
            <div className="p-6 text-center text-sm text-muted-foreground">加载中…</div>
          ) : docs.length === 0 ? (
            <div className="p-6 text-center text-sm text-muted-foreground">暂无知识库文档</div>
          ) : (
            <div className="overflow-x-auto">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>标题</TableHead>
                    <TableHead>分类</TableHead>
                    <TableHead>作用域</TableHead>
                    <TableHead>来源</TableHead>
                    <TableHead>状态</TableHead>
                    <TableHead className="text-right">操作</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {docs.map((d) => (
                    <TableRow key={d.id}>
                      <TableCell className="max-w-64 truncate">{d.title}</TableCell>
                      <TableCell>{d.category || "—"}</TableCell>
                      <TableCell>{d.scope === "task" ? `任务 #${d.task_id ?? ""}` : "全局"}</TableCell>
                      <TableCell>{d.source}</TableCell>
                      <TableCell>
                        {d.indexed ? <Badge variant="secondary">已索引 {d.chunks || ""}</Badge> : <Badge variant="outline">关键词</Badge>}
                      </TableCell>
                      <TableCell className="text-right">
                        <Button size="sm" variant="ghost" onClick={() => void removeDoc(d.id)}>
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

      <Card>
        <CardHeader className="pb-2">
          <CardTitle className="flex items-center gap-2 text-sm">
            <BookOpenIcon className="size-4" /> 嵌入服务配置
          </CardTitle>
          <CardDescription>
            OpenAI 兼容 embeddings 接口。pgvector：
            {cfg?.vector_available ? "可用" : "不可用（当前为关键词检索）"} · 语义就绪：{cfg?.semantic_ready ? "是" : "否"}
          </CardDescription>
        </CardHeader>
        <CardContent className="grid gap-3 md:grid-cols-5">
          <div className="space-y-1.5">
            <Label>启用</Label>
            <select
              className="h-9 w-full rounded-md border bg-background px-2 text-sm"
              value={cfgForm.enabled ? "1" : "0"}
              onChange={(e) => setCfgForm({ ...cfgForm, enabled: e.target.value === "1" })}
            >
              <option value="0">关闭（关键词）</option>
              <option value="1">开启（语义）</option>
            </select>
          </div>
          <div className="space-y-1.5 md:col-span-2">
            <Label>Base URL</Label>
            <Input value={cfgForm.base_url} onChange={(e) => setCfgForm({ ...cfgForm, base_url: e.target.value })} />
          </div>
          <div className="space-y-1.5">
            <Label>Model</Label>
            <Input value={cfgForm.model} onChange={(e) => setCfgForm({ ...cfgForm, model: e.target.value })} />
          </div>
          <div className="space-y-1.5">
            <Label>API Key {cfg?.has_key ? "（已设置，留空保持）" : ""}</Label>
            <Input
              type="password"
              value={cfgForm.api_key}
              onChange={(e) => setCfgForm({ ...cfgForm, api_key: e.target.value })}
              placeholder={cfg?.has_key ? "已配置" : "sk-..."}
            />
          </div>
          <div className="flex flex-wrap items-end gap-2 md:col-span-5">
            <Button onClick={() => void saveConfig()} disabled={cfgBusy}>
              {cfgBusy ? "保存中…" : "保存配置"}
            </Button>
            <Button
              variant="outline"
              onClick={() =>
                api
                  .testKnowledgeEmbedder()
                  .then((r) => toast.success(`连通正常，维度 ${r.dim}`))
                  .catch((e) => toast.error("测试失败：" + (e as Error).message))
              }
            >
              测试连通
            </Button>
            <Button
              variant="outline"
              onClick={() =>
                api
                  .reindexKnowledge()
                  .then((r) => toast.success(`已重建 ${r.indexed} 篇文档索引`))
                  .catch((e) => toast.error("重建失败：" + (e as Error).message))
              }
            >
              <UploadIcon /> 重建索引
            </Button>
          </div>
        </CardContent>
      </Card>
    </div>
  );
}
