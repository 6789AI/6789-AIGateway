// HJM WAN 4.0 — standalone New API task plugin, uploaded as this single file.
// Contract: https://relay.hjm-mb.com/docs/video.html#wan4 and #wan4clip
const SECONDS = "wan4.0";
const CLIP = "wan4.0-clip";
const CLIPS = { type: "number", unit: "count", description: { en: "Videos per request", zh: "生成条数" } };
const HD = ["720p", "1080p"];
const ALL_SIZES = ["480p", ...HD];
const WIDE = ["16:9", "9:16"];
const ALL_RATIOS = [...WIDE, "1:1", "4:3", "3:4", "21:9"];

function resolutionField(sizes) {
  const enumLabels = {};
  for (const size of sizes) enumLabels[size] = { en: size, zh: size };
  return { enum: sizes, enumLabels, description: { en: "Output resolution", zh: "输出分辨率" } };
}

export const meta = {
  apiVersion: 1,
  key: "hjm_wan",
  name: { en: "HJM WAN 4.0", zh: "哈吉米 WAN 4.0" },
  description: {
    en: "WAN 4.0 video with images, audio or first and last frames. Price by requested seconds or per clip.",
    zh: "支持文生视频、图片和音频参考、首帧及首尾帧。wan4.0 按请求秒数计费，wan4.0-clip 按条计费。",
  },
  icon: "Alibaba.Color",
  author: { name: "6789AI" },
  version: "1.0.0",
  models: [SECONDS, CLIP],
  protocols: ["openai_video"],
  upstreams: ["vendor", "new_api"],
  fetchMode: "per_task",
  usageProfiles: [
    {
      models: [SECONDS],
      schema: {
        seconds: { type: "number", unit: "second", description: { en: "Requested seconds", zh: "请求视频秒数" } },
        clips: CLIPS,
        resolution: resolutionField(ALL_SIZES),
      },
      examples: ALL_SIZES.map((resolution) => ({ label: resolution + " / 5s", facts: { resolution, seconds: 5, clips: 1 } })),
    },
    {
      models: [CLIP],
      schema: { clips: CLIPS, resolution: resolutionField(HD) },
      examples: HD.map((resolution) => ({ label: resolution + " / 1", facts: { resolution, clips: 1 } })),
    },
  ],
};

function billingParams(model, req) {
  if (model !== SECONDS && model !== CLIP) throw new Error("Unsupported HJM WAN model");
  const clip = model === CLIP;
  if (req.n !== undefined && req.n !== 1) throw new Error("n must be 1");
  const seconds = req.seconds === undefined ? 5 : req.seconds;
  const min = clip ? 4 : 2;
  if (!Number.isInteger(seconds) || seconds < min || seconds > 45) throw new Error("seconds must be an integer from " + min + " to 45");
  const resolution = req.resolution === undefined ? "720p" : req.resolution;
  if (!(clip ? HD : ALL_SIZES).includes(resolution)) throw new Error("Unsupported resolution for " + model);
  return { seconds, resolution };
}

// The gateway does not download these files. Reject non-HTTPS, credentials,
// local names and private literals before sending any media to the provider.
function mediaURL(url) {
  if (typeof url !== "string" || /[\s\\#]|[^!-~\u0080-\uffff]/.test(url)) throw new Error("Expected a public HTTPS media URL");
  const match = /^https:\/\/([a-z0-9.-]+)(?::([0-9]{1,5}))?(?:[/?]|$)/i.exec(url);
  if (!match || (match[2] && (Number(match[2]) < 1 || Number(match[2]) > 65535))) throw new Error("Expected a public HTTPS media URL");
  const host = match[1].toLowerCase();
  const labels = host.split(".");
  const tld = labels[labels.length - 1];
  if (host.length > 253 || labels.length < 2 || labels.some((label) => !/^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(label))) {
    throw new Error("Invalid media hostname");
  }
  if (/^(?:[0-9]+|0x[0-9a-f]+)$/.test(tld)) {
    if (labels.length !== 4 || labels.some((part) => !/^(?:0|[1-9][0-9]{0,2})$/.test(part) || Number(part) > 255)) throw new Error("Invalid media IP address");
    const [a, b] = labels.map(Number);
    if (
      a === 0 ||
      a === 10 ||
      a === 127 ||
      a >= 224 ||
      (a === 100 && b >= 64 && b <= 127) ||
      (a === 169 && b === 254) ||
      (a === 172 && b >= 16 && b <= 31) ||
      (a === 192 && b === 168) ||
      (a === 198 && (b === 18 || b === 19))
    ) {
      throw new Error("Media IP address must be public");
    }
  } else if (["local", "localhost", "internal", "lan", "home"].includes(tld)) {
    throw new Error("Media hostname must be public");
  }
  // Preserve signed query strings and repeated reference positions verbatim.
  return url;
}

const FIELDS = [
  "model",
  "prompt",
  "seconds",
  "resolution",
  "aspect_ratio",
  "n",
  "references",
  "images",
  "audios",
  "reference_images",
  "reference_audios",
  "first_frame",
  "last_frame",
  "first_frame_image",
  "last_frame_image",
];

function singleField(req, name, alias) {
  if (req[name] !== undefined && req[alias] !== undefined) throw new Error("Use only one of " + name + " and " + alias);
  return req[name] !== undefined ? req[name] : req[alias];
}

function normalize(model, req) {
  if (!req || typeof req !== "object" || Array.isArray(req)) throw new Error("A JSON object is required");
  for (const key of Object.keys(req)) {
    if (!FIELDS.includes(key)) throw new Error("Unsupported WAN video field: " + key.slice(0, 64));
  }
  if (typeof req.prompt !== "string" || !req.prompt.trim() || req.prompt.length > 14000 || Array.from(req.prompt).length > 7000) {
    throw new Error("prompt must contain 1 to 7000 characters");
  }
  const { seconds, resolution } = billingParams(model, req);
  const ratio = req.aspect_ratio === undefined ? "16:9" : req.aspect_ratio;
  if (!(model === CLIP ? WIDE : ALL_RATIOS).includes(ratio)) throw new Error("Unsupported aspect_ratio for " + model);
  const body = { model, prompt: req.prompt, seconds, resolution, aspect_ratio: ratio, n: 1 };
  const first = singleField(req, "first_frame_image", "first_frame");
  const last = singleField(req, "last_frame_image", "last_frame");
  const images = singleField(req, "images", "reference_images");
  const audios = singleField(req, "audios", "reference_audios");
  const lists = images !== undefined || audios !== undefined;
  if (first !== undefined || last !== undefined) {
    if (first === undefined) throw new Error("A last frame requires a first frame");
    if (lists || req.references !== undefined) throw new Error("Do not combine frame inputs with reference images or audio");
    body[model === CLIP ? "first_frame" : "first_frame_image"] = mediaURL(first);
    if (last !== undefined) body[model === CLIP ? "last_frame" : "last_frame_image"] = mediaURL(last);
    return body;
  }
  if (req.references === undefined && !lists) return body;
  let references = req.references;
  if (lists) {
    if (references !== undefined) throw new Error("Do not mix references with images or audios");
    references = [];
    for (const [type, values, limit] of [
      ["image", images, 50],
      ["audio", audios, 10],
    ]) {
      if (values === undefined) continue;
      if (!Array.isArray(values) || values.length > limit) throw new Error("Invalid " + type + " list, maximum " + limit);
      for (const source of values) references.push({ type, role: "reference", source });
    }
  }
  if (!Array.isArray(references) || references.length === 0 || references.length > 60) throw new Error("Supply 1 to 60 references or omit the field");
  let imageCount = 0;
  let audioCount = 0;
  body.references = references.map((ref) => {
    if (!ref || ref.role !== "reference" || Object.keys(ref).some((key) => !["source", "type", "role"].includes(key))) {
      throw new Error("Each reference needs type, role 'reference' and source");
    }
    if (ref.type === "image") imageCount++;
    else if (ref.type === "audio") audioCount++;
    else throw new Error("Only image and audio references are supported");
    return { type: ref.type, role: "reference", source: mediaURL(ref.source) };
  });
  if (imageCount > 50 || audioCount > 10) throw new Error("At most 50 images and 10 audio files are allowed");
  if (model === CLIP && audioCount && !imageCount) throw new Error("wan4.0-clip audio needs at least one image");
  return body;
}

export const protocols = {
  openai_video: {
    decodeRequest(ctx) {
      if (ctx.body.kind !== "json") throw new Error("WAN requires JSON and public HTTPS media URLs");
      const body = normalize(ctx.upstreamModel || ctx.model, ctx.body.value);
      let action = "text_to_video";
      if (body.references) action = "reference_to_video";
      else if (body.last_frame_image || body.last_frame) action = "first_tail_to_video";
      else if (body.first_frame_image || body.first_frame) action = "image_to_video";
      return { kind: "submit", model: ctx.model, action, requestBody: body };
    },
    render(_ctx, task) {
      if (task.status === "FAILURE") return { error: { code: "video_generation_failed", message: "Video generation failed" } };
      return { video_available: task.status === "SUCCESS" };
    },
  },
};

// Bill the requested output. No completion hook may replace it with provider
// progress, milliseconds or a duration reported by the upstream.
export function extractUsage(ctx) {
  const model = ctx.upstreamModel || ctx.model;
  const { resolution, seconds } = billingParams(model, ctx.requestBody);
  return model === CLIP ? { resolution, clips: 1 } : { resolution, seconds, clips: 1 };
}

function videosURL(ctx) {
  return ctx.baseUrl.replace(/\/+$/, "").replace(/\/v1(?:\/videos)?$/, "") + "/v1/videos";
}

function auth(ctx) {
  // A vendor channel supplies a raw key, a New API channel sets authHeader
  // to a complete bearer header. Both supply the same raw apiKey.
  if (!ctx.apiKey) throw new Error("Missing HJM API key");
  return { Authorization: "Bearer " + ctx.apiKey };
}

export function buildSubmitRequest(ctx) {
  const body = normalize(ctx.upstreamModel || ctx.model, ctx.requestBody);
  return { url: videosURL(ctx), method: "POST", headers: { ...auth(ctx), "Content-Type": "application/json" }, body };
}

function taskID(id) {
  if (typeof id !== "string" || !/^[a-zA-Z0-9_-]{1,191}$/.test(id)) throw new Error("Invalid WAN task ID");
  return id;
}

export function parseSubmitResponse(_ctx, response) {
  const body = response.body || {};
  const id = taskID(body.id || body.task_id);
  return { taskId: id, taskData: { status: "queued" } };
}

export function buildQueryRequest(ctx) {
  return { url: ctx.queryUrl || videosURL(ctx) + "/" + taskID(ctx.taskId), method: "GET", headers: auth(ctx) };
}

export function parseTaskResult(ctx, body) {
  if (!body) throw new Error("Invalid WAN task response");
  const id = body.id || body.task_id;
  if (id && id !== ctx.taskId) throw new Error("Mismatched WAN task response");
  switch (body.status) {
    case "queued":
    case "pending":
      return { status: "QUEUED" };
    case "in_progress":
    case "processing":
    case "pending_confirmation":
      if (Number.isFinite(body.progress) && body.progress >= 0 && body.progress < 100)
        return { status: "IN_PROGRESS", progress: Math.floor(body.progress) + "%" };
      return { status: "IN_PROGRESS" };
    case "completed":
      return { status: body.video_available === false ? "IN_PROGRESS" : "SUCCESS" };
    case "failed":
    case "cancelled":
    case "canceled":
      return { status: "FAILURE", reason: "Video generation failed" };
    default:
      throw new Error("Unrecognized WAN task status");
  }
}

export function listArtifacts(task) {
  return task.status === "SUCCESS" ? [{ key: "video", type: "video", mimeType: "video/mp4" }] : [];
}

export function buildContentRequest(ctx) {
  if (ctx.artifactKey !== "video") throw new Error("Unknown WAN video artifact");
  return { url: videosURL(ctx) + "/" + taskID(ctx.upstreamTaskId) + "/content", method: ctx.clientRequest.method, headers: auth(ctx) };
}
