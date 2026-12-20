package gemini

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/setting/model_setting"
)

type nanoBananaImageCapabilities struct {
	model          string
	vertex         bool
	advancedEdits  bool
	cloudOutput    bool
	fixedSize      bool
	maxReferences  int
	sizes          []string
	aspectRatios   []string
	thinkingLevels []string
}

var standardImageRatios = []string{"1:1", "2:3", "3:2", "3:4", "4:3", "4:5", "5:4", "9:16", "16:9", "21:9"}
var extendedImageRatios = append(slices.Clone(standardImageRatios), "1:4", "4:1", "1:8", "8:1")

func nanoBananaCapabilities(model string, vertex bool) nanoBananaImageCapabilities {
	capabilities := nanoBananaImageCapabilities{
		model:          model,
		vertex:         vertex,
		cloudOutput:    vertex,
		maxReferences:  14,
		sizes:          []string{"1K", "2K", "4K"},
		aspectRatios:   extendedImageRatios,
		thinkingLevels: []string{"MINIMAL", "HIGH"},
	}
	switch model {
	case model_setting.GeminiNanoBanana3Model:
		capabilities.advancedEdits = true
		capabilities.sizes = []string{"1K", "2K", "4K", "8K"}
		capabilities.thinkingLevels = []string{"MINIMAL", "MEDIUM", "HIGH"}
	case model_setting.GeminiNanoBanana21Model:
		capabilities.thinkingLevels = []string{"MINIMAL", "MEDIUM", "HIGH"}
	case model_setting.GeminiNanoBanana2LiteModel:
		capabilities.sizes = []string{"1K"}
	case model_setting.GeminiNanoBanana2Model:
		capabilities.sizes = []string{"512", "1K", "2K", "4K"}
	case model_setting.GeminiNanoBananaProModel:
		capabilities.thinkingLevels = []string{"HIGH"}
		if !vertex {
			capabilities.aspectRatios = standardImageRatios
		}
	case model_setting.GeminiNanoBananaModel:
		capabilities.sizes = []string{"1K"}
		capabilities.fixedSize = true
		capabilities.aspectRatios = standardImageRatios
		capabilities.thinkingLevels = nil
		capabilities.maxReferences = 3
		capabilities.cloudOutput = false
	}
	return capabilities
}

func (capabilities nanoBananaImageCapabilities) normalizeResolution(resolution string) (string, error) {
	resolution = strings.ToLower(strings.TrimSpace(resolution))
	switch resolution {
	case "", "auto":
		return "", nil
	case "512", "0.5k":
		resolution = "512"
	case "1k", "standard", "medium", "low":
		resolution = "1K"
	case "2k", "hd", "high":
		resolution = "2K"
	case "4k", "8k":
		resolution = strings.ToUpper(resolution)
	default:
		if strings.Contains(resolution, "x") && capabilities.advancedEdits && capabilities.vertex {
			return validateNanoBananaExactDimensions(resolution)
		}
	}
	if !slices.Contains(capabilities.sizes, resolution) {
		return "", fmt.Errorf("model %q does not support adjustable image size %s", capabilities.model, resolution)
	}
	if capabilities.fixedSize {
		return "", nil
	}
	return resolution, nil
}

func validateNanoBananaExactDimensions(dimensions string) (string, error) {
	widthText, heightText, ok := strings.Cut(dimensions, "x")
	if !ok {
		return "", fmt.Errorf("invalid custom image size %q; use WIDTHxHEIGHT", dimensions)
	}
	width, widthErr := strconv.ParseUint(strings.TrimSpace(widthText), 10, 32)
	height, heightErr := strconv.ParseUint(strings.TrimSpace(heightText), 10, 32)
	if widthErr != nil || heightErr != nil ||
		width*height < 512*512 || width*height > 2048*2048 ||
		width > 8*height || height > 8*width {
		return "", fmt.Errorf("invalid custom image size %q; use positive dimensions with an area of 512×512 to 2048×2048 pixels and a ratio from 1:8 to 8:1", dimensions)
	}
	return fmt.Sprintf("%dx%d", width, height), nil
}
