# 哈吉米 Seedance 2.5 C19 任务插件

版本 `1.0.0`，标识 `hjm_c19`，仅处理 `seedance2.5-C19` 的 `openai_video` 请求。[供应商接口文档](https://relay.hjm-mb.com/docs/video.html#seedance25-c19)

## 安装与定价

1. 在「任务插件」上传同目录的 [plugin.js](plugin.js)，核对标识、版本和启用状态。单文件安装，无需重建镜像。更新时保留插件标识、递增版本并激活。旧任务下载完成前保留原版本、渠道和账号。
2. 使用「任务插件」渠道（类型 61），选择「哈吉米 Seedance 2.5 C19」。上游地址填 `https://relay.hjm-mb.com`，密钥填原始值，启用后台任务轮询。通过兼容的 New API 上游中转时，可选类型 60，并在任务扩展中显式绑定此插件。
3. 选择 `seedance2.5-C19`，若使用别名，将其映射到该精确型号。确保同一个公开模型不会分流到普通 OpenAI 或 Sora 渠道，这两种通用渠道会丢失 C19 的 `references`。
4. 在公开模型名下配置基础单价和 480p、720p、1080p 三档**每秒售价**，开启「固定视频价格按时长计费」。使用表达式定价时，根据 `u("resolution")` 选择每秒价格并乘 `u("seconds")`，表达式结果为美元。`u("clips")` 恒为 1。插件不写入任何售价，不把上游人民币报价直接当作美元。
5. 先核对分组、售价及当前网关的数据保护范围，再决定是否开放。上游回执中的时长、费用和画质不会改写原请求计费。明确失败时由网关按原单退款。

## 创建视频

向网关的 `POST /v1/videos` 提交 JSON，使用网关令牌鉴权。每次新生成前创建并保存唯一的 `Idempotency-Key` 请求头，最多 200 个字符。当前网关不会为此独立插件自动生成或回显该键。无键重试可能再次创建和扣费。

示例里的三个地址都要换成有权使用的公网 HTTPS 原文件直链。

```json
{
  "model": "seedance2.5-C19",
  "prompt": "镜头从湖面缓缓移向岸边，跟随参考视频的运动节奏。",
  "seconds": 6,
  "resolution": "720p",
  "aspect_ratio": "16:9",
  "n": 1,
  "references": [
    { "type": "image", "role": "reference", "source": "https://media.example/lake.jpg" },
    { "type": "video", "role": "reference", "source": "https://media.example/motion.mp4" },
    { "type": "audio", "role": "reference", "source": "https://media.example/waves.mp3" }
  ]
}
```

- `prompt` 必填，最多 7000 个 Unicode 字符。每次生成一条，默认 5 秒、720p、16:9。时长为 4–30 的整数，含参考视频时须显式指定 6–30 秒。支持 16:9、9:16、1:1、4:3、3:4、21:9。
- 文生视频可省略 `references` 或传空数组。最多 30 张图片、10 段视频、10 段音频，**合计不超过 30 项**。保留顺序、重复位置及完整签名参数。链接应能直接下载，插件不代传文件、不验证远端可读性。
- 兼容分开的图片、视频、音频 URL 数组 `images`、`videos`、`audios`，也可分别用 `reference_images`、`reference_videos`、`reference_audios`。每类只用一个字段。插件按图、视频、音频顺序合并，保留各自顺序。需要交错排列时使用 `references`，不要同时传分组数组。
- 不支持首尾帧、`native_face`、`quality`、`fps`、本地路径、Data URL、multipart 或 remix。冲突、超限和不支持的字段会被拒绝。

## 查单、下载与隐私

- 仅提交一次。若创建时断线，用原令牌和原幂等键调用 `GET /v1/video/submissions/lookup` 找回网关任务号。结果未确认时先查原单，勿换键重发。
- 用有效且仍有可用额度的原令牌请求 `GET /v1/videos/{id}`。见到 `metadata.reconciliation_required=true` 时保留任务号核对。完成后用同一令牌从 `GET /v1/videos/{id}/content` 下载。下载失败只重试下载。
- 对外开放前请确认网关包含[哈吉米视频回执保护](../../../docs/channel-endpoint-support.md#哈吉米视频回执保护)。旧版网关（如 `aea3cfc00`）需升级宿主才能保护旧版查单、任务历史、提交错误、用户日志和下载响应。单独上传 JS 无法更新这些接口。
