"use client";

import * as React from "react";

import { ImagePlusIcon, Loader2Icon, Trash2Icon, XIcon } from "lucide-react";
import { toast } from "sonner";

import { CopyButton } from "@/components/copy-button";
import { PacketShotModal } from "@/components/packet-shot-modal";
import { api } from "@/lib/api";
import type { FindingEvidenceEntry, Reproduction } from "@/lib/types";

export function reproductionToMarkdown(rp: Reproduction): string {
  const L: string[] = [];
  if (rp.entry_point?.trim()) L.push(`**入口点**：${rp.entry_point.trim()}`);
  if (rp.prerequisites?.length) {
    L.push("**前置条件**：");
    for (const p of rp.prerequisites) if (p?.trim()) L.push(`- ${p.trim()}`);
  }
  if (rp.provenance?.trim()) L.push(`**来源/依赖**：${rp.provenance.trim()}`);
  (rp.steps ?? []).forEach((st, i) => {
    const meta = [st.expected?.trim() && `预期：${st.expected.trim()}`, st.proves?.trim() && `证明：${st.proves.trim()}`]
      .filter(Boolean)
      .join("；");
    L.push("", `### 步骤 ${i + 1}${meta ? ` — ${meta}` : ""}`);
    if (st.request?.trim()) L.push("", "```http", st.request.trim(), "```");
    if (st.response?.trim()) L.push("", "响应：", "", "```http", st.response.trim(), "```");
  });
  return L.join("\n").trim();
}

function hasContent(rp?: Reproduction | null): rp is Reproduction {
  if (!rp) return false;
  return Boolean(rp.entry_point?.trim() || rp.provenance?.trim() || rp.prerequisites?.length || rp.steps?.length);
}

// EvidenceStrip 是一个步骤（或概览区）下的证据截图条：缩略图 + 图注(失焦存) + 删除 + 上传(绑定 stepIndex)。
// 与 antifox 一致：点"选择文件"、聚焦后 Ctrl/Cmd+V 粘贴系统截图、或直接拖图进来。
function EvidenceStrip({
  findingId,
  stepIndex,
  items,
  onZoom,
  onChanged,
  suggestedCaption,
}: {
  findingId: string;
  stepIndex: number;
  items: FindingEvidenceEntry[];
  onZoom: (url: string) => void;
  onChanged: () => void;
  suggestedCaption?: string;
}) {
  const [uploading, setUploading] = React.useState(false);
  const fileRef = React.useRef<HTMLInputElement>(null);

  async function doUpload(files: File[]) {
    if (!files.length) return;
    setUploading(true);
    try {
      for (const f of files) {
        await api.uploadFindingEvidence(findingId, f, "", stepIndex);
      }
      onChanged();
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      setUploading(false);
      if (fileRef.current) fileRef.current.value = "";
    }
  }
  function onFiles(files: FileList | null) {
    if (files?.length) doUpload(Array.from(files));
  }
  function onPaste(e: React.ClipboardEvent) {
    const imgs = Array.from(e.clipboardData?.items ?? [])
      .filter((it) => it.kind === "file" && it.type.startsWith("image/"))
      .map((it) => it.getAsFile())
      .filter((f): f is File => !!f);
    if (imgs.length) {
      e.preventDefault();
      void doUpload(imgs);
    }
  }
  function onDrop(e: React.DragEvent) {
    const imgs = Array.from(e.dataTransfer?.files ?? []).filter((f) => f.type.startsWith("image/"));
    if (imgs.length) {
      e.preventDefault();
      void doUpload(imgs);
    }
  }

  function saveCaption(it: FindingEvidenceEntry, caption: string) {
    if (caption === it.evidence.caption) return;
    api
      .updateFindingEvidence(findingId, it.evidence.id, {
        caption,
        step_index: it.evidence.step_index,
        sort_order: it.evidence.sort_order,
      })
      .then(onChanged)
      .catch((e) => toast.error((e as Error).message));
  }

  function remove(it: FindingEvidenceEntry) {
    api
      .deleteFindingEvidence(findingId, it.evidence.id)
      .then(onChanged)
      .catch((e) => toast.error((e as Error).message));
  }

  return (
    <div className="mt-2 flex flex-wrap gap-2.5">
      <input
        ref={fileRef}
        type="file"
        accept="image/png,image/jpeg,image/gif,image/webp"
        multiple
        hidden
        onChange={(e) => onFiles(e.target.files)}
      />
      {items.map((it) => (
        <figure key={it.evidence.id} className="group relative w-40 overflow-hidden rounded-md border bg-card">
          {/* eslint-disable-next-line @next/next/no-img-element */}
          <img
            src={it.url}
            alt={it.evidence.caption || "evidence"}
            className="h-24 w-full cursor-zoom-in bg-muted object-cover"
            onClick={() => onZoom(it.url)}
          />
          <button
            type="button"
            aria-label="删除截图"
            className="absolute top-1 right-1 rounded bg-background/80 p-1 text-destructive opacity-0 shadow-sm transition group-hover:opacity-100 hover:bg-background"
            onClick={() => remove(it)}
          >
            <Trash2Icon className="size-3.5" />
          </button>
          <input
            defaultValue={it.evidence.caption || suggestedCaption || ""}
            placeholder="图注"
            className="w-full border-t bg-transparent px-2 py-1 text-[11px] outline-none placeholder:text-muted-foreground/60 focus:bg-muted/40"
            onBlur={(e) => saveCaption(it, e.target.value.trim())}
            onKeyDown={(e) => {
              if (e.key === "Enter") (e.target as HTMLInputElement).blur();
            }}
          />
        </figure>
      ))}
      <div
        tabIndex={0}
        onPaste={onPaste}
        onDragOver={(e) => e.preventDefault()}
        onDrop={onDrop}
        aria-label="粘贴/拖拽截图上传"
        aria-disabled={uploading}
        className="flex h-[116px] w-40 flex-col items-center justify-center gap-1 rounded-md border border-dashed text-muted-foreground outline-none transition hover:border-primary hover:text-primary focus:border-primary focus:ring-2 focus:ring-primary/30 aria-disabled:opacity-60"
      >
        {uploading ? <Loader2Icon className="size-4 animate-spin" /> : <ImagePlusIcon className="size-4" />}
        <span className="px-1 text-center text-[11px] leading-tight">
          {uploading ? "上传中…" : "粘贴 / 拖拽截图"}
        </span>
        <button
          type="button"
          disabled={uploading}
          onClick={() => fileRef.current?.click()}
          className="text-[10px] text-primary underline-offset-2 hover:underline disabled:opacity-60"
        >
          选择文件
        </button>
      </div>
    </div>
  );
}

/** Structured reproduction recipe (entry point / prerequisites / ordered real
 * request-response steps / provenance) recorded inline by report_finding. */
export function FindingReproduction({
  reproduction,
  findingId,
  onEvidenceSaved,
}: {
  reproduction?: Reproduction | null;
  findingId?: string;
  onEvidenceSaved?: () => void;
}) {
  const [packet, setPacket] = React.useState<{ id: string; step: number } | null>(null);
  const [evidences, setEvidences] = React.useState<FindingEvidenceEntry[]>([]);
  const [lightbox, setLightbox] = React.useState<string | null>(null);

  const loadEvidence = React.useCallback(() => {
    if (!findingId) return;
    api
      .findingEvidence(findingId)
      .then(setEvidences)
      .catch(() => {});
  }, [findingId]);

  React.useEffect(() => {
    loadEvidence();
  }, [loadEvidence]);

  const changed = React.useCallback(() => {
    loadEvidence();
    onEvidenceSaved?.();
  }, [loadEvidence, onEvidenceSaved]);

  const byStep = React.useMemo(() => {
    const m = new Map<number, FindingEvidenceEntry[]>();
    for (const it of evidences) {
      const k = it.evidence.step_index || 0;
      (m.get(k) ?? m.set(k, []).get(k)!).push(it);
    }
    return m;
  }, [evidences]);

  if (!hasContent(reproduction)) return null;
  const md = reproductionToMarkdown(reproduction);
  return (
    <div className="space-y-3">
      <div className="flex items-center justify-end">
        <CopyButton text={md} successMessage="已复制复现过程" />
      </div>
      <dl className="space-y-2 text-sm">
        {reproduction.entry_point?.trim() && (
          <div className="flex gap-2">
            <dt className="shrink-0 text-muted-foreground">入口点</dt>
            <dd className="min-w-0 break-all font-mono text-xs leading-5">{reproduction.entry_point}</dd>
          </div>
        )}
        {reproduction.prerequisites?.length ? (
          <div className="flex gap-2">
            <dt className="shrink-0 text-muted-foreground">前置条件</dt>
            <dd className="min-w-0">
              <ul className="list-disc space-y-1 pl-4 text-xs leading-5">
                {reproduction.prerequisites
                  .filter((p) => p?.trim())
                  .map((p, i) => (
                    <li key={i} className="whitespace-pre-wrap break-words">
                      {p}
                    </li>
                  ))}
              </ul>
            </dd>
          </div>
        ) : null}
        {reproduction.provenance?.trim() && (
          <div className="flex gap-2">
            <dt className="shrink-0 text-muted-foreground">来源/依赖</dt>
            <dd className="min-w-0 whitespace-pre-wrap break-words text-xs leading-5">{reproduction.provenance}</dd>
          </div>
        )}
      </dl>
      {(reproduction.steps ?? []).length > 0 && (
        <ol className="space-y-3">
          {(reproduction.steps ?? []).map((st, i) => (
            <li key={i} className="rounded-md border bg-background p-3">
              <div className="mb-2 flex flex-wrap items-center gap-2">
                <span className="rounded bg-primary/10 px-1.5 py-0.5 text-xs font-medium text-primary">步骤 {i + 1}</span>
                {st.expected?.trim() && <span className="text-xs text-muted-foreground">预期：{st.expected}</span>}
                {st.proves?.trim() && <span className="text-xs text-foreground/80">证明：{st.proves}</span>}
                {st.exchange_id && (
                  <button
                    type="button"
                    onClick={() => setPacket({ id: st.exchange_id || "", step: i + 1 })}
                    className="ml-auto rounded border border-primary/40 px-1.5 py-0.5 text-xs text-primary hover:bg-primary/10"
                    title="全屏查看自动关联的真实流量包（截图模式）"
                  >
                    查看流量包
                  </button>
                )}
                {st.request?.trim() && (
                  <span className={st.exchange_id ? "" : "ml-auto"}>
                    <CopyButton text={st.request} successMessage="已复制请求" />
                  </span>
                )}
              </div>
              {st.request?.trim() && (
                <div className="mb-2">
                  <div className="mb-1 text-xs font-medium text-muted-foreground">请求</div>
                  <pre className="max-h-64 overflow-auto rounded bg-muted px-3 py-2 font-mono text-xs whitespace-pre-wrap">
                    {st.request}
                  </pre>
                </div>
              )}
              {st.response?.trim() && (
                <div>
                  <div className="mb-1 text-xs font-medium text-muted-foreground">响应</div>
                  <pre className="max-h-64 overflow-auto rounded bg-muted px-3 py-2 font-mono text-xs whitespace-pre-wrap">
                    {st.response}
                  </pre>
                </div>
              )}
              {findingId && (
                <EvidenceStrip
                  findingId={findingId}
                  stepIndex={i + 1}
                  items={byStep.get(i + 1) ?? []}
                  onZoom={setLightbox}
                  onChanged={changed}
                  suggestedCaption={
                    (st.proves || st.expected || "").trim()
                      ? `步骤 ${i + 1}：${(st.proves || st.expected || "").trim().split("\n")[0].slice(0, 120)}`
                      : undefined
                  }
                />
              )}
            </li>
          ))}
        </ol>
      )}
      {findingId && (
        <div className="rounded-md border border-dashed px-3 py-2">
          <div className="mb-1 text-xs font-medium text-muted-foreground">概览 / 其它证据截图</div>
          <EvidenceStrip
            findingId={findingId}
            stepIndex={0}
            items={byStep.get(0) ?? []}
            onZoom={setLightbox}
            onChanged={changed}
          />
        </div>
      )}
      {lightbox && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/80 p-6"
          onClick={() => setLightbox(null)}
        >
          {/* eslint-disable-next-line @next/next/no-img-element */}
          <img src={lightbox} alt="evidence" className="max-h-full max-w-full rounded-md object-contain shadow-2xl" />
          <button
            type="button"
            aria-label="关闭"
            className="absolute top-4 right-4 rounded-full bg-background/90 p-2 shadow"
            onClick={() => setLightbox(null)}
          >
            <XIcon className="size-5" />
          </button>
        </div>
      )}
      {packet && (
        <PacketShotModal
          exchangeId={packet.id}
          findingId={findingId}
          stepIndex={packet.step}
          onEvidenceSaved={onEvidenceSaved}
          onClose={() => setPacket(null)}
        />
      )}
    </div>
  );
}
