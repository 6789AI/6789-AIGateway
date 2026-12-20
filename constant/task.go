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
	SunoActionMusic  = "MUSIC"
	SunoActionLyrics = "LYRICS"

	TaskActionGenerate          = "generate"
	TaskActionTextGenerate      = "textGenerate"
	TaskActionFirstTailGenerate = "firstTailGenerate"
	TaskActionReferenceGenerate = "referenceGenerate"
	TaskActionRemix             = "remixGenerate"
	TaskActionImageGenerate     = "imageGenerate"
)

var SunoModel2Action = map[string]string{
	"suno_music":  SunoActionMusic,
	"suno_lyrics": SunoActionLyrics,
}
