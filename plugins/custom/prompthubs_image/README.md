# 卡藏图片插件 v1.1.0

独立任务插件 `prompthubs_image` 支持 [Midjourney V9 低并发](https://console.prompt-hubs.com/docs/model/Midjourney-V9-%E4%BD%8E%E5%B9%B6%E5%8F%91) 和 [mj-v8.2](https://console.prompt-hubs.com/docs/model/mj-v8.2)。每次提交一组，最多返回四张原图。上游提供四宫格时另附预览地址。每组使用一次本站按次价格，预览不计入原图数量。

## 管理员安装

1. 先升级到支持 `mj-v8.2` 及本站父任务校验的网关版本。仅支持 V9 的网关即使更新 JS 也无法路由 V8.2。网关更新后，绑定渠道按已启用插件的 `meta.models` 精确匹配映射后的型号。后续同协议新型号可通过上传和激活插件更新，仍需单独配置渠道模型及售价。
2. 在「任务插件」上传 [plugin.js](plugin.js)，核对标识 `prompthubs_image` 和版本 `1.1.0`，再激活并启用。以后更新使用同一标识。保留现有的 `prompthubs_video` 插件和渠道。
3. 新建「任务插件」类型的渠道（类型 61），选择「卡藏图片」，填写 `https://newapi.prompt-hubs.com` 和有该模型权限的凭据。启用后台任务轮询。无需开启普通 OpenAI 渠道的异步图片选项。
4. 已有卡藏图片渠道可保留 `Midjourney-V9-低并发` 和原映射，新增 `mj-v8.2`。也可在模型列表发布别名，例如把 `mj-v9` 映射到 `Midjourney-V9-低并发`，将 `studio-hd` 映射到 `mj-v8.2`。流港的 `midjourney-v8.2` 不是此插件的模型名。如需隐藏真实型号，请对外使用别名。建议先用独立测试分组和唯一别名，避免同组其他渠道参与调度。
5. 为实际公开名配置**按次价格**并确认分组倍率。网关不自动设置售价。缺少按次价格或设置成用量表达式时，生成会在请求上游前被拒绝。
6. 热更新时请兼容旧任务的查询路径及回执格式。后台查单使用当前生效的版本。若要切换到不兼容的版本，先停止接收该插件新单，保留旧插件、轮询和原凭据，等在途任务结束后再切换。已受理任务沿用提交时保存的上游地址和密钥。

## 创建 V9 图片

以下命令在已配置上述别名的测试站执行。请设置本站地址和本站令牌。一次新创作保存一个新的 `Idempotency-Key`，同一请求重试时原样复用。

```sh
export GATEWAY='http://localhost:3000'
export TOKEN='<本站令牌>'
export KEY="$(uuidgen)"
curl -i "$GATEWAY/v1/images/generations" \
  -H "Authorization: Bearer $TOKEN" \
  -H "Idempotency-Key: $KEY" \
  -H 'Content-Type: application/json' \
  -d '{"model":"mj-v9","prompt":"秋日湖畔，薄雾，远山倒影","size":"16:9","n":1,"response_format":"url","async":true}'
```

- 使用 JSON。提示词为 1 至 8000 个字符，不能包含 `--`、`{` 或 `}`。仅支持文生图，禁止参考图和编辑请求。
- `size` 默认 `1:1`，使用 `W:H`，两边取 1 至 999 的整数，长边不超过短边的 14 倍。
- `n` 固定为 1，表示一组。`response_format` 只接受 `url`。不支持流式、Base64、MJ 操作按钮、未列出的额外选项或强制同步。
- 可用 `async: true` 或 `Prefer: respond-async` 选择异步图片渠道。命中本插件时省略两者也返回 HTTP 202 和本站任务号。网关不会把这些异步开关转发给卡藏。
- [卡藏异步说明](https://console.prompt-hubs.com/docs#image-async)给出了 Midjourney 专用入口和兼容入口。本插件按型号页使用兼容的 `POST /v1/images/generations`。上游直接出图或先返回任务号都可处理。异步任务由后台请求上游 `GET /v1/tasks/{id}`，客户端始终查询本站。

## 创建 V8.2 图片

本站入口仍为 `POST /v1/images/generations`，插件把 `mj-v8.2` 转到上游 `POST /v1/midjourney/generations`，后台使用原凭据查单。与 V9 相同，每个独立操作用新幂等键，重试复用原键和原始请求。以下示例沿用前述环境变量。

```sh
export KEY="$(uuidgen)"
curl -i "$GATEWAY/v1/images/generations" \
  -H "Authorization: Bearer $TOKEN" \
  -H "Idempotency-Key: $KEY" \
  -H 'Content-Type: application/json' \
  -d '{"model":"mj-v8.2","prompt":"保留产品外形，改为自然光摄影","image":"https://storage.googleapis.com/generativeai-downloads/images/scones.jpg","size":"16:9","hd":true,"raw":false,"seed":0,"n":1}'
```

- 普通生成需要 1 到 1023 个字符的 `prompt`。画幅填 `size` 或 `aspect_ratio`，默认 `9:16`，支持 `auto`、`1:1`、`3:2`、`4:3`、`5:4`、`16:9`、`21:9` 及各自倒数。`hd: true` 请求 2K，默认 1K。两档共用本站按次价。画质 `quality` 填字符串 `"0.25"`、`"0.5"`、`"1"` 或 `"2"`。
- 普通参考图用单张 `image`、1 到 5 张 `images` 或 `media_inputs` 三选一。后者接收 `{"kind":"image","role":"reference","url":"https://example.org/input.png"}` 组成的数组。可传公网 HTTPS 地址或 PNG、JPEG、WebP、GIF 的 Base64 图片数据地址。
- 支持风格参考 `sref`、`sw`，普通生成还可传深度参考 `dref`、`dw`。本版本按型号参数表限制 `dw` 为 0 到 100。依照版本说明拒绝 `cref` 和 `oref`。可用 `iw`、`seed`、`raw`、`tile`、`stylize`、`chaos`、`weird`、`stop` 和 `negative_prompt`（也可写 `no`）。
- 仍固定 `n=1`、非流式、异步、URL 回执。额外字段及不匹配的素材会在提交前被拒绝。通用 `/v1/images/edits` 不接收本插件的编辑操作。

### 动作及计费

动作可用 `action` 或 `operation` 指定。放大示例中的 `task_id` 是本站返回的已完成任务号。每次新动作独立计一次，下载及轮询免费。

```json
{ "model": "mj-v8.2", "action": "upscale", "task_id": "task_example", "index": 2 }
```

| 动作                                                      | 输入与限制                                                                                                                   |
| --------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------- |
| `blend`                                                   | 2 到 4 张图，可用 `dimensions` 设为 `SQUARE`、`PORTRAIT` 或 `LANDSCAPE`。指定 `size` 时以其为准                              |
| `edits`                                                   | 1 到 4 张图，另带 `prompt`                                                                                                   |
| `upscale`、`variation`、`high_variation`、`low_variation` | 本站 `task_id` 和 `index`，从 1 开始，最多 4，不能超出实际返回数量                                                           |
| `remix_strong`、`remix_subtle`                            | 同上，另带新 `prompt`                                                                                                        |
| `reroll`                                                  | 本站 `task_id`，无需序号                                                                                                     |
| `pan`、`zoom`                                             | 先放大单图，再用放大后的本站任务号和原格序号。平移需 `direction`，取 `left/right/up/down`。扩图可填正数 `zoom_ratio`，默认 2 |
| `describe`                                                | 1 张图，仅允许下述独立别名。返回 `texts` 数组，无图片产物                                                                    |

二次操作需要相同用户、令牌、分组和公开模型，网关锁定原渠道及其原凭据。上游不提供可核验的按钮列表，因此只用序号和方向，不接受裸 `custom_id` 或上游任务号。动作序号从 1 开始，下载路径从 0 开始。

上游对反推文本单独计费。若要启用反推，请额外发布以 `-describe` 结尾的模型名，例如将 `mj-v8.2-describe` 映射到 `mj-v8.2`，为它单独配置本站每次成功反推的售价。该别名不能用于出图，普通出图名也不能用于反推。本站不按供应商文本成本自动结算。上游文档未展示反推回执样例，插件仅接收 `result.data` 下的 `descriptions`、`prompts`、`texts` 或 `text` 字符串或字符串数组，未识别或含敏感信息的内容按失败处理。

## 查询、取图和找回

保存 202 回执中的 `task_id`。按 `Retry-After` 提示查询，本地状态为 `queued`、`in_progress`、`completed` 或 `failed`。响应样例如下。

```json
{
  "id": "task_example",
  "task_id": "task_example",
  "object": "image.generation.task",
  "model": "mj-v9",
  "status": "completed",
  "progress": 100,
  "data": [
    { "url": "/v1/images/generations/task_example/assets/0" },
    { "url": "/v1/images/generations/task_example/assets/1" },
    { "url": "/v1/images/generations/task_example/assets/2" },
    { "url": "/v1/images/generations/task_example/assets/3" }
  ],
  "grid_image_url": "/v1/images/generations/task_example/assets/grid"
}
```

```sh
export TASK_ID='<本站任务号>'
curl "$GATEWAY/v1/images/generations/$TASK_ID" -H "Authorization: Bearer $TOKEN"
curl -f "$GATEWAY/v1/images/generations/$TASK_ID/assets/0" -H "Authorization: Bearer $TOKEN" -o original-0.png
curl "$GATEWAY/v1/images/submissions/lookup" -H "Authorization: Bearer $TOKEN" -H "Idempotency-Key: $KEY"
```

- 遍历实际返回的 `data[].url`，按顺序逐张取回。只有上游提供时才返回 `grid_image_url`。不切割四宫格，不重复图片凑数。临时链接可能过期，请及时保存。网关只代理下载，不永久存储图片。
- 查询、按键找回及下载使用原令牌。原令牌额度耗尽仍可取回已付费任务，令牌过期、被禁用或失去模型权限则无法访问。不要把令牌放入链接。
- 幂等键最长 200 个字符。相同用户、令牌、键和相同原始请求可复用回执。更改请求内容、切换到其他异步协议或前一次提交尚未确认会返回 409。New API 或 Ali 先受理的带键异步请求也会阻止卡藏重复接单。未填写键时系统会生成并回传，两个未带键的独立请求会分别计费。
- 网络中断可通过上面的 `lookup` 按键找回，无需重新生成。上游是否受理无法确认时，网关阻止同键再次发单。此时请保留键和本站请求 ID 核对，避免换键重发。明确失败的任务退回预扣，查单、下载和回执重放不另收费。
- 用户回执仅含本站地址和公开任务号。网关验证公网 HTTPS 图片地址及重定向，不将上游鉴权、客户端令牌或 Cookie 发给图片存储站。

## 通用产物和控制台预览

先升级网关，再上传并激活 v1.1.0。保留原插件标识和渠道配置。v1.0.0 已完成的任务可复用保存的图片状态，原图链接须仍然有效。将 `TaskPublicAddress` 或备用的 `ServerAddress` 配为浏览器可访问的本站地址。

- 控制台从任务日志打开产物，或用原令牌访问 `GET /v1/tasks/{task_id}/artifacts`。未完成或已丢弃结果的任务不列出图片。
- `artifacts` 按专用回执中的原图顺序返回 `image_0` 到 `image_3`，实际数量为 1 至 4 张。若有四宫格，最后一项为 `grid`。两种方式均不增加计费。
- 每个 `content_url` 都是本站单项授权链接，可直接 GET 或 HEAD。链接持有者可以查看对应图片，请勿公开分享。签名预览仍需原令牌有效且满足模型和 IP 限制。使用不带签名的产物内容路径时须携带原令牌。

## 离线检查

```sh
new-api plugin lint plugin.js
new-api plugin test plugin.js --fixture golden.json
```

[回放样例](golden.json)使用模拟响应，不会触发上游生成。
