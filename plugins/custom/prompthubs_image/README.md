# 卡藏图片插件 v1.0.1

独立任务插件 `prompthubs_image` 支持 [Midjourney V9 低并发](https://console.prompt-hubs.com/docs/model/Midjourney-V9-%E4%BD%8E%E5%B9%B6%E5%8F%91)。每次提交一组文生图，最多返回四张原图。上游提供四宫格时另附预览地址。每组使用一次本站按次价格，预览不计入原图数量。

## 管理员安装

1. 先使用包含本次图片任务支持的网关版本。旧版网关缺少专用路由、幂等和下载保护，单独上传 JS 无法启用此线路。
2. 在「任务插件」上传 [plugin.js](plugin.js)，核对标识 `prompthubs_image` 和版本 `1.0.1`，再激活并启用。以后更新使用同一标识。保留现有的 `prompthubs_video` 插件和渠道。
3. 新建「任务插件」类型的渠道（类型 61），选择「卡藏图片」，填写 `https://newapi.prompt-hubs.com` 和有该模型权限的凭据。启用后台任务轮询。无需开启普通 OpenAI 渠道的异步图片选项。
4. 模型名填 `Midjourney-V9-低并发`，或在模型列表发布别名 `mj-v9`，将其映射到 `Midjourney-V9-低并发`。如需隐藏真实型号，请对外使用别名。建议先用独立测试分组和唯一别名，避免同组其他渠道参与调度。
5. 为实际公开名配置**按次价格**并确认分组倍率。网关不自动设置售价。缺少按次价格或设置成用量表达式时，生成会在请求上游前被拒绝。
6. 回退前先停止接收该插件新单，保留旧插件、轮询和原凭据，等在途任务结束后再切换。已受理任务沿用提交时保存的上游地址和密钥。

## 创建图片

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

先升级网关，再上传并激活 v1.0.1。保留原插件标识和渠道配置。v1.0.0 已完成的任务可复用保存的图片状态，原图链接须仍然有效。将 `TaskPublicAddress` 或备用的 `ServerAddress` 配为浏览器可访问的本站地址。

- 控制台从任务日志打开产物，或用原令牌访问 `GET /v1/tasks/{task_id}/artifacts`。未完成或已丢弃结果的任务不列出图片。
- `artifacts` 按专用回执中的原图顺序返回 `image_0` 到 `image_3`，实际数量为 1 至 4 张。若有四宫格，最后一项为 `grid`。两种方式均不增加计费。
- 每个 `content_url` 都是本站单项授权链接，可直接 GET 或 HEAD。链接持有者可以查看对应图片，请勿公开分享。签名预览仍需原令牌有效且满足模型和 IP 限制。使用不带签名的产物内容路径时须携带原令牌。

## 离线检查

```sh
new-api plugin lint plugin.js
new-api plugin test plugin.js --fixture golden.json
```

[回放样例](golden.json)使用模拟响应，不会触发上游生成。
