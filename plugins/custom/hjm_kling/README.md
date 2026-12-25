# 哈吉米可灵 4.5 任务插件

`hjm_kling` 1.0.0 是一个独立的 New API v1 任务插件。只需上传 [plugin.js](plugin.js) 一次。两个型号共用 `POST /v1/videos`，不同的计费单位和输入限制由映射后的上游型号决定。

| [哈吉米在售型号](https://relay.hjm-mb.com/pricing)                      | 输入                 | 秒数          | 清晰度                  | 画幅                            | 上游默认分组报价                  |
| ----------------------------------------------------------------------- | -------------------- | ------------- | ----------------------- | ------------------------------- | --------------------------------- |
| [kling-4.5](https://relay.hjm-mb.com/docs/video.html#kling45)           | 文字、首帧或首尾帧   | 4–45，默认 5  | 480p、1080p，默认 1080p | 16:9、9:16、1:1、4:3、3:4、21:9 | 480p 每秒 ¥0.32，1080p 每秒 ¥0.70 |
| [kling-4.5-clip-xm](https://relay.hjm-mb.com/docs/video.html#kling45xm) | 必须有首帧，尾帧可选 | 3–45，默认 10 | 仅 1080p                | 16:9、9:16                      | 每条 ¥6，时长不影响价格           |

报价核对于 2026-12-25。两款均默认 16:9，每次一条，`prompt` 必填，最多 20,000 个 Unicode 字符。时长只接收整数。只接受可直接下载的公网 HTTPS 图片地址，保留地址中的签名和重复位置。上游负责读取图片。不要提交文件、Base64、音视频、音频开关或 remix。

## 配置与迁移

1. 以超级管理员身份在「任务插件」上传单个 JS 文件。确认标识 `hjm_kling`、版本和启用状态。若上传出现 403，请先核对同一时间的网关和防火墙日志。更新时先保存新版本，核对后再激活。未完成任务仍要使用原版本。
2. 「渠道 → 新建 → 提供商 → 插件」选择「哈吉米 可灵 4.5」（类型 61）。上游填 `https://relay.hjm-mb.com`，填入原始上游密钥，启用后台任务轮询。一个渠道可配置两个型号。仅当上游为兼容此协议的 New API 时，才使用类型 60 的任务扩展并显式绑定此插件。
3. 模型名可直接使用表中两个 ID。若沿用旧公开名，例如 `kling-4.5（线路1）`，在新渠道将其映射为 `kling-4.5-clip-xm`，调用方须提供首帧。先在隔离分组验证，再切换业务分组，移除旧 OpenAI 渠道的同名模型和映射，避免请求随机走错渠道。不要修改原混合渠道的类型或其他模型。旧 [kling-4.5-clip](https://relay.hjm-mb.com/docs/video.html#kling45clip) 已于 12 月 21 日下架，旧任务保留原渠道、凭据和原任务 ID 查单下载。
4. **按客户端使用的公开名称配置售价**。网关按美元配置，不能照抄上游人民币数字。先填按次基础价，再填画质档价。按秒版填 480p、1080p 每秒售价，开启「固定视频价格按时长计费」。XM 填每条售价并关闭该开关。如用表达式，按秒版根据 `u("resolution")` 选择每秒售价并乘 `u("seconds")`，XM 只按 `u("clips")` 计一条。插件不写入任何渠道或价格。
5. 开放前核对下方的隐私限制。停用新单时保留已有任务的插件版本和原渠道直至查询下载结束。可切回此前通过验收的插件版本。

## 请求示例

请求头使用 `Authorization: Bearer <本站令牌>`、`Content-Type: application/json`。每次新任务生成一个唯一的 `Idempotency-Key` 请求头并保存，最长 200 个字符。未提供此键时，当前网关不会为该独立插件自动防重。以下示例的图片需换成可用的公网原图直链。

按秒版的两张图片依次是首帧和尾帧。仅保留第一张即为首帧模式，纯文字生成请省略图片字段。

```json
{
  "model": "kling-4.5",
  "prompt": "沿湖岸缓慢平移，最后停在码头。",
  "resolution": "480p",
  "seconds": 5,
  "aspect_ratio": "16:9",
  "images": ["https://media.example/start.jpg", "https://media.example/end.jpg"]
}
```

XM 默认 10 秒。只用首帧时省略 `last_frame`。

```json
{
  "model": "kling-4.5-clip-xm",
  "prompt": "从一朵花的特写缓慢拉远，露出整片花园。",
  "aspect_ratio": "9:16",
  "first_frame": "https://media.example/start.jpg",
  "last_frame": "https://media.example/end.jpg"
}
```

两款也可用下列 `references` 替换上述图片字段。三种输入形式只能选一种。插件将有序 `images` 转成首尾帧角色，按秒版的具名字段也转成角色。XM 的具名字段原样发送。角色错误、只给尾帧、超过两张、混用格式或不支持的字段会拒绝提交。

```json
{
  "references": [
    { "type": "image", "role": "first_frame", "source": "https://media.example/start.jpg" },
    { "type": "image", "role": "last_frame", "source": "https://media.example/end.jpg" }
  ]
}
```

## 查单、下载和隐私

- 网络中断时用原令牌和原幂等键查 `GET /v1/video/submissions/lookup`。若未查到或标记待核对，保留请求 ID 核查，切勿换键重复创建。
- 使用有剩余额度的有效令牌调用 `GET /v1/videos/{id}`。建议每 10–15 秒查询一次，异常时延长间隔。出现 `metadata.reconciliation_required=true` 时核对原任务。失败时网关按原任务退款。
- 完成后用同一令牌访问 `GET /v1/videos/{id}/content`。根据实际响应的 Content-Type 保存 MP4 或 WebM。下载失败只重试下载。
- 对外开放前请确认网关包含[哈吉米视频回执保护](../../../docs/channel-endpoint-support.md#哈吉米视频回执保护)。旧版网关（如 `aea3cfc00`）需升级宿主才能保护旧版查单、任务历史、提交错误、用户日志和下载响应。单独上传 JS 无法更新这些接口。
