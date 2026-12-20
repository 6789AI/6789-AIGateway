package gemini

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	_ "golang.org/x/image/webp"
)

type nanoBananaInlineImageBudget int64

var errNanoBananaInlineImageLimit = fmt.Errorf("total inline image data exceeds the configured request body size limit: %w", common.ErrRequestBodyTooLarge)

func (budget *nanoBananaInlineImageBudget) consume(size int) error {
	if int64(size) > int64(*budget) {
		return errNanoBananaInlineImageLimit
	}
	*budget -= nanoBananaInlineImageBudget(size)
	return nil
}

func nanoBananaImageParts(c *gin.Context, request dto.ImageRequest, capabilities nanoBananaImageCapabilities, edit bool, operation nanoBananaImageOperation) ([]dto.GeminiPart, error) {
	maxMB := constant.MaxRequestBodyMB
	if maxMB <= 0 {
		maxMB = 128
	}
	budget := nanoBananaInlineImageBudget(int64(maxMB) << 20)
	var images []dto.GeminiPart
	var mask dto.GeminiPart
	var err error
	if c != nil && c.Request != nil && strings.HasPrefix(c.Request.Header.Get("Content-Type"), "multipart/form-data") {
		images, mask, err = nanoBananaMultipartImages(c, capabilities, &budget)
	} else {
		images, mask, err = nanoBananaJSONImages(c, request, capabilities, &budget)
	}
	if err != nil {
		return nil, err
	}
	if operation.Task == "UPSCALE" && len(images) == 0 {
		return nil, errors.New("Nano Banana 3 upscaling requires an input image")
	}
	if (edit || mask.InlineData != nil) && len(images) == 0 {
		return nil, errors.New("image is required for Gemini image edits")
	}
	if mask.InlineData != nil {
		if operation.Task == "UPSCALE" || operation.Task == "SVG_LAYERING" {
			return nil, fmt.Errorf("Nano Banana 3 task %s cannot be combined with a hard mask", operation.Task)
		}
		if operation.ImageSize == "4K" || operation.ImageSize == "8K" {
			return nil, errors.New("Nano Banana 3 hard-mask edits preserve input dimensions and do not accept 4K or 8K output size")
		}
		maskSize := len(mask.InlineData.Data)
		mask.InlineData.Data, err = nanoBananaBinaryMask(mask.InlineData, images[0].InlineData)
		if err != nil {
			return nil, err
		}
		if increase := len(mask.InlineData.Data) - maskSize; increase > 0 {
			if err := budget.consume(increase); err != nil {
				return nil, err
			}
		}
		images[0].ImageMetadata = &dto.GeminiImageMetadata{ReferenceType: common.GetPointer("BASE_IMAGE")}
		mask.ImageMetadata = &dto.GeminiImageMetadata{ReferenceType: common.GetPointer("MASK")}
		// Keep the mask immediately after the base image, ahead of optional references.
		images = slices.Insert(images, 1, mask)
	}
	if operation.Task == "SVG_LAYERING" {
		for _, part := range images {
			mime := ""
			if part.InlineData != nil {
				mime = part.InlineData.MimeType
			} else if part.FileData != nil {
				mime = part.FileData.MimeType
			}
			switch mime {
			case "image/png", "image/jpeg", "image/webp":
			default:
				return nil, fmt.Errorf("Nano Banana 3 SVG layering requires PNG, JPEG, or WebP input, got %q", mime)
			}
		}
	}

	if strings.TrimSpace(request.Prompt) != "" {
		images = append(images, dto.GeminiPart{Text: request.Prompt})
	}
	if len(images) == 0 {
		return nil, errors.New("prompt or image is required for Gemini image generation")
	}
	return images, nil
}

func nanoBananaJSONImages(c *gin.Context, request dto.ImageRequest, capabilities nanoBananaImageCapabilities, budget *nanoBananaInlineImageBudget) (images []dto.GeminiPart, mask dto.GeminiPart, err error) {
	hasMask := len(request.Mask) > 0 && common.GetJsonType(request.Mask) != "null"
	if hasMask && !capabilities.advancedEdits {
		return nil, mask, fmt.Errorf("model %q does not support hard masks", capabilities.model)
	}
	var inputs []json.RawMessage
	for _, raw := range []json.RawMessage{request.Image, request.Images} {
		if len(raw) == 0 || common.GetJsonType(raw) == "null" {
			continue
		}
		items := []json.RawMessage{raw}
		if common.GetJsonType(raw) == "array" {
			if err := common.Unmarshal(raw, &items); err != nil {
				return nil, mask, fmt.Errorf("invalid images: %w", err)
			}
		}
		inputs = append(inputs, items...)
	}
	if len(inputs) > capabilities.maxReferences {
		return nil, mask, fmt.Errorf("model %q accepts up to %d input images", capabilities.model, capabilities.maxReferences)
	}
	for _, input := range inputs {
		part, err := nanoBananaJSONImage(c, input, budget)
		if err != nil {
			return nil, mask, fmt.Errorf("invalid image: %w", err)
		}
		images = append(images, part)
	}
	if hasMask {
		mask, err = nanoBananaJSONImage(c, request.Mask, budget)
		if err != nil {
			return nil, mask, fmt.Errorf("invalid mask: %w", err)
		}
		if mask.InlineData == nil {
			return nil, mask, errors.New("mask requires PNG data or a downloadable PNG URL")
		}
	}
	return images, mask, nil
}

func nanoBananaJSONImage(c *gin.Context, value json.RawMessage, budget *nanoBananaInlineImageBudget) (dto.GeminiPart, error) {
	if common.GetJsonType(value) == "string" {
		var source string
		if err := common.Unmarshal(value, &source); err != nil {
			return dto.GeminiPart{}, err
		}
		return loadNanoBananaImage(c, source, "", budget)
	}
	var image struct {
		ImageURL json.RawMessage `json:"image_url"`
		URL      string          `json:"url"`
		MimeType string          `json:"mime_type"`
		FileURI  string          `json:"file_uri"`
		FileID   string          `json:"file_id"`
	}
	if err := common.Unmarshal(value, &image); err != nil {
		return dto.GeminiPart{}, err
	}
	if image.FileURI != "" {
		mimeType := nanoBananaImageMIME(image.MimeType)
		if mimeType == "" {
			return dto.GeminiPart{}, errors.New("file_uri requires a supported image MIME type")
		}
		if !strings.HasPrefix(image.FileURI, "gs://") && !strings.HasPrefix(image.FileURI, "https://") {
			return dto.GeminiPart{}, errors.New("file_uri must use gs:// or https://")
		}
		return dto.GeminiPart{FileData: &dto.GeminiFileData{FileUri: image.FileURI, MimeType: mimeType}}, nil
	}
	if image.FileID != "" {
		return dto.GeminiPart{}, errors.New("OpenAI file_id cannot be used with Gemini; use image_url or a Google file_uri")
	}
	if len(image.ImageURL) > 0 {
		if common.GetJsonType(image.ImageURL) == "object" {
			var url struct {
				URL string `json:"url"`
			}
			if err := common.Unmarshal(image.ImageURL, &url); err != nil {
				return dto.GeminiPart{}, err
			}
			image.URL = url.URL
		} else if err := common.Unmarshal(image.ImageURL, &image.URL); err != nil {
			return dto.GeminiPart{}, err
		}
	}
	return loadNanoBananaImage(c, image.URL, image.MimeType, budget)
}

func loadNanoBananaImage(c *gin.Context, source, mimeType string, budget *nanoBananaInlineImageBudget) (dto.GeminiPart, error) {
	source = strings.TrimSpace(source)
	if source == "" {
		return dto.GeminiPart{}, errors.New("image data or URL is required")
	}
	if *budget < 4 {
		return dto.GeminiPart{}, errNanoBananaInlineImageLimit
	}
	data, mimeType, err := service.GetBase64Data(c, types.NewFileSourceFromData(source, mimeType), "Gemini image input")
	if err != nil {
		return dto.GeminiPart{}, err
	}
	return nanoBananaInlineImage(data, mimeType, budget)
}

func nanoBananaMultipartImages(c *gin.Context, capabilities nanoBananaImageCapabilities, budget *nanoBananaInlineImageBudget) (images []dto.GeminiPart, mask dto.GeminiPart, err error) {
	form := c.Request.MultipartForm
	if form == nil {
		form, err = common.ParseMultipartFormReusable(c)
		if err != nil {
			return nil, mask, err
		}
		c.Request.MultipartForm = form
	}
	maskCount := len(form.File["mask"]) + len(form.Value["mask"])
	if maskCount > 0 && !capabilities.advancedEdits {
		return nil, mask, fmt.Errorf("model %q does not support hard masks", capabilities.model)
	}
	if maskCount > 1 {
		return nil, mask, errors.New("Nano Banana 3 accepts one mask per request")
	}
	namedFields := []string{"image", "image[]", "images"}
	var indexed []string
	for key := range form.File {
		if _, ok := nanoBananaImageIndex(key); ok {
			indexed = append(indexed, key)
		}
	}
	for key := range form.Value {
		if _, ok := nanoBananaImageIndex(key); ok && len(form.File[key]) == 0 {
			indexed = append(indexed, key)
		}
	}
	slices.SortFunc(indexed, func(left, right string) int {
		i, _ := nanoBananaImageIndex(left)
		j, _ := nanoBananaImageIndex(right)
		if i == j {
			return strings.Compare(left, right)
		}
		if i < j {
			return -1
		}
		return 1
	})
	fields := append(namedFields, indexed...)
	count, fieldGroups := 0, 0
	if len(indexed) > 0 {
		fieldGroups++
	}
	for i, field := range fields {
		files, values := len(form.File[field]), len(form.Value[field])
		count += files + values
		if i < len(namedFields) && files+values > 0 {
			fieldGroups++
		}
		if maskCount > 0 && files > 0 && values > 0 {
			return nil, mask, errors.New("mask edits cannot mix uploaded files and image URLs within the same multipart field")
		}
	}
	if maskCount > 0 && fieldGroups > 1 {
		return nil, mask, errors.New("mask edits require a single multipart image field format to identify the base image")
	}
	if count > capabilities.maxReferences {
		return nil, mask, fmt.Errorf("model %q accepts up to %d input images", capabilities.model, capabilities.maxReferences)
	}
	for _, field := range fields {
		for _, file := range form.File[field] {
			part, err := nanoBananaMultipartFile(file, budget)
			if err != nil {
				return nil, mask, fmt.Errorf("invalid %s: %w", field, err)
			}
			images = append(images, part)
		}
		for _, value := range form.Value[field] {
			part, err := loadNanoBananaImage(c, value, "", budget)
			if err != nil {
				return nil, mask, fmt.Errorf("invalid %s: %w", field, err)
			}
			images = append(images, part)
		}
	}
	switch {
	case len(form.File["mask"]) == 1:
		mask, err = nanoBananaMultipartFile(form.File["mask"][0], budget)
	case len(form.Value["mask"]) == 1:
		mask, err = loadNanoBananaImage(c, form.Value["mask"][0], "", budget)
	}
	if err != nil {
		return nil, mask, fmt.Errorf("invalid mask: %w", err)
	}
	return images, mask, nil
}

func nanoBananaImageIndex(field string) (uint64, bool) {
	if !strings.HasPrefix(field, "image[") || !strings.HasSuffix(field, "]") {
		return 0, false
	}
	index, err := strconv.ParseUint(field[len("image["):len(field)-1], 10, 32)
	return index, err == nil
}

func nanoBananaMultipartFile(header *multipart.FileHeader, budget *nanoBananaInlineImageBudget) (dto.GeminiPart, error) {
	// Each group of four bytes of Base64 can represent at most three source bytes.
	if header.Size > (int64(*budget)/4)*3 {
		return dto.GeminiPart{}, errNanoBananaInlineImageLimit
	}
	file, err := header.Open()
	if err != nil {
		return dto.GeminiPart{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		return dto.GeminiPart{}, err
	}
	mimeType := http.DetectContentType(data)
	if mimeType == "application/octet-stream" && strings.HasPrefix(header.Header.Get("Content-Type"), "image/") {
		mimeType = header.Header.Get("Content-Type")
	}
	return nanoBananaInlineImage(base64.StdEncoding.EncodeToString(data), mimeType, budget)
}

func nanoBananaInlineImage(data, mimeType string, budget *nanoBananaInlineImageBudget) (dto.GeminiPart, error) {
	mimeType = nanoBananaImageMIME(mimeType)
	if data == "" || mimeType == "" {
		return dto.GeminiPart{}, errors.New("input must contain a PNG, JPEG, WebP, HEIC, or HEIF image")
	}
	if err := budget.consume(len(data)); err != nil {
		return dto.GeminiPart{}, err
	}
	return dto.GeminiPart{InlineData: &dto.GeminiInlineData{Data: data, MimeType: mimeType}}, nil
}

func nanoBananaImageMIME(mimeType string) string {
	mimeType, _, _ = strings.Cut(mimeType, ";")
	mimeType = strings.ToLower(strings.TrimSpace(mimeType))
	switch mimeType {
	case "image/jpg":
		return "image/jpeg"
	case "image/png", "image/jpeg", "image/webp", "image/heic", "image/heif":
		return mimeType
	default:
		return ""
	}
}

// nanoBananaBinaryMask preserves an opaque grayscale Google mask. For OpenAI's
// alpha mask, only fully transparent pixels become editable white pixels.
func nanoBananaBinaryMask(inline, base *dto.GeminiInlineData) (string, error) {
	if inline.MimeType != "image/png" {
		return "", errors.New("mask must be a lossless PNG")
	}
	encoded, err := base64.StdEncoding.DecodeString(inline.Data)
	if err != nil {
		return "", errors.New("mask contains invalid base64 data")
	}
	config, err := png.DecodeConfig(bytes.NewReader(encoded))
	if err != nil {
		return "", errors.New("mask contains invalid PNG data")
	}
	const maxMaskPixels = 2048 * 2048
	if config.Width < 1 || config.Height < 1 || config.Width > maxMaskPixels/config.Height {
		return "", errors.New("mask exceeds the 2K pixel limit for Nano Banana 3")
	}
	// Read only the base image header. Google resolves file_uri and HEIF/HEIC inputs.
	if base != nil && base.MimeType != "image/heic" && base.MimeType != "image/heif" {
		reader := base64.NewDecoder(base64.StdEncoding, strings.NewReader(base.Data))
		dimensions, _, err := image.DecodeConfig(reader)
		if err != nil {
			return "", errors.New("cannot read base image dimensions for Nano Banana 3 hard-mask edit")
		}
		if dimensions.Width != config.Width || dimensions.Height != config.Height {
			return "", fmt.Errorf("mask dimensions must match the base image (mask %dx%d, base %dx%d)", config.Width, config.Height, dimensions.Width, dimensions.Height)
		}
	}
	mask, err := png.Decode(bytes.NewReader(encoded))
	if err != nil {
		return "", errors.New("mask contains invalid PNG data")
	}

	binary := image.NewGray(mask.Bounds())
	opaque := true
	grayscale := true
	gradient := false
	var editableAlpha, editableGray bool
	for y := mask.Bounds().Min.Y; y < mask.Bounds().Max.Y; y++ {
		for x := mask.Bounds().Min.X; x < mask.Bounds().Max.X; x++ {
			r, g, b, a := mask.At(x, y).RGBA()
			if a != 0xffff {
				opaque = false
			}
			if r != g || g != b {
				grayscale = false
			}
			if r != 0 && r != 0xffff {
				gradient = true
			}
			if r > 0x7fff {
				editableGray = true
			}
			if a == 0 {
				editableAlpha = true
				binary.SetGray(x, y, color.Gray{Y: 255})
			}
		}
	}
	if opaque && !grayscale {
		return "", errors.New("an opaque mask must be a grayscale PNG")
	}
	switch {
	case opaque && !editableGray:
		return "", errors.New("mask must contain at least one editable pixel")
	case opaque && !gradient:
		return inline.Data, nil
	case opaque:
		for y := mask.Bounds().Min.Y; y < mask.Bounds().Max.Y; y++ {
			for x := mask.Bounds().Min.X; x < mask.Bounds().Max.X; x++ {
				if gray, _, _, _ := mask.At(x, y).RGBA(); gray > 0x7fff {
					binary.SetGray(x, y, color.Gray{Y: 255})
				}
			}
		}
	case !editableAlpha:
		return "", errors.New("mask must contain at least one editable pixel")
	}
	var converted bytes.Buffer
	if err := png.Encode(&converted, binary); err != nil {
		return "", fmt.Errorf("failed to encode binary mask: %w", err)
	}
	return base64.StdEncoding.EncodeToString(converted.Bytes()), nil
}
