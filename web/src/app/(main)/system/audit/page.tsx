"use client";

import * as React from "react";

import { RefreshCwIcon, SearchIcon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { api } from "@/lib/api";
import type { AuditLogItem } from "@/lib/types";

function fmtTime(s: string) {
  const d = new Date(s);
  return Number.isNaN(d.getTime()) ? s : d.toLocaleString("zh-CN");
}

export default function AuditLogsPage() {
  const [items, setItems] = React.useState<AuditLogItem[]>([]);
  const [total, setTotal] = React.useState(0);
  const [page, setPage] = React.useState(1);
  const [loading, setLoading] = React.useState(true);
  const [actor, setActor] = React.useState("");
  const [category, setCategory] = React.useState("");
  const [result, setResult] = React.useState("");
  const [query, setQuery] = React.useState("");
  const size = 50;

  const load = React.useCallback(
    (p = page) => {
      setLoading(true);
      api
        .auditLogs({ page: p, size, actor, category, result, q: query })
        .then((r) => {
          setItems(r.items ?? []);
          setTotal(r.total ?? 0);
          setPage(r.page ?? p);
        })
        .catch((e) => toast.error("加载审计日志失败：" + (e as Error).message))
        .finally(() => setLoading(false));
    },
    [page, actor, category, result, query],
  );

  React.useEffect(() => {
    load(1);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const pages = Math.max(1, Math.ceil(total / size));

  return (
    <div className="flex flex-1 flex-col gap-4 md:gap-6">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight">审计日志</h1>
          <p className="text-sm text-muted-foreground">登录、用户/角色管理与关键配置操作审计记录</p>
        </div>
        <Button variant="outline" size="sm" onClick={() => load()}>
          <RefreshCwIcon /> 刷新
        </Button>
      </div>

      <Card>
        <CardHeader className="pb-2">
          <CardTitle className="text-sm">筛选</CardTitle>
        </CardHeader>
        <CardContent className="flex flex-wrap items-end gap-2">
          <Input className="w-40" placeholder="操作者" value={actor} onChange={(e) => setActor(e.target.value)} />
          <select
            className="h-9 rounded-md border bg-background px-2 text-sm"
            value={category}
            onChange={(e) => setCategory(e.target.value)}
          >
            <option value="">全部分类</option>
            <option value="auth">auth</option>
            <option value="rbac">rbac</option>
            <option value="task">task</option>
            <option value="config">config</option>
            <option value="report">report</option>
          </select>
          <select
            className="h-9 rounded-md border bg-background px-2 text-sm"
            value={result}
            onChange={(e) => setResult(e.target.value)}
          >
            <option value="">全部结果</option>
            <option value="success">success</option>
            <option value="fail">fail</option>
          </select>
          <Input
            className="w-56"
            placeholder="关键词（消息/操作者）"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter") load(1);
            }}
          />
          <Button onClick={() => load(1)}>
            <SearchIcon /> 查询
          </Button>
        </CardContent>
      </Card>

      <Card className="overflow-hidden py-0">
        <CardHeader className="py-3">
          <CardTitle className="text-sm">记录（共 {total} 条）</CardTitle>
        </CardHeader>
        <CardContent className="px-0">
          {loading ? (
            <div className="p-6 text-center text-sm text-muted-foreground">加载中…</div>
          ) : items.length === 0 ? (
            <div className="p-6 text-center text-sm text-muted-foreground">暂无记录</div>
          ) : (
            <div className="overflow-x-auto">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>时间</TableHead>
                    <TableHead>操作者</TableHead>
                    <TableHead>分类 / 动作</TableHead>
                    <TableHead>结果</TableHead>
                    <TableHead>IP</TableHead>
                    <TableHead>消息</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {items.map((it) => (
                    <TableRow key={it.id}>
                      <TableCell className="whitespace-nowrap text-xs">{fmtTime(it.created_at)}</TableCell>
                      <TableCell>{it.actor || "—"}</TableCell>
                      <TableCell>
                        <code className="text-xs">{it.category}</code> / <code className="text-xs">{it.action}</code>
                      </TableCell>
                      <TableCell>
                        <Badge variant={it.result === "success" ? "secondary" : "destructive"}>{it.result}</Badge>
                      </TableCell>
                      <TableCell className="text-xs">{it.ip || "—"}</TableCell>
                      <TableCell className="max-w-96 truncate" title={it.message}>
                        {it.message}
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          )}
          <div className="flex items-center justify-between border-t px-4 py-2 text-xs text-muted-foreground">
            <span>
              第 {page} / {pages} 页
            </span>
            <div className="flex gap-2">
              <Button size="sm" variant="outline" disabled={page <= 1} onClick={() => load(page - 1)}>
                上一页
              </Button>
              <Button size="sm" variant="outline" disabled={page >= pages} onClick={() => load(page + 1)}>
                下一页
              </Button>
            </div>
          </div>
        </CardContent>
      </Card>
    </div>
  );
}
