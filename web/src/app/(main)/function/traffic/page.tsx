"use client";

import * as React from "react";

import { RefreshCwIcon, SearchIcon, UploadIcon } from "lucide-react";
import { toast } from "sonner";

import { PacketShotModal } from "@/components/packet-shot-modal";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { api } from "@/lib/api";
import type { TrafficExchange } from "@/lib/types";
import { cn } from "@/lib/utils";

const METHODS = ["", "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"];
const STATUSES = ["", "2xx", "3xx", "4xx", "5xx"];

function statusTone(status: number) {
  if (status >= 500) return "text-red-500";
  if (status >= 400) return "text-amber-500";
  if (status >= 300) return "text-blue-500";
  if (status >= 200) return "text-emerald-500";
  return "text-muted-foreground";
}

function fmtTime(ts: string) {
  const d = new Date(ts);
  return Number.isNaN(d.getTime()) ? ts : d.toLocaleString("zh-CN");
}

export default function TrafficPage() {
  const [items, setItems] = React.useState<TrafficExchange[]>([]);
  const [loading, setLoading] = React.useState(true);
  const [enabled, setEnabled] = React.useState(true);
  const [total, setTotal] = React.useState(0);
  const [count, setCount] = React.useState(0);
  const [page, setPage] = React.useState(0);
  const [host, setHost] = React.useState("");
  const [method, setMethod] = React.useState("");
  const [q, setQ] = React.useState("");
  const [status, setStatus] = React.useState("");
  const [body, setBody] = React.useState("");
  const [selected, setSelected] = React.useState<TrafficExchange | null>(null);
  const [importing, setImporting] = React.useState(false);
  const harInputRef = React.useRef<HTMLInputElement>(null);
  const size = 100;

  const load = React.useCallback(
    (p = page) => {
      setLoading(true);
      api
        .trafficList({ host, method, q, status, body, page: p, size })
        .then((r) => {
          setItems(r.exchanges ?? []);
          setTotal(r.total ?? 0);
          setCount(r.count ?? 0);
          setEnabled(r.enabled ?? false);
        })
        .catch((e) => toast.error("加载流量失败：" + (e as Error).message))
        .finally(() => setLoading(false));
    },
    [host, method, q, status, body, page, size],
  );

  React.useEffect(() => {
    load(0);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const pages = Math.max(1, Math.ceil(total / size));

  const importHar = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = "";
    if (!file) return;
    setImporting(true);
    try {
      const res = await api.trafficImportHar(file);
      toast.success(
        `HAR 导入完成：${res.imported} 条` + (res.skipped > 0 ? `，跳过 ${res.skipped} 条（非 http(s) 或无 URL）` : ""),
      );
      setPage(0);
      load(0);
    } catch (err) {
      toast.error("HAR 导入失败：" + (err as Error).message);
    } finally {
      setImporting(false);
    }
  };

  return (
    <div className="flex flex-1 flex-col gap-4 p-4 lg:p-6">
      <div className="flex flex-wrap items-end justify-between gap-2">
        <div>
          <h1 className="text-xl font-semibold tracking-tight">流量</h1>
          <p className="text-sm text-muted-foreground">
            自动录制的目标 HTTP(S) 流量包（漏洞复现步骤会自动关联这里对应的报文，可打开截图模式留证）
          </p>
        </div>
        <div className="flex items-center gap-2">
          <input
            ref={harInputRef}
            type="file"
            accept=".har,.json,application/json"
            className="hidden"
            onChange={(e) => void importHar(e)}
          />
          <Button variant="outline" size="sm" disabled={importing} onClick={() => harInputRef.current?.click()}>
            <UploadIcon /> {importing ? "导入中…" : "导入 HAR"}
          </Button>
          <Button variant="outline" size="sm" onClick={() => load()}>
            <RefreshCwIcon /> 刷新
          </Button>
        </div>
      </div>

      <Card>
        <CardHeader className="pb-2">
          <CardTitle className="text-sm">
            过滤（共 {count} 条录制，当前匹配 {total} 条）
          </CardTitle>
        </CardHeader>
        <CardContent className="flex flex-wrap items-end gap-2">
          <Input className="w-52" placeholder="Host（如 example.com）" value={host} onChange={(e) => setHost(e.target.value)} />
          <select
            className="h-9 rounded-md border bg-background px-2 text-sm"
            value={method}
            onChange={(e) => setMethod(e.target.value)}
          >
            {METHODS.map((m) => (
              <option key={m} value={m}>
                {m || "全部方法"}
              </option>
            ))}
          </select>
          <select
            className="h-9 rounded-md border bg-background px-2 text-sm"
            value={status}
            onChange={(e) => setStatus(e.target.value)}
          >
            {STATUSES.map((s) => (
              <option key={s} value={s}>
                {s || "全部状态"}
              </option>
            ))}
          </select>
          <Input className="w-56" placeholder="URL / 路径关键词" value={q} onChange={(e) => setQ(e.target.value)} />
          <Input
            className="w-48"
            placeholder="正文关键词（≥3 字）"
            value={body}
            onChange={(e) => setBody(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter") load(0);
            }}
          />
          <Button
            onClick={() => {
              setPage(0);
              load(0);
            }}
          >
            <SearchIcon /> 查询
          </Button>
        </CardContent>
      </Card>

      <Card className="overflow-hidden py-0">
        <CardContent className="px-0">
          {!enabled && (
            <div className="p-4 text-sm text-muted-foreground">流量录制未启用（可在系统配置开启 traffic_capture）。</div>
          )}
          {loading ? (
            <div className="p-6 text-center text-sm text-muted-foreground">加载中…</div>
          ) : items.length === 0 ? (
            <div className="p-6 text-center text-sm text-muted-foreground">暂无录制流量</div>
          ) : (
            <div className="overflow-x-auto">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>时间</TableHead>
                    <TableHead>方法</TableHead>
                    <TableHead>状态</TableHead>
                    <TableHead>Host</TableHead>
                    <TableHead>URL</TableHead>
                    <TableHead>长度</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {items.map((ex) => (
                    <TableRow
                      key={ex.id}
                      className="cursor-pointer"
                      onClick={() => setSelected(ex)}
                      title="点击查看请求/响应报文（截图模式）"
                    >
                      <TableCell className="whitespace-nowrap text-xs">{fmtTime(ex.ts)}</TableCell>
                      <TableCell>
                        <Badge variant="outline" className="font-mono">
                          {ex.method}
                        </Badge>
                      </TableCell>
                      <TableCell className={cn("font-mono font-semibold", statusTone(ex.status))}>{ex.status}</TableCell>
                      <TableCell className="max-w-48 truncate font-mono text-xs">{ex.host}</TableCell>
                      <TableCell className="max-w-96 truncate font-mono text-xs" title={ex.url}>
                        {ex.url}
                      </TableCell>
                      <TableCell className="text-xs text-muted-foreground">{ex.resp_len}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          )}
          <div className="flex items-center justify-between border-t px-4 py-2 text-xs text-muted-foreground">
            <span>
              第 {page + 1} / {pages} 页
            </span>
            <div className="flex gap-2">
              <Button
                size="sm"
                variant="outline"
                disabled={page <= 0}
                onClick={() => {
                  const p = page - 1;
                  setPage(p);
                  load(p);
                }}
              >
                上一页
              </Button>
              <Button
                size="sm"
                variant="outline"
                disabled={page + 1 >= pages}
                onClick={() => {
                  const p = page + 1;
                  setPage(p);
                  load(p);
                }}
              >
                下一页
              </Button>
            </div>
          </div>
        </CardContent>
      </Card>

      {selected && (
        <PacketShotModal exchangeId={selected.id} exchange={selected} onClose={() => setSelected(null)} />
      )}
    </div>
  );
}
