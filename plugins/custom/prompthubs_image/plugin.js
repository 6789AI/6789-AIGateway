// Standalone task driver. The host owns billing, deduplication and authenticated image downloads.
const MJ82 = "mj-v8.2";
const MJ9 = "Midjourney-V9-低并发";
const FIELDS = ["model", "prompt", "size", "n", "response_format", "async", "stream"];

export const meta = {
  apiVersion: 1,
  key: "prompthubs_image",
  name: { en: "Prompt Hubs Image", zh: "卡藏图片" },
  description: {
    en: "Midjourney V9 low concurrency and v8.2 with references, HD and follow-up actions.",
    zh: "Midjourney V9 低并发和 V8.2。V8.2 支持参考图、2K 和后续操作，按次计费。",
  },
  author: { name: "6789AI" },
  version: "1.1.0",
  models: [MJ9, MJ82],
  upstreams: ["vendor"],
  fetchMode: "per_task",
};

function apiRoot(ctx) {
  return ctx.baseUrl.replace(/\/+$/, "").replace(/\/v1(?:\/(?:images|midjourney)\/generations)?$/, "");
}

function auth(ctx) {
  if (!ctx.apiKey) throw new Error("Missing image credentials");
  return { Authorization: "Bearer " + ctx.apiKey };
}

const V82_OPTIONS = ["raw", "tile", "hd", "quality", "negative_prompt", "seed", "stylize", "chaos", "weird", "stop", "iw", "sw", "dw", "sref", "dref"];
const V82_FIELDS = [
  ...FIELDS,
  ...V82_OPTIONS,
  "no",
  "aspect_ratio",
  "image",
  "images",
  "media_inputs",
  "action",
  "operation",
  "task_id",
  "index",
  "zoom_ratio",
  "direction",
  "dimensions",
];
const SIZES = ["auto", "1:1", "3:2", "2:3", "4:3", "3:4", "5:4", "4:5", "16:9", "9:16", "21:9", "9:21"];
const GRID_ACTIONS = ["upscale", "variation", "high_variation", "low_variation", "remix_strong", "remix_subtle"];
const SINGLE_ACTIONS = ["pan", "zoom"];

function imageAction(req) {
  const { action, operation } = req;
  if (action === undefined && operation === undefined) return "imagine";
  const value = action === undefined ? operation : action;
  if (typeof value !== "string" || (action !== undefined && operation !== undefined && operation !== "change")) throw new Error("Invalid image action");
  const name = value.toLowerCase();
  if (!["imagine", "blend", "edits", "describe", "reroll", ...GRID_ACTIONS, ...SINGLE_ACTIONS].includes(name)) throw new Error("Invalid image action");
  return name;
}

function validReference(value) {
  if (validImageURL(value)) return true;
  if (typeof value !== "string") return false;
  const prefix = /^data:image\/(?:png|jpe?g|webp|gif);base64,/i.exec(value);
  if (!prefix) return false;
  const payload = value.slice(prefix[0].length);
  return payload.length > 0 && payload.length % 4 === 0 && /^[a-z0-9+/]+={0,2}$/i.test(payload);
}

function referenceImages(req) {
  const sources = ["image", "images", "media_inputs"].filter((name) => req[name] !== undefined);
  if (!sources.length) return [];
  if (sources.length > 1) throw new Error("Invalid image reference");
  let images = req.image !== undefined ? [req.image] : req[sources[0]];
  if (!Array.isArray(images) || !images.length || images.length > 5) throw new Error("Invalid image reference count");
  if (req.media_inputs !== undefined) {
    images = images.map((item) => {
      if (item?.kind !== "image" || item.role !== "reference" || Object.keys(item).some((key) => !["url", "kind", "role"].includes(key))) {
        throw new Error("Invalid image reference");
      }
      return item.url;
    });
  }
  if (!images.every(validReference)) throw new Error("Invalid image reference");
  return images;
}

function parentAction(req, action, parent) {
  if (!parent || req.task_id !== parent.taskId || !parent.taskId || !Number.isInteger(parent.imageCount) || parent.imageCount < 1 || parent.imageCount > 4) {
    throw new Error("Invalid parent image task");
  }
  const single = SINGLE_ACTIONS.includes(action);
  const enlarged = parent.action === "upscale" || SINGLE_ACTIONS.includes(parent.action);
  if (single !== enlarged || (single && parent.imageCount !== 1)) throw new Error("Invalid parent image task");
  const body = { task_id: taskID(parent.upstreamTaskId) };
  if (action === "reroll") {
    if (req.index !== undefined) throw new Error("Invalid image action parameters");
  } else {
    // A pan/zoom index can refer to the original cell that was enlarged.
    if (!Number.isInteger(req.index) || req.index < 1 || req.index > (single ? 4 : parent.imageCount)) throw new Error("Invalid image action parameters");
    body.index = req.index;
  }
  if (action === "pan") {
    if (!["left", "right", "up", "down"].includes(req.direction)) throw new Error("Invalid image action parameters");
    body.direction = req.direction;
  }
  if (req.zoom_ratio !== undefined) {
    if (!Number.isFinite(req.zoom_ratio) || req.zoom_ratio <= 0) throw new Error("Invalid image action parameters");
    body.zoom_ratio = req.zoom_ratio;
  }
  return body;
}

function v82Body(req, parent, publicModel) {
  const action = imageAction(req);
  // Text descriptions and image jobs have different supplier pricing. The
  // gateway prices public models per request, so keep their aliases disjoint.
  if ((action === "describe") !== /-describe$/i.test(publicModel)) throw new Error("Use a dedicated -describe model for image descriptions");
  const followUp = GRID_ACTIONS.includes(action) || SINGLE_ACTIONS.includes(action) || action === "reroll";
  const images = referenceImages(req);
  if (
    (action === "blend" && (images.length < 2 || images.length > 4)) ||
    (action === "edits" && (images.length < 1 || images.length > 4)) ||
    (action === "describe" && images.length !== 1) ||
    (followUp && images.length)
  )
    throw new Error("Invalid image reference count");
  if (
    (!followUp && (parent || req.task_id !== undefined || req.index !== undefined)) ||
    (action !== "pan" && req.direction !== undefined) ||
    (action !== "zoom" && req.zoom_ratio !== undefined) ||
    (action !== "blend" && req.dimensions !== undefined) ||
    (action !== "imagine" && (req.dref !== undefined || req.dw !== undefined))
  )
    throw new Error("Invalid image action parameters");

  const body = { model: MJ82, n: 1 };
  if (action !== "imagine") {
    if (req.operation === "change") {
      body.operation = "change";
      body.action = action.toUpperCase();
    } else if (req.operation !== undefined) body.operation = action;
    else body.action = action;
  }
  if (followUp) Object.assign(body, parentAction(req, action, parent));
  if (req.prompt !== undefined || action === "imagine" || action === "edits" || action.startsWith("remix_")) {
    const prompt = req.prompt;
    if (typeof prompt !== "string" || !prompt.trim() || prompt.length > 2046 || Array.from(prompt).length > 1023) {
      throw new Error("Prompt must contain 1 to 1023 characters");
    }
    body.prompt = prompt;
  }
  if (images.length) {
    if (req.image !== undefined) body.image = req.image;
    else body.images = images;
  }
  if (req.dimensions !== undefined) {
    if (!["SQUARE", "PORTRAIT", "LANDSCAPE"].includes(req.dimensions)) throw new Error("Invalid image action parameters");
    body.dimensions = req.dimensions;
  }
  if (req.size !== undefined && req.aspect_ratio !== undefined && req.size !== req.aspect_ratio) throw new Error("Invalid image aspect ratio");
  const size = req.size === undefined ? req.aspect_ratio : req.size;
  if (size !== undefined) {
    if (!SIZES.includes(size)) throw new Error("Invalid image aspect ratio");
    body.size = size;
  } else if (action === "imagine" || action === "edits") body.size = "9:16";

  for (const key of ["raw", "tile", "hd"]) {
    if (req[key] !== undefined && typeof req[key] !== "boolean") throw new Error("Invalid image parameter");
  }
  if (req.quality !== undefined && !["0.25", "0.5", "1", "2"].includes(req.quality)) throw new Error("Invalid image parameter");
  if (req.seed !== undefined && !Number.isSafeInteger(req.seed)) throw new Error("Invalid image parameter");
  for (const [key, max] of Object.entries({ stylize: 1000, chaos: 100, weird: 3000, stop: 100, iw: 3, sw: 1000, dw: 100 })) {
    const value = req[key];
    if (value !== undefined && (!Number.isFinite(value) || value < (key === "stop" ? 10 : 0) || value > max)) throw new Error("Invalid image parameter");
  }
  for (const key of ["sref", "dref"]) {
    if (req[key] !== undefined && !validReference(req[key])) throw new Error("Invalid image reference");
  }
  if (req.no !== undefined) {
    if (typeof req.no !== "string" || req.negative_prompt !== undefined) throw new Error("Invalid image parameter");
    body.negative_prompt = req.no;
  }
  if (req.negative_prompt !== undefined && typeof req.negative_prompt !== "string") throw new Error("Invalid image parameter");
  for (const key of V82_OPTIONS) {
    if (req[key] !== undefined) body[key] = req[key];
  }
  return body;
}

export function buildSubmitRequest(ctx) {
  if (ctx.promptHubsImage !== true || typeof ctx.idempotencyKey !== "string" || !/^[a-zA-Z0-9._-]{1,191}$/.test(ctx.idempotencyKey)) {
    throw new Error("Protected image submission is required");
  }
  const model = ctx.upstreamModel || ctx.model;
  if (model !== MJ82 && model !== MJ9) throw new Error("Unsupported image model");
  const req = ctx.requestBody;
  if (!req || typeof req !== "object" || Array.isArray(req) || ctx.files?.length) throw new Error("Only JSON image generation is supported");
  const fields = model === MJ82 ? V82_FIELDS : FIELDS;
  if (Object.keys(req).some((key) => !fields.includes(key))) throw new Error("Unsupported image field");
  if ((req["async"] !== undefined && req["async"] !== true) || (req.stream !== undefined && req.stream !== false)) {
    throw new Error("Only asynchronous non-streaming image tasks are supported");
  }
  if (req.n !== undefined && req.n !== 1) throw new Error("n must be 1");
  if (req.response_format !== undefined && req.response_format !== "url") throw new Error("Only response_format=url is supported");
  const body = model === MJ82 ? v82Body(req, ctx.imageParent, ctx.model) : v9Body(req);
  const path = model === MJ82 ? "/v1/midjourney/generations" : "/v1/images/generations";
  return {
    method: "POST",
    url: apiRoot(ctx) + path,
    headers: { ...auth(ctx), "Content-Type": "application/json", "Idempotency-Key": ctx.idempotencyKey },
    body,
  };
}

function v9Body(req) {
  const prompt = req.prompt;
  if (typeof prompt !== "string" || !prompt.trim() || prompt.length > 16000 || Array.from(prompt).length > 8000) {
    throw new Error("Prompt must contain 1 to 8000 characters");
  }
  if (/--|[{}]/.test(prompt)) throw new Error("Prompt cannot contain -- or braces");
  const size = req.size === undefined ? "1:1" : req.size;
  if (typeof size !== "string" || !/^[1-9]\d{0,2}:[1-9]\d{0,2}$/.test(size)) throw new Error("Invalid image aspect ratio");
  const [width, height] = size.split(":").map(Number);
  if (Math.max(width, height) > 14 * Math.min(width, height)) throw new Error("Invalid image aspect ratio");

  return { model: MJ9, prompt, size, n: 1, response_format: "url" };
}

function taskID(id) {
  if (typeof id !== "string" || !/^[A-Za-z0-9_-]{1,191}$/.test(id)) throw new Error("Invalid image task ID");
  return id;
}

function receiptID(body) {
  if (!body || typeof body !== "object" || Array.isArray(body) || (body.id !== undefined && body.task_id !== undefined && body.id !== body.task_id)) {
    throw new Error("Invalid image receipt");
  }
  const id = body.task_id === undefined ? body.id : body.task_id;
  return id === undefined ? undefined : taskID(id);
}

export function buildQueryRequest(ctx) {
  return { method: "GET", url: apiRoot(ctx) + "/v1/tasks/" + taskID(ctx.taskId), headers: auth(ctx) };
}

// Reject malformed links before storing them. The host checks DNS and every redirect at download time.
function validImageURL(url) {
  if (typeof url !== "string" || url.length > 16384 || /[^!-~]|[\\#]|%(?![0-9a-f]{2})/i.test(url)) return false;
  const match = /^https:\/\/([a-z0-9.-]+)(?::443)?(?:[/?]|$)/i.exec(url);
  if (!match || match[1].length > 253) return false;
  const labels = match[1].toLowerCase().split(".");
  const suffix = labels[labels.length - 1];
  return (
    labels.length > 1 &&
    /^[a-z]/.test(suffix) &&
    !["local", "localhost", "internal", "lan", "home"].includes(suffix) &&
    labels.every((label) => /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(label))
  );
}

// Only the private state holds signed URLs. The optional grid never becomes a fifth original.
function completedImages(body) {
  const data = body.result?.data;
  let images = data?.image_urls;
  if (images === undefined && data?.image_url !== undefined) images = [data.image_url];
  if (images === undefined && Array.isArray(body.data) && body.data.length <= 4) images = body.data.map((entry) => entry?.url);
  if (!Array.isArray(images) || images.length < 1 || images.length > 4 || !images.every(validImageURL)) return null;
  const state = { images };
  if (validImageURL(data?.grid_image_url)) state.grid = data.grid_image_url;
  return state;
}

// Check all task identifiers before accepting a nested receipt or a header-only acknowledgement.
function readReceipt(raw, headers, allowHeaderOnly = false) {
  const outer = raw == null || raw === "" ? {} : raw;
  const outerID = receiptID(outer);
  const inner = outer.data;
  const nested =
    inner &&
    typeof inner === "object" &&
    !Array.isArray(inner) &&
    (inner.task_id !== undefined || inner.id !== undefined || inner.status !== undefined || inner.result !== undefined);
  const ids = [outerID, nested ? receiptID(inner) : undefined];
  if (!allowHeaderOnly && !ids[0] && !ids[1]) throw new Error("Mismatched image task response");
  for (const [name, values] of Object.entries(headers || {})) {
    if (name.toLowerCase() !== "x-newapi-task-id") continue;
    for (const value of Array.isArray(values) ? values : [values]) ids.push(taskID(value));
  }
  const id = ids.find((value) => value !== undefined);
  if (ids.some((value) => value !== undefined && value !== id)) throw new Error("Invalid image receipt");
  const body = nested ? { ...outer, ...inner } : outer;
  if (nested && receiptFailed(outer)) body.status = "failed";
  return { id, body };
}

function receiptFailed(body) {
  return body.status === "failed" || body.error || (body.error_code && body.error_code !== "0");
}

function completedDescriptions(data, id, apiKey) {
  const value = data?.descriptions ?? data?.prompts ?? data?.texts ?? data?.text;
  const texts = typeof value === "string" ? [value] : value;
  const privateText =
    /https?:|www\.|:\/\/|\/\/[a-z0-9]|data:image\/|prompt[-_ ]?hubs|mj-v8\.2|卡藏|余额|额度|balance|quota|charged_amount|api[_ -]?key|bearer\s|sk-|task[_-]|(?:token|authorization)["']?\s*[=:]|\b[a-z0-9-]+\.[a-z]{2,63}\b|\b(?:\d{1,3}\.){3}\d{1,3}\b|上游|upstream/i;
  if (
    !Array.isArray(texts) ||
    !texts.length ||
    texts.length > 4 ||
    texts.some(
      (text) =>
        typeof text !== "string" ||
        !text.trim() ||
        text.length > 16000 ||
        Array.from(text).length > 8000 ||
        privateText.test(text) ||
        (id && text.includes(id)) ||
        (apiKey && text.includes(apiKey))
    )
  )
    return null;
  return { texts };
}

function imageResult(body, action, id, apiKey) {
  if (receiptFailed(body)) return { status: "FAILURE", reason: "Image generation failed" };
  if (body.status === "completed" || (body.status === undefined && (Array.isArray(body.data) || body.result?.data !== undefined))) {
    const state = action === "describe" ? completedDescriptions(body.result?.data, id, apiKey) : completedImages(body);
    if (!state) return { status: "FAILURE", reason: action === "describe" ? "Image description unavailable" : "Image generation returned no valid originals" };
    if (action) state.action = action;
    return { status: "SUCCESS", progress: "100%", state };
  }
  if (body.status === "queued" || body.status === "submitted") return { status: "QUEUED" };
  if (body.status === "processing" || body.status === "in_progress") {
    const value = body.progress;
    const percent = typeof value === "string" && /^\d{1,2}%?$/.test(value) ? parseInt(value, 10) : value;
    if (Number.isFinite(percent) && percent >= 0 && percent < 100) return { status: "IN_PROGRESS", progress: Math.floor(percent) + "%" };
    return { status: "IN_PROGRESS" };
  }
  throw new Error("Unknown image task status");
}

export function parseSubmitResponse(ctx, response) {
  const { id, body } = readReceipt(response.body, response.headers, true);
  const req = ctx.requestBody;
  const action = req && (req.action !== undefined || req.operation !== undefined) ? imageAction(req) : undefined;
  // An acknowledgement with no final status or output must still be polled.
  const output = body.result?.data;
  const pending =
    id &&
    body.status === undefined &&
    !receiptFailed(body) &&
    !body.data?.length &&
    !output?.image_urls?.length &&
    !output?.image_url &&
    !(action === "describe" && output);
  if (!pending) {
    const { state, ...result } = imageResult(body, action, id, ctx.apiKey);
    if (result.status === "SUCCESS" || result.status === "FAILURE") {
      const receipt = { taskId: id || taskID(ctx.publicTaskId), immediate: result, taskData: { status: result.status === "SUCCESS" ? "completed" : "failed" } };
      if (state) receipt.state = state;
      return receipt;
    }
  }
  const receipt = { taskId: taskID(id), taskData: { status: "queued" } };
  if (action) receipt.state = { action };
  return receipt;
}

export function parseTaskResult(ctx, raw, response) {
  const { id, body } = readReceipt(raw, response?.headers);
  if (id !== taskID(ctx.taskId)) throw new Error("Mismatched image task response");
  return imageResult(body, ctx.state?.action, id, ctx.apiKey);
}

function imageAssets(task) {
  if (task.status !== "SUCCESS" || task.action !== "imageGenerate" || task.state?.action === "describe") return [];
  const { images, grid } = task.state || {};
  if (!Array.isArray(images) || images.length < 1 || images.length > 4 || !images.every(validImageURL)) return [];
  const assets = images.map((url, index) => ({ key: `image_${index}`, url }));
  if (grid) {
    if (!validImageURL(grid)) return [];
    assets.push({ key: "grid", url: grid });
  }
  return assets;
}

export function listArtifacts(task) {
  return imageAssets(task).map(({ key }) => ({ key, type: "image" }));
}

export function buildContentRequest(ctx) {
  const asset = imageAssets(ctx).find(({ key }) => key === ctx.artifactKey);
  if (!asset) throw new Error("Unknown image artifact");
  return { url: asset.url, method: ctx.clientRequest.method, credentialless: true };
}
