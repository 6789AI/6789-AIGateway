// Standalone task plugin for https://relay.hjm-mb.com/docs/video.html#seedance25-c19
const MODEL = "seedance2.5-C19";
const RESOLUTIONS = ["480p", "720p", "1080p"];
const RATIOS = ["16:9", "9:16", "1:1", "4:3", "3:4", "21:9"];

export const meta = {
  apiVersion: 1,
  key: "hjm_c19",
  name: { en: "HJM Seedance 2.5 C19", zh: "哈吉米 Seedance 2.5 C19" },
  description: {
    en: "Generate video from text or mixed image, video and audio references. Price by resolution and requested seconds.",
    zh: "支持文生视频及图片、视频、音频混合参考。按画质和请求秒数计费。",
  },
  icon: "Doubao.Color",
  author: { name: "6789AI" },
  version: "1.0.0",
  models: [MODEL],
  protocols: ["openai_video"],
  upstreams: ["vendor", "new_api"],
  fetchMode: "per_task",
  usageSchema: {
    seconds: { type: "number", unit: "second", description: { en: "Requested duration", zh: "请求视频秒数" } },
    clips: { type: "number", unit: "count", description: { en: "Videos per request", zh: "生成条数" } },
    resolution: {
      enum: RESOLUTIONS,
      enumLabels: {
        "480p": { en: "480p", zh: "480p" },
        "720p": { en: "720p", zh: "720p" },
        "1080p": { en: "1080p", zh: "1080p" },
      },
      description: { en: "Output resolution", zh: "输出分辨率" },
    },
  },
  usageExamples: RESOLUTIONS.map((resolution) => ({ label: resolution + " / 5s", facts: { resolution, seconds: 5, clips: 1 } })),
};

// The gateway does not download these files. Reject non-HTTPS, credentials,
// local names and private literals before sending any media to the provider.
function validateMediaURL(url) {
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
}

const LISTS = [
  ["image", "images", "reference_images"],
  ["video", "videos", "reference_videos"],
  ["audio", "audios", "reference_audios"],
];
const FIELDS = [
  "model",
  "prompt",
  "seconds",
  "resolution",
  "aspect_ratio",
  "n",
  "references",
  "images",
  "reference_images",
  "videos",
  "reference_videos",
  "audios",
  "reference_audios",
];

function referenceList(req) {
  // Typed references carry cross-media order. Legacy lists only preserve
  // positions within each type, so concatenate in image, video, audio order.
  const refs = req.references === undefined ? [] : req.references;
  if (!Array.isArray(refs) || refs.length > 30) throw new Error("references must be an array of at most 30 items");
  for (const [type, name, alias] of LISTS) {
    if (req[name] === undefined && req[alias] === undefined) continue;
    if (req.references !== undefined) throw new Error("Do not mix references with separate media lists");
    if (req[name] !== undefined && req[alias] !== undefined) throw new Error("Use only one of " + name + " and " + alias);
    const list = req[name] === undefined ? req[alias] : req[name];
    if (!Array.isArray(list) || refs.length + list.length > 30) throw new Error("Supply media URL arrays with at most 30 items in total");
    for (const source of list) refs.push({ type, role: "reference", source });
  }

  let videos = 0;
  let audios = 0;
  for (const ref of refs) {
    if (!ref || ref.role !== "reference" || Object.keys(ref).some((key) => !["type", "role", "source"].includes(key))) {
      throw new Error("Each reference needs type, role 'reference' and source");
    }
    if (ref.type === "video") videos++;
    else if (ref.type === "audio") audios++;
    else if (ref.type !== "image") throw new Error("Reference type must be image, video or audio");
    // Validate without rewriting signed query strings or deduplicating URLs.
    validateMediaURL(ref.source);
  }
  if (videos > 10 || audios > 10) throw new Error("At most 10 videos and 10 audio files are allowed");
  return { refs, hasVideo: videos > 0 };
}

function normalize(model, req) {
  if (model !== MODEL) throw new Error("Unsupported HJM C19 model");
  if (!req || typeof req !== "object" || Array.isArray(req)) throw new Error("A JSON object is required");
  for (const key of Object.keys(req)) {
    if (!FIELDS.includes(key)) throw new Error("Unsupported C19 field: " + key.slice(0, 64));
  }
  if (typeof req.prompt !== "string" || !req.prompt.trim() || req.prompt.length > 14000 || Array.from(req.prompt).length > 7000) {
    throw new Error("prompt must contain 1 to 7000 characters");
  }
  if (req.n !== undefined && req.n !== 1) throw new Error("n must be 1");
  const { refs, hasVideo } = referenceList(req);
  const seconds = req.seconds === undefined ? 5 : req.seconds;
  if (!Number.isInteger(seconds) || seconds < 4 || seconds > 30) throw new Error("seconds must be an integer from 4 to 30");
  if (hasVideo && seconds < 6) throw new Error("Video references require an explicit duration of 6 to 30 seconds");
  const resolution = req.resolution === undefined ? "720p" : req.resolution;
  if (!RESOLUTIONS.includes(resolution)) throw new Error("resolution must be 480p, 720p or 1080p");
  const ratio = req.aspect_ratio === undefined ? "16:9" : req.aspect_ratio;
  if (!RATIOS.includes(ratio)) throw new Error("Unsupported C19 aspect_ratio");
  const body = { model, prompt: req.prompt, seconds, resolution, aspect_ratio: ratio, n: 1 };
  if (refs.length || req.references !== undefined) body.references = refs;
  return body;
}

export const protocols = {
  openai_video: {
    decodeRequest(ctx) {
      if (ctx.body.kind !== "json") throw new Error("C19 requires application/json and public HTTPS media URLs");
      const body = normalize(ctx.upstreamModel || ctx.model, ctx.body.value);
      const action = body.references && body.references.length ? "reference_to_video" : "text_to_video";
      return { kind: "submit", model: ctx.model, action, requestBody: body };
    },
    render(_ctx, task) {
      if (task.status === "FAILURE") return { error: { code: "video_generation_failed", message: "Video generation failed" } };
      if (
        task.status === "IN_PROGRESS" &&
        task.data &&
        (["unknown", "accepted_unconfirmed", "pending_confirmation"].includes(task.data.status) || task.data.metadata?.reconciliation_required === true)
      ) {
        return { video_available: false, metadata: { reconciliation_required: true } };
      }
      return { video_available: task.status === "SUCCESS" };
    },
  },
};

// No completion usage hook. Provider receipts cannot change the requested
// duration, resolution or quantity frozen at submission.
export function extractUsage(ctx) {
  const { seconds, resolution } = normalize(ctx.upstreamModel || ctx.model, ctx.requestBody);
  return { seconds, resolution, clips: 1 };
}

function videosURL(ctx) {
  return ctx.baseUrl.replace(/\/+$/, "").replace(/\/v1(?:\/videos)?$/, "") + "/v1/videos";
}

function auth(ctx) {
  if (!ctx.apiKey) throw new Error("Missing HJM API key");
  return { Authorization: "Bearer " + ctx.apiKey };
}

export function buildSubmitRequest(ctx) {
  if (ctx.action === "remix" || ctx.files?.length) throw new Error("C19 only supports JSON video creation");
  const body = normalize(ctx.upstreamModel || ctx.model, ctx.requestBody);
  return { url: videosURL(ctx), method: "POST", headers: { ...auth(ctx), "Content-Type": "application/json" }, body };
}

function taskID(id) {
  if (typeof id !== "string" || !/^[a-zA-Z0-9_-]{1,191}$/.test(id)) throw new Error("Invalid C19 task ID");
  return id;
}

export function parseSubmitResponse(_ctx, response) {
  const body = response.body || {};
  return { taskId: taskID(body.id || body.task_id), taskData: { status: "queued" } };
}

export function buildQueryRequest(ctx) {
  return { url: videosURL(ctx) + "/" + taskID(ctx.taskId), method: "GET", headers: auth(ctx) };
}

export function parseTaskResult(ctx, body) {
  if (!body) throw new Error("Invalid C19 task response");
  const id = body.id || body.task_id;
  if (id && id !== ctx.taskId) throw new Error("Mismatched C19 task response");
  switch (body.status) {
    case "queued":
    case "pending":
      return { status: "QUEUED" };
    case "in_progress":
    case "processing":
    case "unknown":
    case "pending_confirmation":
    case "accepted_unconfirmed":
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
      throw new Error("Unrecognized C19 task status");
  }
}

export function listArtifacts(task) {
  return task.status === "SUCCESS" ? [{ key: "video", type: "video", mimeType: "video/mp4" }] : [];
}

export function buildContentRequest(ctx) {
  if (ctx.artifactKey !== "video") throw new Error("Unknown C19 video artifact");
  return { url: videosURL(ctx) + "/" + taskID(ctx.upstreamTaskId) + "/content", method: ctx.clientRequest.method, headers: auth(ctx) };
}
