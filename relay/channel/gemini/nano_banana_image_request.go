package gemini

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	channeltype "github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
)

type nanoBananaImageOperation struct {
	Task        string `json:"task"`
	ImageSize   string `json:"imageSize"`
	AspectRatio string `json:"aspectRatio"`
}

func convertNanoBananaImageRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.ImageRequest) (*dto.GeminiChatRequest, error) {
	multipartInput := c != nil && c.Request != nil && strings.HasPrefix(c.Request.Header.Get("Content-Type"), "multipart/form-data")
	if err := validateNanoBananaOpenAIOptions(request, multipartInput); err != nil {
		return nil, err
	}
	capabilities := nanoBananaCapabilities(strings.TrimSpace(info.UpstreamModelName), info.ChannelType == channeltype.ChannelTypeVertexAi)
	converted := &dto.GeminiChatRequest{
		GenerationConfig: dto.GeminiChatGenerationConfig{
			ResponseModalities: []string{"TEXT", "IMAGE"},
		},
	}
	if err := configureNanoBananaImageOutput(converted, request, capabilities); err != nil {
		return nil, err
	}
	var operation nanoBananaImageOperation
	if len(converted.GenerationConfig.ImageConfig) > 0 {
		if err := common.Unmarshal(converted.GenerationConfig.ImageConfig, &operation); err != nil {
			return nil, err
		}
	}
	if operation.Task == "UPSCALE" {
		if strings.TrimSpace(request.Prompt) != "" || operation.AspectRatio != "" {
			return nil, errors.New("Nano Banana 3 upscaling preserves the source framing and does not accept prompt or aspect_ratio")
		}
		switch operation.ImageSize {
		case "", "2K", "4K", "8K":
		default:
			return nil, errors.New("Nano Banana 3 upscaling supports only 2K, 4K, or 8K output size")
		}
		converted.GenerationConfig.ResponseModalities = []string{"IMAGE"}
	}
	parts, err := nanoBananaImageParts(c, request, capabilities, info.RelayMode == constant.RelayModeImagesEdits, operation)
	if err != nil {
		return nil, err
	}
	converted.Contents = []dto.GeminiChatContent{{Role: "user", Parts: parts}}
	for _, category := range SafetySettingList {
		if threshold := model_setting.GetGeminiSafetySetting(category); threshold != "" {
			converted.SafetySettings = append(converted.SafetySettings, dto.GeminiChatSafetySettings{Category: category, Threshold: threshold})
		}
	}
	return converted, nil
}

func validateNanoBananaOpenAIOptions(request dto.ImageRequest, multipartInput bool) error {
	for _, option := range []struct {
		name string
		raw  json.RawMessage
	}{
		{"style", request.Style},
		{"moderation", request.Moderation},
		{"input_fidelity", request.InputFidelity},
		{"partial_images", request.PartialImages},
		{"user", request.User},
		{"user_id", request.UserId},
		{"extra_fields", request.ExtraFields},
	} {
		raw := option.raw
		if len(raw) == 0 {
			raw = request.Extra[option.name]
		}
		if len(raw) == 0 || common.GetJsonType(raw) == "null" {
			continue
		}
		if option.name == "partial_images" && (string(raw) == "0" || string(raw) == `"0"`) {
			continue
		}
		return fmt.Errorf("Gemini image conversion does not support %s", option.name)
	}
	if request.Watermark != nil && !*request.Watermark {
		return errors.New("Gemini image watermarking cannot be disabled")
	}
	watermark := request.WatermarkEnabled
	if len(watermark) == 0 {
		watermark = request.Extra["watermark_enabled"]
	}
	if len(watermark) > 0 && common.GetJsonType(watermark) != "null" {
		var enabled bool
		var err error
		if multipartInput && common.GetJsonType(watermark) == "string" {
			var value string
			if err = common.Unmarshal(watermark, &value); err == nil {
				enabled, err = strconv.ParseBool(value)
			}
		} else {
			err = common.Unmarshal(watermark, &enabled)
		}
		if err != nil || !enabled {
			return errors.New("Gemini image watermarking cannot be disabled")
		}
	}
	for name, raw := range request.Extra {
		if common.GetJsonType(raw) == "null" {
			continue
		}
		switch name {
		case "aspect_ratio", "aspectRatio", "image_size", "imageSize", "ratio", "task",
			"google", "extra_body", "image_config", "imageConfig", "output_config", "outputConfig",
			"output_format", "output_compression", "response_format", "background", "partial_images",
			"image", "images", "mask", "watermark_enabled":
		default:
			_, indexedImage := nanoBananaImageIndex(name)
			if !multipartInput || (!indexedImage && name != "image[]") {
				return fmt.Errorf("unsupported Gemini image request field %q", name)
			}
		}
	}
	return nil
}

func configureNanoBananaImageOutput(converted *dto.GeminiChatRequest, request dto.ImageRequest, capabilities nanoBananaImageCapabilities) error {
	google, err := nanoBananaGoogleOptions(request.Extra)
	if err != nil {
		return err
	}
	imageConfig, err := nanoBananaChildObject(google, "imageConfig")
	if err != nil {
		return err
	}
	if err := canonicalNanoBananaKeys(imageConfig, "aspect_ratio", "aspectRatio", "image_size", "imageSize", "image_output_options", "imageOutputOptions", "person_generation", "personGeneration", "prominent_people", "prominentPeople"); err != nil {
		return err
	}
	for field := range imageConfig {
		switch field {
		case "aspectRatio", "imageSize", "background", "task", "imageOutputOptions":
		case "personGeneration", "prominentPeople":
			if !capabilities.vertex {
				return fmt.Errorf("extra_body.google.image_config.%s requires a Vertex AI channel", field)
			}
		default:
			return fmt.Errorf("unsupported Gemini image_config.%s", field)
		}
	}
	imageOutput, err := nanoBananaChildObject(imageConfig, "imageOutputOptions")
	if err != nil {
		return err
	}
	if err := canonicalNanoBananaKeys(imageOutput, "mime_type", "mimeType", "compression_quality", "compressionQuality"); err != nil {
		return err
	}

	responseFormat, err := nanoBananaChildObject(google, "responseFormat")
	if err != nil {
		return err
	}
	responseImage, err := nanoBananaChildObject(responseFormat, "image")
	if err != nil {
		return err
	}
	if err := canonicalNanoBananaKeys(responseImage, "mime_type", "mimeType", "aspect_ratio", "aspectRatio", "image_size", "imageSize"); err != nil {
		return err
	}
	if err := mergeNanoBananaResponseDimensions(imageConfig, responseImage); err != nil {
		return err
	}

	if err := configureNanoBananaDimensions(imageConfig, request, capabilities); err != nil {
		return err
	}
	if _, exists := imageConfig["task"]; !exists {
		task, err := nanoBananaStringOption(nil, request.Extra, "task")
		if err != nil {
			return err
		}
		if task != "" {
			imageConfig["task"] = task
		}
	}
	for _, key := range []string{"background", "task"} {
		if value, exists := imageConfig[key]; exists {
			text, ok := value.(string)
			if !ok || strings.TrimSpace(text) == "" {
				return fmt.Errorf("extra_body.google.image_config.%s must be a non-empty string", key)
			}
			imageConfig[key] = strings.ToUpper(strings.TrimSpace(text))
		}
	}
	if _, exists := imageConfig["background"]; !exists {
		background, err := nanoBananaStringOption(request.Background, request.Extra, "background")
		if err != nil {
			return err
		}
		switch strings.ToLower(background) {
		case "":
		case "auto", "transparent", "opaque":
			imageConfig["background"] = strings.ToUpper(background)
		default:
			return fmt.Errorf("invalid background %q; use auto, transparent, or opaque", background)
		}
	}
	if !capabilities.advancedEdits {
		switch imageConfig["background"] {
		case "AUTO", "BACKGROUND_UNSPECIFIED":
			delete(imageConfig, "background")
		case nil:
		default:
			return fmt.Errorf("model %q does not support setting background transparency", capabilities.model)
		}
		if imageConfig["task"] == "TASK_UNSPECIFIED" {
			delete(imageConfig, "task")
		} else if imageConfig["task"] != nil {
			return fmt.Errorf("model %q does not support image task %s", capabilities.model, imageConfig["task"])
		}
	} else {
		switch imageConfig["background"] {
		case nil, "AUTO", "BACKGROUND_UNSPECIFIED", "OPAQUE", "TRANSPARENT":
		default:
			return fmt.Errorf("unsupported Gemini image background %q", imageConfig["background"])
		}
		switch imageConfig["task"] {
		case nil, "TASK_UNSPECIFIED", "UPSCALE", "SVG_LAYERING":
		default:
			return fmt.Errorf("unsupported Gemini image task %q", imageConfig["task"])
		}
	}
	if err := configureNanoBananaImageEncoding(imageConfig, imageOutput, responseFormat, responseImage, request, capabilities.vertex); err != nil {
		return err
	}

	if thinkingConfig, err := nanoBananaChildObject(google, "thinkingConfig"); err != nil {
		return err
	} else if len(thinkingConfig) > 0 {
		if err := canonicalNanoBananaKeys(thinkingConfig, "thinking_level", "thinkingLevel", "include_thoughts", "includeThoughts"); err != nil {
			return err
		}
		if len(capabilities.thinkingLevels) == 0 {
			return fmt.Errorf("model %q does not support thinking_config", capabilities.model)
		}
		for key := range thinkingConfig {
			if key != "thinkingLevel" && key != "includeThoughts" {
				return fmt.Errorf("unsupported Gemini image thinking_config.%s", key)
			}
		}
		if value, exists := thinkingConfig["thinkingLevel"]; exists {
			level, ok := value.(string)
			level = strings.ToUpper(strings.TrimSpace(level))
			if !ok || !slices.Contains(capabilities.thinkingLevels, level) {
				return fmt.Errorf("model %q supports thinking levels %s", capabilities.model, strings.Join(capabilities.thinkingLevels, ", "))
			}
			thinkingConfig["thinkingLevel"] = level
		}
		raw, err := common.Marshal(thinkingConfig)
		if err != nil {
			return err
		}
		if err := common.Unmarshal(raw, &converted.GenerationConfig.ThinkingConfig); err != nil {
			return fmt.Errorf("invalid extra_body.google.thinking_config: %w", err)
		}
	}

	outputConfig, err := nanoBananaChildObject(google, "outputConfig")
	if err != nil {
		return err
	}
	if err := canonicalNanoBananaKeys(outputConfig, "output_uri_prefix", "outputUriPrefix"); err != nil {
		return err
	}
	if len(outputConfig) > 0 && !capabilities.cloudOutput {
		return fmt.Errorf("extra_body.google.output_config requires Cloud Storage output support on the Vertex AI model %q", capabilities.model)
	}
	prefix := ""
	for key, value := range outputConfig {
		if key != "outputUriPrefix" {
			return fmt.Errorf("unsupported Gemini output_config.%s", key)
		}
		prefix, _ = value.(string)
		if !strings.HasPrefix(prefix, "gs://") || len(strings.TrimPrefix(prefix, "gs://")) == 0 {
			return errors.New("output_uri_prefix must be a Cloud Storage URI")
		}
	}
	if request.ResponseFormat != "" && request.ResponseFormat != "b64_json" && request.ResponseFormat != "url" {
		return fmt.Errorf("invalid response_format %q; use b64_json or url", request.ResponseFormat)
	}
	imageURI := prefix != "" || responseImage["delivery"] == "URI"
	if request.ResponseFormat == "url" && !imageURI {
		return errors.New("response_format=url requires a Google image URI delivery option")
	}
	if request.ResponseFormat == "b64_json" && imageURI {
		return errors.New("response_format=b64_json cannot be combined with Google image URI delivery")
	}

	for _, body := range []struct {
		data   map[string]any
		target *json.RawMessage
	}{
		{imageConfig, &converted.GenerationConfig.ImageConfig},
		{responseFormat, &converted.GenerationConfig.ResponseFormat},
		{outputConfig, &converted.OutputConfig},
	} {
		if len(body.data) > 0 {
			*body.target, err = common.Marshal(body.data)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func mergeNanoBananaResponseDimensions(imageConfig, responseImage map[string]any) error {
	for _, dimension := range []struct {
		field string
		enum  map[string]string
	}{
		{"imageSize", map[string]string{
			"IMAGE_SIZE_UNSPECIFIED": "auto", "IMAGE_SIZE_FIVE_TWELVE": "512",
			"IMAGE_SIZE_ONE_K": "1K", "IMAGE_SIZE_TWO_K": "2K",
			"IMAGE_SIZE_FOUR_K": "4K", "IMAGE_SIZE_EIGHT_K": "8K",
		}},
		{"aspectRatio", map[string]string{
			"ASPECT_RATIO_UNSPECIFIED": "auto", "ASPECT_RATIO_ONE_BY_ONE": "1:1",
			"ASPECT_RATIO_TWO_BY_THREE": "2:3", "ASPECT_RATIO_THREE_BY_TWO": "3:2",
			"ASPECT_RATIO_THREE_BY_FOUR": "3:4", "ASPECT_RATIO_FOUR_BY_THREE": "4:3",
			"ASPECT_RATIO_FOUR_BY_FIVE": "4:5", "ASPECT_RATIO_FIVE_BY_FOUR": "5:4",
			"ASPECT_RATIO_NINE_BY_SIXTEEN": "9:16", "ASPECT_RATIO_SIXTEEN_BY_NINE": "16:9",
			"ASPECT_RATIO_TWENTY_ONE_BY_NINE": "21:9", "ASPECT_RATIO_ONE_BY_FOUR": "1:4",
			"ASPECT_RATIO_FOUR_BY_ONE": "4:1", "ASPECT_RATIO_ONE_BY_EIGHT": "1:8",
			"ASPECT_RATIO_EIGHT_BY_ONE": "8:1",
		}},
	} {
		value, exists := responseImage[dimension.field]
		if !exists {
			continue
		}
		text, ok := value.(string)
		if !ok {
			return fmt.Errorf("response_format.image.%s must be a string", dimension.field)
		}
		if normalized, exists := dimension.enum[strings.ToUpper(text)]; exists {
			text = normalized
		}
		if configured, exists := imageConfig[dimension.field]; exists && configured != text {
			return fmt.Errorf("conflicting %s values in image_config and response_format", dimension.field)
		}
		imageConfig[dimension.field] = text
		delete(responseImage, dimension.field)
	}
	return nil
}

func configureNanoBananaDimensions(imageConfig map[string]any, request dto.ImageRequest, capabilities nanoBananaImageCapabilities) error {
	size := strings.ToLower(strings.TrimSpace(request.Size))
	resolution := request.Quality
	ratio := ""
	switch size {
	case "", "auto":
	case "512", "0.5k", "1k", "2k", "4k", "8k":
		resolution = size
	case "1024x1024":
		ratio = "1:1"
		if resolution == "" || strings.EqualFold(resolution, "auto") {
			resolution = "1K"
		}
	case "512x512", "2048x2048", "4096x4096", "8192x8192":
		width, _, _ := strings.Cut(size, "x")
		ratio = "1:1"
		resolution = width
		switch width {
		case "2048":
			resolution = "2K"
		case "4096":
			resolution = "4K"
		case "8192":
			resolution = "8K"
		}
	default:
		if strings.Contains(size, "x") {
			if capabilities.vertex && capabilities.advancedEdits {
				resolution = size
			} else {
				// Older OpenAI clients use these dimensions as portrait and landscape aliases.
				switch size {
				case "1024x1536":
					ratio = "2:3"
				case "1536x1024":
					ratio = "3:2"
				case "1024x1792":
					ratio = "9:16"
				case "1792x1024":
					ratio = "16:9"
				default:
					return fmt.Errorf("model %q cannot represent custom size %q on this channel; specify aspect_ratio and image_size", capabilities.model, size)
				}
			}
		} else {
			ratio = size
		}
	}
	if request.Ratio != nil {
		ratio = *request.Ratio
	} else if value, err := nanoBananaStringOption(nil, request.Extra, "ratio"); err != nil {
		return err
	} else if value != "" {
		ratio = value
	}
	if ratio != "" {
		normalized, err := normalizeImageAspectRatio(ratio)
		if err != nil {
			return err
		}
		ratio = normalized
	}
	for _, option := range []struct {
		canonical string
		alias     string
		fallback  string
	}{
		{"aspectRatio", "aspect_ratio", ratio},
		{"imageSize", "image_size", resolution},
	} {
		value, exists, err := imageRequestExtraString(request.Extra, option.alias, option.canonical)
		if err != nil {
			return err
		}
		if !exists {
			value = option.fallback
		}
		if configured, exists := imageConfig[option.canonical]; exists {
			var ok bool
			value, ok = configured.(string)
			if !ok {
				return fmt.Errorf("extra_body.google.image_config.%s must be a string", option.canonical)
			}
		}
		if option.canonical == "aspectRatio" {
			value, err = normalizeImageAspectRatio(value)
			if err == nil && value != "" && !slices.Contains(capabilities.aspectRatios, value) {
				return fmt.Errorf("model %q does not support aspect ratio %s on this channel", capabilities.model, value)
			}
		} else {
			value, err = capabilities.normalizeResolution(value)
		}
		if err != nil {
			return err
		}
		if value != "" {
			imageConfig[option.canonical] = value
		} else {
			delete(imageConfig, option.canonical)
		}
	}
	if size, _ := imageConfig["imageSize"].(string); strings.Contains(size, "x") && imageConfig["aspectRatio"] != nil {
		return errors.New("custom image size cannot be combined with aspect_ratio")
	}
	return nil
}

func configureNanoBananaImageEncoding(imageConfig, imageOutput, responseFormat, responseImage map[string]any, request dto.ImageRequest, vertex bool) error {
	outputFormat, err := nanoBananaStringOption(request.OutputFormat, request.Extra, "output_format")
	if err != nil {
		return err
	}
	preferred := imageOutput["mimeType"]
	if responseImage["mimeType"] != nil && (!vertex || preferred == nil) {
		preferred = responseImage["mimeType"]
	}
	if preferred != nil {
		var ok bool
		outputFormat, ok = preferred.(string)
		if !ok {
			return errors.New("image output MIME type must be a string")
		}
	}
	var mimeType, formatEnum string
	switch strings.ToLower(strings.TrimSpace(outputFormat)) {
	case "":
	case "png", "image/png", "image_png":
		mimeType, formatEnum = "image/png", "IMAGE_PNG"
	case "jpg", "jpeg", "image/jpeg", "image_jpeg":
		mimeType, formatEnum = "image/jpeg", "IMAGE_JPEG"
	default:
		return fmt.Errorf("unsupported image output format %q; use png or jpeg", outputFormat)
	}
	if imageConfig["background"] == "TRANSPARENT" {
		if mimeType == "image/jpeg" {
			return errors.New("transparent output requires PNG")
		}
		mimeType, formatEnum = "image/png", "IMAGE_PNG"
	}

	compression := request.OutputCompression
	if len(compression) == 0 {
		compression = request.Extra["output_compression"]
	}
	if len(compression) > 0 && common.GetJsonType(compression) != "null" && imageOutput["compressionQuality"] == nil {
		if !vertex {
			return errors.New("output_compression requires a Vertex AI channel")
		}
		text := string(compression)
		if common.GetJsonType(compression) == "string" {
			if err := common.Unmarshal(compression, &text); err != nil {
				return err
			}
		}
		value, err := strconv.Atoi(text)
		if err != nil || value < 0 || value > 100 {
			return errors.New("output_compression must be an integer between 0 and 100")
		}
		imageOutput["compressionQuality"] = value
	}
	if vertex {
		// Vertex's Nano Banana 3 image guide configures encoding inside
		// imageConfig and redirects files via the top-level outputConfig.
		delete(responseImage, "mimeType")
		delete(responseFormat, "image")
		if len(responseImage) > 0 || len(responseFormat) > 0 {
			return errors.New("response_format options beyond MIME type must use Vertex image_config or output_config")
		}
		if mimeType != "" {
			imageOutput["mimeType"] = mimeType
		}
		if len(imageOutput) > 0 {
			imageConfig["imageOutputOptions"] = imageOutput
		}
		return nil
	}

	delete(imageOutput, "mimeType")
	if len(imageOutput) > 0 {
		return errors.New("extra_body.google.image_config.image_output_options only supports MIME type on a Gemini Developer API channel")
	}
	delete(imageConfig, "imageOutputOptions")
	if delivery, exists := responseImage["delivery"]; exists {
		value, ok := delivery.(string)
		if !ok {
			return errors.New("image response delivery must be a string")
		}
		responseImage["delivery"] = strings.ToUpper(strings.TrimSpace(value))
	}
	if formatEnum != "" {
		responseImage["mimeType"] = formatEnum
	}
	if len(responseImage) > 0 {
		responseFormat["image"] = responseImage
	}
	return nil
}

func nanoBananaGoogleOptions(fields map[string]json.RawMessage) (map[string]any, error) {
	wrapper, err := nanoBananaObject(fields["extra_body"])
	if err != nil {
		return nil, fmt.Errorf("invalid extra_body: %w", err)
	}
	for key := range wrapper {
		if key != "google" {
			return nil, fmt.Errorf("unsupported Gemini image option extra_body.%s", key)
		}
	}
	google, err := nanoBananaChildObject(wrapper, "google")
	if err != nil {
		return nil, err
	}
	rootGoogle, err := nanoBananaObject(fields["google"])
	if err != nil {
		return nil, fmt.Errorf("invalid google: %w", err)
	}
	for _, source := range []map[string]any{google, rootGoogle} {
		if err := canonicalNanoBananaKeys(source, "image_config", "imageConfig", "output_config", "outputConfig", "response_format", "responseFormat", "thinking_config", "thinkingConfig"); err != nil {
			return nil, err
		}
	}
	for key, value := range rootGoogle {
		if err := mergeNanoBananaOption(google, key, value); err != nil {
			return nil, err
		}
	}
	for _, option := range []struct{ alias, canonical string }{
		{"image_config", "imageConfig"},
		{"output_config", "outputConfig"},
	} {
		for _, name := range []string{option.alias, option.canonical} {
			direct := fields[name]
			if len(direct) == 0 || common.GetJsonType(direct) == "null" {
				continue
			}
			object, err := nanoBananaObject(direct)
			if err != nil {
				return nil, fmt.Errorf("invalid %s: %w", name, err)
			}
			if err := mergeNanoBananaOption(google, option.canonical, object); err != nil {
				return nil, err
			}
		}
	}
	for key := range google {
		switch key {
		case "imageConfig", "outputConfig", "responseFormat", "thinkingConfig":
		default:
			return nil, fmt.Errorf("unsupported Gemini image option extra_body.google.%s", key)
		}
	}
	return google, nil
}

func nanoBananaObject(raw json.RawMessage) (map[string]any, error) {
	object := make(map[string]any)
	if common.GetJsonType(raw) == "string" {
		var encoded string
		if err := common.Unmarshal(raw, &encoded); err != nil {
			return nil, err
		}
		raw = []byte(encoded)
	}
	if len(raw) > 0 && common.GetJsonType(raw) != "null" {
		if err := common.Unmarshal(raw, &object); err != nil {
			return nil, err
		}
	}
	return object, nil
}

func nanoBananaChildObject(parent map[string]any, name string) (map[string]any, error) {
	value := parent[name]
	if value == nil {
		return make(map[string]any), nil
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s must be an object", name)
	}
	return object, nil
}

func canonicalNanoBananaKeys(object map[string]any, aliasPairs ...string) error {
	for i := 0; i < len(aliasPairs); i += 2 {
		alias, canonical := aliasPairs[i], aliasPairs[i+1]
		if value, exists := object[alias]; exists {
			if err := mergeNanoBananaOption(object, canonical, value); err != nil {
				return err
			}
			delete(object, alias)
		}
	}
	return nil
}

func mergeNanoBananaOption(object map[string]any, key string, value any) error {
	current, exists := object[key]
	if !exists {
		object[key] = value
		return nil
	}
	currentObject, currentIsObject := current.(map[string]any)
	valueObject, valueIsObject := value.(map[string]any)
	if currentIsObject && valueIsObject {
		for child, childValue := range valueObject {
			if err := mergeNanoBananaOption(currentObject, child, childValue); err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
		}
		return nil
	}
	if !reflect.DeepEqual(current, value) {
		return fmt.Errorf("conflicting Gemini image option %q from multiple inputs", key)
	}
	return nil
}

func nanoBananaStringOption(raw json.RawMessage, extra map[string]json.RawMessage, key string) (string, error) {
	if len(raw) == 0 {
		raw = extra[key]
	}
	if len(raw) == 0 || common.GetJsonType(raw) == "null" {
		return "", nil
	}
	var value string
	if err := common.Unmarshal(raw, &value); err != nil {
		return "", fmt.Errorf("%s must be a string", key)
	}
	return strings.TrimSpace(value), nil
}
