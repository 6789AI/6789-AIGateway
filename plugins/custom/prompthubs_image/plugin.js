// Standalone task driver. The host owns billing, deduplication and authenticated image downloads.
const MODEL = "Midjourney-V9-低并发";
const FIELDS = ["model", "prompt", "size", "n", "response_format", "async", "stream"];

export const meta = {
  apiVersion: 1,
  key: "prompthubs_image",
  name: { en: "Prompt Hubs Image", zh: "卡藏图片" },
  description: {
    en: "Midjourney V9 low concurrency. One charge for up to four original images.",
    zh: "Midjourney V9 低并发文生图。每组按一次计费，最多四张独立原图。",
  },
  author: { name: "6789AI" },
  version: "1.0.1",
  models: [MODEL],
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

export function buildSubmitRequest(ctx) {
  if (ctx.promptHubsImage !== true || typeof ctx.idempotencyKey !== "string" || !/^[a-zA-Z0-9._-]{1,191}$/.test(ctx.idempotencyKey)) {
    throw new Error("Protected image submission is required");
  }
  if ((ctx.upstreamModel || ctx.model) !== MODEL) throw new Error("Unsupported image model");
  const req = ctx.requestBody;
  if (!req || typeof req !== "object" || Array.isArray(req) || ctx.files?.length) throw new Error("Only JSON image generation is supported");
  if (Object.keys(req).some((key) => !FIELDS.includes(key))) throw new Error("Unsupported image field");
  if ((req["async"] !== undefined && req["async"] !== true) || (req.stream !== undefined && req.stream !== false)) {
    throw new Error("Only asynchronous non-streaming image tasks are supported");
  }
  if (req.n !== undefined && req.n !== 1) throw new Error("n must be 1");
  if (req.response_format !== undefined && req.response_format !== "url") throw new Error("Only response_format=url is supported");
  const prompt = req.prompt;
  if (typeof prompt !== "string" || !prompt.trim() || prompt.length > 16000 || Array.from(prompt).length > 8000) {
    throw new Error("Prompt must contain 1 to 8000 characters");
  }
  if (/--|[{}]/.test(prompt)) throw new Error("Prompt cannot contain -- or braces");
  const size = req.size === undefined ? "1:1" : req.size;
  if (typeof size !== "string" || !/^[1-9]\d{0,2}:[1-9]\d{0,2}$/.test(size)) throw new Error("Invalid image aspect ratio");
  const [width, height] = size.split(":").map(Number);
  if (Math.max(width, height) > 14 * Math.min(width, height)) throw new Error("Invalid image aspect ratio");

  // This model queues by default. The vendor does not accept Prefer: respond-async.
  return {
    method: "POST",
    url: apiRoot(ctx) + "/v1/images/generations",
    headers: { ...auth(ctx), "Content-Type": "application/json", "Idempotency-Key": ctx.idempotencyKey },
    body: { model: MODEL, prompt, size, n: 1, response_format: "url" },
  };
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
  if (images === undefined && Array.isArray(body.data) && body.data.length <= 4) images = body.data.map((entry) => entry?.url);
  if (!Array.isArray(images) || images.length < 1 || images.length > 4 || !images.every(validImageURL)) return null;
  const state = { images };
  if (validImageURL(data?.grid_image_url)) state.grid = data.grid_image_url;
  return state;
}

function imageResult(body) {
  if (body.status === "failed" || body.error) return { status: "FAILURE", reason: "Image generation failed" };
  if (body.status === "completed" || (body.status === undefined && (Array.isArray(body.data) || body.result?.data?.image_urls !== undefined))) {
    const state = completedImages(body);
    if (!state) return { status: "FAILURE", reason: "Image generation returned no valid originals" };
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
  const body = response.body;
  const id = receiptID(body);
  // Acknowledgements may carry only a task ID or an empty data list.
  // Do not settle or refund while the original task can still be queried.
  if (id && body.status === undefined && !body.error && !body.data?.length && !body.result?.data?.image_urls?.length) {
    return { taskId: id, taskData: { status: "queued" } };
  }
  const { state, ...result } = imageResult(body);
  if (result.status === "SUCCESS" || result.status === "FAILURE") {
    // Direct responses may contain images without a vendor task ID. No polling is required.
    const receipt = { taskId: id || taskID(ctx.publicTaskId), immediate: result, taskData: { status: result.status === "SUCCESS" ? "completed" : "failed" } };
    if (state) receipt.state = state;
    return receipt;
  }
  return { taskId: taskID(id), taskData: { status: "queued" } };
}

export function parseTaskResult(ctx, body) {
  if (receiptID(body) !== taskID(ctx.taskId)) throw new Error("Mismatched image task response");
  return imageResult(body);
}

function imageAssets(task) {
  if (task.status !== "SUCCESS" || task.action !== "imageGenerate") return [];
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
