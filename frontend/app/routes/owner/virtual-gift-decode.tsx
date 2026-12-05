import * as React from "react"
import { useMutation, useQuery } from "@tanstack/react-query"
import {
  CopyIcon,
  FileSearch2Icon,
  Loader2Icon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  UploadCloudIcon,
  XIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Input } from "~/components/ui/input"
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from "~/components/ui/field"
import { ApiError } from "~/lib/api"
import {
  giftAuditApi,
  type GiftDecodeCapabilities,
  type GiftDecodedView,
  type GiftFeatureHit,
  type GiftFreqHit,
  type GiftPRNUHit,
  type GiftRegionalHit,
  type GiftVideoHit,
} from "~/lib/api/mall"
import { cn } from "~/lib/utils"

/**
 * 虚拟礼物 · 水印解析
 *
 * 用于运营 / 安全侧：拿到一份疑似泄漏的素材文件，把它丢进这个页面就能反查：
 *   - 谁下载的（uid + username 快照）
 *   - 哪一笔订单（order_code / order_id）
 *   - 走的是哪条链路（单文件直链 = job_id 0；批量加密包 = 具体 job_id）
 *   - 时间戳 + nonce（同一用户同一文件多次下载用 nonce 区分）
 *
 * 前端只切片末尾 64 KiB 即可，避免上传整个大文件。后端从 trailer 还原 payload。
 */

const TAIL_BYTES = 64 * 1024
// 与后端 decodeMaxImageBytes / decodeMaxVideoBytes 保持一致
const FULL_IMAGE_MAX = 25 * 1024 * 1024
const FULL_VIDEO_MAX = 200 * 1024 * 1024

export default function VirtualGiftDecodePage() {
  const [file, setFile] = React.useState<File | null>(null)
  const [sha256, setSha256] = React.useState("")
  const [result, setResult] = React.useState<GiftDecodedView | null>(null)
  const [dragOver, setDragOver] = React.useState(false)
  const inputRef = React.useRef<HTMLInputElement>(null)

  // 服务端能力探测：ffmpeg 是否可用决定视频签名校验是否启用。
  // 5 分钟内只查一次（管理后台单页应用，刷新或重进页面会刷新）。
  const capabilities = useQuery({
    queryKey: ["virtual-gift", "decode", "capabilities"],
    queryFn: giftAuditApi.capabilities,
    staleTime: 5 * 60_000,
    gcTime: 30 * 60_000,
  })
  const videoEnabled = capabilities.data?.video_backend_available ?? false

  const decodeMut = useMutation({
    mutationFn: async () => {
      if (!file) throw new Error("请先选择文件")
      const isImg = isImageFile(file)
      const isVid = isVideoFile(file)
      // 视频且 ≤ 200 MB 且服务端 ffmpeg 可用 → 整段上传跑 trailer + 视频签名
      if (isVid && file.size <= FULL_VIDEO_MAX && videoEnabled) {
        return giftAuditApi.decode({ video: file, sha256: sha256 || undefined })
      }
      // 图片且 ≤ 25 MB → 整张上传跑 trailer + 频域水印
      if (isImg && file.size <= FULL_IMAGE_MAX) {
        return giftAuditApi.decode({ image: file, sha256: sha256 || undefined })
      }
      // 否则只切尾部 64KB 跑 trailer
      const tail =
        file.size > TAIL_BYTES ? file.slice(file.size - TAIL_BYTES) : file
      return giftAuditApi.decode({ tail, sha256: sha256 || undefined })
    },
    onSuccess: (data) => {
      setResult(data)
      if (data.found) toast.success("水印解析成功")
      else toast.warning(data.note || "未找到水印")
    },
    onError: (err) => {
      toast.error(err instanceof ApiError ? err.message : "解析失败")
    },
  })

  const decodePayloadOnlyMut = useMutation({
    mutationFn: async (payloadJson: string) => {
      const empty = new Blob([new Uint8Array(0)])
      return giftAuditApi.decode({ tail: empty, payloadJson })
    },
    onSuccess: (data) => {
      setResult(data)
      toast.success("已根据 payload 反查")
    },
    onError: (err) => {
      toast.error(err instanceof ApiError ? err.message : "解析失败")
    },
  })

  const onPick = (f: File | undefined | null) => {
    if (!f) return
    setFile(f)
    setResult(null)
  }

  return (
    <div className="mx-auto flex max-w-4xl flex-col gap-6 p-6">
      <header className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h1 className="flex items-center gap-2 text-2xl font-semibold tracking-tight">
            <FileSearch2Icon className="size-5 text-emerald-600" />
            虚拟礼物 · 水印解析
          </h1>
          <p className="mt-1 max-w-2xl text-sm text-muted-foreground">
            把一份疑似泄漏的素材文件拖进来，系统从文件末尾的 trailer 中还原出溯源
            payload，并联表查出当时下载的用户 / 订单 / 任务。前端只上传末尾 64 KiB，
            不会上传完整文件内容。
          </p>
        </div>
      </header>

      {capabilities.data && (
        <CapabilityBanner caps={capabilities.data} />
      )}

      <Card className="flex flex-col gap-5 p-6">
        <FieldGroup>
          <Field>
            <FieldLabel>选择待解析文件</FieldLabel>
            <div
              onClick={() => inputRef.current?.click()}
              onDragOver={(e) => {
                e.preventDefault()
                setDragOver(true)
              }}
              onDragLeave={() => setDragOver(false)}
              onDrop={(e) => {
                e.preventDefault()
                setDragOver(false)
                onPick(e.dataTransfer.files?.[0])
              }}
              className={cn(
                "flex cursor-pointer flex-col items-center justify-center gap-2 rounded-lg border border-dashed bg-muted/30 px-4 py-8 text-sm transition-colors",
                dragOver && "border-primary bg-primary/5",
              )}
            >
              <UploadCloudIcon className="size-6 text-muted-foreground" />
              <div className="text-center">
                <span className="font-medium">点击或拖拽选择</span>
                <span className="text-muted-foreground">
                  {" "}
                  · 仅会上传末尾 64 KiB
                </span>
              </div>
              <input
                ref={inputRef}
                type="file"
                className="hidden"
                onChange={(e) => {
                  onPick(e.target.files?.[0])
                  e.target.value = ""
                }}
              />
            </div>
            {file && (
              <div className="flex items-center justify-between rounded-md border bg-card px-3 py-2 text-xs">
                <div className="min-w-0">
                  <div className="truncate font-medium">{file.name}</div>
                  <div className="text-muted-foreground tabular-nums">
                    {humanSize(file.size)}
                    {(() => {
                      const isImg = isImageFile(file)
                      const isVid = isVideoFile(file)
                      if (isVid && file.size <= FULL_VIDEO_MAX && videoEnabled) {
                        return (
                          <span className="ml-2 text-emerald-700 dark:text-emerald-300">
                            · 整段上传（启用视频 pHash 签名校验 + 尾部 trailer）
                          </span>
                        )
                      }
                      if (isVid && !videoEnabled) {
                        return (
                          <span className="ml-2 text-amber-700 dark:text-amber-300">
                            · 服务端缺 ffmpeg，仅做尾部 trailer 校验
                          </span>
                        )
                      }
                      if (isImg && file.size <= FULL_IMAGE_MAX) {
                        return (
                          <span className="ml-2 text-emerald-700 dark:text-emerald-300">
                            · 整图上传（启用频域水印校验 + 尾部 trailer）
                          </span>
                        )
                      }
                      if (file.size > TAIL_BYTES) {
                        return (
                          <span className="ml-2">
                            · 实际上传 {humanSize(TAIL_BYTES)}（仅末尾 trailer 校验）
                          </span>
                        )
                      }
                      return null
                    })()}
                  </div>
                </div>
                <Button
                  size="icon-sm"
                  variant="ghost"
                  onClick={() => {
                    setFile(null)
                    setResult(null)
                  }}
                  aria-label="移除"
                >
                  <XIcon />
                </Button>
              </div>
            )}
          </Field>

          <Field>
            <FieldLabel>水印产物 sha256（可选）</FieldLabel>
            <Input
              value={sha256}
              onChange={(e) => setSha256(e.target.value.trim())}
              placeholder="64 字符 hex；提供则会反查 virtual_gift_files 表"
              className="font-mono text-xs"
            />
            <FieldDescription>
              拿到泄漏文件先 sha256sum 一下；填入这里可在审计表中精确反查记录次数。
            </FieldDescription>
          </Field>
        </FieldGroup>

        <div className="flex flex-wrap items-center justify-end gap-2">
          <Button
            variant="outline"
            disabled={decodeMut.isPending}
            onClick={() => {
              const txt = window.prompt(
                "粘贴 payload JSON（用于在没有原文件时直接联表反查）",
                "",
              )
              if (!txt) return
              decodePayloadOnlyMut.mutate(txt)
            }}
          >
            从 JSON 解析
          </Button>
          <Button
            disabled={!file || decodeMut.isPending}
            onClick={() => decodeMut.mutate()}
          >
            {decodeMut.isPending ? (
              <>
                <Loader2Icon className="size-4 animate-spin" />
                解析中…
              </>
            ) : (
              "解析水印"
            )}
          </Button>
        </div>
      </Card>

      {result && <ResultCard view={result} />}

      <Card className="flex items-start gap-3 rounded-2xl bg-amber-50/50 p-4 text-sm text-amber-900 ring-1 ring-amber-300/30 dark:bg-amber-950/30 dark:text-amber-100">
        <ShieldAlertIcon className="size-4 shrink-0 translate-y-0.5" />
        <div className="space-y-1">
          <div className="font-medium">说明</div>
          <ul className="list-disc space-y-1 pl-5 text-xs leading-relaxed">
            <li>
              所有"虚拟礼物"附件下载链路都会嵌入水印；图片 / 视频类附件还会再叠加一层频域类水印。
            </li>
            <li>
              <span className="font-medium">尾部 trailer（所有格式可用）</span>
              ：v2 自带 HMAC-SHA256 签名，篡改 uid / 订单号 / 时间戳后会立即"签名失效"；v1 历史水印无签名，仅可识别。
            </li>
            <li>
              <span className="font-medium">频域盲水印（PNG / JPEG）</span>
              ：写在像素 DCT 系数里，剪裁 / 重存 / 截屏 / 转码后大概率仍能解出；与 trailer 互为冗余。
            </li>
            <li>
              <span className="font-medium">局部 4×4 区域 pHash（图片专属）</span>
              ：每张图下载时落 16 个区域指纹，鉴定时按格匹配 — 处理「截图截一半 / 拼接别人内容 / 加水印涂抹」攻击。匹配率 ≥ 25% 即识别用户，匹配格的位置同时画出"伪造区域热力图"。
            </li>
            <li>
              <span className="font-medium">视频 pHash 签名（MP4 / MOV / MKV / WebM …）</span>
              ：服务端在下载时用 ffmpeg 抽 5 帧、按 32×32 DCT 算 64-bit pHash 拼成签名落 audit；
              不修改用户拿到的视频字节、不丢音轨、无重编码耗时；鉴定时同样抽帧做汉明距离 fuzzy 匹配。
            </li>
            <li>
              即便所有水印都被绕过，仍可通过水印产物的 sha256 在 virtual_gift_files
              审计表反查源头（命中数会显示在结果卡）。
            </li>
            <li>
              服务器 HMAC secret + 频域水印 seed 都自动生成于首次启动，永不通过 API 返回；
              如怀疑泄漏，可由超管分别轮换。
            </li>
          </ul>
        </div>
      </Card>
    </div>
  )
}

function ResultCard({ view }: { view: GiftDecodedView }) {
  return (
    <Card className="flex flex-col gap-4 p-6">
      <div className="flex flex-wrap items-center gap-2">
        {view.found ? (
          <Badge className="gap-1 bg-emerald-100 text-emerald-900 hover:bg-emerald-100 dark:bg-emerald-500/20 dark:text-emerald-100">
            <ShieldCheckIcon className="size-3.5" />
            已识别水印
          </Badge>
        ) : (
          <Badge variant="outline" className="gap-1 text-muted-foreground">
            <ShieldAlertIcon className="size-3.5" />
            未识别水印
          </Badge>
        )}
        <SignatureBadge view={view} />
        {view.note && (
          <span className="text-xs text-muted-foreground">{view.note}</span>
        )}
      </div>

      {view.payload && (
        <div className="grid grid-cols-2 gap-4 sm:grid-cols-3">
          <KV k="UID" v={String(view.payload.uid)} />
          <KV k="嵌入时用户名" v={view.payload.u || "—"} />
          <KV k="订单号" v={view.payload.oc || "—"} mono />
          <KV k="附件 ID" v={String(view.payload.aid)} />
          <KV k="任务 ID" v={view.payload.jid ? String(view.payload.jid) : "0（单文件）"} />
          <KV k="时间戳" v={formatTime(view.payload.ts)} />
          <KV k="Nonce" v={view.payload.n} mono span={2} />
          <KV k="协议版本" v={`v${view.payload.v}`} />
        </div>
      )}

      {view.user && (
        <div className="rounded-lg border bg-card p-3">
          <div className="mb-2 text-xs font-medium text-muted-foreground">
            当前数据库中的用户
          </div>
          <div className="grid grid-cols-2 gap-3 text-sm sm:grid-cols-4">
            <KV k="用户 ID" v={String(view.user.id)} />
            <KV k="昵称" v={view.user.nickname || "—"} />
          </div>
        </div>
      )}

      {view.order && (
        <div className="rounded-lg border bg-card p-3">
          <div className="mb-2 text-xs font-medium text-muted-foreground">
            关联订单
          </div>
          <div className="grid grid-cols-2 gap-3 text-sm sm:grid-cols-4">
            <KV k="订单 ID" v={String(view.order.id)} />
            <KV k="订单号" v={view.order.code} mono />
            <KV k="状态" v={view.order.status} />
            <KV k="商品 ID" v={String(view.order.product_id)} />
          </div>
        </div>
      )}

      {view.job && (
        <div className="rounded-lg border bg-card p-3">
          <div className="mb-2 text-xs font-medium text-muted-foreground">
            打包任务
          </div>
          <div className="grid grid-cols-2 gap-3 text-sm sm:grid-cols-4">
            <KV k="任务 ID" v={String(view.job.id)} />
            <KV k="状态" v={view.job.state} />
            <KV k="订单号" v={view.job.order_code || "—"} mono />
            <KV k="文件数" v={String(view.job.total_files)} />
          </div>
        </div>
      )}

      {(view.freq_attempted || (view.freq_hits && view.freq_hits.length > 0)) && (
        <FreqSection view={view} />
      )}

      {(view.video_attempted || (view.video_hits && view.video_hits.length > 0)) && (
        <VideoSection view={view} />
      )}

      {(view.regional_attempted || (view.regional_hits && view.regional_hits.length > 0)) && (
        <RegionalSection view={view} />
      )}

      {(view.prnu_attempted || view.prnu_hit) && (
        <PRNUSection hit={view.prnu_hit} />
      )}

      {(view.feature_attempted || (view.feature_hits && view.feature_hits.length > 0)) && (
        <FeatureSection view={view} />
      )}

      {view.hits_by_sha != null && (
        <div className="text-xs text-muted-foreground">
          按 sha256 反查命中{" "}
          <span className="font-medium text-foreground tabular-nums">
            {view.hits_by_sha}
          </span>{" "}
          条 virtual_gift_files 记录。
        </div>
      )}

      {view.payload && (
        <div className="flex items-center justify-end gap-2 border-t pt-3">
          <Button
            size="sm"
            variant="outline"
            onClick={() => {
              const json = JSON.stringify(view.payload, null, 2)
              void navigator.clipboard.writeText(json)
              toast.success("payload JSON 已复制")
            }}
          >
            <CopyIcon className="size-3.5" />
            复制 payload JSON
          </Button>
        </div>
      )}
    </Card>
  )
}

/**
 * CapabilityBanner 把后端解析能力按三类后端依赖（ffmpeg / fpcalc / OpenCV）展开成
 * 一张状态卡：每行一个绿/灰徽标 + 安装提示，缺哪条就明确告诉运营怎么补。
 */
function CapabilityBanner({ caps }: { caps: GiftDecodeCapabilities }) {
  const allOK =
    caps.video_backend_available &&
    caps.audio_backend_available &&
    caps.align_backend_available &&
    caps.feature_backend_available
  return (
    <Card
      className={cn(
        "rounded-xl p-3 text-xs ring-1",
        allOK
          ? "border-emerald-300/40 bg-emerald-50/40 text-emerald-900 ring-emerald-300/30 dark:border-emerald-500/30 dark:bg-emerald-950/20 dark:text-emerald-100"
          : "border-amber-300/40 bg-amber-50/60 text-amber-900 ring-amber-300/30 dark:border-amber-500/30 dark:bg-amber-950/30 dark:text-amber-100",
      )}
    >
      <div className="mb-2 flex items-center gap-2 font-medium">
        {allOK ? (
          <ShieldCheckIcon className="size-4" />
        ) : (
          <ShieldAlertIcon className="size-4" />
        )}
        <span>解析能力</span>
        <span className="ml-auto text-muted-foreground">
          {[
            caps.video_backend_available && "video",
            caps.audio_backend_available && "audio",
            caps.align_backend_available && "align",
            caps.feature_backend_available && "orb",
          ]
            .filter(Boolean)
            .join(" · ") || "仅 trailer + 频域水印 + 局部 pHash + PRNU"}
        </span>
      </div>
      <ul className="space-y-1 leading-relaxed">
        <CapRow
          ok={caps.video_backend_available}
          name="ffmpeg / ffprobe"
          desc="视频 pHash 抽帧匹配（24 帧 + 3×3 空间分块 + 滑窗 LCS）"
          install="Linux apt install ffmpeg · macOS brew install ffmpeg · Windows winget install ffmpeg"
        />
        <CapRow
          ok={caps.audio_backend_available}
          name="fpcalc / Chromaprint"
          desc="音频指纹（视频转码/调色后仍能命中的第二路）"
          install="Linux apt install libchromaprint-tools · macOS brew install chromaprint · Windows scoop install chromaprint"
        />
        <CapRow
          ok={caps.align_backend_available}
          name="OpenCV (gocv) · 几何对齐"
          desc="ORB+RANSAC 几何对齐（旋转 / 仿射 / 透视上传原图后可恢复）"
          install="后端构建时加 -tags gocv 并安装 OpenCV 4.x"
        />
        <CapRow
          ok={caps.feature_backend_available}
          name="OpenCV (gocv) · 特征点签名"
          desc="ORB 描述子 fuzzy 匹配——独立于水印的'指纹型'反查，强抗几何变形"
          install="同上：后端构建时 -tags gocv"
        />
      </ul>
    </Card>
  )
}

function CapRow({
  ok,
  name,
  desc,
  install,
}: {
  ok: boolean
  name: string
  desc: string
  install: string
}) {
  return (
    <li className="flex items-start gap-2">
      <span
        className={cn(
          "mt-0.5 inline-flex size-1.5 shrink-0 rounded-full",
          ok ? "bg-emerald-500" : "bg-amber-500",
        )}
        aria-hidden
      />
      <div className="min-w-0 flex-1">
        <div className="flex items-baseline gap-2">
          <code className="text-foreground/90">{name}</code>
          <span className={ok ? "text-emerald-700 dark:text-emerald-300" : "text-amber-700 dark:text-amber-300"}>
            {ok ? "已就绪" : "未安装"}
          </span>
        </div>
        <div className="text-muted-foreground">{desc}</div>
        {!ok && <div className="mt-0.5 text-[11px] text-muted-foreground">{install}</div>}
      </div>
    </li>
  )
}

/**
 * SignatureBadge 用三态展示水印 HMAC 签名校验结果：
 *
 *   - 有效（v2 + 验签通过）：绿色 ✅，证明文件未被篡改
 *   - 失效（v2 但 mac 对不上）：红色 ⚠，可能被改 uid/oc 嫁祸或服务器密钥已轮换
 *   - 不可用（v1 或无水印）：灰色，仅作信息提示，不能判定篡改
 */
function SignatureBadge({ view }: { view: GiftDecodedView }) {
  if (!view.found) return null
  if (view.signature_present && view.signature_valid) {
    return (
      <Badge className="gap-1 bg-emerald-100 text-emerald-900 hover:bg-emerald-100 dark:bg-emerald-500/20 dark:text-emerald-100">
        <ShieldCheckIcon className="size-3.5" />
        签名有效
      </Badge>
    )
  }
  if (view.signature_present && !view.signature_valid) {
    return (
      <Badge
        variant="destructive"
        className="gap-1"
        title="HMAC 签名校验失败：可能被篡改/伪造，或服务器密钥已轮换"
      >
        <ShieldAlertIcon className="size-3.5" />
        签名失效 · 疑似被篡改
      </Badge>
    )
  }
  // v1 或无签名字段
  return (
    <Badge
      variant="outline"
      className="gap-1 text-muted-foreground"
      title="该水印为旧格式（无 HMAC 签名），无法判定是否被篡改"
    >
      <ShieldAlertIcon className="size-3.5" />
      无签名 (v1)
    </Badge>
  )
}

/**
 * FreqSection 展示频域盲水印解码结果。
 *
 *   - 命中 ≥1 条：绿色卡片列出所有 audit + 当时下载者
 *   - 上传了图片但 0 命中：黄色提示「图片中未检测到频域水印」
 */
function FreqSection({ view }: { view: GiftDecodedView }) {
  const hits = view.freq_hits ?? []
  if (hits.length === 0) {
    return (
      <div className="rounded-lg border border-amber-300/40 bg-amber-50/60 p-3 text-xs text-amber-900 dark:border-amber-500/30 dark:bg-amber-950/30 dark:text-amber-100">
        已尝试频域盲水印解码，但未在该图片中检测到水印——可能是非"虚拟礼物"图片，或被严重再压缩 / 几何变换破坏。
      </div>
    )
  }
  return (
    <div className="rounded-lg border bg-card p-3">
      <div className="mb-2 flex items-center gap-2">
        <Badge className="gap-1 bg-emerald-100 text-emerald-900 hover:bg-emerald-100 dark:bg-emerald-500/20 dark:text-emerald-100">
          <ShieldCheckIcon className="size-3.5" />
          频域水印命中
        </Badge>
        <span className="text-xs text-muted-foreground">
          剪裁 / 转码 / 重存后仍可恢复，与文件末尾 trailer 互为冗余
        </span>
      </div>
      <div className="flex flex-col gap-3">
        {hits.map((h) => (
          <FreqHitRow key={h.audit_id} hit={h} />
        ))}
      </div>
    </div>
  )
}

function FreqHitRow({ hit }: { hit: GiftFreqHit }) {
  return (
    <div className="grid grid-cols-2 gap-3 rounded-md border bg-muted/30 p-3 text-sm sm:grid-cols-3">
      <KV k="Audit ID" v={hit.audit_id} mono span={2} />
      <KV k="Provider" v={hit.provider} />
      <KV k="UID" v={String(hit.user_id)} />
      <KV k="用户名" v={hit.username || "—"} />
      <KV k="文件 ID" v={String(hit.file_id)} />
      <KV k="场景" v={hit.scene_code} />
      <KV k="访问 IP" v={hit.access_ip || "—"} />
      <KV k="时间" v={formatTime(hit.at)} />
      {hit.extra && Object.keys(hit.extra).length > 0 && (
        <div className="col-span-full">
          <span className="text-[11px] uppercase tracking-wide text-muted-foreground">
            Extra
          </span>
          <pre className="mt-1 overflow-x-auto rounded bg-background p-2 font-mono text-[11px]">
            {JSON.stringify(hit.extra, null, 2)}
          </pre>
        </div>
      )}
    </div>
  )
}

/**
 * VideoSection 展示视频 pHash 签名 fuzzy 匹配命中。
 *
 *   - 命中 ≥1 条：列出每条命中含匹配率（matched/total），按匹配率降序
 *   - 上传了视频但 0 命中：橙色提示（剪辑过深 / 非虚拟礼物视频）
 */
function VideoSection({ view }: { view: GiftDecodedView }) {
  const hits = view.video_hits ?? []
  if (hits.length === 0) {
    return (
      <div className="rounded-lg border border-amber-300/40 bg-amber-50/60 p-3 text-xs text-amber-900 dark:border-amber-500/30 dark:bg-amber-950/30 dark:text-amber-100">
        已尝试视频 pHash 签名匹配，但未命中——可能是剪辑过深 / 非"虚拟礼物"视频，
        或服务端未安装 ffmpeg。
      </div>
    )
  }
  return (
    <div className="rounded-lg border bg-card p-3">
      <div className="mb-2 flex items-center gap-2">
        <Badge className="gap-1 bg-emerald-100 text-emerald-900 hover:bg-emerald-100 dark:bg-emerald-500/20 dark:text-emerald-100">
          <ShieldCheckIcon className="size-3.5" />
          视频签名命中
        </Badge>
        <span className="text-xs text-muted-foreground">
          基于 32×32 DCT pHash 抽帧匹配；剪辑、转码、改码率/分辨率后仍能恢复
        </span>
      </div>
      <div className="flex flex-col gap-3">
        {hits.map((h) => (
          <VideoHitRow key={h.audit_id} hit={h} />
        ))}
      </div>
    </div>
  )
}

function VideoHitRow({ hit }: { hit: GiftVideoHit }) {
  // 综合分数 = max(video, audio)，决定最终置信度色
  const overall = Math.max(hit.match_pct, hit.audio_match_pct ?? -1)
  const conf =
    overall >= 80
      ? { label: "高置信度", cls: "bg-emerald-500" }
      : overall >= 65
        ? { label: "中等置信度", cls: "bg-amber-500" }
        : { label: "低置信度", cls: "bg-rose-500" }
  return (
    <div className="grid grid-cols-2 gap-3 rounded-md border bg-muted/30 p-3 text-sm sm:grid-cols-3">
      <div className="col-span-full flex flex-wrap items-center gap-2">
        <span
          className={cn(
            "inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium text-white",
            conf.cls,
          )}
        >
          {overall}% · {conf.label}
        </span>
        {hit.match_source === "both" && (
          <span className="rounded-full border border-emerald-300 px-1.5 py-0.5 text-[10px] text-emerald-700 dark:border-emerald-500/40 dark:text-emerald-300">
            视频 + 音频 双路命中
          </span>
        )}
        {hit.match_source === "audio" && (
          <span className="rounded-full border border-sky-300 px-1.5 py-0.5 text-[10px] text-sky-700 dark:border-sky-500/40 dark:text-sky-300">
            仅音频命中
          </span>
        )}
        {hit.match_source === "video" && (
          <span className="rounded-full border border-indigo-300 px-1.5 py-0.5 text-[10px] text-indigo-700 dark:border-indigo-500/40 dark:text-indigo-300">
            仅视频命中
          </span>
        )}
        <span className="text-[11px] text-muted-foreground tabular-nums">
          视频 {hit.matched_frames}/{hit.total_frames} 帧
          {hit.audio_match_pct != null && hit.audio_match_pct >= 0 && (
            <> · 音频 {hit.audio_match_pct}%</>
          )}
        </span>
      </div>
      <KV k="Audit ID" v={hit.audit_id} mono span={2} />
      <KV k="UID" v={String(hit.user_id)} />
      <KV k="用户名" v={hit.username || "—"} />
      <KV k="文件 ID" v={String(hit.file_id)} />
      <KV k="访问 IP" v={hit.access_ip || "—"} />
      <KV k="时间" v={formatTime(hit.at)} />
      {hit.extra && Object.keys(hit.extra).length > 0 && (
        <div className="col-span-full">
          <span className="text-[11px] uppercase tracking-wide text-muted-foreground">
            Extra
          </span>
          <pre className="mt-1 overflow-x-auto rounded bg-background p-2 font-mono text-[11px]">
            {JSON.stringify(hit.extra, null, 2)}
          </pre>
        </div>
      )}
    </div>
  )
}

/**
 * RegionalSection 展示图像 4×4 区域 pHash 命中 + "拼接热力图"。
 *
 * 对每条命中：
 *   - 顶部徽标：识别到的用户 + 匹配率 + 旋转校正角度
 *   - 网格热力图：绿格 = 匹配（来自原图），红格 = 不匹配（疑似拼接进来的内容）
 *   - 警告徽标：matched ∈ [25%, 80%] 标"⚠ 可疑拼接 / 部分截图"
 */
function RegionalSection({ view }: { view: GiftDecodedView }) {
  const hits = view.regional_hits ?? []
  if (hits.length === 0) {
    return (
      <div className="rounded-lg border border-amber-300/40 bg-amber-50/60 p-3 text-xs text-amber-900 dark:border-amber-500/30 dark:bg-amber-950/30 dark:text-amber-100">
        已尝试图像 4×4 区域指纹匹配，但未命中——保留区域过小（&lt; 25% 面积）或图片过小。
      </div>
    )
  }
  return (
    <div className="rounded-lg border bg-card p-3">
      <div className="mb-2 flex items-center gap-2">
        <Badge className="gap-1 bg-emerald-100 text-emerald-900 hover:bg-emerald-100 dark:bg-emerald-500/20 dark:text-emerald-100">
          <ShieldCheckIcon className="size-3.5" />
          局部指纹命中
        </Badge>
        <span className="text-xs text-muted-foreground">
          基于 4×4 区域 DCT pHash；处理截图 / 拼接 / 局部重组——保留 25% 真区域即可识别用户
        </span>
      </div>
      <div className="flex flex-col gap-3">
        {hits.map((h) => (
          <RegionalHitRow key={h.audit_id} hit={h} />
        ))}
      </div>
    </div>
  )
}

function RegionalHitRow({ hit }: { hit: GiftRegionalHit }) {
  return (
    <div className="grid grid-cols-2 gap-3 rounded-md border bg-muted/30 p-3 text-sm sm:grid-cols-3">
      <div className="col-span-full flex flex-wrap items-center gap-2">
        <span
          className={cn(
            "inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium text-white",
            hit.match_pct >= 80
              ? "bg-emerald-500"
              : hit.match_pct >= 50
                ? "bg-amber-500"
                : "bg-rose-500",
          )}
        >
          {hit.match_pct}% · {hit.matched}/{hit.total} 格匹配
        </span>
        {hit.suspected_splice && (
          <span className="rounded-full border border-rose-300 px-1.5 py-0.5 text-[10px] text-rose-700 dark:border-rose-500/40 dark:text-rose-300">
            ⚠ 可疑拼接 / 部分截图
          </span>
        )}
        {hit.rotation_deg ? (
          <span className="rounded-full border border-sky-300 px-1.5 py-0.5 text-[10px] text-sky-700 dark:border-sky-500/40 dark:text-sky-300">
            校正旋转 {hit.rotation_deg}°
          </span>
        ) : null}
        <span className="text-[11px] text-muted-foreground tabular-nums">
          最小汉明 {hit.hamming_min} · 平均 {hit.hamming_mean.toFixed(1)}
        </span>
      </div>

      {/* 拼接热力图：N×N 网格，绿=原图 / 红=可疑拼接 */}
      <div className="col-span-full">
        <SpliceHeatmap gridN={hit.grid_n} mask={hit.match_mask} />
      </div>

      <KV k="Audit ID" v={hit.audit_id} mono span={2} />
      <KV k="UID" v={String(hit.user_id)} />
      <KV k="用户名" v={hit.username || "—"} />
      <KV k="文件 ID" v={String(hit.file_id)} />
      <KV k="访问 IP" v={hit.access_ip || "—"} />
      <KV k="时间" v={formatTime(hit.at)} />
    </div>
  )
}

/**
 * SpliceHeatmap 把 4×4 区域匹配 mask 渲染为可视化网格：
 *   - 绿格 = 该区域 pHash 与原图一致 → 真实保留区域
 *   - 红格 = 不一致 → 可能被替换 / 拼接 / 加 logo / 涂改
 *
 * 网格按比例近似图片实际位置：左上对应图左上，便于运营对照原图找出篡改区。
 */
function SpliceHeatmap({ gridN, mask }: { gridN: number; mask: boolean[] }) {
  if (!gridN || gridN < 2 || mask.length !== gridN * gridN) return null
  const cells: React.ReactNode[] = []
  for (let r = 0; r < gridN; r++) {
    for (let c = 0; c < gridN; c++) {
      const ok = mask[r * gridN + c]
      cells.push(
        <div
          key={`${r}-${c}`}
          className={cn(
            "aspect-square rounded-sm border text-[10px] font-medium",
            "flex items-center justify-center",
            ok
              ? "border-emerald-400/60 bg-emerald-200/60 text-emerald-900 dark:bg-emerald-500/30 dark:text-emerald-100"
              : "border-rose-400/60 bg-rose-200/60 text-rose-900 dark:bg-rose-500/30 dark:text-rose-100",
          )}
          title={
            ok ? `(${r},${c}) 原图区域` : `(${r},${c}) 不匹配 — 疑似拼接`
          }
        >
          {ok ? "✓" : "×"}
        </div>,
      )
    }
  }
  return (
    <div>
      <div className="mb-1 text-[11px] text-muted-foreground">
        伪造区域热力图：
        <span className="ml-1 text-emerald-700 dark:text-emerald-300">绿 = 原图保留</span>
        <span className="mx-1 text-muted-foreground/60">·</span>
        <span className="text-rose-700 dark:text-rose-300">红 = 疑似拼接 / 篡改</span>
      </div>
      <div
        className="grid w-fit gap-[2px] rounded border bg-background p-1"
        style={{
          gridTemplateColumns: `repeat(${gridN}, minmax(28px, 36px))`,
        }}
      >
        {cells}
      </div>
    </div>
  )
}

/**
 * PRNUSection 展示 PRNU-lite 噪声互相关命中。
 *
 *   - hit 存在：绿徽标 + 相关系数 + 显著性
 *   - hit 为空：橙色提示"互相关未达阈值"
 */
function PRNUSection({ hit }: { hit?: GiftPRNUHit }) {
  if (!hit) {
    return (
      <div className="rounded-lg border border-amber-300/40 bg-amber-50/60 p-3 text-xs text-amber-900 dark:border-amber-500/30 dark:bg-amber-950/30 dark:text-amber-100">
        已尝试 PRNU-lite 噪声互相关，但未达阈值（最高相关 &lt; 0.04）。可能不是虚拟礼物图片，
        或被强烈降噪 / 高斯模糊处理过。
      </div>
    )
  }
  const tone =
    hit.confidence_level === "high"
      ? { label: "高置信度", cls: "bg-emerald-500" }
      : hit.confidence_level === "medium"
        ? { label: "中等置信度", cls: "bg-amber-500" }
        : { label: "低置信度", cls: "bg-rose-500" }
  return (
    <div className="rounded-lg border bg-card p-3">
      <div className="mb-2 flex items-center gap-2">
        <Badge className="gap-1 bg-emerald-100 text-emerald-900 hover:bg-emerald-100 dark:bg-emerald-500/20 dark:text-emerald-100">
          <ShieldCheckIcon className="size-3.5" />
          PRNU 互相关命中
        </Badge>
        <span className="text-xs text-muted-foreground">
          软判决——抗 JPEG 重压 / 模糊 / 加噪比硬判决频域水印更稳
        </span>
      </div>
      <div className="grid grid-cols-2 gap-3 rounded-md border bg-muted/30 p-3 text-sm sm:grid-cols-3">
        <div className="col-span-full flex flex-wrap items-center gap-2">
          <span
            className={cn(
              "inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium text-white",
              tone.cls,
            )}
          >
            r={hit.correlation.toFixed(3)} · {tone.label}
          </span>
          <span className="text-[11px] text-muted-foreground tabular-nums">
            次高差距 {hit.peak_advantage.toFixed(3)}
          </span>
        </div>
        <KV k="Audit ID" v={hit.audit_id} mono span={2} />
        <KV k="UID" v={String(hit.user_id)} />
        <KV k="用户名" v={hit.username || "—"} />
        <KV k="文件 ID" v={String(hit.file_id)} />
        <KV k="访问 IP" v={hit.access_ip || "—"} />
        <KV k="时间" v={formatTime(hit.at)} />
      </div>
    </div>
  )
}

/**
 * FeatureSection 展示 ORB 特征点签名命中（仅 gocv 启用时有结果）。
 *
 *   - hits ≥ 1：绿徽标 + 每条带匹配率
 *   - 空：灰提示「未启用 ORB 后端」或「未命中」
 */
function FeatureSection({ view }: { view: GiftDecodedView }) {
  const hits = view.feature_hits ?? []
  if (hits.length === 0) {
    return (
      <div className="rounded-lg border border-amber-300/40 bg-amber-50/60 p-3 text-xs text-amber-900 dark:border-amber-500/30 dark:bg-amber-950/30 dark:text-amber-100">
        已尝试 ORB 特征点签名匹配，但未命中。如服务端未编译 -tags gocv 则该路径完全跳过。
      </div>
    )
  }
  return (
    <div className="rounded-lg border bg-card p-3">
      <div className="mb-2 flex items-center gap-2">
        <Badge className="gap-1 bg-emerald-100 text-emerald-900 hover:bg-emerald-100 dark:bg-emerald-500/20 dark:text-emerald-100">
          <ShieldCheckIcon className="size-3.5" />
          特征点签名命中
        </Badge>
        <span className="text-xs text-muted-foreground">
          ORB 描述子 fuzzy 匹配；强抗旋转 / 缩放 / 部分仿射变形
        </span>
      </div>
      <div className="flex flex-col gap-3">
        {hits.map((h) => (
          <FeatureHitRow key={h.audit_id} hit={h} />
        ))}
      </div>
    </div>
  )
}

function FeatureHitRow({ hit }: { hit: GiftFeatureHit }) {
  const tone =
    hit.confidence_level === "high"
      ? { cls: "bg-emerald-500" }
      : hit.confidence_level === "medium"
        ? { cls: "bg-amber-500" }
        : { cls: "bg-rose-500" }
  return (
    <div className="grid grid-cols-2 gap-3 rounded-md border bg-muted/30 p-3 text-sm sm:grid-cols-3">
      <div className="col-span-full flex flex-wrap items-center gap-2">
        <span
          className={cn(
            "inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[11px] font-medium text-white",
            tone.cls,
          )}
        >
          {hit.match_pct}% · {hit.confidence_level}
        </span>
        <span className="text-[11px] text-muted-foreground tabular-nums">
          {hit.matched}/{hit.total} 描述子配对
        </span>
      </div>
      <KV k="Audit ID" v={hit.audit_id} mono span={2} />
      <KV k="UID" v={String(hit.user_id)} />
      <KV k="用户名" v={hit.username || "—"} />
      <KV k="文件 ID" v={String(hit.file_id)} />
      <KV k="时间" v={formatTime(hit.at)} />
    </div>
  )
}

function isVideoFile(f: File): boolean {
  if (f.type) {
    const t = f.type.toLowerCase()
    if (t.startsWith("video/")) return true
  }
  const lower = f.name.toLowerCase()
  return /\.(mp4|mov|m4v|mkv|webm|avi|3gp|3gpp|mpeg|mpg|ogv)$/.test(lower)
}

function isImageFile(f: File): boolean {
  if (f.type) {
    const t = f.type.toLowerCase()
    if (t === "image/png" || t === "image/jpeg" || t === "image/jpg") return true
  }
  const lower = f.name.toLowerCase()
  return /\.(png|jpe?g)$/.test(lower)
}

function KV({
  k,
  v,
  mono,
  span,
}: {
  k: string
  v: React.ReactNode
  mono?: boolean
  span?: number
}) {
  return (
    <div className={cn(span === 2 && "col-span-2", "flex flex-col gap-0.5")}>
      <span className="text-[11px] uppercase tracking-wide text-muted-foreground">
        {k}
      </span>
      <span
        className={cn("truncate text-sm", mono && "font-mono text-[12px]")}
        title={typeof v === "string" ? v : undefined}
      >
        {v}
      </span>
    </div>
  )
}

function humanSize(bytes: number): string {
  if (!Number.isFinite(bytes)) return ""
  const u = ["B", "KB", "MB", "GB"]
  let i = 0
  let n = bytes
  while (n >= 1024 && i < u.length - 1) {
    n /= 1024
    i++
  }
  return `${n.toFixed(n >= 10 || i === 0 ? 0 : 1)} ${u[i]}`
}

function formatTime(iso: string): string {
  try {
    const d = new Date(iso)
    if (Number.isNaN(d.getTime())) return iso
    return d.toLocaleString()
  } catch {
    return iso
  }
}
