"use client";

import * as React from "react";

import { CameraIcon, XIcon } from "lucide-react";

import { HttpCodeBlock } from "@/components/http-code-block";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { api } from "@/lib/api";
import type { TrafficDetail, TrafficExchange } from "@/lib/types";
import { cn } from "@/lib/utils";

function fmtTime(ts?: string) {
  if (!ts) return "";
  const d = new Date(ts);
  return Number.isNaN(d.getTime())
    ? ts
    : d.toLocaleString("zh-CN", { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", second: "2-digit" });
}

function statusTone(status: number) {
  if (status >= 500) return "text-red-500";
  if (status >= 400) return "text-amber-500";
  if (status >= 300) return "text-blue-500";
  if (status >= 200) return "text-emerald-500";
  return "text-muted-foreground";
}

function withHost(raw: string, host: string) {
  if (!raw || !host) return raw;
  const lines = raw.replaceAll("\r\n", "\n").split("\n");
  if (lines.slice(0, 30).some((l) => /^host:/i.test(l.trim()))) return raw;
  lines.splice(1, 0, `Host: ${host}`);
  return lines.join("\n");
}

// PacketShotModal：全屏「截图模式」——请求+响应一屏、顶部自说明头(方法/状态/目标/URL/时间)，
// 专为替代 Burp 截图。与 antifox 一致：用系统截图工具截取后，在漏洞复现步骤的证据区
// Ctrl/Cmd+V 粘贴（或拖入/选择文件上传）。
export function PacketShotModal({
  exchangeId,
  exchange,
  findingId: _findingId,
  stepIndex: _stepIndex,
  onEvidenceSaved: _onEvidenceSaved,
  onClose,
}: {
  exchangeId: string;
  exchange?: TrafficExchange | null;
  findingId?: string;
  stepIndex?: number;
  onEvidenceSaved?: () => void;
  onClose: () => void;
}) {
  const [meta, setMeta] = React.useState<TrafficExchange | null>(exchange ?? null);
  const [detail, setDetail] = React.useState<TrafficDetail | null>(null);
  const [error, setError] = React.useState("");

  React.useEffect(() => {
    let alive = true;
    if (!exchange) {
      api
        .trafficMeta(exchangeId)
        .then((m) => alive && setMeta(m))
        .catch(() => {});
    }
    api
      .trafficExchange(exchangeId)
      .then((d) => alive && setDetail(d))
      .catch((e) => {
        if (!alive) return;
        setError((e as Error).message || "加载失败");
        setDetail({ req: "", resp: "" });
      });
    return () => {
      alive = false;
    };
  }, [exchangeId, exchange]);

  const host = meta?.host ?? "";
  const method = meta?.method ?? "GET";
  const status = meta?.status ?? 0;
  const url = meta?.url ?? "";

  return (
    <div className="fixed inset-0 z-50 flex flex-col bg-background p-4">
      <div className="mb-3 border-b pb-3">
        <div className="flex items-center gap-3">
          <Badge variant="outline" className="font-mono">
            {method}
          </Badge>
          <span className={cn("font-mono text-sm font-semibold tabular-nums", statusTone(status))}>{status}</span>
          <span className="ml-auto shrink-0 text-xs text-muted-foreground tabular-nums">{fmtTime(meta?.ts)}</span>
          <span className="hidden shrink-0 items-center gap-1 text-xs text-muted-foreground sm:inline-flex">
            <CameraIcon className="size-3.5" />
            系统截图后 Ctrl+V 粘贴到漏洞证据区
          </span>
          <Button variant="outline" size="sm" className="h-8 shrink-0" onClick={onClose}>
            <XIcon className="size-4" /> 关闭
          </Button>
        </div>
        <div className="mt-1.5 truncate font-mono text-base font-semibold" title={host}>
          {host}
        </div>
        <div className="truncate font-mono text-xs text-muted-foreground" title={url}>
          {url}
        </div>
      </div>
      {error && <div className="mb-2 text-xs text-destructive">{error}</div>}
      <div className="grid min-h-0 flex-1 grid-cols-2 gap-3">
        <div className="flex min-h-0 min-w-0 flex-col gap-1.5">
          <span className="text-xs font-semibold text-muted-foreground">请求 Request</span>
          <div className="min-h-0 flex-1 overflow-auto rounded-md border">
            <HttpCodeBlock raw={withHost(detail?.req ?? "", host)} />
          </div>
        </div>
        <div className="flex min-h-0 min-w-0 flex-col gap-1.5">
          <span className="text-xs font-semibold text-muted-foreground">响应 Response</span>
          <div className="min-h-0 flex-1 overflow-auto rounded-md border">
            <HttpCodeBlock raw={detail?.resp ?? ""} />
          </div>
        </div>
      </div>
    </div>
  );
}
