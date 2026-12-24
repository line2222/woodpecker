"use client";

import * as React from "react";

import { CameraIcon, Loader2Icon, SendIcon, XIcon } from "lucide-react";
import { toast } from "sonner";

import { HttpCodeBlock } from "@/components/http-code-block";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { api } from "@/lib/api";
import type { RepeaterResponse } from "@/lib/types";
import { cn } from "@/lib/utils";

const METHODS = ["GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"];

function statusTone(status: number) {
  if (status >= 500) return "text-red-500";
  if (status >= 400) return "text-amber-500";
  if (status >= 300) return "text-blue-500";
  if (status >= 200) return "text-emerald-500";
  return "text-muted-foreground";
}

function hostOf(rawURL: string) {
  try {
    return new URL(rawURL).host;
  } catch {
    return "";
  }
}

export default function RepeaterPage() {
  const [method, setMethod] = React.useState("GET");
  const [url, setUrl] = React.useState("");
  const [headersText, setHeadersText] = React.useState("");
  const [body, setBody] = React.useState("");
  const [timeoutMs, setTimeoutMs] = React.useState(30000);
  const [follow, setFollow] = React.useState(false);
  const [sending, setSending] = React.useState(false);
  const [resp, setResp] = React.useState<RepeaterResponse | null>(null);
  const [shotOpen, setShotOpen] = React.useState(false);

  async function send() {
    const target = url.trim();
    if (!target) {
      toast.error("请输入 URL");
      return;
    }
    const headers = headersText
      .split(/\r?\n/)
      .map((line) => line.trim())
      .filter((line) => line && !line.startsWith("#") && line.includes(":"))
      .map((line) => {
        const i = line.indexOf(":");
        return { key: line.slice(0, i).trim(), value: line.slice(i + 1).trim() };
      });
    try {
      setSending(true);
      const r = await api.repeaterSend({
        method,
        url: target,
        headers,
        body: body,
        timeout_ms: timeoutMs,
        follow_redirects: follow,
      });
      setResp(r);
      if (!r.ok) toast.error("请求失败：" + (r.error || ""));
    } catch (e) {
      toast.error("发送失败：" + (e as Error).message);
    } finally {
      setSending(false);
    }
  }

  const hasResp = !!resp && resp.ok;

  return (
    <div className="flex flex-1 flex-col gap-4 p-4 lg:p-6">
      <div>
        <h1 className="text-xl font-semibold tracking-tight">发包工具</h1>
        <p className="text-sm text-muted-foreground">
          内置 HTTP Repeater —— 手工发包、查看原始请求/响应，支持截图模式用于报告证据截图
        </p>
      </div>

      <Card>
        <CardHeader className="pb-2">
          <CardTitle className="text-sm">请求</CardTitle>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="flex flex-wrap gap-2">
            <select
              className="h-9 rounded-md border bg-background px-2 font-mono text-sm"
              value={method}
              onChange={(e) => setMethod(e.target.value)}
            >
              {METHODS.map((m) => (
                <option key={m} value={m}>
                  {m}
                </option>
              ))}
            </select>
            <Input
              className="min-w-80 flex-1 font-mono"
              placeholder="https://target.example.com/api/path?x=1"
              value={url}
              onChange={(e) => setUrl(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) void send();
              }}
            />
            <Button onClick={() => void send()} disabled={sending}>
              {sending ? <Loader2Icon className="animate-spin" /> : <SendIcon />}
              {sending ? "发送中…" : "发送"}
            </Button>
          </div>
          <div className="grid gap-3 md:grid-cols-2">
            <div className="space-y-1.5">
              <Label>请求头（每行一条，Key: Value）</Label>
              <textarea
                className="min-h-28 w-full rounded-md border bg-background p-2 font-mono text-xs"
                placeholder={"Accept: */*\nContent-Type: application/json"}
                value={headersText}
                onChange={(e) => setHeadersText(e.target.value)}
              />
            </div>
            <div className="space-y-1.5">
              <Label>请求体</Label>
              <textarea
                className="min-h-28 w-full rounded-md border bg-background p-2 font-mono text-xs"
                placeholder='{"key":"value"}'
                value={body}
                onChange={(e) => setBody(e.target.value)}
              />
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-3 text-xs text-muted-foreground">
            <label className="flex items-center gap-1.5">
              <input type="checkbox" checked={follow} onChange={(e) => setFollow(e.target.checked)} />
              跟随重定向
            </label>
            <label className="flex items-center gap-1.5">
              超时(ms)
              <input
                type="number"
                min={1000}
                max={120000}
                step={1000}
                className="h-7 w-24 rounded border bg-background px-1.5"
                value={timeoutMs}
                onChange={(e) => setTimeoutMs(Number(e.target.value) || 30000)}
              />
            </label>
            <span>Ctrl/Cmd + Enter 发送</span>
          </div>
        </CardContent>
      </Card>

      {resp && (
        <Card className="overflow-hidden">
          <CardHeader className="flex-row flex-wrap items-center gap-3 border-b pb-3">
            <Badge variant="outline" className="font-mono">
              {method}
            </Badge>
            {resp.ok ? (
              <span className={cn("font-mono text-sm font-semibold tabular-nums", statusTone(resp.status))}>
                {resp.status} {resp.status_text}
              </span>
            ) : (
              <span className="text-sm text-destructive">请求失败：{resp.error}</span>
            )}
            <span className="text-xs text-muted-foreground">
              {resp.duration_ms} ms · {resp.body_bytes} B{resp.truncated ? "（已截断）" : ""}
            </span>
            {hasResp && (
              <Button size="sm" variant="outline" className="ml-auto" onClick={() => setShotOpen(true)}>
                <CameraIcon /> 截图模式
              </Button>
            )}
          </CardHeader>
          <CardContent className="p-0">
            <div className="grid gap-0 lg:grid-cols-2 lg:divide-x">
              <div className="min-w-0">
                <div className="px-4 pt-3 text-xs font-semibold text-muted-foreground">请求 Request</div>
                <HttpCodeBlock raw={resp.request_raw} />
              </div>
              <div className="min-w-0">
                <div className="px-4 pt-3 text-xs font-semibold text-muted-foreground">响应 Response</div>
                <HttpCodeBlock raw={resp.response_raw} />
              </div>
            </div>
          </CardContent>
        </Card>
      )}

      {shotOpen && resp && (
        <div className="fixed inset-0 z-50 flex flex-col bg-background p-4">
          <div className="mb-3 border-b pb-3">
            <div className="flex items-center gap-3">
              <Badge variant="outline" className="font-mono">
                {method}
              </Badge>
              <span className={cn("font-mono text-sm font-semibold tabular-nums", statusTone(resp.status))}>
                {resp.status}
              </span>
              <span className="ml-auto shrink-0 text-xs text-muted-foreground tabular-nums">
                {new Date().toLocaleString("zh-CN", { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", second: "2-digit" })}
              </span>
              <Button variant="outline" size="sm" className="h-8 shrink-0" onClick={() => setShotOpen(false)}>
                <XIcon className="size-4" /> 关闭
              </Button>
            </div>
            <div className="mt-1.5 truncate font-mono text-base font-semibold" title={hostOf(resp.url || url)}>
              {hostOf(resp.url || url)}
            </div>
            <div className="truncate font-mono text-xs text-muted-foreground" title={resp.url || url}>
              {resp.url || url}
            </div>
          </div>
          <div className="grid min-h-0 flex-1 grid-cols-1 gap-3 lg:grid-cols-2">
            <div className="flex min-h-0 flex-col gap-1.5">
              <span className="text-xs font-semibold text-muted-foreground">请求 Request</span>
              <div className="min-h-0 flex-1 overflow-auto rounded-md border">
                <HttpCodeBlock raw={resp.request_raw} />
              </div>
            </div>
            <div className="flex min-h-0 flex-col gap-1.5">
              <span className="text-xs font-semibold text-muted-foreground">响应 Response</span>
              <div className="min-h-0 flex-1 overflow-auto rounded-md border">
                <HttpCodeBlock raw={resp.response_raw} />
              </div>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
