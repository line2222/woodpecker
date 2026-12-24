"use client";

import * as React from "react";

import { PlusIcon, RefreshCwIcon, SaveIcon, ShieldCheckIcon, Trash2Icon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { api } from "@/lib/api";
import type { RBACPermission, RBACRole } from "@/lib/types";

const SCOPE_LABEL: Record<string, string> = {
  all: "全部资源 (all)",
  assigned: "分配资源 (assigned)",
  own: "仅本人 (own)",
};

export default function RBACPage() {
  const [roles, setRoles] = React.useState<RBACRole[]>([]);
  const [perms, setPerms] = React.useState<RBACPermission[]>([]);
  const [scopes, setScopes] = React.useState<string[]>([]);
  const [loading, setLoading] = React.useState(true);
  const [editing, setEditing] = React.useState<RBACRole | null>(null);
  const [form, setForm] = React.useState({ name: "", description: "", scope: "own", permissions: [] as string[] });
  const [saving, setSaving] = React.useState(false);

  const load = React.useCallback(() => {
    api
      .rbacMetadata()
      .then((r) => {
        setRoles(r.roles ?? []);
        setPerms(r.permissions ?? []);
        setScopes(r.scopes ?? []);
      })
      .catch((e) => toast.error("加载 RBAC 失败：" + (e as Error).message))
      .finally(() => setLoading(false));
  }, []);

  React.useEffect(() => {
    load();
  }, [load]);

  const byModule = React.useMemo(() => {
    const m = new Map<string, RBACPermission[]>();
    for (const p of perms) {
      const arr = m.get(p.module) ?? [];
      arr.push(p);
      m.set(p.module, arr);
    }
    return Array.from(m.entries());
  }, [perms]);

  function openCreate() {
    setEditing(null);
    setForm({ name: "", description: "", scope: "own", permissions: [] });
  }

  function openEdit(r: RBACRole) {
    setEditing(r);
    setForm({ name: r.name, description: r.description, scope: r.scope, permissions: [...(r.permissions ?? [])] });
  }

  function togglePerm(key: string) {
    setForm((f) => ({
      ...f,
      permissions: f.permissions.includes(key) ? f.permissions.filter((x) => x !== key) : [...f.permissions, key],
    }));
  }

  async function save() {
    if (!form.name.trim()) {
      toast.error("角色名称不能为空");
      return;
    }
    try {
      setSaving(true);
      if (editing) {
        await api.updateRbacRole(editing.id, form);
        toast.success("角色已更新");
      } else {
        await api.createRbacRole(form);
        toast.success("角色已创建");
      }
      setEditing(null);
      load();
    } catch (e) {
      toast.error("保存失败：" + (e as Error).message);
    } finally {
      setSaving(false);
    }
  }

  async function remove(r: RBACRole) {
    if (!confirm(`确定删除角色「${r.name}」？`)) return;
    try {
      await api.deleteRbacRole(r.id);
      toast.success("角色已删除");
      load();
    } catch (e) {
      toast.error("删除失败：" + (e as Error).message);
    }
  }

  return (
    <div className="flex flex-1 flex-col gap-4 md:gap-6">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h1 className="flex items-center gap-2 text-xl font-semibold tracking-tight">
            <ShieldCheckIcon className="size-5" /> 权限角色
          </h1>
          <p className="text-sm text-muted-foreground">RBAC 权限矩阵：自定义角色、权限分配与资源范围</p>
        </div>
        <div className="flex gap-2">
          <Button variant="outline" size="sm" onClick={() => load()}>
            <RefreshCwIcon /> 刷新
          </Button>
          <Button size="sm" onClick={openCreate}>
            <PlusIcon /> 新建角色
          </Button>
        </div>
      </div>

      <Card className="overflow-hidden py-0">
        <CardHeader className="py-3">
          <CardTitle className="text-sm">角色列表</CardTitle>
          <CardDescription>系统内置角色不可删除；管理员角色固定全部权限</CardDescription>
        </CardHeader>
        <CardContent className="px-0">
          {loading ? (
            <div className="p-6 text-center text-sm text-muted-foreground">加载中…</div>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>角色</TableHead>
                  <TableHead>说明</TableHead>
                  <TableHead>资源范围</TableHead>
                  <TableHead>权限数</TableHead>
                  <TableHead className="text-right">操作</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {roles.map((r) => (
                  <TableRow key={r.id}>
                    <TableCell className="font-medium">
                      {r.name} {r.is_system && <Badge variant="secondary">内置</Badge>}
                    </TableCell>
                    <TableCell className="max-w-72 truncate text-muted-foreground">{r.description || "—"}</TableCell>
                    <TableCell>{SCOPE_LABEL[r.scope] ?? r.scope}</TableCell>
                    <TableCell>{r.permissions?.length ?? 0}</TableCell>
                    <TableCell className="text-right">
                      <Button size="sm" variant="ghost" onClick={() => openEdit(r)}>
                        编辑
                      </Button>
                      {!r.is_system && (
                        <Button size="sm" variant="ghost" onClick={() => void remove(r)}>
                          <Trash2Icon />
                        </Button>
                      )}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader className="pb-2">
          <CardTitle className="text-sm">{editing ? `编辑角色：${editing.name}` : "新建角色"}</CardTitle>
          <CardDescription>勾选该角色拥有的接口权限；普通用户默认使用 operator 角色</CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="grid gap-3 md:grid-cols-3">
            <div className="space-y-1.5">
              <Label>角色名称</Label>
              <Input
                value={form.name}
                disabled={!!editing?.is_system && editing.name === "admin"}
                onChange={(e) => setForm({ ...form, name: e.target.value })}
              />
            </div>
            <div className="space-y-1.5">
              <Label>资源范围</Label>
              <select
                className="h-9 w-full rounded-md border bg-background px-2 text-sm"
                value={form.scope}
                disabled={editing?.name === "admin"}
                onChange={(e) => setForm({ ...form, scope: e.target.value })}
              >
                {(scopes.length ? scopes : ["all", "assigned", "own"]).map((s) => (
                  <option key={s} value={s}>
                    {SCOPE_LABEL[s] ?? s}
                  </option>
                ))}
              </select>
            </div>
            <div className="space-y-1.5">
              <Label>说明</Label>
              <Input value={form.description} onChange={(e) => setForm({ ...form, description: e.target.value })} />
            </div>
          </div>
          <div className="grid gap-3 md:grid-cols-2 lg:grid-cols-3">
            {byModule.map(([mod, list]) => (
              <div key={mod} className="rounded-md border p-3">
                <div className="mb-2 text-xs font-semibold uppercase text-muted-foreground">{mod}</div>
                <div className="space-y-1.5">
                  {list.map((p) => (
                    <label key={p.key} className="flex cursor-pointer items-start gap-2 text-xs">
                      <input
                        type="checkbox"
                        disabled={editing?.name === "admin"}
                        checked={form.permissions.includes(p.key)}
                        onChange={() => togglePerm(p.key)}
                      />
                      <span className="min-w-0">
                        <code className="font-mono">{p.key}</code>
                        <div className="text-muted-foreground">{p.description}</div>
                      </span>
                    </label>
                  ))}
                </div>
              </div>
            ))}
          </div>
          <div className="flex gap-2">
            <Button onClick={() => void save()} disabled={saving}>
              <SaveIcon /> {saving ? "保存中…" : "保存角色"}
            </Button>
            {editing && (
              <Button variant="outline" onClick={() => setEditing(null)}>
                取消编辑
              </Button>
            )}
          </div>
        </CardContent>
      </Card>
    </div>
  );
}
