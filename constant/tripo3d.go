package constant

const (
	Tripo3DV31 = "tripo3d-v3.1-20260211"
	Tripo3DV30 = "tripo3d-v3.0-20250812"

	Tripo3DGeneratePath       = "/v1/tripo3d/generate"
	Tripo3DUploadPath         = "/v1/tripo3d/upload"
	Tripo3DSegmentPath        = "/v1/tripo3d/mesh/segment"
	Tripo3DDecimatePath       = "/v1/tripo3d/mesh/decimate"
	Tripo3DImage2DecimatePath = "/v1/tripo3d/mesh/image2decimate"

	TaskActionTripo3DGenerate       = "tripo3dGenerate"
	TaskActionTripo3DSegment        = "tripo3dSegment"
	TaskActionTripo3DDecimate       = "tripo3dDecimate"
	TaskActionTripo3DImage2Decimate = "tripo3dImage2Decimate"
)

// Tripo3DModel resolves native versions to the model IDs used for channel
// selection, token restrictions and pricing. Mesh operations are path-bound.
func Tripo3DModel(path, model string) string {
	switch path {
	case Tripo3DGeneratePath, Tripo3DUploadPath:
		switch model {
		case "", "v3.1-20260211":
			return Tripo3DV31
		case "v3.0-20250812":
			return Tripo3DV30
		}
		return model
	case Tripo3DSegmentPath:
		return "tripo3d-segment"
	case Tripo3DDecimatePath:
		return "tripo3d-decimate"
	case Tripo3DImage2DecimatePath:
		return "tripo3d-image2decimate"
	}
	return ""
}

func IsTripo3DPath(path string) bool {
	return Tripo3DModel(path, "") != ""
}
