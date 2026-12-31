# 渠道端点支持矩阵

本文档记录各渠道类型在 New API 默认请求流程中的端点支持状态，也是新增或修改渠道类型时必须同步维护的能力清单。

## 适用范围

- 以仓库当前代码为准，不以供应商宣传页或路由是否存在作为唯一判断依据。
- “支持”要求默认流程完整具备路由、请求转换、上游 URL、请求发送和响应处理；仅注册 Gin 路由不算支持。
- 本文档按全局和渠道级 `PassThroughBodyEnabled` 均关闭的默认行为记录。开启透传后，上游可能接受更多端点，但不改变本表的默认支持结论。
- 异步图像默认关闭；表中的“异步图像（配置）”需在旧渠道高级设置中启用相应协议，或在 61 号渠道绑定相应任务插件。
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
| 1 | OpenAI | Chat、Comp、Msg、Resp、Compact、Gemini、Mod | Emb、Rank（透传） | ImgG、ImgE、TTS、STT | RT、OpenAI Video、FluxPort Video（配置）、异步图像（配置）、Tripo3D（配置） | `seedream-5.5` 文生图将 `aspect_ratio` 别名映射为 `ratio`；对 `relay.hjm-mb.com` 再将常用比例转换为 `size`（上游决定最终像素）；OpenAI 视频创建支持本地幂等和按键找回，兼容 SD2.5 线路 1 和多尺寸线路 3 的参考素材。FluxPort 视频独立支持 minimax-h3-满血，图像协议支持 midjourney-v8.2 和 Tripo3D。异步图片 New API 协议支持下述同键防重；官方上游是否实现 Rank 由上游决定。历史 Sora 任务按原单快照轮询和下载。 |
| 2 | MjProxy | - | - | - | Midjourney | 仅使用 `/mj` 专用任务路由。提交和用户查单隐藏上游额度错误。 |
| 3 | Azure | Chat、Comp、Msg、Resp、Compact、Gemini、Mod | Emb、Rank（透传） | ImgG、ImgE、TTS、STT（条件） | RT、异步图像（配置） | 使用 Azure deployment 和 API version URL；无视频任务适配器 |
| 4 | Ollama | Chat、Comp、Msg | Emb | - | - | 分别映射到 `/api/chat`、`/api/generate`、`/api/embed` |
| 5 | MjProxyPlus | - | - | - | Midjourney | 仅使用 `/mj` 专用任务路由。提交和用户查单隐藏上游额度错误。 |
| 7 | OhMyGPT | OpenAI 兼容端点（透传，含 Compact） | 透传 | 透传 | RT（透传）、异步图像（配置） | 使用 OpenAI 适配器；实际能力由上游决定；无视频任务 |
| 8 | Custom | OpenAI 兼容端点（条件） | 条件 | 条件 | RT（条件）、异步图像（配置） | 所有请求发送到填写的同一个完整 URL，不自动拼接入口路径；无视频任务 |
| 14 | Anthropic | Chat、Msg | - | - | - | Chat 转换为 Anthropic Messages；无 Responses、Embedding 和任务端点 |
| 15 | Baidu | Chat | Emb | - | - | 旧千帆适配器 |
| 16 | Zhipu | Chat | - | - | - | 旧 `/api/paas/v3/model-api` 适配器 |
| 17 | Ali | Chat、Comp、Msg（条件）、Resp | Emb、Rank | ImgG、ImgE | Ali Video、异步图像（配置） | Anthropic Messages 仅配置匹配模型；不支持 Compact 和 Audio。统一视频创建入口传入幂等键时支持按键找回。 |
| 18 | Xunfei | Chat | - | - | - | 使用讯飞专用 WebSocket 请求链 |
| 19 | 360 | OpenAI 兼容端点（透传，含 Compact） | 透传 | 透传 | RT（透传）、异步图像（配置） | 实际能力由上游决定；无视频任务 |
| 20 | OpenRouter | OpenAI 兼容端点（透传，不含 Compact） | 透传 | 透传 | RT（透传）、异步图像（配置） | `APITypeOpenRouter` 不在 Compact 白名单；无视频任务 |
| 22 | FastGPT | OpenAI 兼容端点（透传，含 Compact） | 透传 | 透传 | RT（透传）、异步图像（配置） | 实际能力由上游决定；无视频任务 |
| 23 | Tencent | Chat | - | - | - | 腾讯混元签名请求链 |
| 24 | Gemini | Chat、Msg、Resp、Gemini | Emb | ImgG（Gemini 图片模型、旧版 Imagen）、ImgE（正式 Nano Banana 型号） | Gemini/Veo Video、异步图像（配置） | Gemini 图片模型通过 `generateContent` 返回图片，按型号校验参数。Nano Banana 3 的 ImgE 会检查可解析底图与硬蒙版的尺寸。无 Compact、Audio 和 Rank。Veo 提交和计费使用同一组时长与画质参数。终态查单读取本地结果。统一视频创建入口传入幂等键时支持按键找回。 |
| 25 | Moonshot | Chat、Comp、Msg | Emb、Rank | - | - | Responses 和 Audio 未实现 |
| 26 | Zhipu V4 | Chat、Msg | Emb | ImgG | 异步图像（配置） | 无 Responses、Audio 和 Rank |
| 27 | Perplexity | Chat、Msg、Resp | - | - | - | 无 Compact 及其他媒体端点 |
| 31 | LingYiWanWu | OpenAI 兼容端点（透传，含 Compact） | 透传 | 透传 | RT（透传）、异步图像（配置） | 实际能力由上游决定；无视频任务 |
| 33 | AWS | Chat、Msg | - | - | - | Bedrock Claude/Nova 转换；无 Responses、Embedding 和任务端点 |
| 34 | Cohere | Chat | Rank | - | - | 无 Embedding、Responses 和媒体端点 |
| 35 | MiniMax | Chat、Msg | - | ImgG、TTS | MiniMax/Hailuo Video、异步图像（配置） | Embedding 有请求函数但 URL 构造不支持，因此不计为支持。统一视频创建入口传入幂等键时支持按键找回。 |
| 36 | SunoAPI | - | - | - | Suno | 仅使用 `/suno` 专用任务路由。批量查单按原渠道和凭据隔离。 |
| 37 | Dify | Chat | - | - | - | 默认映射到 Dify chat-messages |
| 38 | Jina | - | Emb、Rank | - | - | 仅向量和重排 |
| 39 | Cloudflare | Chat、Resp | Emb | STT | - | Audio 仅转录/翻译；无 Img、TTS；Comp/Rank 响应链不完整 |
| 40 | SiliconFlow | Chat、Comp、Msg | Emb、Rank | ImgG、ImgE、TTS、STT | RT（透传）、异步图像（配置） | Responses 未实现；实时能力由上游兼容性决定 |
| 41 | Vertex AI | Chat、Msg、Gemini | - | ImgG（Gemini 图片模型、旧版 Imagen）、ImgE（正式 Nano Banana 型号） | Vertex/Veo Video、异步图像（配置） | 按模型选择可用区域，符合条件的图片模型支持 Cloud Storage 输出。Nano Banana 3 的 ImgE 会检查可解析底图与硬蒙版的尺寸。无 Responses、Embedding 和 Audio。Veo 提交和计费使用同一组时长与画质参数。终态查单读取本地结果。统一视频创建入口传入幂等键时支持按键找回。 |
| 42 | Mistral | Chat | - | - | - | Embedding、Responses、Messages 和媒体转换未实现 |
| 43 | DeepSeek | Chat、Comp、Msg、Resp | - | - | - | Comp 用于 FIM；无 Compact、Embedding 和媒体端点 |
| 44 | MokaAI | - | Emb | - | - | 其他端点未实现 |
| 45 | VolcEngine | Chat、Msg、Resp | Emb | ImgG、TTS | Doubao Video、异步图像（配置） | ImgE 转换未完成；Rank 请求转换为空，不计为支持。统一视频创建入口传入幂等键时支持按键找回。 |
| 46 | Baidu V2 | Chat | - | - | - | URL 构造器虽列出 Emb/Img/Rank，但默认转换器未实现 |
| 47 | Xinference | OpenAI 兼容端点（透传，不含 Compact） | 透传 | 透传 | RT（透传）、异步图像（配置） | `APITypeXinference` 不在 Compact 白名单；无视频任务 |
| 48 | xAI | Chat、Resp | - | ImgG、ImgE | 异步图像（配置） | 无 Compact、Messages、Embedding、Audio 和 Video |
| 49 | Coze | Chat | - | - | - | 使用 Coze chat 创建和轮询流程 |
| 50 | Kling | - | - | - | Kling Video | 支持通用视频路由及 `/kling/v1` 专用路由。统一视频创建入口传入幂等键时支持按键找回。 |
| 51 | Jimeng | - | - | ImgG | Jimeng Video、异步图像（配置） | 同步适配器面向图像；视频另走任务适配器和 `/jimeng/` 路由。统一视频创建入口传入幂等键时支持按键找回。 |
| 52 | Vidu | - | - | - | Vidu Video | 支持文生、图生、首尾帧和参考图任务模式。统一视频创建入口传入幂等键时支持按键找回。 |
| 53 | Submodel | Chat | - | - | - | 代码明确拒绝其他转换器 |
| 54 | DoubaoVideo | - | - | - | Doubao Video | 仅视频任务。统一视频创建入口传入幂等键时支持按键找回。 |
| 55 | Sora | - | - | - | OpenAI Video、FluxPort Video（配置） | OpenAI 协议支持创建幂等、按键找回、remix 和 SD2.5 线路 1 和多尺寸线路 3 的参考素材。FluxPort 视频仅支持 minimax-h3-满血，不支持 remix。历史单的查询和下载保留提交时的地址与认证。 |
| 56 | Replicate | - | - | ImgG、ImgE | 异步图像（配置） | 其他转换器明确未实现 |
| 57 | ChatGPT Subscription (Codex) | Resp、Compact、Alpha | - | - | - | 明确拒绝 Chat、Msg、Gemini、Embedding、Image、Audio 和 Rank |
| 58 | Advanced Custom | 按 route/converter 配置 | 按配置 | 按配置 | RT（按配置）、异步图像（配置） | 可覆盖已注册同步路由和 Alpha；无视频 TaskAdaptor |
| 59 | Sub2API | Chat、Comp、Msg、Resp、Compact、Gemini、Mod、Alpha | Emb | ImgG、ImgE | 异步图像（配置） | 继承 New API 适配器；Audio、Rank、RT 和 Video 不支持 |
| 60 | New API | Chat、Comp、Msg、Resp、Compact、Gemini、Mod、Alpha | Emb | ImgG、ImgE | 异步图像（配置）、任务扩展（条件） | 无 RT。插件须声明支持 new_api 上游并显式绑定。绑定 `sora`、已上传的 `hjm_wan`、`hjm_c19` 或 `hjm_kling` 时，视频创建显式传入幂等键可按键找回。哈吉米插件适用下述回执保护。 |
| 61 | Task Plugin | 由插件声明。部分支持 Resp | 由插件声明 | ImgG、ImgE（条件） | 统一视频、异步图片、Tripo3D、原生任务路由（按插件） | 仅已启用的绑定、协议、模型及配置生效。下表列出本站插件，包括可选上传的 `hjm_wan`、`hjm_c19`、`hjm_kling` 和 `prompthubs_video`。这四种视频插件适用下述回执保护。卡藏视频逐单保留原上游连接，Muse 2 的通用任务入口与标准视频入口共享幂等键，托管视频支持安全跳转下载。独立上传的 `prompthubs_image` 仅承接已绑定渠道中、映射后与生效插件 `meta.models` 精确匹配的型号，支持专用图片回执、通用产物列表和鉴权下载。内置 Google 与 Vertex 的 Veo 参数规则见下文。统一视频创建入口传入幂等键时支持按键找回。 |
| 62 | vLLM | Chat、Comp、Resp、Msg（透传） | Emb（透传） | - | - | 内置 Advanced Custom 预设。模型目录与透传能力取决于上游 |
| 63 | SGLang | Chat、Comp、Resp、Msg（透传） | Emb（透传）、Rank（转换） | - | - | 内置 Advanced Custom 预设。排序转换至 /v1/rerank |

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
| 硬蒙版编辑 | `POST /v1/images/edits` 提交 `image`（多图用 `images` 或表单 `image[]`）、`mask` 和 `prompt`。首张图用作底图，表单中的图片使用同一种字段形式。使用同尺寸 PNG 蒙版，支持白色可编辑的灰度蒙版和完全透明处可编辑的 alpha 蒙版。内联或已下载的 PNG、JPEG、WebP 底图与蒙版尺寸不一致时，网关直接返回 HTTP 400。`file_uri`、HEIC 和 HEIF 底图由上游校验。 |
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

查询已有任务时，如果网关过载保护返回 HTTP 503，响应头 `Retry-After` 给出建议等待的秒数。OpenAI 格式的 `error.code` 为 `system_cpu_overloaded`、`system_memory_overloaded` 或 `system_disk_overloaded`。此时网关尚未执行本次查询，原任务仍由后台处理。请保留任务 ID，等待后重试原 GET 请求，持续过载时增加重试间隔并限制次数。不要重新提交生成请求。管理员可用响应头 `X-Oneapi-Request-Id` 在访问日志中核对触发资源及阈值。

rc.53 的内置任务插件由 `plugins/tasks/<key>/plugin.js` 注册。`plugins/custom/` 下的插件需在后台上传并启用。选择 61 号渠道时，保存 `setting.task_plugin_key`，配置该插件的上游地址、认证和模型。已有渠道沿用原来的开关和协议。名称相同的普通同步请求仍需经过渠道匹配。后台轮询必须启用，插件及对应模型必须处于可用状态。

| 61 号渠道绑定 | 客户端使用方式 | 旧任务兼容 |
| --- | --- | --- |
| `sora` | `POST /v1/videos` 和 `POST /v1/video/generations` 支持本地幂等 | 与类型 1、55 的普通 OpenAI 视频创建协议一致 |
| [`prompthubs_image`](../plugins/custom/prompthubs_image/README.md) | 卡藏图片 v1.1.0，独立上传并显式绑定。`Midjourney-V9-低并发` 文生图，`mj-v8.2` 支持参考图、HD、编辑和后续操作。只接受 JSON，按公开模型计次，反推使用独立别名 | 同步或异步上游回执均返回本站 202，后台查单沿用原地址和凭据。通用产物按原图顺序列出，可附四宫格。保留插件和原任务供查询与取图 |
| [`prompthubs_video`](../plugins/custom/prompthubs_video/README.md) | 卡藏视频独立上传，仅显式绑定 61 号渠道。v1.2.0 支持 S-2.0-官转、S-2.0-Fast、S-2.0-Mini、[`muse-video-2-稳定`](https://console.prompt-hubs.com/docs/model/muse-video-2-%E7%A8%B3%E5%AE%9A) 和 [`S-2.5-官转`](https://console.prompt-hubs.com/docs/model/S-2.5-%E5%AE%98%E8%BD%AC)。JSON 文字、混合参考、首尾帧。S-2.0 及 S-2.5 提供尾帧下载，仅 S-2.5 支持编辑、延长和样片升级 | 不接管同名普通渠道。按本站任务号查单和下载。包括 Muse 2 在内的旧任务支持托管视频跳转。新单使用原连接快照，旧单需核对原提交记录。仅采纳匹配原任务号的轮询回执。保留原插件版本和有效凭据 |
| [`hjm_kling`](../plugins/custom/hjm_kling/README.md) | 显式绑定 61 号渠道或 60 号任务扩展。哈吉米 [`kling-4.5`](https://relay.hjm-mb.com/docs/video.html#kling45) 支持文字、首帧或首尾帧，按请求秒数计价。[`kling-4.5-clip-xm`](https://relay.hjm-mb.com/docs/video.html#kling45xm) 必须有首帧，按条计价。仅 JSON | 新插件不接管已下架的 `kling-4.5-clip`。保留原任务号、原渠道和凭据。使用标准视频查单和鉴权下载 |
| [`hjm_c19`](../plugins/custom/hjm_c19/README.md) | 显式绑定 61 号渠道或 60 号任务扩展。以 JSON 提交 `seedance2.5-C19`，支持文本和有序图、视频、音频参考，按申请秒数和画质计费 | 单独上传，保留原插件、渠道及账号。使用标准视频查单和鉴权下载 |
| [`hjm_wan`](../plugins/custom/hjm_wan/README.md) | 显式绑定 61 号渠道或 60 号任务扩展。仅用 `POST /v1/videos` 提交 JSON，支持文本、图片和音频参考、首帧与首尾帧。`wan4.0` 按请求秒数，`wan4.0-clip` 按条，均可分画质定价 | 旧任务保留原插件版本记录。保留旧版本和渠道以继续查单和下载。同名模型不自动绑定，其他 WAN 渠道沿用原配置 |
| `fluxport_video` | `POST /v1/videos` 提交 `minimax-h3-满血`，支持模型别名。仅 JSON，202 后按任务号查单 | 类型 1、55 显式启用 FluxPort 时使用相同实现。普通 MiniMax 视频归 `hailuo`，Sora 归 `sora` |
| `alibaba` | 包括 `wanx-v1` 的受支持 Ali 异步模型可显式请求 202，普通同步图片请求按 `openai_image` 处理。异步提交支持本地幂等键 | 沿用 `async_image_ali` 及历史 17 号图片任务。同步模型排除项由 `qwen.sync_image_models` 控制 |
| `async_image_new_api` | 显式异步图片请求。按渠道填写真实上游模型或映射，保留扩展参数。显式幂等键在网关本地防重 | 沿用原平台、提交地址和认证快照 |
| `fluxport` | `midjourney-v8.2` 异步图片，支持父任务操作及按原图序号下载 | 保留既有 FluxPort 图片任务。一次操作返回多张图仍按一次计费 |
| `tripo3d` | 下表列出的上传、生成、网格处理及查询路径。免费上传由网关处理 | 已保存的任务 ID、凭据和查询路径继续有效，创建 ID 与作品 ID 分开核验 |

后台轮询按本地任务主键定位记录。批量查单只在同一平台、渠道和提交凭据内匹配上游编号。如果同批仍有编号冲突，冲突任务暂缓处理并记录警告，其余任务照常轮询。

任务插件提供请求描述、回执解析、状态转换及声明的用量字段。网关校验地址、请求参数、素材和计费数量，保存原始大整数 ID 和轮询凭据，负责幂等、结算及权限检查。官方同步 Go 渠道继续使用原转换器。通用插件的 `GET /v1/tasks/:key` 和产物接口按任务所有权或授权链接访问，原生路由由启用插件的声明决定。


| 客户端入口 | 支持的渠道类型 | 说明 |
| --- | --- | --- |
| `POST /v1/videos` | OpenAI、Sora、Gemini、Vertex AI、Ali、Kling、Jimeng、Vidu、VolcEngine、DoubaoVideo、MiniMax、支持 openai_video 的任务插件 | 统一视频创建入口。各渠道共享客户端提供的 `Idempotency-Key`。OpenAI / Sora 默认协议按映射后的模型名适配 SD2.5 线路 1 和多尺寸线路 3 的参考素材。显式选择 FluxPort 时接收 H3 JSON 并返回 202。卡藏 Muse 2 稳定版、S-2.0 三款及 S-2.5 官转通过 `prompthubs_video` 转为 `video.v1`，保留素材顺序、角色及音轨开关。S-2.0 及 S-2.5 需视频提交保护和分档表达式，S-2.5 样片升级也走此入口。哈吉米 WAN 4.0 通过已绑定的 `hjm_wan` 插件创建，每次一条。哈吉米 [C19](https://relay.hjm-mb.com/docs/video.html#seedance25-c19) 和可灵 4.5 分别绑定 `hjm_c19`、`hjm_kling`，客户端需提供 `Idempotency-Key` 才能防重。Google 和 Vertex 的 Veo 使用下述时长和画质优先级。 |
| `POST /v1/tasks/prompthubs_video` | 61 号渠道绑定卡藏视频的 Muse 2 | 兼容通用任务回执。与标准视频创建共享幂等键，改换入口重试返回 409。S-2.0 和 S-2.5 仍须走 `/v1/videos` |
| `GET /v1/video/submissions/lookup` | 上述视频任务渠道 | 使用原令牌和 `Idempotency-Key` 找回本地任务号，无需重新发送提示词和素材，不触发创建、轮询或扣费。 |
| `GET /v1/videos/:task_id` | 上述视频任务渠道 | 查询本系统任务。卡藏 S-2.0 及 S-2.5 请求尾帧且有可用结果时返回本站 last_frame_url。Sora、哈吉米 WAN、卡藏视频和 FluxPort 视频可用已耗尽额度的原令牌查单。C19 和哈吉米可灵 4.5 查单和下载均需有效且有可用额度的令牌。FluxPort 视频由后台轮询，客户端读取本地快照。旧版 Sora 的待确认或视频未就绪状态显示为 `processing`。 |
| `POST /v1/videos/:video_id/remix` | OpenAI、Sora | 只有 OpenAI 协议的 Sora/OpenAI 任务适配器实现真正的 remix 上游路径；FluxPort 配置拒绝 remix |
| `GET /v1/videos/:task_id/content`、`HEAD /v1/videos/:task_id/content` | 已完成且具有可代理内容的视频任务 | Sora、哈吉米 WAN 和卡藏视频任务可用已耗尽额度的原令牌下载。卡藏视频通过原渠道鉴权后可跳转至公网 HTTPS 地址，跳转请求不带凭据。插件视频按鉴权规则访问，历史视频渠道的公开链接及 H3 以不可猜测的任务号访问。图片、音频和 3D 任务不能通过视频链接下载。FluxPort 通过原任务的地址和密钥下载，支持断点续传，未就绪返回 409，过期返回 410。视频代理支持 `Range` / `If-Range`，并转发 `206` / `416` 状态；视频响应不透传会阻止浏览器直接播放的上游 CSP。旧版 Sora 的本站代理链接指向原任务的上游内容接口。 |
| `GET /v1/tasks/:task_id/artifacts/last_frame/content`、`HEAD` | 卡藏 S-2.0 三款及 S-2.5 官转成功任务，提交时开启 `return_last_frame` 且有可用尾帧 | 通过本站令牌或任务产物签名授权，允许已耗尽额度的原令牌。仅代理 JPEG、PNG、WebP，隐藏上游地址 |
| `GET /v1/tasks/:key/artifacts/video/content` | 有可读取视频产物的任务 | 校验所有权或授权链接。旧版 Sora 的代理下载使用与视频接口一致的原单绑定 |
| `POST /v1/video/generations`、`GET /v1/video/generations/:task_id` | 与统一视频任务渠道相同，哈吉米 WAN、C19、可灵 4.5 和卡藏视频使用标准入口创建 | 旧版兼容入口。哈吉米和卡藏插件的旧版 GET 保留通用结构，用户回执与标准查单共用公开字段。按键找回、创建幂等规则、SD2.5 线路 1 和多尺寸线路 3 的参考素材与统一入口一致。FluxPort 仍使用 H3 JSON 创建，旧版查询返回通用任务结构。Veo 沿用统一视频入口的计量规则。Gemini 和 Vertex 的视频任务进入成功或失败状态后直接返回本地结果。 |
| `/kling/v1/videos/text2video`、`/kling/v1/videos/image2video` 及查询路由 | Kling | Kling 官方格式兼容入口。哈吉米可灵 4.5 使用 `POST /v1/videos` |
| `POST /jimeng/` | Jimeng | 即梦官方格式入口 |
| `POST /v1/images/generations`，请求 `async=true` 或 Header `Prefer: respond-async` | 已配置异步图片协议的渠道或上表对应的 61 号插件渠道 | 按绑定选择 Ali、New API、FluxPort 或卡藏图片。卡藏图片也支持省略异步标记。同键跨异步协议重试返回 409，详见下文 |
| `GET /v1/images/generations/:task_id` | 异步图像任务 | 查询本系统任务。卡藏图片按原令牌校验，出图仅返回本站下载地址，反推返回经过滤的 `texts` |
| `GET /v1/images/submissions/lookup` | 卡藏图片已提交任务 | 原令牌和提交时的 `Idempotency-Key` 可找回本站回执。不会发起生成或扣费 |
| `GET /v1/tasks/:key/artifacts`、`GET /api/task/:task_id/artifacts` | 已提供产物列表的任务插件 | 卡藏图片自 v1.0.1 支持原令牌查询和控制台预览。返回 `image_0` 至 `image_3` 中实际存在的原图，另附可选 `grid`。仅返回本站签名地址 |
| `GET`、`HEAD /v1/tasks/:key/artifacts/:artifact_key/content` | 具备下载能力的任务插件 | 卡藏视频的成片与 `/v1/videos/:task_id/content` 共用下载策略。卡藏图片使用提交时的令牌或单项授权链接。签名预览复核原令牌有效性、IP 和模型权限。余额已用完仍可取回已付费结果 |
| `GET /v1/images/generations/:task_id/assets/:index` | FluxPort 和卡藏图片已完成的任务 | 原图序号从 0 开始。卡藏图片使用提交时的本站令牌下载，若返回四宫格还可用 `grid` 下载。上游密钥只在服务端使用 |
| `POST /v1/tripo3d/upload` | 旧渠道选择 FluxPort 异步协议，或 61 号渠道绑定 tripo3d | 上传一个文件，返回临时地址，不创建计费任务 |
| `POST /v1/tripo3d/generate` | 同上 | Tripo3D 3.1 / 3.0 文字、单图、多视角生成 |
| `POST /v1/tripo3d/mesh/segment`、`/v1/tripo3d/mesh/decimate`、`/v1/tripo3d/mesh/image2decimate` | 同上 | 拆分 GLB、重拓扑 FBX、图片生成低面模型，分别按对应的模型 ID 计价 |
| `GET /v1/tripo3d/query/:task_id`、`GET /v1/tripo3d/works/:task_id` | 同上 | 分别查询生成和网格处理任务。提交时的 New API 令牌即使额度用尽仍可查询原任务，禁用或过期则拒绝 |
| `/mj/submit/*`、`/mj/task/*`、`/mj/insight-face/*` | MjProxy、MjProxyPlus | 提交、换脸、查单和用户绘图日志过滤上游额度错误，保留本站余额提示和管理员诊断 |
| `/mj/image/:id` | MjProxy、MjProxyPlus | 正常图片流式转发。上游以 HTTP 200 返回文本错误时改为 502，不透传错误正文 |
| `/suno/submit/:action`、`/suno/fetch` | SunoAPI | Suno 专用任务集合 |

<a id="哈吉米视频回执保护"></a>

### 哈吉米和卡藏视频回执保护

- 卡藏 Muse 2 的通用任务入口和统一视频入口按用户、令牌和 `Idempotency-Key` 共享提交记录。同入口同请求重试返回原任务，改动请求或更换入口返回 409。断线后可用 `GET /v1/video/submissions/lookup` 找回。其他插件的通用任务入口不变。
- Muse 2 成片通过原任务的鉴权内容接口取回。每次下载重新请求该接口，支持旧任务的临时签名跳转。网关仅向公网 HTTPS 地址跟随跳转，清除渠道凭据、Cookie、自定义请求头和来源信息，保留单段 `Range`。下载不会触发生成或再次计费。
- 卡藏视频新单在私有数据中保存提交时的连接。编辑渠道只影响新请求，后台查单和托管下载使用原地址、原凭据及原连接设置。旧单未保存快照时，先核验原提交记录和当前渠道指纹。无法确认时暂停访问，不能用新账号的 404 给旧单退款。样片升级是新请求，仍需原渠道和原账号可用。
- 卡藏 S-2.0 三款及 S-2.5 走 `POST /v1/videos`。这四款需要标准入口解析素材和样片来源，使用通用任务入口会在扣费前拒绝。仅 S-2.5 已完成的 480p 样片可在提交起 7 天内用本站任务号升级一次。网关校验用户、公开名、原渠道和原账号，跨幂等键、令牌和档位防重。未发出或明确未受理可重新申请，超时或受理不明时先查原单。
- S-2.0 三款及 S-2.5 的 `callback_url` 由网关通知公网 HTTPS 443，发送本站终态回执，不跟随重定向。托管成片通过鉴权内容接口下载。官转成片直链及尾帧地址仅保存在私有状态，代理下载和跳转均使用不带渠道凭据的公网 HTTPS 连接。

- 适用于 60 号任务扩展和 61 号渠道绑定的 `hjm_kling`、`hjm_c19`、`hjm_wan`，以及 61 号渠道绑定的 `prompthubs_video`。按已保存的平台或执行快照识别历史任务，按插件审计标识识别历史日志。普通 OpenAI、Sora 和其他插件不会因模型同名而切换规则。
- 视频查单、通用任务详情和个人任务历史只展示本站任务号、公开模型、状态、进度等必要信息。保留可下载标志和待核对标志。上游任务号、映射、账号、余额、素材链接和原始错误不返回给用户。用户日志及导出保留本站计费信息，管理员按权限排查原任务。卡藏视频公开日志的 `usage_facts` 允许展示已记录的 `4k` 分辨率和布尔字段 `has_video`。未记录该字段时不推断其取值。
- 提交失败返回网关提示。断连、网关错误或受理回执无法解析时，请先核对原单。客户端应始终提供幂等键。
- 视频和产物下载经网关代理，支持 MP4、WebM、HEAD 与单段 Range。网关不转发上游错误正文、文件名或 ETag。插件无法提供下载请求时不回退到原始回执中的地址。

### 异步图像的重复提交保护

`POST /v1/images/generations` 显式传入 `Idempotency-Key` 后，Ali、New API、卡藏和 FluxPort 常规异步生成按用户和令牌共享提交记录。重试请保持原请求内容、协议及幂等键。相同协议下已入库的任务返回原任务号，改换协议或提交结果尚未确认时返回 409。FluxPort 的 modal 仍按父任务限制确认次数。Ali 和 New API 的幂等键只在网关使用，无键时沿用各自原流程。旧版本没有登记幂等键的历史请求无法补做判重。

### 卡藏 Midjourney V9 低并发与 V8.2

插件热更新后，网关按已启用版本的 `meta.models` 识别同协议的新型号。渠道仍需发布公开模型并配置按次价格，插件不会自动新增渠道、模型或售价。路由时核对当前声明，发单时再次核对该请求所用的插件版本。二次操作要求父子任务的公开名和映射后的上游型号都相同。新版本删除的型号不能再创建任务，已受理任务仍使用原有查单和取图机制。

- [V9 文档](https://console.prompt-hubs.com/docs/model/Midjourney-V9-%E4%BD%8E%E5%B9%B6%E5%8F%91)与[异步说明](https://console.prompt-hubs.com/docs#image-async)分别给出直接出图和先受理后查询两种回执。使用 61 号渠道上传并绑定 `prompthubs_image`，填写 `https://newapi.prompt-hubs.com`，开启后台轮询，配置公开模型的按次价格。单独上传 JS 需要网关已支持对应能力。
- 本站统一使用 `POST /v1/images/generations`，`n=1` 代表一组。拒绝流式和未声明的参数。V9 只支持文生图，上游使用同名路径。上游请求使用派生幂等键，后台通过 `GET /v1/tasks/{上游任务号}` 轮询。网关不向客户端返回该上游编号。这两个型号不走通用插件提交入口。
- [卡藏 mj-v8.2](https://console.prompt-hubs.com/docs/model/mj-v8.2) 由插件转换到上游 `POST /v1/midjourney/generations`，支持最多 5 张普通参考图、`hd` 和图像操作。`edits` 是此模型的 JSON 动作，不新增本站 `/v1/images/edits` 路由。二次操作以原令牌提交本站 `task_id`，核验成功后使用父任务原渠道、地址及凭据。流港 `midjourney-v8.2` 仍走原协议。
- `describe` 仅允许用以 `-describe` 结尾并映射到 `mj-v8.2` 的独立公开模型按次定价，成功时返回文本而无图片产物。该别名不能用于出图。供应商的文本成本不在本站自动折算。
- 同键同请求复用本站任务，发单状态不明时拒绝二次提交。调用方需在首次发送前保存唯一键，避免无键重试形成两单。原令牌额度耗尽后仍可查单、按键找回和下载已付费作品。明确失败退回预扣。只结算一次整组费用，下载、四宫格和结果张数不增加费用。
- 完成后按 `data[].url` 顺序下载 1–4 张原图，`grid_image_url` 仅在有四宫格时提供。签名源链接只在任务私有状态中使用。上游仅返回部分原图时按实际数量展示。与流港、MjProxy、普通图片渠道及卡藏视频插件各自独立。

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

可绑定 `tripo3d` 插件，也可单独配置 OpenAI 渠道。代理地址填 `https://api.uselg.top`，使用已开通 Tripo3D 分组的流港密钥。旧渠道在高级设置中启用异步生图，选择 FluxPort。创建任务时使用 JSON，无需 `async` 字段。不支持流式输出和骨骼绑定。详见[流港 Tripo3D 接口说明](https://uselg.top/docs?model=tripo3d-v3.1-20260211&group_id=169&offer_id=media_89f25209045bcf3b87db294d24fa57cc)。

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

### FluxPort 视频

按[流港 minimax-h3-满血 分组 105 的说明](https://uselg.top/docs?model=minimax-h3-%E6%BB%A1%E8%A1%80&group_id=105&offer_id=media_e9628c7ff83f20870b5b111de8f3b929)，单独添加 OpenAI 或 Sora 渠道，在高级设置中将视频协议设为 FluxPort（`settings.video_protocol=fluxport`）。地址填 `https://api.ai-media.vip`，选用已开通相应分组的密钥，开启后台任务轮询。模型名或渠道映射后的名称必须为 `minimax-h3-满血`。协议不按域名自动启用，独立于异步生图开关和 MiniMax 官方 Hailuo 渠道。

通过 `POST /v1/videos` 提交 JSON。以下示例中的素材地址需替换为可公开读取的 HTTP(S) 直链。纯文生视频时省略两个参考数组。

```json
{
  "model": "minimax-h3-满血",
  "prompt": "图一中的人物沿着图二的海边步道慢跑，脚步配合参考音乐的节拍。",
  "seconds": 8,
  "resolution": "1080p",
  "aspect_ratio": "1:1",
  "reference_images": ["https://example.com/person.png", "https://example.com/coast.png"],
  "reference_audios": ["https://example.com/music.mp3"]
}
```

- 网关要求显式传入画质和比例，避免猜测上游默认值。支持 768p、1080p 和文档列出的 `6:9`、`9:16`、`1:1`、`21:9`。整数时长按文档推荐范围限定为 3 到 15 秒，768p 另支持 30 秒。
- 参考图最多 9 张，参考音频最多 3 段，按数组顺序发送。每段音频最长 15 秒，由上游校验素材可读性、类型和时长。文档未承诺混用总上限。专用首尾帧、视频参考、额外采样步数、remix 和未声明字段会被拒绝。
- 在公开模型的按次定价中配置基础价格和两个画质档，开启「固定视频价格按时长计费」即可按输出秒数计价。文档分组列出的 768p、1080p 单价分别为每秒 0.08、0.11 美元。实际扣费取本站配置，未填的档位沿用基础价。
- 请求可带 `Idempotency-Key`（最多 200 字符）。网关在同一令牌下对同一键、路径、Content-Type 和原始请求体复用已入库任务。省略键时网关生成并回传。创建成功返回 202，使用 `Location` 中的公开任务 ID 查询。上游创建结果不明时不会自动重发或切换渠道，同键重试返回 409。请保留请求 ID，先核对上游受理情况。
- `GET /v1/videos/{id}` 使用原令牌读取本地进度。预扣用完额度后，原令牌仍可查询该任务，禁用或过期的令牌不能查询。后台至少间隔 5 秒轮询，遵守更长的 `poll_after_ms` 和 `Retry-After`。暂停和待确认状态保留为 `paused` 和 `pending_confirmation`。文件保存中或暂不可用时继续等待。明确失败或取消时按原预扣额度退款。
- 状态为 `completed` 且 `video_available=true` 后，通过 `GET /v1/videos/{id}/content` 下载。后台查询和下载固定使用提交时的上游地址与密钥，代理配置仍从原渠道读取。内容链接沿用现有公开访问规则，请妥善保管，并在文件过期前保存。已生成的文件过期不会触发退款。

### Google 与 Vertex 的 Veo 视频

未完成任务的实时查询和后台轮询通过同一条状态更新路径结算。已完成的任务不再向上游查询状态，过期的操作编号和延迟到达的响应不会改写终态。资源链接本身的有效期由上游决定。

两个内置插件按 `metadata.durationSeconds`、`duration`、`seconds` 的顺序取有效秒数，均缺省时使用 8 秒。时长可选 4、6、8 秒。画质按 `metadata.resolution`、顶层 `resolution`、`size` 推导值依次取用，默认 720p。显式分辨率支持 720p、1080p 和 4K。插件对传入的时长及分辨率别名逐项校验，使用同一组有效参数提交、预扣和结算。具体型号可用的组合仍受上游限制。

### MjProxy 的用户可见信息

上游明确返回额度不足的失败任务不会作为成功任务扣款或轮询。默认关闭通知时，网关从请求体和查询参数移除 `notifyHook`。若管理员启用直连通知，上游发往用户地址的回调不经过网关过滤。此项只适用于类型 2、5，FluxPort 的 Midjourney 使用独立协议。

### OpenAI 兼容视频

类型 1、55 的历史 Sora 任务优先使用保存的轮询地址、转义任务号与原认证。快照损坏时拒绝请求，禁止将原认证转发到重定向地址。没有快照的旧单仅在渠道仍兼容且凭据可匹配时使用当前渠道。本站代理结果从上游获取，避免请求自身。

OpenAI 和 Sora 渠道的视频协议只支持 OpenAI 和 FluxPort。未填写时默认使用 OpenAI，网关不会按上游域名切换协议。显式配置不支持的协议时，网关会拒绝视频提交，管理员需重新选择协议并核对地址。已保存的任务若记录了不支持的视频协议，网关将跳过上游轮询，查单、下载及 remix 返回 HTTP 410。

普通 OpenAI/Sora 视频渠道按兼容协议转发请求，上游实现仍需自行验证。创建和查询响应中的 `seconds` 可为 JSON 数字或字符串，`error` 可为字符串或包含 `message` 的对象；轮询收到 `pending_confirmation` 时继续等待并对客户端暂报 `processing`，收到明确的 `failed/cancelled` 时记录失败原因并结束任务。若上游明确返回 `status:"completed"` 且 `video_available:false`，任务继续轮询，对客户端暂报 `processing`，直到文件可下载。没有 `video_available` 字段的上游仍按 `completed` 判定成功。

#### 普通视频创建的重复提交保护

适用于 `POST /v1/videos` 和 `POST /v1/video/generations`。客户端在首次提交前生成并保存一个 `Idempotency-Key`（最多 200 个字符）。键只用于网关本地判重。不同令牌的键彼此独立。生成新视频时请换新键。

- 同一用户、同一令牌、同一键在这两个入口共享一次提交机会，覆盖普通 OpenAI、Sora、FluxPort H3 以及海螺等视频插件。无键时普通 OpenAI、Sora、哈吉米 WAN、卡藏视频和 H3 会生成并回传一个新键，其他插件保留原行为。两次无键请求可以分别生成和计费。各插件专用路由和 remix 不在此范围内。
- 已入库的同键重试返回原公开任务号和当前状态，已失败或已退款的任务也不会重新生成。普通视频返回 HTTP 200，H3 沿用 202。重试须保持入口、Content-Type 和 JSON 原始请求体一致，普通视频还要保持查询字符串一致。multipart 可更换自动生成的 boundary，字段顺序、各部分的头和内容须一致。更改请求或将原渠道协议从普通视频改为 H3（或反向）会返回 409。
- 首单仍在提交时返回 409（`idempotency_in_progress`）。网关发出创建请求后不自动重发或切换渠道。普通视频在客户端断开后仍会在超时范围内接收回执并保存原单。只有确定尚未发出请求时（如本地校验失败），才能修正后复用原键。
- 若响应丢失，用原令牌和原 `Idempotency-Key` 请求 `GET /v1/video/submissions/lookup`。返回 200 时按 `id` 继续查单。404 表示当前令牌下未找到该键，409 表示已登记但尚无可用回执，410 表示原任务已不可用。这些状态均不能证明上游未受理。请保留请求编号核实，避免换键重发。
- 令牌在预扣后用完额度仍可找回原单，不能新建任务。若原渠道停用，已保存的回执仍可找回。已禁用、撤销、过期或无权访问原模型的令牌不能通过该接口找回任务。退款后仅在令牌因额度耗尽而暂停、未过期且余额已为正时恢复可用。

#### SD2.5 参考素材

使用 OpenAI 或 Sora 渠道的默认 OpenAI 视频协议，通过 `POST /v1/videos` 或 `POST /v1/video/generations` 提交 JSON。客户端继续使用本站公开模型名，网关根据渠道映射后的完整模型名选择流港分组 104 的字段格式。两条线路都要求非空 `prompt` 和 5–30 秒的整数时长 `seconds`，兼容整数形式的字符串。每次生成一条视频，允许传 `n: 1`，转发时省略。

| 映射后的上游模型 | 参考素材字段 | 画质和比例 | 采用上游计费方式时的本站配置 |
| --- | --- | --- | --- |
| [`SD2.5-301010-线路1`](https://uselg.top/docs?model=SD2.5-301010-%E7%BA%BF%E8%B7%AF1&group_id=104&offer_id=media_3ed6f7f091e2b842616883cea4d1a744) | `images`、`videos`、`audios`，公网 HTTPS 直链 | 固定 720p，转发时省略 `resolution`。支持 21:9、16:9、4:3、1:1、3:4、9:16 | 按条定价，关闭「固定视频价格按时长计费」 |
| [`SD2.5-多尺寸-线路3`](https://uselg.top/docs?model=SD2.5-%E5%A4%9A%E5%B0%BA%E5%AF%B8-%E7%BA%BF%E8%B7%AF3&group_id=104&offer_id=media_7a0e01abc5971403c41edba034d74665) | `reference_images`、`reference_videos`、`reference_audios`，公网 HTTP(S) 直链。首尾帧分别用 `start_frame`、`end_frame` 两个单独的地址 | 480p、720p、1080p，默认 720p。文档列出 16:9、9:16、1:1，默认 16:9 | 在公开模型下配置画质档单价，开启「固定视频价格按时长计费」 |

- 定价按公开模型的现有设置执行，接入线路 1 时请核对按条开关，接入线路 3 时请核对画质单价与按秒开关。两条线路结算时，`seconds` 或 `duration` 必须为 5–30 秒的整数或整数字符串，不能超过申请时长，两者同时出现须一致。无效值不会用于追加扣费或退款。按秒计费的合法较短结果正常退差。
- 两条线路的普通用户查单回执仅包含公开任务信息。下载使用网关内容地址，避免回传上游素材地址、凭据、额度及内部任务号。
- 两条线路均接受表中两套参考数组名。图片也可用 `image_urls` 数组，或单个 `image`、`input_reference` 地址。同类素材只填一个字段，未使用的字段请省略。最多 30 张参考图、10 段视频和 10 段音频，按原顺序保留重复位置。普通参考图不会自动作为首尾帧使用。
- 多尺寸线路 3 兼容 `duration`、`ratio` 和常用像素尺寸 `size`。例如 `1920x1080` 转成 `resolution: "1080p"` 和 `aspect_ratio: "16:9"`。提交与计费使用同一组参数。字段冲突、素材超限或无法识别的尺寸在预扣前返回 400。
- 画布还提供 4:3、3:4、21:9 和 `adaptive`。线路 3 会原样转发这些比例，由上游决定是否支持。
- 其他走 OpenAI 兼容视频通用校验的模型保留 `reference_images`、`reference_videos`、`reference_audios`、`image_urls`、`videos`、`audios`、`aspect_ratio` 和 `ratio` 的原字段名。实际支持情况取决于上游。
- Sora 插件的普通创建请求仅允许单条输出，`n` 可省略或为 1。`seconds` 和 `duration` 同时提供时须为相同的有效整数时长。原生 Sora 的 JSON 和 multipart 请求均在预扣前校验，冲突时返回 400。

#### 统一视频计价

卡藏视频的公开别名只要在所有启用渠道中均绑定到该插件的同一型号，价格目录就按结算顺序取用量表达式。优先级从高到低为别名插件覆盖、映射目标插件覆盖、别名模型表达式、映射目标模型表达式。混用不同渠道或不同目标时请分开设置公开名，避免一条报价对应多种结算。已受理任务仍按原计费快照结算。

卡藏 Muse 2 稳定版仅支持 720p，每次一条。按公开模型名配置每秒售价并开启时长计费。预扣使用 `duration_seconds`（4–30 秒，默认 10 秒）。成功回执明确给出更短且有效的整数秒数时按短时长结算，缺失、异常或超出预扣时长时保留原价。素材不参与倍率，失败退回预扣。

卡藏 S-2.0-官转、S-2.0-Fast 和 S-2.0-Mini 每次一条，4–15 秒，默认 5 秒、720p。混合参考最多 9 图、3 视频、3 音频，共 15 项。按视频出现顺序逐段提供 `referenceVideoDurations`，单段与合计最多 15 秒。成对的首尾帧与普通参考互斥。不支持编辑、延长和样片。官转采用下述六档。Fast 和 Mini 仅按输出秒数和 480p、720p 两档计费，用量表达式不能引用 `has_video`。参考视频时长不计费。

卡藏 S-2.5 官转每次一条，4–30 秒，默认 5 秒。普通参考支持 30 图、10 视频、10 音频，最多 50 项。首帧可单独使用，尾帧必须与首帧配对，帧与普通参考互斥。视频编辑和延长须有源片。480p 和 720p 各一档，1080p、4k 各分有无参考视频两档。按输出秒数计费，样片和升级分别计价，升级继承样片有效秒数与参考视频标记。必须配置包含 `seconds`、`resolution`、`has_video` 的用量表达式，示例见[插件说明](../plugins/custom/prompthubs_video/README.md)。成功回执的短时长结算规则与 Muse 2 相同。

统一视频任务的按次定价可配置 480p、720p、768p、1080p、2K 单价；OpenAI/Sora（含 FluxPort）、Ali、Gemini/Vertex、Vidu、Hailuo、DoubaoVideo 按有效上游画质匹配，未配置档位保留原计费。命中画质价格后不重复应用内置分辨率倍率，计费与结算策略见 [按次视频画质定价](video-resolution-pricing.md)。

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
