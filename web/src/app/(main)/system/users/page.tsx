"use client";

import * as React from "react";

import { KeyRoundIcon, PlusIcon, ShieldCheckIcon, Trash2Icon, UserCogIcon } from "lucide-react";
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
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Sheet, SheetContent, SheetDescription, SheetFooter, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useCurrentUser } from "@/hooks/use-current-user";
import { api } from "@/lib/api";
import type { AppUser, LLMProfile, RBACRole, UserRole } from "@/lib/types";

const ROLE_LABEL: Record<UserRole, string> = {
  super_admin: "超级管理员",
  user: "普通用户",
};

const USERNAME_RE = /^[A-Za-z0-9_.-]{2,32}$/;

function fmtTime(iso?: string): string {
  if (!iso) return "—";
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleString("zh-CN");
}

type UserForm = {
  username: string;
  display_name: string;
  password: string;
  role: UserRole;
  enabled: boolean;
  llm_profile_id: string;
  rbac_role_id: string;
};

const emptyForm = (): UserForm => ({
  username: "",
  display_name: "",
  password: "",
  role: "user",
  enabled: true,
  llm_profile_id: "",
  rbac_role_id: "",
});

export default function UsersPage() {
  const currentUser = useCurrentUser();
  const [users, setUsers] = React.useState<AppUser[]>([]);
  const [profiles, setProfiles] = React.useState<LLMProfile[]>([]);
  const [rbacRoles, setRbacRoles] = React.useState<RBACRole[]>([]);
  const [loading, setLoading] = React.useState(true);
  const [forbidden, setForbidden] = React.useState(false);
  const [loadError, setLoadError] = React.useState("");

  const [open, setOpen] = React.useState(false);
  const [editing, setEditing] = React.useState<AppUser | null>(null);
  const [form, setForm] = React.useState<UserForm>(emptyForm);
  const [saving, setSaving] = React.useState(false);
  const [deleteTarget, setDeleteTarget] = React.useState<AppUser | null>(null);
  const [deleting, setDeleting] = React.useState(false);

  const load = React.useCallback(() => {
    setLoadError("");
    api
      .users()
      .then(({ users: list }) => {
        setUsers(list);
        setForbidden(false);
      })
      .catch((e) => {
        const msg = (e as Error).message || "加载用户失败";
        if (msg.includes("超级管理员")) setForbidden(true);
        else setLoadError(msg);
      })
      .finally(() => setLoading(false));
  }, []);

  React.useEffect(() => {
    load();
    api
      .llmProfiles()
      .then(setProfiles)
      .catch(() => setProfiles([]));
    api
      .rbacMetadata()
      .then((r) => setRbacRoles(r.roles ?? []))
      .catch(() => setRbacRoles([]));
  }, [load]);

  function setF(patch: Partial<UserForm>) {
    setForm((f) => ({ ...f, ...patch }));
  }

  function openCreate() {
    setEditing(null);
    setForm(emptyForm());
    setOpen(true);
  }

  function openEdit(u: AppUser) {
    setEditing(u);
    setForm({
      username: u.username,
      display_name: u.display_name || u.username,
      password: "",
      role: u.role,
      enabled: u.enabled,
      llm_profile_id: u.llm_profile_id ?? "",
      rbac_role_id: u.rbac_role_id ? String(u.rbac_role_id) : "",
    });
    setOpen(true);
  }

  const isBuiltin = editing ? (editing.username.toLowerCase() === "woodpecker" || editing.username.toLowerCase() === "artex") : false;

  async function save(e: React.FormEvent) {
    e.preventDefault();
    const username = form.username.trim();
    const display = form.display_name.trim();
    if (!editing) {
      if (!USERNAME_RE.test(username)) {
        toast.error("用户名需为 2～32 位，仅支持字母、数字、下划线、点和短横线");
        return;
      }
      if (form.password.length < 8) {
        toast.error("密码长度至少 8 位");
        return;
      }
    } else if (form.password && form.password.length < 8) {
      toast.error("新密码长度至少 8 位");
      return;
    }
    setSaving(true);
    try {
      if (!editing) {
        await api.createUser({
          username,
          display_name: display || username,
          password: form.password,
          role: form.role,
          enabled: form.enabled,
          llm_profile_id: form.llm_profile_id ? Number(form.llm_profile_id) : 0,
          rbac_role_id: form.rbac_role_id ? Number(form.rbac_role_id) : undefined,
        });
        toast.success(`已创建用户「${username}」`);
      } else {
        const patch: {
          display_name?: string;
          role?: UserRole;
          enabled?: boolean;
          password?: string;
          llm_profile_id?: number;
          rbac_role_id?: number;
        } = {
          display_name: display || editing.username,
          password: form.password || undefined,
          llm_profile_id: form.llm_profile_id ? Number(form.llm_profile_id) : 0,
          rbac_role_id: form.rbac_role_id ? Number(form.rbac_role_id) : 0,
        };
        if (!isBuiltin) {
          patch.role = form.role;
          patch.enabled = form.enabled;
        }
        await api.updateUser(editing.id, patch);
        toast.success(`已更新用户「${editing.username}」`);
      }
      setOpen(false);
      load();
    } catch (err) {
      toast.error(`保存失败：${(err as Error).message}`);
    } finally {
      setSaving(false);
    }
  }

  async function confirmDelete() {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      await api.deleteUser(deleteTarget.id);
      toast.success(`已删除用户「${deleteTarget.username}」`);
      setDeleteTarget(null);
      load();
    } catch (err) {
      toast.error(`删除失败：${(err as Error).message}`);
    } finally {
      setDeleting(false);
    }
  }

  if (forbidden) {
    return (
      <div className="flex flex-1 flex-col gap-4">
        <div>
          <h1 className="text-xl font-semibold tracking-tight">用户管理</h1>
          <p className="text-sm text-muted-foreground">管理系统登录账号与权限</p>
        </div>
        <Card>
          <CardContent className="flex items-center gap-3 py-10 text-sm text-muted-foreground">
            <ShieldCheckIcon className="size-5" />
            仅超级管理员可以访问用户管理。
          </CardContent>
        </Card>
      </div>
    );
  }

  return (
    <div className="flex flex-1 flex-col gap-4 md:gap-6">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight">用户管理</h1>
          <p className="text-sm text-muted-foreground">
            管理系统登录账号与权限；内置超级管理员 <span className="font-mono">Woodpecker</span> 不可删除或禁用
          </p>
        </div>
        <Button onClick={openCreate}>
          <PlusIcon className="size-4" />
          新建用户
        </Button>
      </div>

      <Card>
        <CardHeader className="pb-2">
          <CardTitle className="flex items-center gap-2 text-base">
            <UserCogIcon className="size-4" />
            用户列表
          </CardTitle>
          <CardDescription>共 {users.length} 个账号</CardDescription>
        </CardHeader>
        <CardContent>
          {loading ? (
            <div className="py-10 text-center text-sm text-muted-foreground">加载中…</div>
          ) : loadError ? (
            <div className="py-10 text-center text-sm text-destructive">{loadError}</div>
          ) : users.length === 0 ? (
            <div className="py-10 text-center text-sm text-muted-foreground">暂无用户</div>
          ) : (
            <div className="overflow-x-auto">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>用户名</TableHead>
                    <TableHead>显示名称</TableHead>
                    <TableHead>角色</TableHead>
                    <TableHead>状态</TableHead>
                    <TableHead>最近登录</TableHead>
                    <TableHead>创建时间</TableHead>
                    <TableHead className="text-right">操作</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {users.map((u) => {
                    const builtin = (u.username.toLowerCase() === "woodpecker" || u.username.toLowerCase() === "artex");
                    const isSelf = u.id === currentUser.id || u.username === currentUser.username;
                    return (
                      <TableRow key={u.id}>
                        <TableCell className="font-mono text-xs">
                          <div className="flex items-center gap-1.5">
                            {u.username}
                            {builtin && <Badge variant="secondary" className="px-1.5 py-0 text-[10px]">内置</Badge>}
                            {isSelf && <Badge variant="outline" className="px-1.5 py-0 text-[10px]">当前</Badge>}
                          </div>
                        </TableCell>
                        <TableCell>{u.display_name || "—"}</TableCell>
                        <TableCell>
                          <Badge
                            variant="outline"
                            className={
                              u.role === "super_admin"
                                ? "border-violet-500/40 text-violet-600"
                                : "text-muted-foreground"
                            }
                          >
                            {ROLE_LABEL[u.role] ?? u.role}
                          </Badge>
                        </TableCell>
                        <TableCell>
                          <Badge
                            variant="outline"
                            className={
                              u.enabled
                                ? "border-emerald-500/40 text-emerald-600"
                                : "border-destructive/40 text-destructive"
                            }
                          >
                            {u.enabled ? "启用" : "禁用"}
                          </Badge>
                        </TableCell>
                        <TableCell className="text-xs text-muted-foreground">{fmtTime(u.last_login_at)}</TableCell>
                        <TableCell className="text-xs text-muted-foreground">{fmtTime(u.created_at)}</TableCell>
                        <TableCell className="text-right">
                          <div className="flex justify-end gap-1">
                            <Button variant="ghost" size="sm" onClick={() => openEdit(u)}>
                              <KeyRoundIcon className="size-3.5" />
                              编辑
                            </Button>
                            <Button
                              variant="ghost"
                              size="sm"
                              className="text-destructive hover:text-destructive"
                              disabled={builtin || isSelf}
                              onClick={() => setDeleteTarget(u)}
                            >
                              <Trash2Icon className="size-3.5" />
                              删除
                            </Button>
                          </div>
                        </TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
            </div>
          )}
        </CardContent>
      </Card>

      <Sheet open={open} onOpenChange={setOpen}>
        <SheetContent className="w-full overflow-y-auto sm:max-w-md">
          <form onSubmit={save} className="flex h-full flex-col">
            <SheetHeader>
              <SheetTitle>{editing ? `编辑用户 · ${editing.username}` : "新建用户"}</SheetTitle>
              <SheetDescription>
                {editing
                  ? "修改显示名称、角色、启用状态，或为对方重置登录密码。"
                  : "创建一个新的登录账号并设置初始密码。"}
              </SheetDescription>
            </SheetHeader>
            <div className="flex flex-col gap-4 px-4 py-2">
              {!editing && (
                <div className="space-y-1.5">
                  <Label htmlFor="user-username">用户名</Label>
                  <Input
                    id="user-username"
                    value={form.username}
                    onChange={(e) => setF({ username: e.target.value })}
                    placeholder="如 alice"
                    autoComplete="off"
                    disabled={saving}
                  />
                  <p className="text-[11px] text-muted-foreground">
                    2～32 位，仅支持字母、数字、下划线、点和短横线；登录时使用该用户名
                  </p>
                </div>
              )}
              <div className="space-y-1.5">
                <Label htmlFor="user-display">显示名称</Label>
                <Input
                  id="user-display"
                  value={form.display_name}
                  onChange={(e) => setF({ display_name: e.target.value })}
                  placeholder="可选，默认与用户名相同"
                  disabled={saving}
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="user-rbac-role">权限角色</Label>
                <Select
                  value={form.rbac_role_id || "__default__"}
                  onValueChange={(v) => setF({ rbac_role_id: v === "__default__" ? "" : v })}
                  disabled={saving || isBuiltin}
                >
                  <SelectTrigger id="user-rbac-role">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="__default__">默认（operator）</SelectItem>
                    {rbacRoles.map((r) => (
                      <SelectItem key={r.id} value={String(r.id)}>
                        {r.name} · {r.permissions?.length ?? 0} 项权限
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                <p className="text-[11px] text-muted-foreground">
                  决定该用户可访问的模块与操作；可在「系统 → 权限角色」自定义权限矩阵
                </p>
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="user-llm-profile">默认 LLM 配置</Label>
                <Select
                  value={form.llm_profile_id || "__none__"}
                  onValueChange={(v) => setF({ llm_profile_id: v === "__none__" ? "" : v })}
                  disabled={saving}
                >
                  <SelectTrigger id="user-llm-profile">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="__none__">跟随全局激活配置</SelectItem>
                    {profiles.map((p) => (
                      <SelectItem key={p.id} value={p.id}>
                        {p.name} · {p.model}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                <p className="text-[11px] text-muted-foreground">
                  该用户创建的任务固定使用此配置（不同配置的限速器互相独立）；留空则跟随全局激活配置
                </p>
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="user-role">角色</Label>
                <Select
                  value={form.role}
                  onValueChange={(v) => setF({ role: v as UserRole })}
                  disabled={saving || isBuiltin}
                >
                  <SelectTrigger id="user-role">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="user">普通用户</SelectItem>
                    <SelectItem value="super_admin">超级管理员</SelectItem>
                  </SelectContent>
                </Select>
                <p className="text-[11px] text-muted-foreground">
                  超级管理员可以管理用户；内置账号 Woodpecker 固定为超级管理员
                </p>
              </div>
              <div className="flex items-center justify-between rounded-md border px-3 py-2">
                <div>
                  <Label htmlFor="user-enabled" className="text-sm">
                    启用账号
                  </Label>
                  <p className="text-[11px] text-muted-foreground">禁用后该用户无法登录</p>
                </div>
                <Switch
                  id="user-enabled"
                  checked={form.enabled}
                  onCheckedChange={(v) => setF({ enabled: v })}
                  disabled={saving || isBuiltin}
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="user-password">{editing ? "重置密码（留空则不修改）" : "初始密码"}</Label>
                <Input
                  id="user-password"
                  type="password"
                  value={form.password}
                  onChange={(e) => setF({ password: e.target.value })}
                  placeholder={editing ? "输入新密码（至少 8 位）" : "至少 8 位"}
                  autoComplete="new-password"
                  disabled={saving}
                />
              </div>
            </div>
            <SheetFooter>
              <Button type="button" variant="outline" onClick={() => setOpen(false)} disabled={saving}>
                取消
              </Button>
              <Button type="submit" disabled={saving}>
                {saving ? "保存中…" : editing ? "保存修改" : "创建用户"}
              </Button>
            </SheetFooter>
          </form>
        </SheetContent>
      </Sheet>

      <AlertDialog open={!!deleteTarget} onOpenChange={(o) => !o && setDeleteTarget(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>删除用户</AlertDialogTitle>
            <AlertDialogDescription>
              确认删除用户 <span className="font-mono">{deleteTarget?.username}</span>？
              删除后该账号将无法登录，且操作不可撤销。
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleting}>取消</AlertDialogCancel>
            <AlertDialogAction
              onClick={(e) => {
                e.preventDefault();
                void confirmDelete();
              }}
              disabled={deleting}
            >
              {deleting ? "删除中…" : "确认删除"}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
