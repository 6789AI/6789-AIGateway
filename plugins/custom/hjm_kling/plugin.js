// Standalone HJM task plugin. https://relay.hjm-mb.com/docs/video.html#kling45 and #kling45xm
const SECONDS = "kling-4.5";
const CLIP = "kling-4.5-clip-xm";
const WIDE = ["16:9", "9:16"];
const RATIOS = [...WIDE, "1:1", "4:3", "3:4", "21:9"];
const SIZES = ["480p", "1080p"];
const CLIPS = { type: "number", unit: "count", description: { en: "Videos per request", zh: "生成条数" } };

function resolutionField(sizes) {
  const enumLabels = {};
  for (const size of sizes) enumLabels[size] = { en: size, zh: size };
  return { enum: sizes, enumLabels, description: { en: "Output resolution", zh: "输出分辨率" } };
}

export const meta = {
  apiVersion: 1,
  key: "hjm_kling",
  name: { en: "HJM Kling 4.5", zh: "哈吉米 可灵 4.5" },
  description: {
    en: "Kling 4.5 bills by requested seconds. Preview XM requires a first frame and bills per clip.",
    zh: "可灵 4.5 支持文生视频、首帧和首尾帧，按秒计费。Preview XM 必须提供首帧，按条计费。",
  },
  icon: "Kling.Color",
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
        seconds: { type: "number", unit: "second", description: { en: "Requested duration", zh: "请求视频秒数" } },
        clips: CLIPS,
        resolution: resolutionField(SIZES),
      },
      examples: SIZES.map((resolution) => ({ label: resolution + " / 5s", facts: { resolution, seconds: 5, clips: 1 } })),
    },
    {
      models: [CLIP],
      schema: { clips: CLIPS, resolution: resolutionField(["1080p"]) },
      examples: [{ label: "1080p / 1", facts: { resolution: "1080p", clips: 1 } }],
    },
  ],
};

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

const FIELDS = ["model", "prompt", "seconds", "resolution", "aspect_ratio", "n", "references", "images", "first_frame", "last_frame"];
const ROLES = ["first_frame", "last_frame"];

function frameInputs(req) {
  const named = req.first_frame !== undefined || req.last_frame !== undefined;
  if (Number(named) + Number(req.references !== undefined) + Number(req.images !== undefined) > 1) {
    throw new Error("Use one frame format: references, images, or first_frame and last_frame");
  }
  if (named) {
    if (req.first_frame === undefined) throw new Error("A last frame requires a first frame");
    const frames = [mediaURL(req.first_frame)];
    if (req.last_frame !== undefined) frames.push(mediaURL(req.last_frame));
    return frames;
  }
  const typed = req.references !== undefined;
  const list = typed ? req.references : req.images;
  if (list === undefined) return [];
  if (!Array.isArray(list) || list.length < 1 || list.length > 2) throw new Error("Supply one or two frames, or omit the list for text only");
  if (!typed) return list.map(mediaURL);
  return list.map((ref, index) => {
    if (!ref || ref.type !== "image" || ref.role !== ROLES[index] || Object.keys(ref).some((key) => !["type", "role", "source"].includes(key))) {
      throw new Error("Expected an image with role " + ROLES[index] + " and a source URL");
    }
    return mediaURL(ref.source);
  });
}

function normalize(model, req) {
  if (model !== SECONDS && model !== CLIP) throw new Error("Unsupported HJM Kling model");
  if (!req || typeof req !== "object" || Array.isArray(req)) throw new Error("A JSON object is required");
  for (const key of Object.keys(req)) {
    if (!FIELDS.includes(key)) throw new Error("Unsupported Kling 4.5 field: " + key.slice(0, 64));
  }
  if (typeof req.prompt !== "string" || !req.prompt.trim() || req.prompt.length > 40000 || Array.from(req.prompt).length > 20000) {
    throw new Error("prompt must contain 1 to 20000 characters");
  }
  if (req.n !== undefined && req.n !== 1) throw new Error("n must be 1");
  const clip = model === CLIP;
  const { seconds = clip ? 10 : 5, resolution = "1080p", aspect_ratio = "16:9" } = req;
  const min = clip ? 3 : 4;
  if (!Number.isInteger(seconds) || seconds < min || seconds > 45) throw new Error("seconds must be an integer from " + min + " to 45");
  if (resolution !== "1080p" && (clip || resolution !== "480p")) throw new Error("Unsupported resolution for " + model);
  if (!(clip ? WIDE : RATIOS).includes(aspect_ratio)) throw new Error("Unsupported aspect_ratio for " + model);

  const frames = frameInputs(req);
  if (clip && frames.length === 0) throw new Error("Kling Preview XM requires a first frame");
  const body = { model, prompt: req.prompt, seconds, resolution, aspect_ratio, n: 1 };
  if (clip && req.first_frame !== undefined) {
    body.first_frame = frames[0];
    if (frames.length === 2) body.last_frame = frames[1];
  } else if (frames.length) {
    body.references = frames.map((source, i) => ({ type: "image", role: ROLES[i], source }));
  }
  return body;
}

const UNCONFIRMED = ["unknown", "pending_confirmation", "accepted_unconfirmed"];

export const protocols = {
  openai_video: {
    decodeRequest(ctx) {
      if (ctx.body.kind !== "json") throw new Error("Kling 4.5 requires JSON and public HTTPS frame URLs");
      const body = normalize(ctx.upstreamModel || ctx.model, ctx.body.value);
      let action = "text_to_video";
      if (body.last_frame || body.references?.length === 2) action = "first_tail_to_video";
      else if (body.first_frame || body.references) action = "image_to_video";
      return { kind: "submit", model: ctx.model, action, requestBody: body };
    },
    render(_ctx, task) {
      if (task.status === "FAILURE") return { error: { code: "video_generation_failed", message: "Video generation failed" } };
      if (task.status === "IN_PROGRESS" && (UNCONFIRMED.includes(task.data?.status) || task.data?.metadata?.reconciliation_required === true)) {
        return { video_available: false, metadata: { reconciliation_required: true } };
      }
      return { video_available: task.status === "SUCCESS" };
    },
  },
};

// The requested duration prices only the per-second model. Ignore provider costs and actual render times.
export function extractUsage(ctx) {
  const { model, seconds, resolution } = normalize(ctx.upstreamModel || ctx.model, ctx.requestBody);
  return model === CLIP ? { resolution, clips: 1 } : { resolution, seconds, clips: 1 };
}

function videosURL(ctx) {
  return ctx.baseUrl.replace(/\/+$/, "").replace(/\/v1(?:\/videos)?$/, "") + "/v1/videos";
}

function auth(ctx) {
  if (!ctx.apiKey) throw new Error("Missing HJM API key");
  return { Authorization: "Bearer " + ctx.apiKey };
}

export function buildSubmitRequest(ctx) {
  if (ctx.action === "remix" || ctx.files?.length) throw new Error("Kling 4.5 only supports JSON video creation");
  const body = normalize(ctx.upstreamModel || ctx.model, ctx.requestBody);
  return { url: videosURL(ctx), method: "POST", headers: { ...auth(ctx), "Content-Type": "application/json" }, body };
}

function taskID(id) {
  if (typeof id !== "string" || !/^[a-zA-Z0-9_-]{1,191}$/.test(id)) throw new Error("Invalid Kling 4.5 task ID");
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
  if (!body) throw new Error("Invalid Kling 4.5 task response");
  const id = body.id || body.task_id;
  if (id && id !== ctx.taskId) throw new Error("Mismatched Kling 4.5 task response");
  if (UNCONFIRMED.includes(body.status)) return { status: "IN_PROGRESS" };
  switch (body.status) {
    case "queued":
    case "pending":
      return { status: "QUEUED" };
    case "in_progress":
    case "processing":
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
      throw new Error("Unrecognized Kling 4.5 task status");
  }
}

export function listArtifacts(task) {
  return task.status === "SUCCESS" ? [{ key: "video", type: "video" }] : [];
}

export function buildContentRequest(ctx) {
  if (ctx.artifactKey !== "video") throw new Error("Unknown Kling 4.5 video artifact");
  return { url: videosURL(ctx) + "/" + taskID(ctx.upstreamTaskId) + "/content", method: ctx.clientRequest.method, headers: auth(ctx) };
}
