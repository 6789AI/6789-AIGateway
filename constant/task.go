package constant

type TaskPlatform string

func (p TaskPlatform) IsFluxPort() bool {
	return p == TaskPlatformFluxPort || p == TaskPlatformTripo3D || p == TaskPlatformFluxPortVideo
}

// IsHJMVideo matches the saved plugin key, never a model alias or channel URL.
func (p TaskPlatform) IsHJMVideo() bool {
	return p == TaskPlatformHJMWan || p == TaskPlatformHJMC19 || p == TaskPlatformHJMKling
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
	TaskPlatformHJMWan                        = "hjm_wan"
	TaskPlatformHJMC19                        = "hjm_c19"
	TaskPlatformHJMKling                      = "hjm_kling"
	TaskPlatformTripo3D                       = "tripo3d"
	TaskPlatformAsyncImageAli                 = "async_image_ali"
	TaskPlatformAsyncImageNewAPI              = "async_image_new_api"
)

const (
	FluxPortH3Model   = "minimax-h3-满血"
	FluxPortSD25Line1 = "SD2.5-301010-线路1"
	FluxPortSD25Line3 = "SD2.5-多尺寸-线路3"
)

// IsSD25VideoModel matches the exact upstream names after channel mapping.
func IsSD25VideoModel(name string) bool {
	return name == FluxPortSD25Line1 || name == FluxPortSD25Line3
}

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
