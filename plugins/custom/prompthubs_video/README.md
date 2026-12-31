# 卡藏视频插件 v1.2.0

独立上传的 New API 任务插件，标识为 `prompthubs_video`。同一个插件支持以下五款模型。升级不会自动新增渠道、修改售价或调整画布。

| 上游模型 ID 与文档                                                                              | 输出秒数（默认值） | 可以选择的分辨率      | 计费配置                           |
| ----------------------------------------------------------------------------------------------- | ------------------ | --------------------- | ---------------------------------- |
| [S-2.0-官转](https://console.prompt-hubs.com/docs/model/S-2.0-%E5%AE%98%E8%BD%AC)               | 4–15（5）          | 480p、720p、1080p、4k | 六档，1080p 和 4k 区分有无参考视频 |
| [S-2.0-Fast](https://console.prompt-hubs.com/docs/model/S-2.0-Fast)                             | 4–15（5）          | 480p、720p            | 两档，参考视频不加价               |
| [S-2.0-Mini](https://console.prompt-hubs.com/docs/model/S-2.0-Mini)                             | 4–15（5）          | 480p、720p            | 两档，参考视频不加价               |
| [S-2.5-官转](https://console.prompt-hubs.com/docs/model/S-2.5-%E5%AE%98%E8%BD%AC)               | 4–30（5）          | 480p、720p、1080p、4k | 六档，支持样片升级                 |
| [muse-video-2-稳定](https://console.prompt-hubs.com/docs/model/muse-video-2-%E7%A8%B3%E5%AE%9A) | 4–30（10）         | 720p                  | 保持原有固定视频按时长计费         |

## 安装和热更新

1. 先更新网关到包含本次 S-2.0 计费与结果保护的版本。只在旧网关上传 v1.2.0 能加载插件，缺少对应保护时 S-2.0 会拒绝提交。S-2.5 仍要求 v1.1.0 引入的网关能力。
2. 在「任务插件」上传 [plugin.js](plugin.js)，检查标识和版本后激活并启用。原有用户沿用同一标识，保留旧版本供历史任务使用。
3. 使用「任务插件」渠道（类型 61），选择「卡藏视频」。地址填 `https://newapi.prompt-hubs.com`，密钥填卡藏 API 密钥，开启后台任务轮询。建议先用测试分组。
4. 按需添加表中准确的模型 ID。隐藏上游名称时，在模型列表填公开别名，例如 `s20-fast`，在映射右侧填 `S-2.0-Fast`。同一分组内避免其他渠道同时使用该别名。
5. 三款 S-2.0 需要分别配置售价。已配置好的 S-2.5 可保留原设置。Muse 2 继续按公开名配置按次基础价和 720p 秒价，开启「固定视频价格按时长计费」。确认各档的金额和分组倍率后再开放。
6. 新任务的后台查询和托管下载沿用提交时的上游连接，编辑渠道后请保留原账号的有效访问权限。旧版无连接快照的任务须能核对原提交记录和当前连接。切换供应商前先确认历史任务均已取回。网关会核对查单回执中的任务号，收到缺号或错号的 New API 包装回执时保留原状态，等待下次查询。
7. 回退前先停止接收目标旧版本不支持的模型新单，待在途任务完成后再回切，保留历史任务下载和样片升级所需的版本、渠道及凭据。v1.1.0 支持 S-2.5 和 Muse 2，v1.0.0 只支持 Muse 2。

## S-2.0 官转和 S-2.5 官转的六档售价

在模型定价的用量表达式源码模式下，为两个模型分别设置公式。插件覆盖项分别为 `prompthubs_video::S-2.0-官转` 和 `prompthubs_video::S-2.5-官转`。映射的别名可继承对应公式。计费依次查找别名的插件覆盖、原型号的插件覆盖、别名的模型表达式和原型号的模型表达式。要用别名单独定价，请留意原型号的插件覆盖优先于别名的普通模型表达式。仅绑定本插件且映射到唯一目标的别名，价格目录采用同一顺序。不同供应商或不同型号使用不同的公开名。带布尔条件的公式请在源码模式保存。

网关检查 `seconds`、`resolution` 和 `has_video` 三个维度。缺少任一维度、未配置表达式或只有固定价都会拒绝创建。管理员仍需核对六个分支和金额。

**下方是本地测试用的美元每秒单价，不代表上游成本或推荐售价。** 请按本站售价替换六个数字。低两档不区分参考视频，高两档分别设置有视频和无视频的单价。参考视频的时长不计入输出秒数。

```text
u("resolution") == "480p" ? tier("480p", u("seconds") * 0.01) :
u("resolution") == "720p" ? tier("720p", u("seconds") * 0.02) :
u("resolution") == "1080p" && u("has_video") == true ? tier("1080p-video", u("seconds") * 0.04) :
u("resolution") == "1080p" && u("has_video") == false ? tier("1080p", u("seconds") * 0.03) :
u("resolution") == "4k" && u("has_video") == true ? tier("4k-video", u("seconds") * 0.06) :
tier("4k", u("seconds") * 0.05)
```

例如按上面测试价生成 5 秒 4K，有参考视频预扣 0.30 美元，无视频预扣 0.25 美元。若有效完成回执只有 4 秒，有参考视频的任务按提交时的价格结算 0.24 美元。S-2.5 的样片与升级正片各自计费。

## Fast 与 Mini 的两档售价

分别按输出秒数 `seconds` 和分辨率 `resolution` 计费。任一维度缺失、仅设固定价或使用 `has_video` 的六档公式会在请求上游前拒绝。两个模型均可使用可视化矩阵。以下是美元测试价，请分别换成实际售价。

`prompthubs_video::S-2.0-Fast`

```text
u("resolution") == "480p" ? tier("480p", u("seconds") * 0.008) :
tier("720p", u("seconds") * 0.015)
```

`prompthubs_video::S-2.0-Mini`

```text
u("resolution") == "480p" ? tier("480p", u("seconds") * 0.005) :
tier("720p", u("seconds") * 0.009)
```

## 提交

调用本站 `POST /v1/videos`，使用 `Authorization: Bearer <本站令牌>` 和 `Content-Type: application/json`。首次提交前保存唯一的 `Idempotency-Key` 请求头，最长 200 个字符。每次新创作换一个键，超时重试保留原键和请求内容。缺省时网关会生成并回传键，两次无键创建仍可能产生两笔费用。Muse 2 也兼容 `POST /v1/tasks/prompthubs_video`，与标准入口共享同一幂等键。重试时更换入口会返回 409。S-2.0、S-2.5 仍需使用标准入口。

## S-2.0 官转、Fast 和 Mini

以下示例生成 5 秒视频，含两段时长分别为 6.75 秒、8.25 秒的参考视频。使用时替换为公网可访问的素材地址。即使参考视频总长 15 秒，也只预扣 5 秒输出费用。使用 Fast 或 Mini 时将模型名替换为对应的公开名，分辨率选 `480p` 或 `720p`。

```json
{
  "model": "S-2.0-官转",
  "prompt": "保留参考图的海岸配色，结合两段镜头的运动，跟随音乐节奏。",
  "duration_seconds": 5,
  "resolution": "4k",
  "generate_audio": false,
  "seed": 0,
  "watermark": false,
  "return_last_frame": true,
  "media_inputs": [
    { "kind": "video", "role": "reference", "url": "https://media.example/first.mp4" },
    { "kind": "image", "role": "reference", "url": "https://media.example/coast.png" },
    { "kind": "audio", "role": "audio_reference", "url": "https://media.example/rhythm.wav" },
    { "kind": "video", "role": "reference", "url": "https://media.example/second.mp4" }
  ],
  "referenceVideoDurations": [6.75, 8.25]
}
```

- 每次一条，`prompt` 必须非空。`duration_seconds` 是 4–15 的整数，默认 5 秒，兼容 `seconds` 和 `duration`。默认 720p。可选 16:9、4:3、1:1、3:4、9:16、21:9。无视频默认 16:9，含视频时可省略画幅。
- 混合参考最多 9 张图片、3 段视频、3 段音频，总计不超过 15 项。公网 HTTP(S) 素材链接的顺序、重复位置和签名查询参数保持不变。兼容 `reference_images`、`reference_videos`、`reference_audios`，以及对应驼峰字段和 `images`、`videos`、`audios`。这些数组不与 `media_inputs` 混用。
- 有视频时按视频出现顺序逐段填写 `referenceVideoDurations`，每段为正数，可含小数，单段及合计不超过 15 秒。卡藏的参数表将该数组标为可选，型号对比专节明确要求有视频时逐段填写。插件按专节处理，缺失、错位或超时长会在扣费前拒绝。网关校验声明值，不下载参考素材探测真实时长。
- 首尾帧按三款模型的参数表成对提交，各一张公网 HTTP(S) 图片，使用 `role=first_frame` 和 `role=last_frame` 或扁平字段 `first_frame_url`、`last_frame_url`。不能同时传普通参考图、视频或音频。
- 可在顶层或 `options` 设置 `seed`、`watermark`、`generate_audio`、`return_last_frame`、`referenceVideoDurations` 和 `callback_url`。保留明确的 `false` 和 `0`。不接受 `omni_reference_task_type`、`draft`、`draft_task_id`。需要编辑、延长或样片时请选 S-2.5。

## S-2.5-官转

常规请求需要非空 `prompt`。一次一条，`duration_seconds` 为 4–30 的整数，默认 5 秒。也可用 `seconds` 或 `duration` 的整数或整数字符串。支持 `480p`、`720p`（默认）、`1080p` 和 `4k`。支持 16:9、4:3、1:1、3:4、9:16、21:9。无视频默认 16:9，含视频时省略画幅可跟随源片。

### 参考、编辑和延长

```json
{
  "model": "S-2.5-官转",
  "prompt": "保留@视频1的镜头运动，按@图1调整海面色彩，跟随背景音乐的节奏。",
  "omni_reference_task_type": "edit",
  "duration_seconds": 5,
  "resolution": "4k",
  "generate_audio": false,
  "watermark": false,
  "seed": 0,
  "return_last_frame": true,
  "media_inputs": [
    { "kind": "video", "role": "reference", "url": "https://media.example/move.mp4" },
    { "kind": "image", "role": "reference", "url": "https://media.example/coast.jpg" },
    { "kind": "audio", "role": "audio_reference", "url": "https://media.example/rhythm.wav" }
  ]
}
```

- `omni_reference_task_type` 可省略或传 `auto`。显式 `reference` 需要素材，`edit` 和 `extend` 需要源视频。延长时把上例改为 `extend`，建议保留原画幅。省略 `operation` 可按素材推断。
- `media_inputs` 保留顺序、重复项和签名查询参数。最多 30 张图、10 段视频、10 段音频，共 50 项。使用公网 HTTP(S) 直链。支持下方 Muse 2 示例中的扁平数组及首尾帧别名，不能混用两种格式。S-2.5 不接收 Base64、文件或未声明字段。
- 普通参考视频单段及合计最多 30 秒。可选 `referenceVideoDurations` 按视频顺序填正数秒数，例如 `[12.5, 5]`。网关验证非空数组的数量及声明时长，不下载素材探测，实际时长和可访问性由上游校验。编辑、延长不要求声明源片时长，也不套用该 30 秒上限。
- 首尾帧使用 `kind=image` 配合 `role=first_frame` 和 `role=last_frame`，各一张公网 HTTPS 图片。卡藏参数表与首尾帧专节对单首帧的描述有差异，此处按专节接受单首帧，拒绝单尾帧和帧与普通参考图、视频或音频混用。
- `generate_audio`、`return_last_frame`、`draft`、`watermark` 为布尔值，`seed` 为安全整数。这些选项及 `omni_reference_task_type`、`referenceVideoDurations`、`callback_url` 可放顶层或 `options`，请只提供一次。保留显式 `false` 和 `0`。

### 样片升级

先提交样片。传 `draft=true` 时只接受 480p，未指定分辨率时自动使用 480p。

```json
{ "model": "S-2.5-官转", "prompt": "低空掠过海面", "draft": true, "resolution": "480p", "duration_seconds": 5 }
```

样片成功后另用新幂等键，填写本站返回的样片 `id`，只传下列三个字段。目标为 `1080p` 或 `4k`。

```json
{ "model": "S-2.5-官转", "draft_task_id": "task_替换成本站样片ID", "resolution": "4k" }
```

从提交起 7 天内，同用户和同一公开模型可升级一次。网关绑定原渠道及原账号，继承样片秒数和有无参考视频，向上游提交时才替换私有任务号。并发、换令牌或改分辨率不能重复占用。未发出或明确未受理时可重新发起。已受理、超时或结果不明时保留占用，先查原单。

## S-2.0 及 S-2.5 的尾帧和回调

- 开启 `return_last_frame` 且成功回执有可用的 HTTPS 尾帧地址时，`last_frame_url` 返回本站相对路径 `/v1/tasks/{id}/artifacts/last_frame/content`，带本站令牌下载 JPEG、PNG 或 WebP。任务产物列表也支持本站签名访问。若上游未给出可用尾帧，查询结果不包含该字段。
- `callback_url` 只允许公网 HTTPS 的 443 端口。网关在正常写入终态后异步 POST 本站公开回执，移除私有任务号、上游链接、费用和原始错误，不向上游转交回调地址。回调不携带令牌、不跟随跳转，超时 8 秒，不自动重发。以本站查单为准。
- 成片始终经本站代理下载。按[卡藏的下载说明](https://console.prompt-hubs.com/docs)，托管视频使用带鉴权的内容接口。若回执直接给出官方 HTTPS 直链，网关将地址保存在私有状态，通过无凭据的公网连接读取。跳转只允许公网 HTTPS，移除认证头和来源信息。官方直链可能过期，请及时下载。

## Muse Video 2 稳定版

文生视频只需要 `model` 和非空 `prompt`。每次生成一条，默认 10 秒、720p、16:9，带音轨。可用画幅为 16:9、9:16、1:1、4:3、3:4、3:2、2:3、21:9。含参考视频且未指定画幅时，交由上游跟随原视频。

混合参考示例中的媒体地址需换成真实可读取的公网直链。

```json
{
  "model": "muse-video-2-稳定",
  "prompt": "沿参考视频的运镜拍摄图片中的海岸，配合音频的节奏切换镜头。",
  "duration_seconds": 12,
  "generate_audio": true,
  "media_inputs": [
    { "kind": "image", "role": "reference", "url": "https://media.example/coast.jpg" },
    { "kind": "video", "role": "reference", "url": "https://media.example/move.mp4" },
    { "kind": "audio", "role": "audio_reference", "url": "https://media.example/rhythm.wav" }
  ]
}
```

无声首尾帧示例使用兼容字段。只提供首帧时省略 `last_frame_url`。

```json
{
  "model": "muse-video-2-稳定",
  "prompt": "镜头从树梢缓缓落到溪流。",
  "duration_seconds": 6,
  "aspect_ratio": "9:16",
  "generate_audio": false,
  "first_frame_url": "https://media.example/start.jpg",
  "last_frame_url": "https://media.example/end.jpg"
}
```

- `duration_seconds` 为 4–30 的整数。兼容 `seconds` 和 `duration` 的整数或整数字符串，同时提供时必须一致。`generate_audio` 必须为布尔值，兼容 `options.generate_audio`。仅支持 720p。未知字段、`keyframes`、文件上传、remix、冲突参数会拒绝提交。
- 使用 `media_inputs` 时保留跨类型顺序、重复位置和签名参数。最多 20 图、5 视频、5 音频，合计 30 项。图片角色可选 `reference`、`first_frame`、`last_frame`。首尾帧计入图片数，各限一张，尾帧需要首帧，不能和参考视频一起用。
- 也可按类型提交 `reference_images`、`reference_videos`、`reference_audios` 三个地址数组，支持驼峰别名或 `images`、`videos`、`audios`。首尾帧支持 `first_frame`、`last_frame` 别名。避免同一字段使用多个名字。扁平字段不能和 `media_inputs` 混用。
- 所有素材支持公网 HTTP(S) 地址。图片也支持图片 data URL，普通参考图另支持标准 Base64 字符串。网关不下载或压缩素材，素材可访问性和文件内容由上游校验。
- 插件统一生成 `video.v1`。视频优先推断为 `video_to_video`，只有图片或图片与音频组合时为 `image_to_video`，纯文本为 `text_to_video`。仅有音频参考且未指定操作时留给上游推断。

## 五款模型的查单、下载与结算

- 保存本站返回的 `id`，用原令牌调用 `GET /v1/videos/{id}`。收到 `completed` 后即可下载，包括创建时直接完成的任务。查询未完成时等待再查。
- 创建超时后用原令牌及原幂等键请求 `GET /v1/video/submissions/lookup`。同一令牌、同一键、相同请求的重放会复用已有任务。状态尚未确认时先核对原单，避免换键重复创建。
- 通过本站 `GET /v1/videos/{id}/content` 下载，支持单段 Range。用户只会收到本站下载地址。请及时下载成片。
- Muse 2 成片若由托管接口跳转交付，需使用支持该跳转的网关版本，无需重新上传插件。旧任务可用原令牌和本站任务号重新下载，也可使用 `GET /v1/tasks/{id}/artifacts/video/content`。网关重新获取临时下载地址，不会再次提交或收费。原渠道凭据须仍有效，且上游仍保留成片。
- 预扣使用请求秒数。成功回执若明确包含模型允许范围内的整数 `duration_seconds` 且短于申请时长，按较短的时长结算。回执无有效时长或超出申请时长时保留原预扣。不按素材的时长收费，不使用上游金额字段。失败退回预扣。

## 本地验证

在插件目录使用网关命令行检查并重放 [golden.json](golden.json)。这些样例不向上游发出请求。

```sh
new-api plugin lint plugin.js
new-api plugin test plugin.js --fixture golden.json
```
