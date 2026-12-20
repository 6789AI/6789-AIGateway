package constant

type TaskPlatform string

func (p TaskPlatform) IsFluxPort() bool {
	return p == TaskPlatformFluxPort || p == TaskPlatformTripo3D || p == TaskPlatformFluxPortVideo
}

// UsesPollSchedule identifies providers with per-task polling deadlines.
func (p TaskPlatform) UsesPollSchedule() bool {
	return p == TaskPlatformTripo3D || p == TaskPlatformFluxPortVideo
}

const (
	TaskPlatformSuno             TaskPlatform = "suno"
	TaskPlatformMidjourney                    = "mj"
	TaskPlatformFluxPort                      = "fluxport"
	TaskPlatformFluxPortVideo                 = "fluxport_video"
	TaskPlatformTripo3D                       = "tripo3d"
	TaskPlatformAsyncImageAli                 = "async_image_ali"
	TaskPlatformAsyncImageNewAPI              = "async_image_new_api"
)

const FluxPortH3Model = "minimax-h3-满血"

const (
	TaskActionImageGenerate    = "imageGenerate"
	TaskActionImageToVideo     = "image_to_video"
	TaskActionTextToVideo      = "text_to_video"
	TaskActionFirstTailToVideo = "first_tail_to_video"
	TaskActionReferenceToVideo = "reference_to_video"
	TaskActionRemix            = "remix"
)

var legacyTaskActionAliases = map[string]string{
	"generate":          TaskActionImageToVideo,
	"textGenerate":      TaskActionTextToVideo,
	"firstTailGenerate": TaskActionFirstTailToVideo,
	"referenceGenerate": TaskActionReferenceToVideo,
	"remixGenerate":     TaskActionRemix,
}

// TaskPluginEnabled is the master switch for the whole task-plugin system.
// When disabled, factory and override plugins both stop serving.
var TaskPluginEnabled = true

// NormalizeTaskAction maps persisted legacy action names to the canonical task
// action vocabulary. Unknown platform-specific actions pass through unchanged.
func NormalizeTaskAction(action string) string {
	if canonical, ok := legacyTaskActionAliases[action]; ok {
		return canonical
	}
	return action
}
