"use client";

import * as React from "react";

import { BookOpenCheckIcon, PencilIcon, PlusIcon, Trash2Icon, UploadIcon } from "lucide-react";
import { toast } from "sonner";

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Sheet, SheetContent, SheetDescription, SheetFooter, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { api } from "@/lib/api";
import type { TaskSpec } from "@/lib/types";

function fmtTime(ts?: string) {
  if (!ts) return "—";
  return new Date(ts).toLocaleString("zh-CN", {
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
  });
}

export default function TaskSpecsPage() {
  const [specs, setSpecs] = React.useState<TaskSpec[]>([]);
  const [loading, setLoading] = React.useState(true);
  const [editorOpen, setEditorOpen] = React.useState(false);
  const [editingID, setEditingID] = React.useState<number | null>(null);
  const [name, setName] = React.useState("");
  const [description, setDescription] = React.useState("");
  const [content, setContent] = React.useState("");
  const [loadingContent, setLoadingContent] = React.useState(false);
  const [saving, setSaving] = React.useState(false);
  const [deleteTarget, setDeleteTarget] = React.useState<TaskSpec | null>(null);
  const [deleting, setDeleting] = React.useState(false);
  const fileInputRef = React.useRef<HTMLInputElement>(null);

  const reload = React.useCallback(async () => {
    try {
      const list = await api.taskSpecs();
      setSpecs(list);
    } catch (e) {
      toast.error("加载规范库失败：" + (e as Error).message);
    } finally {
      setLoading(false);
    }
  }, []);

  React.useEffect(() => {
    void reload();
  }, [reload]);

  const openCreate = () => {
    setEditingID(null);
    setName("");
    setDescription("");
    setContent("");
    setEditorOpen(true);
  };

  const openEdit = (spec: TaskSpec) => {
    setEditingID(spec.id);
    setName(spec.name);
    setDescription(spec.description ?? "");
    setContent("");
    setEditorOpen(true);
    setLoadingContent(true);
    api
      .taskSpec(spec.id)
      .then((full) => {
        setName(full.name);
        setDescription(full.description ?? "");
        setContent(full.content ?? "");
      })
      .catch((e) => toast.error("读取规范正文失败：" + (e as Error).message))
      .finally(() => setLoadingContent(false));
  };

  const pickFile = async (files: FileList | null) => {
    const file = files?.[0];
    if (!file) return;
    try {
      const text = await file.text();
      setContent(text);
      if (!name.trim()) {
        setName(file.name.replace(/\.(md|markdown|txt)$/i, ""));
      }
    } catch (e) {
      toast.error("读取文件失败：" + (e as Error).message);
    } finally {
      if (fileInputRef.current) fileInputRef.current.value = "";
    }
  };

  const save = async () => {
    const trimmedName = name.trim();
    const trimmedContent = content.trim();
    if (!trimmedName) {
      toast.error("请填写规范名称");
      return;
    }
    if (!trimmedContent) {
      toast.error("请填写规范正文");
      return;
    }
    setSaving(true);
    try {
      if (editingID != null) {
        await api.updateTaskSpec(editingID, {
          name: trimmedName,
          description: description.trim(),
          content: trimmedContent,
        });
        toast.success("规范已更新");
      } else {
        await api.createTaskSpec({
          name: trimmedName,
          description: description.trim(),
          content: trimmedContent,
        });
        toast.success("规范已创建");
      }
      setEditorOpen(false);
      await reload();
    } catch (e) {
      toast.error("保存失败：" + (e as Error).message);
    } finally {
      setSaving(false);
    }
  };

  const remove = async () => {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      await api.deleteTaskSpec(deleteTarget.id);
      toast.success(`已删除规范「${deleteTarget.name}」`);
      setDeleteTarget(null);
      await reload();
    } catch (e) {
      toast.error("删除失败：" + (e as Error).message);
    } finally {
      setDeleting(false);
    }
  };

  return (
    <div className="flex flex-1 flex-col gap-4 md:gap-6">
      <div className="flex items-start justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight">规范库</h1>
          <p className="text-muted-foreground text-sm">
            新建任务时可单选一份规范；选定后快照进任务并锁定，所有 Agent 每轮强制携带
          </p>
        </div>
        <Button size="sm" onClick={openCreate}>
          <PlusIcon /> 新建规范
        </Button>
      </div>

      <Card>
        <CardHeader>
          <CardTitle>规范清单</CardTitle>
          <CardDescription>
            共 {specs.length} 份 · 修改或删除规范库条目不会影响已创建任务（任务保留创建时的规范快照）
          </CardDescription>
        </CardHeader>
        <CardContent>
          {loading ? (
            <div className="text-muted-foreground flex items-center justify-center gap-2 py-10 text-sm">
              <Spinner /> 加载中…
            </div>
          ) : specs.length === 0 ? (
            <p className="text-muted-foreground py-10 text-center text-sm">
              暂无规范，点击右上角「新建规范」创建或上传 Markdown 文件。
            </p>
          ) : (
            <div className="flex flex-col gap-2">
              {specs.map((spec) => (
                <div key={spec.id} className="flex items-start justify-between gap-3 rounded-lg border p-3">
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-2">
                      <BookOpenCheckIcon className="size-4 shrink-0 text-primary" />
                      <span className="truncate text-sm font-medium">{spec.name}</span>
                    </div>
                    {spec.description && (
                      <p className="text-muted-foreground mt-1 line-clamp-2 text-xs">{spec.description}</p>
                    )}
                    <p className="text-muted-foreground mt-1 text-[11px]">更新于 {fmtTime(spec.updated_at)}</p>
                  </div>
                  <div className="flex shrink-0 items-center gap-1">
                    <Button size="sm" variant="outline" onClick={() => openEdit(spec)}>
                      <PencilIcon /> 编辑
                    </Button>
                    <Button
                      size="sm"
                      variant="outline"
                      className="text-destructive hover:text-destructive"
                      onClick={() => setDeleteTarget(spec)}
                    >
                      <Trash2Icon /> 删除
                    </Button>
                  </div>
                </div>
              ))}
            </div>
          )}
        </CardContent>
      </Card>

      <Sheet open={editorOpen} onOpenChange={setEditorOpen}>
        <SheetContent
          side="right"
          className="flex w-full! max-w-none! flex-col gap-0 p-0 sm:w-[55vw]! sm:max-w-[55vw]!"
        >
          <SheetHeader className="border-b p-6">
            <SheetTitle>{editingID != null ? "编辑规范" : "新建规范"}</SheetTitle>
            <SheetDescription>
              规范正文支持 Markdown；保存后可在新建任务时选择，选定后所有 Agent 每轮强制携带全文。
            </SheetDescription>
          </SheetHeader>
          <div className="flex-1 overflow-y-auto p-6">
            <div className="grid gap-4">
              <div className="grid gap-2">
                <Label htmlFor="spec-name">名称</Label>
                <Input
                  id="spec-name"
                  placeholder="例如：SRC 挖洞规范 / 漏洞报告格式规范"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                />
              </div>
              <div className="grid gap-2">
                <Label htmlFor="spec-description">描述（可选）</Label>
                <Input
                  id="spec-description"
                  placeholder="一两句话说明这份规范约束什么"
                  value={description}
                  onChange={(e) => setDescription(e.target.value)}
                />
              </div>
              <div className="grid gap-2">
                <div className="flex items-center justify-between gap-2">
                  <Label htmlFor="spec-content">规范正文</Label>
                  <div className="flex items-center gap-2">
                    <input
                      ref={fileInputRef}
                      type="file"
                      accept=".md,.markdown,.txt,text/markdown,text/plain"
                      className="hidden"
                      onChange={(e) => void pickFile(e.target.files)}
                    />
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      onClick={() => fileInputRef.current?.click()}
                      disabled={loadingContent}
                    >
                      <UploadIcon /> 上传 Markdown 文件
                    </Button>
                  </div>
                </div>
                {loadingContent ? (
                  <div className="text-muted-foreground flex h-64 items-center justify-center gap-2 rounded-md border text-sm">
                    <Spinner /> 读取规范正文…
                  </div>
                ) : (
                  <Textarea
                    id="spec-content"
                    className="min-h-[50vh] font-mono text-xs"
                    placeholder="粘贴或上传规范 Markdown 全文…"
                    value={content}
                    onChange={(e) => setContent(e.target.value)}
                  />
                )}
                <p className="text-muted-foreground text-xs">
                  至少 1 个字符，最多 100000 字符；任务创建后规范快照锁定，修改本库不影响已建任务。
                </p>
              </div>
            </div>
          </div>
          <SheetFooter className="flex-row justify-end gap-2 border-t p-4">
            <Button variant="outline" onClick={() => setEditorOpen(false)} disabled={saving}>
              取消
            </Button>
            <Button onClick={() => void save()} disabled={saving || loadingContent}>
              {saving && <Spinner data-icon="inline-start" />}
              保存
            </Button>
          </SheetFooter>
        </SheetContent>
      </Sheet>

      <AlertDialog open={!!deleteTarget} onOpenChange={(open) => !open && setDeleteTarget(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>删除规范「{deleteTarget?.name}」？</AlertDialogTitle>
            <AlertDialogDescription>
              已创建并选择该规范的任务保留创建时的规范快照，不受影响；此操作不可撤销。
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleting}>取消</AlertDialogCancel>
            <AlertDialogAction
              onClick={(e) => {
                e.preventDefault();
                void remove();
              }}
              disabled={deleting}
            >
              {deleting && <Spinner data-icon="inline-start" />}
              删除
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
