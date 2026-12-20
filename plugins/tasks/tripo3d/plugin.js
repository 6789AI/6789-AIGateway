export const meta = {
  apiVersion: 1,
  key: "tripo3d",
  name: "FluxPort Tripo3D",
  version: "1.0.0",
  author: { name: "6789AI" },
  fetchMode: "per_task",
  models: ["tripo3d-v3.1-20260211", "tripo3d-v3.0-20250812", "tripo3d-segment", "tripo3d-decimate", "tripo3d-image2decimate"],
};

export function buildSubmitRequest(ctx) {
  const paths = {
    tripo3dGenerate: "/generate",
    tripo3dSegment: "/mesh/segment",
    tripo3dDecimate: "/mesh/decimate",
    tripo3dImage2Decimate: "/mesh/image2decimate",
  };
  if (!paths[ctx.action] || !ctx.submitUrl.endsWith("/v1/tripo3d" + paths[ctx.action])) throw new Error("invalid Tripo3D operation");
  return { url: ctx.submitUrl, method: "POST", body: ctx.requestBody };
}

export function parseSubmitResponse(ctx, response) {
  const body = response.body;
  const id = ctx.action === "tripo3dGenerate" ? body.creationsId : body.worksId;
  return { taskId: id || body.id, taskData: body };
}

// The gateway resolves the trusted destination and applies the saved credentials.
// Honor its per-task snapshot even after a channel has been edited.
export function buildQueryRequest(ctx) {
  if (!ctx.queryUrl) throw new Error("missing polling URL");
  return { method: "GET", url: ctx.queryUrl };
}

export function parseTaskResult(ctx, body) {
  switch (String(body.status).toLowerCase()) {
    case "queued":
      return { status: "QUEUED" };
    case "running":
    case "submitting":
    case "uncertain":
    case "retryable":
      return { status: "IN_PROGRESS" };
    case "success":
      return { status: "SUCCESS" };
    case "failed":
      return { status: "FAILURE" };
    default:
      throw new Error("unknown Tripo3D status");
  }
}
