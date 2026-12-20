package fluxport

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// request is the validation view of the client JSON. The upstream body is
// built from the original field values after model and parent resolution.
type request struct {
	Model          string          `json:"model"`
	Operation      string          `json:"operation"`
	Prompt         string          `json:"prompt"`
	Speed          *string         `json:"speed,omitempty"`
	N              *uint           `json:"n,omitempty"`
	Async          *bool           `json:"async,omitempty"`
	Stream         *bool           `json:"stream,omitempty"`
	ResponseFormat string          `json:"response_format"`
	Size           json.RawMessage `json:"size"`
	Quality        json.RawMessage `json:"quality"`
	Background     json.RawMessage `json:"background"`
	OutputFormat   json.RawMessage `json:"output_format"`
	Images         []struct {
		ImageURL string `json:"image_url"`
	} `json:"images"`
	Dimensions   *string  `json:"dimensions,omitempty"`
	ParentTaskID string   `json:"parent_task_id"`
	ActionID     string   `json:"action_id"`
	Mask         string   `json:"mask_base64"`
	Zoom         *float64 `json:"zoom,omitempty"`
}

var versionOption = regexp.MustCompile(`(?i)(?:^|\s)--(version|v|niji)(?:\s+|=|$)(\S*)`)

func (r *request) validate() error {
	if strings.TrimSpace(r.Model) == "" {
		return errors.New("model is required")
	}
	if (r.Async != nil && !*r.Async) || (r.Stream != nil && *r.Stream) {
		return errors.New("FluxPort only supports asynchronous, non-streaming image tasks")
	}
	if r.ResponseFormat != "" && r.ResponseFormat != "url" {
		return errors.New("FluxPort only supports response_format=url")
	}
	if r.Size != nil || r.Quality != nil || r.Background != nil || r.OutputFormat != nil {
		return errors.New("FluxPort does not support size, quality, background or output_format, use aspect_ratio for framing")
	}
	if r.N != nil && *r.N != 1 {
		return errors.New("FluxPort requires n=1")
	}
	if r.Speed != nil && *r.Speed != "fast" {
		return errors.New("FluxPort only supports speed=fast")
	}
	if r.Operation == "" {
		r.Operation = "imagine"
	}
	if r.Dimensions != nil && r.Operation != "blend" {
		return errors.New("dimensions requires a blend operation")
	}
	if r.Operation != "modal" && (r.Mask != "" || r.Zoom != nil) {
		return errors.New("mask_base64 and zoom require a modal operation")
	}
	if r.Operation == "imagine" || r.Operation == "modal" {
		if strings.TrimSpace(r.Prompt) == "" {
			return errors.New("prompt is required")
		}
		for _, option := range versionOption.FindAllStringSubmatch(r.Prompt, -1) {
			if strings.EqualFold(option[1], "niji") || option[2] != "8.2" {
				return errors.New("FluxPort only supports Midjourney version 8.2")
			}
		}
	}
	switch r.Operation {
	case "imagine", "blend", "describe":
		if r.ParentTaskID != "" || r.ActionID != "" {
			return errors.New("parent_task_id and action_id require a follow-up operation")
		}
		if len(r.Images) > 5 {
			return errors.New("FluxPort accepts at most 5 reference images")
		}
		if r.Operation == "blend" && len(r.Images) < 2 {
			return errors.New("blend requires at least 2 images")
		}
		if r.Dimensions != nil && *r.Dimensions != "SQUARE" && *r.Dimensions != "PORTRAIT" && *r.Dimensions != "LANDSCAPE" {
			return errors.New("blend dimensions must be SQUARE, PORTRAIT or LANDSCAPE")
		}
		if r.Operation == "describe" && len(r.Images) != 1 {
			return errors.New("describe requires exactly one image")
		}
		for i, image := range r.Images {
			if err := validateImageDataURL(image.ImageURL, false); err != nil {
				return fmt.Errorf("images[%d].image_url: %w", i, err)
			}
		}
	case "upscale", "upscale_creative", "upscale_subtle", "upscale_subtile", "variation", "high_variation", "low_variation",
		"reroll", "zoom", "custom_zoom", "pan", "inpaint", "modal":
		if strings.TrimSpace(r.ParentTaskID) == "" || strings.TrimSpace(r.ActionID) == "" {
			return errors.New("follow-up operations require parent_task_id and action_id")
		}
		if len(r.Images) > 0 {
			return errors.New("follow-up operations use the parent task image")
		}
		if r.Operation != "modal" {
			return nil
		}
		if (r.Zoom == nil) == (r.Mask == "") {
			return errors.New("modal requires either mask_base64 or zoom")
		}
		if r.Mask != "" {
			return validateImageDataURL(r.Mask, true)
		}
		if *r.Zoom < 1 || *r.Zoom > 2 {
			return errors.New("zoom must be between 1 and 2")
		}
	default:
		return errors.New("unsupported FluxPort operation")
	}
	return nil
}

func validateImageDataURL(value string, mask bool) error {
	prefix, data, _ := strings.Cut(value, ",")
	if mask && prefix != "data:image/png;base64" {
		return errors.New("mask_base64 must be a PNG data URL")
	}
	switch prefix {
	case "data:image/png;base64", "data:image/jpeg;base64", "data:image/webp;base64":
	default:
		return errors.New("expected a PNG, JPEG or WebP data URL")
	}
	const maxBytes = 20 << 20
	reader := base64.NewDecoder(base64.StdEncoding, strings.NewReader(data))
	size, err := io.Copy(io.Discard, io.LimitReader(reader, maxBytes+1))
	if err != nil || size == 0 || size > maxBytes {
		return errors.New("image must contain valid base64 data of at most 20 MB")
	}
	return nil
}
