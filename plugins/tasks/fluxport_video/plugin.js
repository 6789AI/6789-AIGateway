export const meta = {
  apiVersion: 1,
  key: "fluxport_video",
  name: "FluxPort Video",
  version: "1.0.0",
  author: { name: "6789AI" },
  models: ["minimax-h3-满血"],
  protocols: ["openai_video"],
  fetchMode: "per_task",
  usageSchema: {
    seconds: { type: "number", unit: "second", description: { en: "Duration", zh: "时长" } },
    resolution: {
      enum: ["768p", "1080p"],
      description: { en: "Resolution", zh: "分辨率" },
      enumLabels: { "768p": { en: "768p", zh: "768p" }, "1080p": { en: "1080p", zh: "1080p" } },
    },
  },
};

export const protocols = {
  openai_video: {
    decodeRequest(ctx) {
      if (ctx.body.kind !== "json") throw new Error("JSON required");
      const req = ctx.body.value;
      return { kind: "submit", model: req.model, requestBody: req };
    },
    render(ctx, task) {
      return { video_available: task.status === "SUCCESS" && ready(task.data) };
    },
  },
};

export function extractUsage(ctx) {
  const { seconds, resolution } = ctx.requestBody;
  if (!Number.isInteger(seconds) || !((seconds >= 3 && seconds <= 15) || (seconds === 30 && resolution === "768p"))) throw new Error("invalid duration");
  return { seconds, resolution };
}

export function buildSubmitRequest(ctx) {
  const body = { ...ctx.requestBody, model: ctx.upstreamModel };
  if (body.model !== meta.models[0]) throw new Error("invalid H3 model");
  return { url: ctx.submitUrl, method: "POST", body };
}

export function parseSubmitResponse(ctx, response) {
  return { taskId: response.body.id, taskData: response.body };
}

// The gateway resolves the trusted destination and applies the saved credentials.
// Honor its per-task snapshot even after a channel has been edited.
export function buildQueryRequest(ctx) {
  if (!ctx.queryUrl) throw new Error("missing polling URL");
  return { method: "GET", url: ctx.queryUrl };
}

function ready(body) {
  if (!body || String(body.status).toLowerCase() !== "completed" || body.video_expired === true) return false;
  if (["saving", "pending", "processing", "unavailable", "expired"].includes(String(body.asset_state).toLowerCase())) return false;
  if (String(body.video_unavailable_reason).toLowerCase() === "expired") return false;
  return body.video_available === true || (body.video_available === undefined && !body.video_unavailable_reason);
}

export function parseTaskResult(ctx, body) {
  switch (String(body.status).toLowerCase()) {
    case "queued":
      return { status: "QUEUED" };
    case "in_progress":
    case "paused":
    case "pending_confirmation":
      return { status: "IN_PROGRESS" };
    case "completed":
      return { status: ready(body) || ctx.expired ? "SUCCESS" : "IN_PROGRESS" };
    case "failed":
    case "canceled":
    case "cancelled":
      return { status: "FAILURE" };
    default:
      throw new Error("unknown video status");
  }
}

export function listArtifacts(task) {
  return task.status === "SUCCESS" && ready(task.data) ? [{ key: "video", type: "video" }] : [];
}

export function buildContentRequest(ctx) {
  if (ctx.artifactKey !== "video" || !/^[a-zA-Z0-9_-]+$/.test(ctx.upstreamTaskId)) throw new Error("invalid artifact");
  const base = ctx.baseUrl.replace(/\/+$/, "").replace(/\/v1(\/videos)?$/, "");
  return { url: base + "/v1/videos/" + ctx.upstreamTaskId + "/content", method: ctx.clientRequest.method, headers: { Authorization: "Bearer " + ctx.apiKey } };
}
