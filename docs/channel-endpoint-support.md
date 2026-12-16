# 渠道端点支持矩阵

本文档记录各渠道类型在 New API 默认请求流程中的端点支持状态，也是新增或修改渠道类型时必须同步维护的能力清单。

## 适用范围

- 以仓库当前代码为准，不以供应商宣传页或路由是否存在作为唯一判断依据。
- “支持”要求默认流程完整具备路由、请求转换、上游 URL、请求发送和响应处理；仅注册 Gin 路由不算支持。
- 本文档按全局和渠道级 `PassThroughBodyEnabled` 均关闭的默认行为记录。开启透传后，上游可能接受更多端点，但不改变本表的默认支持结论。
- 异步图像默认关闭；表中的“异步图像（配置）”仅在渠道高级设置显式开启并选择与上游匹配的 Ali、New API 或 FluxPort 协议后可用。
- 模型、API 版本、区域、密钥类型或自定义 Base URL 造成的供应商限制，记录为“条件支持”。
- `GET /v1/models` 等模型目录接口主要返回本系统可用模型，不代表所选上游渠道支持表中的所有推理端点。

## 状态定义

| 状态 | 含义 |
| --- | --- |
| 支持 | 默认流程的请求转换、URL 构造和响应处理完整 |
| 条件 | 仅特定模型、配置、Base URL 或上游兼容实现可用 |
| 透传 | 代码按 OpenAI 兼容路径转发，但项目不保证目标供应商实现该端点 |
| 不支持 | 缺少转换器、URL、响应处理或任务适配器，或代码明确拒绝 |

## 端点缩写

| 缩写 | 客户端入口 |
| --- | --- |
| Chat | `POST /v1/chat/completions` |
| Comp | `POST /v1/completions` |
| Msg | `POST /v1/messages` |
| Resp | `POST /v1/responses` |
| Compact | `POST /v1/responses/compact` |
| Alpha | `POST /v1/alpha/search` |
| Gemini | `POST /v1beta/models/*` 或 `POST /v1/models/*` |
| Emb | `POST /v1/embeddings`，以及兼容的 Gemini embedding 路由 |
| Rank | `POST /v1/rerank` |
| ImgG | `POST /v1/images/generations` |
| ImgE | `POST /v1/images/edits` |
| TTS | `POST /v1/audio/speech` |
| STT | `POST /v1/audio/transcriptions`、`POST /v1/audio/translations` |
| Mod | `POST /v1/moderations` |
| RT | `GET /v1/realtime` WebSocket |

## 当前可选渠道类型

下表必须保持每个前端可选渠道类型一行。端点后缀“条件”或“透传”按上面的状态定义解释；未列出的标准端点均视为不支持。

| ID | 渠道类型 | 文本与协议 | 向量与排序 | 图像与音频 | 实时与任务 | 关键限制 |
| ---: | --- | --- | --- | --- | --- | --- |
| 1 | OpenAI | Chat、Comp、Msg、Resp、Compact、Gemini、Mod | Emb、Rank（透传） | ImgG、ImgE、TTS、STT | RT、OpenAI Video、Vinted Video（配置）、异步图像（配置）、Tripo3D（配置） | `seedream-5.5` 文生图将 `aspect_ratio` 别名映射为 `ratio`；对 `relay.hjm-mb.com` 再将常用比例转换为 `size`（上游决定最终像素）；FluxPort 支持 midjourney-v8.2 和 Tripo3D 原生任务；官方上游是否实现 Rank 由上游决定；Vinted 按映射模型及实时目录转换，不支持 remix |
| 2 | MjProxy | - | - | - | Midjourney | 仅使用 `/mj` 专用任务路由 |
| 3 | Azure | Chat、Comp、Msg、Resp、Compact、Gemini、Mod | Emb、Rank（透传） | ImgG、ImgE、TTS、STT（条件） | RT、异步图像（配置） | 使用 Azure deployment 和 API version URL；无视频任务适配器 |
| 4 | Ollama | Chat、Comp、Msg | Emb | - | - | 分别映射到 `/api/chat`、`/api/generate`、`/api/embed` |
| 5 | MjProxyPlus | - | - | - | Midjourney | 仅使用 `/mj` 专用任务路由 |
| 7 | OhMyGPT | OpenAI 兼容端点（透传，含 Compact） | 透传 | 透传 | RT（透传）、异步图像（配置） | 使用 OpenAI 适配器；实际能力由上游决定；无视频任务 |
| 8 | Custom | OpenAI 兼容端点（条件） | 条件 | 条件 | RT（条件）、异步图像（配置） | 所有请求发送到填写的同一个完整 URL，不自动拼接入口路径；无视频任务 |
| 14 | Anthropic | Chat、Msg | - | - | - | Chat 转换为 Anthropic Messages；无 Responses、Embedding 和任务端点 |
| 15 | Baidu | Chat | Emb | - | - | 旧千帆适配器 |
| 16 | Zhipu | Chat | - | - | - | 旧 `/api/paas/v3/model-api` 适配器 |
| 17 | Ali | Chat、Comp、Msg（条件）、Resp | Emb、Rank | ImgG、ImgE | Ali Video、异步图像（配置） | Anthropic Messages 仅配置匹配模型；不支持 Compact 和 Audio |
| 18 | Xunfei | Chat | - | - | - | 使用讯飞专用 WebSocket 请求链 |
| 19 | 360 | OpenAI 兼容端点（透传，含 Compact） | 透传 | 透传 | RT（透传）、异步图像（配置） | 实际能力由上游决定；无视频任务 |
| 20 | OpenRouter | OpenAI 兼容端点（透传，不含 Compact） | 透传 | 透传 | RT（透传）、异步图像（配置） | `APITypeOpenRouter` 不在 Compact 白名单；无视频任务 |
| 22 | FastGPT | OpenAI 兼容端点（透传，含 Compact） | 透传 | 透传 | RT（透传）、异步图像（配置） | 实际能力由上游决定；无视频任务 |
| 23 | Tencent | Chat | - | - | - | 腾讯混元签名请求链 |
| 24 | Gemini | Chat、Msg、Resp、Gemini | Emb | ImgG（Gemini 图片模型、旧版 Imagen）、ImgE（正式 Nano Banana 型号） | Gemini/Veo Video、异步图像（配置） | Gemini 图片模型通过 `generateContent` 返回图片，按型号校验参数；无 Compact、Audio 和 Rank |
| 25 | Moonshot | Chat、Comp、Msg | Emb、Rank | - | - | Responses 和 Audio 未实现 |
| 26 | Zhipu V4 | Chat、Msg | Emb | ImgG | 异步图像（配置） | 无 Responses、Audio 和 Rank |
| 27 | Perplexity | Chat、Msg、Resp | - | - | - | 无 Compact 及其他媒体端点 |
| 31 | LingYiWanWu | OpenAI 兼容端点（透传，含 Compact） | 透传 | 透传 | RT（透传）、异步图像（配置） | 实际能力由上游决定；无视频任务 |
| 33 | AWS | Chat、Msg | - | - | - | Bedrock Claude/Nova 转换；无 Responses、Embedding 和任务端点 |
| 34 | Cohere | Chat | Rank | - | - | 无 Embedding、Responses 和媒体端点 |
| 35 | MiniMax | Chat、Msg | - | ImgG、TTS | MiniMax/Hailuo Video、异步图像（配置） | Embedding 有请求函数但 URL 构造不支持，因此不计为支持 |
| 36 | SunoAPI | - | - | - | Suno | 仅使用 `/suno` 专用任务路由 |
| 37 | Dify | Chat | - | - | - | 默认映射到 Dify chat-messages |
| 38 | Jina | - | Emb、Rank | - | - | 仅向量和重排 |
| 39 | Cloudflare | Chat、Resp | Emb | STT | - | Audio 仅转录/翻译；无 Img、TTS；Comp/Rank 响应链不完整 |
| 40 | SiliconFlow | Chat、Comp、Msg | Emb、Rank | ImgG、ImgE、TTS、STT | RT（透传）、异步图像（配置） | Responses 未实现；实时能力由上游兼容性决定 |
| 41 | Vertex AI | Chat、Msg、Gemini | - | ImgG（Gemini 图片模型、旧版 Imagen）、ImgE（正式 Nano Banana 型号） | Vertex/Veo Video、异步图像（配置） | 按模型选择可用区域，符合条件的图片模型支持 Cloud Storage 输出；无 Responses、Embedding 和 Audio |
| 42 | Mistral | Chat | - | - | - | Embedding、Responses、Messages 和媒体转换未实现 |
| 43 | DeepSeek | Chat、Comp、Msg、Resp | - | - | - | Comp 用于 FIM；无 Compact、Embedding 和媒体端点 |
| 44 | MokaAI | - | Emb | - | - | 其他端点未实现 |
| 45 | VolcEngine | Chat、Msg、Resp | Emb | ImgG、TTS | Doubao Video、异步图像（配置） | ImgE 转换未完成；Rank 请求转换为空，不计为支持 |
| 46 | Baidu V2 | Chat | - | - | - | URL 构造器虽列出 Emb/Img/Rank，但默认转换器未实现 |
| 47 | Xinference | OpenAI 兼容端点（透传，不含 Compact） | 透传 | 透传 | RT（透传）、异步图像（配置） | `APITypeXinference` 不在 Compact 白名单；无视频任务 |
| 48 | xAI | Chat、Resp | - | ImgG、ImgE | 异步图像（配置） | 无 Compact、Messages、Embedding、Audio 和 Video |
| 49 | Coze | Chat | - | - | - | 使用 Coze chat 创建和轮询流程 |
| 50 | Kling | - | - | - | Kling Video | 支持通用视频路由及 `/kling/v1` 专用路由 |
| 51 | Jimeng | - | - | ImgG | Jimeng Video、异步图像（配置） | 同步适配器面向图像；视频另走任务适配器和 `/jimeng/` 路由 |
| 52 | Vidu | - | - | - | Vidu Video | 支持文生、图生、首尾帧和参考图任务模式 |
| 53 | Submodel | Chat | - | - | - | 代码明确拒绝其他转换器 |
| 54 | DoubaoVideo | - | - | - | Doubao Video | 仅视频任务 |
| 55 | Sora | - | - | - | OpenAI Video、Vinted Video（配置） | OpenAI 协议支持 remix；Vinted 按映射模型及实时目录转换，不支持 remix；未就绪成片继续轮询，明确失败时保留上游原因 |
| 56 | Replicate | - | - | ImgG、ImgE | 异步图像（配置） | 其他转换器明确未实现 |
| 57 | ChatGPT Subscription (Codex) | Resp、Compact、Alpha | - | - | - | 明确拒绝 Chat、Msg、Gemini、Embedding、Image、Audio 和 Rank |
| 58 | Advanced Custom | 按 route/converter 配置 | 按配置 | 按配置 | RT（按配置）、异步图像（配置） | 可覆盖已注册同步路由和 Alpha；无视频 TaskAdaptor |
| 59 | Sub2API | Chat、Comp、Msg、Resp、Compact、Gemini、Mod、Alpha | Emb | ImgG、ImgE | 异步图像（配置） | 继承 New API 适配器；Audio、Rank、RT 和 Video 不支持 |
| 60 | New API | Chat、Comp、Msg、Resp、Compact、Gemini、Mod、Alpha | Emb | ImgG、ImgE | 异步图像（配置） | 适配器明确拒绝 Audio 和 Rank；无 RT 和 Video |

### Gemini 和 Vertex AI 图像参数

Gemini 和 Vertex AI 渠道中的正式 Nano Banana 型号支持 OpenAI `/v1/images/generations` 和 `/v1/images/edits`。参考图编辑可用 JSON 的 `image`、`images` 或 multipart 的 `image`、`image[]`。参考图和蒙版转换后的内联数据共用 `MAX_REQUEST_BODY_MB` 限制，超限返回 HTTP 413。生成请求可用 `aspect_ratio` 指定比例，`size` 指定尺寸档位。各档位的实际像素由模型和比例决定。使用 `n=1` 进行同步请求，输出中的 `data[]` 仍会保留上游返回的所有成品。

| 型号 | `size` 档位 | 参考图数量 |
| --- | --- | --- |
| `gemini-2.5-flash-image`（初代） | 约 1K，像素随比例变化 | 3 |
| `gemini-3.1-flash-image`（2） | 512、1K、2K、4K | 14 |
| `gemini-3.1-flash-lite-image`（2 Lite） | 1K | 14，适合简单局部编辑 |
| `gemini-nano-banana-2.1`（2.1） | 1K、2K、4K | 14 |
| `gemini-3-pro-image`（Pro） | 1K、2K、4K | 14 |
| `gemini-nano-banana-3`（3） | 1K、2K、4K、8K，Vertex 另支持自定义像素 | 14 |

超出型号能力的参数返回 HTTP 400。硬蒙版、原生透明抠图和分层输出需要 Nano Banana 3。[Google 图片生成指南](https://aistudio.google.com/docs/image-generation) · [Vertex 图片生成限制](https://docs.cloud.google.com/gemini/platform/models/capabilities/gemini-image-generation-limitations)

常见 OpenAI 像素尺寸（如 `1024x1536`）在固定档位的模型上对应比例和尺寸档位。需要准确像素尺寸时，使用 Vertex 上 Nano Banana 3 的自定义尺寸。Vertex 的 2 Lite、2.1 和 3 使用项目级 `global` 端点。Nano Banana 2 支持 `global`、`us` 和 `eu`，Express Mode API Key 适用于初代、2 和 Pro。[Vertex 多区域端点](https://docs.cloud.google.com/gemini/platform/resources/locations#multi-region-endpoints) · [Vertex Express Mode 型号列表](https://docs.cloud.google.com/gemini/platform/models/start/express-mode/overview#available-models-and-rate-limits-in-express-mode)

#### Nano Banana 3 扩展参数

原生 `generateContent` 保留硬蒙版角色、图像配置、响应格式和 Vertex 的 Cloud Storage 输出配置，并原样返回上游响应。

| 操作 | OpenAI 图片接口参数 |
| --- | --- |
| 硬蒙版编辑 | `POST /v1/images/edits` 提交 `image`（多图用 `images` 或表单 `image[]`）、`mask` 和 `prompt`。首张图用作底图，表单中的图片使用同一种字段形式。使用同尺寸 PNG 蒙版，支持白色可编辑的灰度蒙版和完全透明处可编辑的 alpha 蒙版。 |
| 透明抠图 | 使用原图和提示词请求提取目标，设置 `background: "transparent"` 和 `output_format: "png"`。 |
| PNG 拆层 | 提交原图及要求按顺序拆层的提示词，设置 `output_format: "png"`。底板需要保留背景时，使用默认背景或设置 `background: "auto"`。 |
| 可编辑 SVG | 在生成或编辑请求中设置 `extra_body.google.image_config.task: "SVG_LAYERING"`。读取各 `data[]` 条目的 `mime_type`，区分 SVG 和 PNG 预览。 |
| 图片放大 | 提交参考图，设置 `extra_body.google.image_config.task: "UPSCALE"`。`size` 可省略，也可用 `2K`、`4K` 或 `8K`。放大请求只接受图像输入，不能同时指定提示词、比例或蒙版。[Google 放大参数说明](https://docs.cloud.google.com/gemini/platform/models/capabilities/upscale-images) |

`data[]` 保留上游成品顺序和 `mime_type`。内联结果使用 `b64_json`，文件结果将上游 URI 放在 `url`。Vertex AI 的 Nano Banana 2、2 Lite、2.1、Pro 和 3 可通过 `extra_body.google.output_config.output_uri_prefix` 指定 Cloud Storage 位置。读取 `gs://` 文件需要对应的存储权限。[Google Cloud Storage 输出说明](https://docs.cloud.google.com/gemini/platform/models/capabilities/image-generation#save-generated-images-to-cloud-storage)

## 隐藏或遗留渠道类型

这些类型存在于后端常量中，但当前前端 `CHANNEL_TYPES` 不提供选择。删除、恢复或改变它们的映射时仍需维护本节。

| ID | 渠道类型 | 当前状态 |
| ---: | --- | --- |
| 6 | OpenAIMax | 回落到 OpenAI 兼容适配器；前端隐藏 |
| 9 | AILS | 回落到 OpenAI 兼容适配器；前端隐藏 |
| 10 | AIProxy | 回落到 OpenAI 兼容适配器；前端隐藏 |
| 11 | PaLM | 仅 Chat，映射到 PaLM `generateMessage`；前端隐藏 |
| 12 | API2GPT | 回落到 OpenAI 兼容适配器；前端隐藏 |
| 13 | AIGC2D | 回落到 OpenAI 兼容适配器；前端隐藏 |
| 21 | AIProxyLibrary | `ChannelType2APIType` 有映射，但 `GetAdaptor` 没有对应适配器，当前不可用且前端隐藏 |

## 视频和异步任务端点

| 客户端入口 | 支持的渠道类型 | 说明 |
| --- | --- | --- |
| `POST /v1/videos` | OpenAI、Sora、Gemini、Vertex AI、Ali、Kling、Jimeng、Vidu、VolcEngine、DoubaoVideo、MiniMax | 统一视频创建入口；Vinted 配置将现有平铺请求转换为实时目录、图库资产和报价合同 |
| `GET /v1/videos/:task_id` | 上述视频任务渠道 | 查询本系统任务并调用对应上游查询逻辑 |
| `POST /v1/videos/:video_id/remix` | OpenAI、Sora | 只有 OpenAI 协议的 Sora/OpenAI 任务适配器实现真正的 remix 上游路径；Vinted 配置拒绝 remix |
| `GET /v1/videos/:task_id/content`、`HEAD /v1/videos/:task_id/content` | 已完成且具有可代理内容的视频任务 | 公共内容能力 URL；Vinted 原画代理支持 `Range` / `If-Range`，并转发 `206` / `416` 状态；视频响应不透传会阻止浏览器直接播放的上游 CSP |
| `POST /v1/video/generations`、`GET /v1/video/generations/:task_id` | 与统一视频任务渠道相同 | 旧版兼容入口 |
| `/kling/v1/videos/text2video`、`/kling/v1/videos/image2video` 及查询路由 | Kling | Kling 官方格式兼容入口 |
| `POST /jimeng/` | Jimeng | 即梦官方格式入口 |
| `POST /v1/images/generations`，请求 `async=true` 或 Header `Prefer: respond-async` | 表中标记“异步图像（配置）”且已开启开关的渠道 | 按渠道选择 Ali、New API 或 FluxPort 提交协议；协议与上游不匹配时直接报错，不降级同步 |
| `GET /v1/images/generations/:task_id` | 异步图像任务 | 查询本系统任务；提交时已快照上游轮询 URL 与认证配置 |
| `GET /v1/images/generations/:task_id/assets/:index` | FluxPort 已完成的图片任务 | 使用当前用户的 New API 令牌下载原图，序号从 0 开始。上游密钥只在服务端使用 |
| `POST /v1/tripo3d/upload` | 标有异步图像配置且选择 FluxPort 的渠道 | 上传一个文件，返回临时地址，不创建计费任务 |
| `POST /v1/tripo3d/generate` | 同上 | Tripo3D 3.1 / 3.0 文字、单图、多视角生成 |
| `POST /v1/tripo3d/mesh/segment`、`/v1/tripo3d/mesh/decimate`、`/v1/tripo3d/mesh/image2decimate` | 同上 | 拆分 GLB、重拓扑 FBX、图片生成低面模型，分别按对应的模型 ID 计价 |
| `GET /v1/tripo3d/query/:task_id`、`GET /v1/tripo3d/works/:task_id` | 同上 | 分别查询生成和网格处理任务。提交时的 New API 令牌即使额度用尽仍可查询原任务，禁用或过期则拒绝 |
| `/mj/submit/*`、`/mj/task/*`、`/mj/insight-face/*` | MjProxy、MjProxyPlus | Midjourney 专用任务集合 |
| `/suno/submit/:action`、`/suno/fetch` | SunoAPI | Suno 专用任务集合 |

### FluxPort 异步图片

在有“异步图像（配置）”标记的渠道中开启异步图片，选择 **FluxPort**（`async_image_provider: "fluxport"`）。推荐使用 OpenAI 渠道、Base URL `https://api.ai-media.vip` 和绑定 MidJourney 分组的密钥。这里按 FluxPort 协议直接拼接上游路径，无需在自定义路由中配置转换。只有映射后为 `midjourney-v8.2` 的模型走此协议。参见[流港模型文档](https://uselg.top/docs?model=midjourney-v8.2&group_id=136&offer_id=media_e38d9cf05ab4e950b4db27d4c9eb15d5)。

```http
POST /v1/images/generations
Authorization: Bearer <New API 令牌>
Content-Type: application/json
Idempotency-Key: mj-request-001

{"model":"midjourney-v8.2","async":true,"operation":"imagine","prompt":"雨后山村","aspect_ratio":"16:9","speed":"fast","n":1}
```

- 推荐显式使用 `async: true` 或 `Prefer: respond-async` 以筛选异步渠道。若已选中启用 FluxPort 的对应渠道，省略异步标记也按异步任务处理。拒绝 `async: false`、`stream: true`、`n` 不等于 1、非 fast 速度及不适用的 `size`、`quality`、`background`、`output_format`。
- 绘图默认 `imagine`。参考图放入 `images[].image_url`，用 PNG、JPEG 或 WebP Data URL，每张最多 20 MB，整个请求仍受本站请求大小限制。`blend` 要求 2–5 张，`describe` 要求 1 张。暂不支持 `shorten` 和 `uploads`。
- 收到 HTTP 202 后，使用返回的公开任务 ID 查询 `GET /v1/images/generations/{task_id}`。网关轮询上游 `/v1/images/tasks/{上游ID}?view=summary`，把状态转为 `queued`、`in_progress`、`completed` 或 `failed`。`upstream_status` 保留原始状态，`paused` 和 `uncertain` 表示尚未确认，继续查询原任务。图片通过 `data[].url` 或 `assets[].download_url` 返回本站相对路径，下载携带本站令牌。反推结果见 `midjourney.text` 或 `texts`。
- 选图、变化、放大、重抽、扩图和局部编辑时，把上一步的公开 ID 作为 `parent_task_id`，并原样使用其 `midjourney.actions[]` 里的 `operation` 和 `action_id`，沿用原模型、用户和分组。网关校验并绑定原渠道和凭据。局部编辑或自定义扩图若要求确认，使用窗口任务新 ID 和按钮主动提交 `modal`，带 `prompt` 和 `mask_base64`（与原图同尺寸的全不透明灰度 PNG Data URL，白色为修改区域）或 `zoom`（1–2）。
- 需要配置模型按次价格。可在模型定价中添加 `<请求模型名>:<operation>` 的按次价，例如 `midjourney-v8.2:upscale`。未设置操作价时使用请求模型的按次价。一次操作返回多张图片也只算一次，编辑和确认分别计费。任务失败走现有退款流程，查询和下载不计费。
- 每次新操作建议使用新的 `Idempotency-Key`，断线后应使用原请求体和原键重试。网关按用户和令牌隔离，避免重复受理或扣费。已获得任务 ID 时优先查询原任务，不要换键重提。

### FluxPort Tripo3D

推荐单独配置 OpenAI 渠道，代理地址填 `https://api.uselg.top`，使用已开通 Tripo3D 分组的流港密钥。在高级设置中启用异步生图，选择 FluxPort。该开关也控制以下 3D 路由。创建任务时使用 JSON，无需 `async` 字段。不支持流式输出和骨骼绑定。详见[流港 Tripo3D 接口说明](https://uselg.top/docs?model=tripo3d-v3.1-20260211&group_id=169&offer_id=media_89f25209045bcf3b87db294d24fa57cc)。

将需要的模型 ID 添加到渠道并分别配置按次价格。生成和上传接受完整 ID、去掉 `tripo3d-` 前缀的短版本号或渠道映射别名，省略时默认使用 3.1。网格操作由路径决定模型。每个任务预扣一次，明确失败后退款。文件数量、组件数量和贴图分辨率不增加计费次数，上传和查单免费。

| 渠道模型 ID | 路径（相对于 `/v1/tripo3d`） | 参数 |
| --- | --- | --- |
| `tripo3d-v3.1-20260211` | `/generate` | 支持 2K、4K、8K 贴图 |
| `tripo3d-v3.0-20250812` | `/generate` | 支持 2K、4K 贴图 |
| `tripo3d-segment` | `/mesh/segment` | `glbUrl` |
| `tripo3d-decimate` | `/mesh/decimate` | `fbxUrl`、`numOfFaces` |
| `tripo3d-image2decimate` | `/mesh/image2decimate` | `imageUrl`、`numOfFaces` |

```http
POST /v1/tripo3d/generate
Authorization: Bearer <New API 令牌>
Content-Type: application/json
Idempotency-Key: 0e13221c-c3ad-47c1-839e-e7c934ba8dd6

{"model":"v3.1-20260211","prompt":"陶瓷茶壶，竹制提梁","faceCount":100000,"enableTexture":true,"textureOptions":{"texRes":"8K","removeLighting":false}}
```

- 生成时在 `prompt`（1–2000 个字符）、`imageUrl`（单张 HTTP(S) 地址）和多视角数组之间三选一。多视角使用等长的 `imageList` 和 `imageTagList`，要求 2–8 张、标签唯一且包含 `frontView`。其他标签有 `rearView`、`leftView`、`rightView`、`topView`、`bottomView`、`frontLeftView` 和 `frontRightView`。生成面数 `faceCount` 为 1–2,000,000 的整数。传 `enableTexture: false` 时省略 `textureOptions`。
- 本地文件先通过 `multipart/form-data` 提交到 `/v1/tripo3d/upload`，包含单个 `file` 和可选的 `model`。单文件最多 50 MiB，整个表单仍受站点请求体上限约束。将返回的 `url` 用于对应的图片或模型字段。
- 两种拓扑操作要求 `numOfFaces` 为 100–60,000 的整数，可选 `polygonType` 为 `triangle` 或 `quadrilateral`，可选 `modelVersion` 仅支持 `v3.0`。
- 每个新任务使用独立 UUID 作为 `Idempotency-Key`。未提供时网关代为生成并在响应头返回。同一令牌和 UUID 重放时须保持方法、路径、Content-Type 和正文一致，冲突返回 409。通常返回已保存任务。只有上游明确返回 `retry_same_request: true`，客户端重放原请求时才会使用原凭据和幂等编号再次提交，不二次预扣。网关不会自动切换渠道重试。
- 创建返回 HTTP 202，保存 `id` 和 `query`。生成还返回 `creationsId`，网格操作还返回 `worksId`。用相同的 New API 令牌 GET `query` 指向的本站路径，遵守 `Retry-After`。网关使用原上游密钥轮询。遇到 `submitting`、`uncertain` 或 `retryable` 时优先查询原任务。成功后按实际返回的 `files.glb`、`files.fbx`、`files.obj` 下载，不向文件地址发送本站密钥。流港查单窗口为 7 天，文件链接可能更早过期。

### Vinted 视频

OpenAI/Sora 渠道可通过 `settings.video_protocol=vinted` 启用 Vinted 专用协议；为兼容已有配置，未设置该字段且 Base URL 主机为 `vinted.cam` 或其子域时也会识别。客户端继续使用平铺 JSON（`model/prompt/duration/ratio/resolution/image_urls` 及既有图片别名）；网关以渠道映射后的模型 ID 查询 `/v1/catalog`，仅接受当前目录中可用的模型，不内置旧模型白名单。目录未就绪或过期时停止新建。参数默认值、枚举、范围、提示词长度、输入模式和图片组合按目录校验，未声明的画质字段不会发给上游；显式非法值不会被静默替换。参考图片通过受保护下载器读取原字节，按带 `name/image_b64` 的 `/v1/files` 合同换取 `asset_id`；旧 `image_ids` 先读取原图片再上传，不能冒充图库资产。网关不对外暴露 `/v1/files`，也不添加视频或音频参考入口。

网关构造 `model_id/catalog_revision/input_mode/input/parameters`，在本地计费预扣前以完整正文请求 `/v1/videos/quote`，创建时使用相同正文并携带 `Expected-Quote-Id`。一次适配器执行内复用素材、报价和请求正文；报价失败不创建视频，不自动换报价重试。网关对客户端的价格仍按已配置的模型计费规则计算，不直接将上游积分当成本地额度。客户端提供 `Idempotency-Key` 时，继续按用户和令牌持久化请求占位、锁定原渠道凭据索引、复用公开任务 ID，并向上游发送作用域哈希后的幂等键。目录变更导致请求正文变化时，上游的同键冲突保护仍适用，不能通过换键自动重新生成。

任务提交时会持久化轮询协议、URL 和认证请求头，后续渠道配置变更不影响在途任务。任务轮询识别 `queued/running/succeeded/failed`；明确返回 `has_file:false` 的成功任务继续等待归档。内容代理通过无旧查询参数的 `/signed_url` 获取地址，兼容当前无 `quality` 字段的响应，同时拒绝明确标记的预览文件；支持相对地址、匿名成片下载和 `Range` / `If-Range`。兼容画布 `seconds/aspect_ratio/reference_images` 和 `metadata.ratio/resolution` 字段别名，详见 [Vinted 渠道适配](vinted-video-adapter.md)。

普通 OpenAI/Sora 视频渠道按兼容协议转发请求，上游实现仍需自行验证。创建和查询响应中的 `seconds` 可为 JSON 数字或字符串，`error` 可为字符串或包含 `message` 的对象；轮询收到 `pending_confirmation` 时继续等待并对客户端暂报 `processing`，收到明确的 `failed/cancelled` 时记录失败原因并结束任务。若上游明确返回 `status:"completed"` 且 `video_available:false`，任务继续轮询，对客户端暂报 `processing`，直到文件可下载。没有 `video_available` 字段的上游仍按 `completed` 判定成功。

统一视频任务的按次定价可配置 480p、720p、768p、1080p、2K 单价；OpenAI/Sora（含 Vinted）、Ali、Gemini/Vertex、Vidu、Hailuo、DoubaoVideo 按有效上游画质匹配，未配置档位保留原计费。命中画质价格后不重复应用内置分辨率倍率，计费与结算策略见 [按次视频画质定价](video-resolution-pricing.md)。

## 已注册但未实现的端点

以下路由会进入 `RelayNotImplemented`，不得在渠道矩阵中标记为支持：

- `/v1/images/variations`
- `/v1/files` 及文件详情/内容/删除路由
- `/v1/fine-tunes` 及详情、取消、事件路由
- `DELETE /v1/models/:model`

## 维护规则

每次新增、删除或修改渠道能力时，必须在同一变更中更新本文档。至少检查：

1. `constant/channel.go`、`constant/api_type.go` 和 `common/api_type.go` 的渠道/API 类型及映射。
2. `web/src/features/channels/constants.ts` 的前端可选类型和显示顺序。
3. `relay/relay_adaptor.go` 的同步适配器与任务适配器选择。
4. `router/relay-router.go`、`router/video-router.go` 及其他公开路由文件。
5. 对应适配器的请求转换、`GetRequestURL`、`DoRequest`、`DoResponse`，不能只凭某一个函数存在就标记支持。
6. 模型限定、API 版本、密钥格式、Base URL、流式、异步轮询和响应格式等条件限制。
7. 新渠道类型必须新增独立表格行；不支持的端点要明确保持未列出或在限制栏说明，禁止写成模糊的“兼容全部”。

源码入口：[`router/relay-router.go`](../router/relay-router.go)、[`router/video-router.go`](../router/video-router.go)、[`relay/relay_adaptor.go`](../relay/relay_adaptor.go)、[`common/api_type.go`](../common/api_type.go)、[`web/src/features/channels/constants.ts`](../web/src/features/channels/constants.ts)。
