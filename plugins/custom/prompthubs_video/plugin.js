// Standalone New API task plugin. Only explicitly supported models may submit.
const MUSE_STABLE = "muse-video-2-稳定";
const MUSE_RATIOS = ["16:9", "9:16", "1:1", "4:3", "3:4", "3:2", "2:3", "21:9"];

const S25 = "S-2.5-官转";
const S20 = "S-2.0-官转";
const S20_LOW_RES_MODELS = ["S-2.0-Fast", "S-2.0-Mini"];
const S20_MODELS = [S20, ...S20_LOW_RES_MODELS];
const LOW_RESOLUTIONS = ["480p", "720p"];
const ALL_RESOLUTIONS = [...LOW_RESOLUTIONS, "1080p", "4k"];
const SEEDANCE_RATIOS = ["16:9", "9:16", "1:1", "4:3", "3:4", "21:9"];

export const meta = {
  apiVersion: 1,
  key: "prompthubs_video",
  name: { en: "Prompt Hubs Video", zh: "卡藏视频" },
  description: {
    en: "Muse Video 2 Stable, S-2.5 and S-2.0 (standard, Fast, Mini). Mixed references and per-second pricing. Only S-2.5 supports editing, extension and draft upgrades.",
    zh: "Muse Video 2 稳定版、S-2.5 官转、S-2.0 官转、Fast 和 Mini。支持混合参考和分档秒价。仅 S-2.5 支持编辑、延长和样片升级。",
  },
  author: { name: "6789AI" },
  version: "1.2.0",
  models: [MUSE_STABLE, S25, ...S20_MODELS],
  protocols: ["openai_video"],
  upstreams: ["vendor"],
  fetchMode: "per_task",
  usageSchema: {
    seconds: { type: "number", unit: "second", description: { en: "Output duration", zh: "输出秒数" } },
    resolution: { enum: ["720p"], description: { en: "Output resolution", zh: "输出分辨率" } },
    clips: { type: "number", unit: "count", description: { en: "Videos per request", zh: "生成条数" } },
  },
  usageProfiles: [
    {
      models: [S25, S20],
      schema: {
        seconds: { type: "number", unit: "second", description: { en: "Output duration", zh: "输出秒数" } },
        clips: { type: "number", unit: "count", description: { en: "Videos per request", zh: "生成条数" } },
        resolution: { enum: ALL_RESOLUTIONS, description: { en: "Output resolution", zh: "输出分辨率" } },
        has_video: { type: "boolean", description: { en: "Reference video present", zh: "含参考视频" } },
      },
      examples: ALL_RESOLUTIONS.flatMap((resolution) =>
        (LOW_RESOLUTIONS.includes(resolution) ? [false] : [false, true]).map((hasVideo) => ({
          label: resolution + (hasVideo ? " + video" : "") + " / 5s",
          facts: { seconds: 5, resolution, has_video: hasVideo, clips: 1 },
        }))
      ),
    },
    {
      models: S20_LOW_RES_MODELS,
      schema: {
        seconds: { type: "number", unit: "second", description: { en: "Output duration", zh: "输出秒数" } },
        clips: { type: "number", unit: "count", description: { en: "Videos per request", zh: "生成条数" } },
        resolution: { enum: LOW_RESOLUTIONS, description: { en: "Output resolution", zh: "输出分辨率" } },
      },
      examples: LOW_RESOLUTIONS.map((resolution) => ({ label: resolution + " / 5s", facts: { seconds: 5, resolution, clips: 1 } })),
    },
  ],
  usageExamples: [{ label: "720p / 10s", facts: { seconds: 10, resolution: "720p", clips: 1 } }],
};

function checkFields(value, fields) {
  if (!value || typeof value !== "object" || Array.isArray(value)) throw new Error("Expected a JSON object");
  for (const key of Object.keys(value)) {
    if (!fields.includes(key)) throw new Error("Unsupported video field: " + key.slice(0, 64));
  }
}

// Never fetch media in the gateway or rewrite a signed query string.
function validateURL(url) {
  const match = /^https?:\/\/([a-z0-9.-]+)(?::([0-9]{1,5}))?(?:[/?]|$)/i.exec(url);
  if (!match || /[\s\\#]|[^!-~\u0080-\uffff]/.test(url) || (match[2] && (Number(match[2]) < 1 || Number(match[2]) > 65535))) {
    throw new Error("Expected a public HTTP(S) media URL");
  }
  const host = match[1].toLowerCase();
  const labels = host.split(".");
  const tld = labels[labels.length - 1];
  if (host.length > 253 || labels.length < 2 || labels.some((part) => !/^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(part))) {
    throw new Error("Invalid media hostname");
  }
  if (/^(?:[0-9]+|0x[0-9a-f]+)$/.test(tld)) {
    if (labels.length !== 4 || labels.some((part) => !/^(?:0|[1-9][0-9]{0,2})$/.test(part) || Number(part) > 255)) {
      throw new Error("Invalid media IP address");
    }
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
    )
      throw new Error("Media IP address must be public");
  } else if (["local", "localhost", "internal", "lan", "home"].includes(tld)) {
    throw new Error("Media hostname must be public");
  }
}

function validateImage(url, role) {
  if (/^https?:\/\//i.test(url)) return validateURL(url);
  const prefix = /^data:image\/[a-z0-9.+-]+;base64,/i.exec(url);
  if (!prefix && role !== "reference") throw new Error("Frames require an HTTP(S) URL or an image data URL");
  const encoded = prefix ? url.slice(prefix[0].length) : url;
  if (!encoded || encoded.length % 4 !== 0 || !/^[A-Za-z0-9+/]+={0,2}$/.test(encoded)) {
    throw new Error("Invalid base64 image");
  }
}

const MEDIA_FIELDS = [
  ["image", "first_frame", "first_frame_url", "first_frame"],
  ["image", "last_frame", "last_frame_url", "last_frame"],
  ["image", "reference", "reference_images", "referenceImages", "images"],
  ["video", "reference", "reference_videos", "referenceVideos", "videos"],
  ["audio", "audio_reference", "reference_audios", "referenceAudios", "audios"],
];
const MUSE_FIELDS = [
  "model",
  "version",
  "operation",
  "prompt",
  "duration_seconds",
  "seconds",
  "duration",
  "resolution",
  "aspect_ratio",
  "generate_audio",
  "options",
  "n",
  "media_inputs",
  ...MEDIA_FIELDS.flatMap((entry) => entry.slice(2)),
];

function videoMedia(req, model) {
  const seedance = model !== MUSE_STABLE;
  const s20 = S20_MODELS.includes(model);
  const limit = s20 ? 15 : seedance ? 50 : 30;
  const items = req.media_inputs === undefined ? [] : req.media_inputs;
  if (!Array.isArray(items) || items.length > limit) throw new Error("media_inputs must contain at most " + limit + " items");
  for (const [kind, role, ...names] of MEDIA_FIELDS) {
    const provided = names.filter((name) => req[name] !== undefined);
    if (!provided.length) continue;
    if (req.media_inputs !== undefined || provided.length > 1) throw new Error("Use a single format for reference media");
    const value = req[provided[0]];
    const list = role === "first_frame" || role === "last_frame" ? [value] : value;
    if (!Array.isArray(list) || items.length + list.length > limit) throw new Error("Supply media URL arrays with at most " + limit + " items in total");
    for (const url of list) items.push({ kind, role, url });
  }

  let images = 0,
    videos = 0,
    audios = 0,
    first = 0,
    last = 0;
  for (const item of items) {
    checkFields(item, ["kind", "role", "url"]);
    const { kind, role, url } = item;
    if (typeof url !== "string" || !url) throw new Error("Missing media URL");
    if (kind === "image") {
      images++;
      if (role === "first_frame") first++;
      else if (role === "last_frame") last++;
      else if (role !== "reference") throw new Error("Invalid image role");
      if (seedance) {
        validateURL(url);
        if (model === S25 && role !== "reference" && !/^https:/i.test(url)) throw new Error("Expected a public HTTPS media URL");
      } else validateImage(url, role);
    } else {
      if (kind === "video" && role === "reference") videos++;
      else if (kind === "audio" && role === "audio_reference") audios++;
      else throw new Error("Invalid media kind or role");
      validateURL(url);
    }
  }
  if (seedance) {
    if (s20 && (images > 9 || videos > 3 || audios > 3)) throw new Error("At most 9 images, 3 videos and 3 audio files are allowed");
    if (model === S25 && (images > 30 || videos > 10 || audios > 10)) throw new Error("At most 30 images, 10 videos and 10 audio files are allowed");
    if ((first || last) && items.length > first + last) throw new Error("Do not combine frames with reference media");
  } else if (images > 20 || videos > 5 || audios > 5) throw new Error("At most 20 images, 5 videos and 5 audio files are allowed");
  if (first > 1 || last > 1) throw new Error("Supply at most one first frame and one last frame");
  if (last && !first) throw new Error("A last frame requires a first frame");
  if (s20 && first && !last) throw new Error("A first frame and a last frame are required together");
  if (first && videos) throw new Error("Frames cannot be combined with reference videos");

  // The provider does not specify an operation for audio alone. Let it infer one.
  const operation = videos ? "video_to_video" : images ? "image_to_video" : audios ? undefined : "text_to_video";
  if (req.operation !== undefined && req.operation !== (operation || "text_to_video")) {
    throw new Error("operation does not match the reference media");
  }
  return { items, videos, operation: req.operation || operation };
}

function validSeconds(value, max = 30) {
  return Number.isInteger(value) && value >= 4 && value <= max;
}

function videoSeconds(req, fallback, max = 30) {
  let seconds;
  for (const field of ["duration_seconds", "seconds", "duration"]) {
    let value = req[field];
    if (value === undefined) continue;
    if (field !== "duration_seconds" && typeof value === "string" && /^[1-9][0-9]?$/.test(value)) value = Number(value);
    if (!validSeconds(value, max)) throw new Error("seconds must be an integer from 4 to " + max);
    if (seconds !== undefined && value !== seconds) throw new Error("Conflicting video durations");
    seconds = value;
  }
  return seconds === undefined ? fallback : seconds;
}

function normalizeMuse(req) {
  checkFields(req, MUSE_FIELDS);
  if (req.version !== undefined && req.version !== "video.v1") throw new Error("Invalid video protocol version");
  if (typeof req.prompt !== "string" || !req.prompt.trim()) throw new Error("A non-empty prompt is required");
  if (req.n !== undefined && req.n !== 1) throw new Error("n must be 1");
  if (req.resolution !== undefined && req.resolution !== "720p") throw new Error("Unsupported resolution, expected 720p");
  if (req.aspect_ratio !== undefined && !MUSE_RATIOS.includes(req.aspect_ratio)) throw new Error("Unsupported aspect_ratio");
  const options = req.options === undefined ? {} : req.options;
  checkFields(options, ["generate_audio"]);
  if (req.generate_audio !== undefined && options.generate_audio !== undefined && req.generate_audio !== options.generate_audio) {
    throw new Error("Conflicting generate_audio values");
  }
  const audio = req.generate_audio === undefined ? options.generate_audio : req.generate_audio;
  if (audio !== undefined && typeof audio !== "boolean") throw new Error("generate_audio must be a boolean");
  const { items, operation } = videoMedia(req, MUSE_STABLE);
  const body = {
    version: "video.v1",
    model: MUSE_STABLE,
    prompt: req.prompt,
    duration_seconds: videoSeconds(req, 10),
    resolution: "720p",
    generate_audio: audio === undefined ? true : audio,
  };
  if (operation) body.operation = operation;
  if (items.length || req.media_inputs !== undefined) body.media_inputs = items;
  if (req.aspect_ratio !== undefined) body.aspect_ratio = req.aspect_ratio;
  else if (operation !== "video_to_video") body.aspect_ratio = "16:9";
  return body;
}

const S20_OPTIONS = ["generate_audio", "return_last_frame", "seed", "watermark", "callback_url", "referenceVideoDurations"];
const S25_OPTIONS = [...S20_OPTIONS, "omni_reference_task_type", "draft"];
const S20_FIELDS = [...MUSE_FIELDS, ...S20_OPTIONS];
const S25_FIELDS = [...MUSE_FIELDS, ...S25_OPTIONS, "draft_task_id"];

function normalizeSeedance(model, req) {
  const s20 = S20_MODELS.includes(model);
  checkFields(req, s20 ? S20_FIELDS : S25_FIELDS);
  if (model === S25 && req.draft_task_id !== undefined) {
    // Only the public ID is present at decode time. The host verifies the owner
    // and pins the origin channel before supplying its private ID to the driver.
    checkFields(req, ["model", "draft_task_id", "resolution"]);
    if (typeof req.draft_task_id !== "string" || !/^task_[a-zA-Z0-9_-]{1,186}$/.test(req.draft_task_id)) throw new Error("A gateway draft task ID is required");
    if (!["1080p", "4k"].includes(req.resolution)) throw new Error("Draft upgrades require 1080p or 4k");
    return { model: S25, draft_task_id: req.draft_task_id, resolution: req.resolution };
  }
  if (req.version !== undefined && req.version !== "video.v1") throw new Error("Invalid video protocol version");
  if (typeof req.prompt !== "string" || !req.prompt.trim()) throw new Error("A non-empty prompt is required");
  if (req.n !== undefined && req.n !== 1) throw new Error("n must be 1");
  if (req.aspect_ratio !== undefined && !SEEDANCE_RATIOS.includes(req.aspect_ratio)) throw new Error("Unsupported aspect_ratio");

  const options = req.options === undefined ? {} : req.options;
  const allowedOptions = s20 ? S20_OPTIONS : S25_OPTIONS;
  checkFields(options, allowedOptions);
  const body = { version: "video.v1", model, prompt: req.prompt, duration_seconds: videoSeconds(req, 5, s20 ? 15 : 30) };
  for (const field of allowedOptions) {
    if (req[field] !== undefined && options[field] !== undefined && req[field] !== options[field]) throw new Error("Conflicting video options");
    const value = req[field] === undefined ? options[field] : req[field];
    if (value !== undefined) body[field] = value;
  }
  for (const field of ["generate_audio", "return_last_frame", "watermark", "draft"]) {
    if (body[field] !== undefined && typeof body[field] !== "boolean") throw new Error("Expected a boolean video option");
  }
  if (body.seed !== undefined && !Number.isSafeInteger(body.seed)) throw new Error("seed must be a safe integer");
  if (body.callback_url !== undefined) {
    if (typeof body.callback_url !== "string" || !/^https:\/\/[a-z0-9.-]+(:443)?([/?]|$)/i.test(body.callback_url) || body.callback_url.length > 2048) {
      throw new Error("Expected a public HTTPS callback URL");
    }
    validateURL(body.callback_url);
  }
  body.resolution = req.resolution === undefined ? (body.draft ? "480p" : "720p") : req.resolution;
  const resolutions = S20_LOW_RES_MODELS.includes(model) ? LOW_RESOLUTIONS : ALL_RESOLUTIONS;
  if (!resolutions.includes(body.resolution)) throw new Error("Unsupported resolution");
  if (body.draft && body.resolution !== "480p") throw new Error("Drafts require 480p");
  const { items, operation, videos } = videoMedia(req, model);
  const mode = body.omni_reference_task_type;
  if (mode !== undefined && !["auto", "reference", "edit", "extend"].includes(mode)) throw new Error("Invalid reference task type");
  const editing = mode === "edit" || mode === "extend";
  if (editing && !videos) throw new Error("Video editing and extension require a source video");
  if (mode === "reference" && !items.length) throw new Error("Reference mode requires reference media");
  const values = body.referenceVideoDurations;
  if (s20 && videos && (!Array.isArray(values) || values.length !== videos)) throw new Error("Provide one referenceVideoDurations value per video");
  if (values !== undefined) {
    if (!Array.isArray(values) || (values.length && values.length !== videos)) throw new Error("Reference durations must match the videos");
    let total = 0;
    for (const value of values) {
      if (!Number.isFinite(value) || value <= 0) throw new Error("Invalid reference duration");
      if (s20 && value > 15) throw new Error("Reference videos exceed 15 seconds");
      total += value;
    }
    // Three decimal durations such as 2.2 + 5.9 + 6.9 can round just above 15.
    if (s20 && total > 15 + 15 * Number.EPSILON) throw new Error("Reference videos exceed 15 seconds");
    if (!editing && total > 30) throw new Error("Reference videos exceed 30 seconds");
  }
  if (operation) body.operation = operation;
  if (items.length || req.media_inputs !== undefined) body.media_inputs = items;
  if (req.aspect_ratio !== undefined) body.aspect_ratio = req.aspect_ratio;
  else if (!videos) body.aspect_ratio = "16:9";
  return body;
}

function draftOrigin(ctx, body) {
  const origin = ctx.originTasks?.[0];
  if (
    ctx.action !== "draft_upgrade" ||
    ctx.originTasks?.length !== 1 ||
    origin.taskId !== body.draft_task_id ||
    origin.status !== "SUCCESS" ||
    origin.state?.draft !== true ||
    origin.state.resolution !== "480p" ||
    !validSeconds(origin.state.requestedSeconds) ||
    typeof origin.state.hasVideo !== "boolean"
  ) {
    throw new Error("A completed draft owned by this account is required");
  }
  return origin;
}

function seedanceUsage(ctx, body) {
  const draft = body.draft_task_id ? draftOrigin(ctx, body).state : null;
  const usage = {
    seconds: draft ? draft.requestedSeconds : body.duration_seconds,
    resolution: body.resolution,
    clips: 1,
  };
  // Fast and Mini only have output resolution tiers. Source duration never
  // contributes billable seconds, even when the provider requires it.
  if (!S20_LOW_RES_MODELS.includes(body.model)) usage.has_video = draft ? draft.hasVideo : body.operation === "video_to_video";
  return usage;
}

function protectedSeedanceHost(ctx, model) {
  return model === S25 ? ctx.promptHubsS25 === true : ctx.promptHubsS20 === true;
}

function publicMediaURL(url) {
  if (typeof url !== "string" || !/^https:\/\//i.test(url) || url.length > 16384) return false;
  try {
    validateURL(url);
  } catch {
    return false;
  }
  return true;
}

// Official delivery may return an external URL instead of a hosted copy.
// Only the plugin's private state may contain either media URL.
function completedState(state, body) {
  if (typeof state?.hasVideo !== "boolean") return state;
  const output = body.outputs?.[0];
  const completed = { ...state };
  const video = output?.content_url || output?.download_url || body.video_url || body.result_url || body.download_url || body.url;
  // For hosted results always use the authenticated endpoint, even if the
  // receipt has an expiring signature. Never forward credentials to a CDN.
  if (publicMediaURL(video) && !/\/v1\/videos\/[^/?]+\/content(?:[/?]|$)/i.test(video)) completed.videoUrl = video;
  const frame = body.last_frame_url || output?.last_frame_url;
  if (state.returnLastFrame && publicMediaURL(frame)) completed.lastFrameUrl = frame;
  return completed;
}

function normalize(model, req) {
  if (model === S25 || S20_MODELS.includes(model)) return normalizeSeedance(model, req);
  if (model === MUSE_STABLE) return normalizeMuse(req);
  throw new Error("Unsupported video model");
}

export const protocols = {
  openai_video: {
    decodeRequest(ctx) {
      if (ctx.body.kind !== "json") throw new Error("Video creation requires application/json");
      const body = normalize(ctx.upstreamModel || ctx.model, ctx.body.value);
      if (body.draft_task_id) return { kind: "submit", model: ctx.model, action: "draft_upgrade", originTaskIds: [body.draft_task_id], requestBody: body };
      return { kind: "submit", model: ctx.model, action: body.operation || "reference_to_video", requestBody: body };
    },
    render(_ctx, task) {
      if (task.status === "FAILURE") return { error: { code: "video_generation_failed", message: "Video generation failed" } };
      if (task.status === "IN_PROGRESS" && task.data?.metadata?.reconciliation_required === true) {
        return { video_available: false, metadata: { reconciliation_required: true } };
      }
      const frame = "/v1/tasks/" + task.task_id + "/artifacts/last_frame/content";
      if (task.status === "SUCCESS" && task.data?.last_frame_url === frame) return { video_available: true, last_frame_url: frame };
      return { video_available: task.status === "SUCCESS" };
    },
  },
};

export function extractUsage(ctx) {
  const body = normalize(ctx.upstreamModel || ctx.model, ctx.requestBody);
  if (body.model !== MUSE_STABLE) {
    if (ctx.usagePurpose && (!protectedSeedanceHost(ctx, body.model) || ctx.usagePurpose !== "facts"))
      throw new Error("Protected tiered video billing is required");
    return seedanceUsage(ctx, body);
  }
  return { seconds: body.duration_seconds, resolution: body.resolution, clips: 1 };
}

function videosURL(ctx) {
  return ctx.baseUrl.replace(/\/+$/, "").replace(/\/v1(?:\/videos)?$/, "") + "/v1/videos";
}

function auth(ctx) {
  if (!ctx.apiKey) throw new Error("Missing video credentials");
  return { Authorization: "Bearer " + ctx.apiKey };
}

export function buildSubmitRequest(ctx) {
  if (ctx.action === "remix" || ctx.files?.length) throw new Error("Only JSON video creation is supported");
  const body = normalize(ctx.upstreamModel || ctx.model, ctx.requestBody);
  if (body.model !== MUSE_STABLE && !protectedSeedanceHost(ctx, body.model)) throw new Error("Protected video delivery is required");
  if (body.draft_task_id) body.draft_task_id = taskID(draftOrigin(ctx, body).upstreamTaskId);
  // The gateway sends a public terminal notification. Do not let the vendor
  // send raw receipts (or its own task IDs) directly to the caller.
  delete body.callback_url;
  return { url: videosURL(ctx), method: "POST", headers: { ...auth(ctx), "Content-Type": "application/json" }, body };
}

function taskID(id) {
  if (typeof id !== "string" || !/^[A-Za-z0-9_-]{1,191}$/.test(id)) throw new Error("Unconfirmed video task ID");
  return id;
}

function receiptID(body) {
  if (!body || (body.id !== undefined && body.task_id !== undefined && body.id !== body.task_id)) throw new Error("Invalid video receipt");
  return taskID(body.id === undefined ? body.task_id : body.id);
}

export function parseSubmitResponse(ctx, response) {
  const body = response.body;
  const taskId = receiptID(body);
  let state;
  const model = ctx.upstreamModel || ctx.model;
  if (model === S25 || S20_MODELS.includes(model)) {
    const request = normalizeSeedance(model, ctx.requestBody);
    const usage = seedanceUsage(ctx, request);
    state = { requestedSeconds: usage.seconds, resolution: usage.resolution, hasVideo: usage.has_video ?? request.operation === "video_to_video" };
    if (model === S25) state.draft = request.draft === true;
    if (request.return_last_frame) state.returnLastFrame = true;
    if (request.callback_url) state.callbackUrl = request.callback_url;
  } else state = { requestedSeconds: videoSeconds(ctx.requestBody, 10) };
  const taskData = { status: "queued" };
  const result = { taskId, state, taskData };
  if (body.status === "completed" && body.video_available !== false) {
    result.state = completedState(state, body);
    result.immediate = { status: "SUCCESS", progress: "100%" };
    taskData.status = "completed";
    if (validSeconds(body.duration_seconds) && body.duration_seconds <= state.requestedSeconds) taskData.duration_seconds = body.duration_seconds;
  } else if (body.status === "failed") {
    result.immediate = { status: "FAILURE", reason: "Video generation failed" };
    taskData.status = "failed";
  }
  return result;
}

// Immediate results use the submit hook for fixed prices. Polled results and
// expression pricing use the completion hook. Never multiply by input media.
function outputUsage(requested, body) {
  const actual = body?.duration_seconds;
  if (body?.status !== "completed" || !validSeconds(requested) || !validSeconds(actual) || actual >= requested) return {};
  return { seconds: actual };
}

export function extractUsageOnSubmit(ctx, data) {
  const model = ctx.upstreamModel || ctx.model;
  if (model === S25 || S20_MODELS.includes(model)) return outputUsage(extractUsage(ctx).seconds, data);
  return outputUsage(videoSeconds(ctx.requestBody, 10), data);
}

export function extractUsageOnComplete(ctx, result, body) {
  if (result.status !== "SUCCESS") return {};
  return outputUsage(ctx.state?.requestedSeconds, body);
}

export function buildQueryRequest(ctx) {
  return { url: videosURL(ctx) + "/" + taskID(ctx.taskId), method: "GET", headers: auth(ctx) };
}

export function parseTaskResult(ctx, body) {
  if (receiptID(body) !== ctx.taskId) throw new Error("Mismatched video task response");
  switch (body.status) {
    case "queued":
      return { status: "QUEUED" };
    case "in_progress":
    case "unknown":
    case "pending_confirmation":
    case "accepted_unconfirmed":
      if (Number.isFinite(body.progress) && body.progress >= 0 && body.progress < 100) {
        return { status: "IN_PROGRESS", progress: Math.floor(body.progress) + "%" };
      }
      return { status: "IN_PROGRESS" };
    case "completed":
      if (body.video_available === false) return { status: "IN_PROGRESS" };
      if (typeof ctx.state?.hasVideo === "boolean") return { status: "SUCCESS", state: completedState(ctx.state, body) };
      return { status: "SUCCESS" };
    case "failed":
      return { status: "FAILURE", reason: "Video generation failed" };
    default:
      throw new Error("Unrecognized video task status");
  }
}

export function listArtifacts(task) {
  if (task.status !== "SUCCESS") return [];
  const artifacts = [{ key: "video", type: "video", mimeType: "video/mp4" }];
  if (task.state?.returnLastFrame && task.state.lastFrameUrl) artifacts.push({ key: "last_frame", type: "image" });
  return artifacts;
}

export function buildContentRequest(ctx) {
  if (ctx.artifactKey === "last_frame" && ctx.state?.returnLastFrame && ctx.state.lastFrameUrl) {
    return { url: ctx.state.lastFrameUrl, method: ctx.clientRequest.method, credentialless: true };
  }
  if (ctx.artifactKey !== "video") throw new Error("Unknown video artifact");
  if (ctx.state?.videoUrl) return { url: ctx.state.videoUrl, method: ctx.clientRequest.method, credentialless: true };
  return { url: videosURL(ctx) + "/" + taskID(ctx.upstreamTaskId) + "/content", method: ctx.clientRequest.method, headers: auth(ctx) };
}
