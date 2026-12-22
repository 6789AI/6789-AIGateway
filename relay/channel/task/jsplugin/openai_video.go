package jsplugin

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
)

func (a *TaskAdaptor) prepareOpenAIVideo(c *gin.Context, info *relaycommon.RelayInfo) error {
	request, _ := c.Get("task_request")
	upstream := info.GetUpstreamModelName()
	sd25 := constant.IsSD25VideoModel(upstream)
	// Native requests already contain the fields from the protocol decoder,
	// including multipart values. The basic DTO can lose reference arrays
	// and merge two different durations, so inspect its original JSON.
	basic := isBasicTaskRequest(request)
	var raw map[string]any
	if basic || sd25 {
		if c.ContentType() != gin.MIMEJSON {
			if sd25 {
				return errors.New("SD2.5 requires an application/json request with public media URLs")
			}
			return nil
		}
		if err := common.UnmarshalBodyReusable(c, &raw); err != nil {
			return err
		}
	} else {
		raw, _ = request.(map[string]any)
	}
	if n, present := raw["n"]; present {
		count, _ := usageNumber(n)
		if count != 1 && (sd25 || n != "1") {
			return errors.New("only one video per request is supported")
		}
	}
	if sd25 {
		body, err := fluxPortSD25Request(raw, upstream == constant.FluxPortSD25Line3)
		if err != nil {
			return err
		}
		switch {
		case body["end_frame"] != nil:
			info.Action = constant.TaskActionFirstTailToVideo
		case body["start_frame"] != nil:
			info.Action = constant.TaskActionImageToVideo
		case body["images"] != nil || body["videos"] != nil || body["audios"] != nil ||
			body["reference_images"] != nil || body["reference_videos"] != nil || body["reference_audios"] != nil:
			info.Action = constant.TaskActionReferenceToVideo
		default:
			info.Action = constant.TaskActionTextToVideo
		}
		a.videoRequest = body
		return nil
	}

	var duration int
	for _, key := range []string{"duration", "seconds"} {
		value, present := raw[key]
		if !present {
			continue
		}
		seconds := videoSeconds(value)
		if seconds == 0 {
			return fmt.Errorf("%s must be an integer between 1 and %d", key, relaycommon.MaxTaskDurationSeconds)
		}
		if duration != 0 && duration != seconds {
			return errors.New("duration and seconds must agree")
		}
		duration = seconds
	}
	if !basic {
		return nil
	}

	// Restore only known media fields, never arbitrary billing or provider
	// options. Other providers keep their original reference field names.
	extra := make(map[string]any)
	for _, key := range []string{"aspect_ratio", "ratio", "reference_images", "reference_videos", "reference_audios", "image_urls", "videos", "audios", "n"} {
		if value, present := raw[key]; present {
			extra[key] = value
		}
	}
	if len(extra) == 0 {
		return nil
	}
	for _, key := range []string{"duration", "seconds"} {
		if value, present := raw[key]; present {
			extra[key] = value
		}
	}
	if err := convert(request, &a.videoRequest); err != nil {
		return err
	}
	maps.Copy(a.videoRequest, extra)
	return nil
}

// Accept legacy decimal strings, but never coerce booleans, fractions or
// out-of-range values into a duration used for billing.
func videoSeconds(value any) int {
	if v, ok := value.(string); ok {
		if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= relaycommon.MaxTaskDurationSeconds {
			return n
		}
		return 0
	}
	if v, ok := usageNumber(value); ok && v >= 1 && v <= relaycommon.MaxTaskDurationSeconds && float64(int(v)) == v {
		return int(v)
	}
	return 0
}

// SD2.5 can report a shorter video. Validate both original fields before
// the Sora hook coerces values to numbers or caps them at its generic limit.
// A malformed receipt must not replace the frozen estimate in either mode.
func validSoraCompletionDuration(task *model.Task, body any) bool {
	name := task.Properties.UpstreamModelName
	if name == "" {
		name = task.Properties.OriginModelName
	}
	if !constant.IsSD25VideoModel(name) {
		return true
	}
	raw, _ := body.(map[string]any)
	seconds, hasSeconds := raw["seconds"]
	duration, hasDuration := raw["duration"]
	if !hasSeconds && !hasDuration {
		return true
	}
	if !hasSeconds {
		seconds = duration
	}
	actual := videoSeconds(seconds)
	if actual < 5 || actual > 30 || (hasDuration && actual != videoSeconds(duration)) {
		return false
	}
	billing := task.PrivateData.BillingContext
	if billing == nil {
		return true
	}
	if snap := billing.TieredSnapshot; snap != nil {
		reserved, _ := usageNumber(snap.UsageFacts["seconds"])
		return float64(actual) <= reserved
	}
	// A flat per-video price has no duration multiplier to adjust.
	reserved := billing.OtherRatios["seconds"]
	return reserved == 0 || float64(actual) <= reserved
}

// FluxPort numbers references by position within each media type. Never merge
// competing arrays, sort URLs, or remove duplicate positions.
func fluxPortSD25Request(raw map[string]any, multiSize bool) (map[string]any, error) {
	// raw was decoded for this attempt only. Normalize aliases before the
	// plugin builds the body and reads these same values for pricing.
	if multiSize {
		if err := normalizeSD25MultiSize(raw); err != nil {
			return nil, err
		}
	}
	seconds := videoSeconds(raw["seconds"])
	if seconds < 5 || seconds > 30 {
		return nil, errors.New("SD2.5 seconds must be an integer between 5 and 30")
	}
	body := map[string]any{"model": raw["model"], "prompt": raw["prompt"], "seconds": seconds}
	for name, value := range raw {
		var field string
		limit := 10
		switch name {
		case "model", "prompt", "seconds", "n":
			continue
		case "resolution":
			if multiSize {
				body[name] = value
				continue
			}
			if value != "720p" {
				return nil, errors.New("SD2.5 only supports 720p")
			}
			continue
		case "start_frame", "end_frame":
			if !multiSize {
				return nil, errors.New("this SD2.5 model does not support frame inputs")
			}
			if !validSD25MediaURL(value, true) {
				return nil, fmt.Errorf("%s must be a public HTTP(S) URL without credentials", name)
			}
			body[name] = value
			continue
		case "aspect_ratio":
			// Keep extra canvas ratios intact for the upstream to decide.
			// Only line 3 exposes the adaptive option in the canvas.
			if multiSize && value == "adaptive" {
				body[name] = value
				continue
			}
			switch value {
			case "21:9", "16:9", "4:3", "1:1", "3:4", "9:16":
				body[name] = value
			default:
				return nil, errors.New("invalid SD2.5 aspect_ratio")
			}
			continue
		case "images", "reference_images", "image_urls", "image", "input_reference":
			field, limit = "images", 30
			if name == "image" || name == "input_reference" {
				value = []any{value}
			}
		case "videos", "reference_videos":
			field = "videos"
		case "audios", "reference_audios":
			field = "audios"
		default:
			return nil, fmt.Errorf("unsupported SD2.5 field %q", name)
		}
		if multiSize {
			field = "reference_" + field
		}
		if _, exists := body[field]; exists {
			return nil, fmt.Errorf("provide only one field for SD2.5 %s", field)
		}
		refs, ok := value.([]any)
		if !ok || len(refs) == 0 || len(refs) > limit {
			return nil, fmt.Errorf("%s must contain 1 to %d media URLs", name, limit)
		}
		for i, ref := range refs {
			if !validSD25MediaURL(ref, multiSize) {
				scheme := "HTTPS"
				if multiSize {
					scheme = "HTTP(S)"
				}
				return nil, fmt.Errorf("%s[%d] must be a public %s URL without credentials", name, i, scheme)
			}
		}
		body[field] = refs
	}
	return body, nil
}

func validSD25MediaURL(value any, allowHTTP bool) bool {
	source, _ := value.(string)
	u, err := url.Parse(source)
	if err != nil || u.User != nil || strings.ContainsAny(source, " \t\r\n\\") ||
		(u.Scheme != "https" && !(allowHTTP && u.Scheme == "http")) ||
		strings.EqualFold(strings.TrimSuffix(u.Hostname(), "."), "localhost") {
		return false
	}
	var policy common.SSRFProtection
	return policy.ValidateURL(source) == nil
}

// The multi-size route also accepts duration, ratio and pixel dimensions.
// Emit one unambiguous specification so the Sora plugin does not price an
// SD2.5 size using its own size enum or large-resolution multiplier.
func normalizeSD25MultiSize(raw map[string]any) error {
	if duration, ok := raw["duration"]; ok {
		if seconds, exists := raw["seconds"]; exists && videoSeconds(seconds) != videoSeconds(duration) {
			return errors.New("duration and seconds must agree")
		}
		raw["seconds"] = duration
		delete(raw, "duration")
	}
	if ratio, ok := raw["ratio"]; ok {
		v, valid := ratio.(string)
		if !valid {
			return errors.New("ratio must be a string")
		}
		if r, exists := raw["aspect_ratio"]; exists && r != v {
			return errors.New("ratio and aspect_ratio must agree")
		}
		raw["aspect_ratio"] = v
		delete(raw, "ratio")
	}

	if size, ok := raw["size"]; ok {
		s, _ := size.(string)
		resolution, ratio, err := sd25Size(s)
		if err != nil {
			return err
		}
		if r, exists := raw["resolution"]; exists && r != resolution {
			return errors.New("size and resolution must agree")
		}
		if r, exists := raw["aspect_ratio"]; exists && r != ratio {
			return errors.New("size and aspect_ratio must agree")
		}
		raw["resolution"], raw["aspect_ratio"] = resolution, ratio
		delete(raw, "size")
	}
	if _, ok := raw["resolution"]; !ok {
		raw["resolution"] = "720p"
	}
	if _, ok := raw["aspect_ratio"]; !ok {
		raw["aspect_ratio"] = "16:9"
	}
	switch raw["resolution"] {
	case "480p", "720p", "1080p":
	default:
		return errors.New("SD2.5 resolution must be 480p, 720p or 1080p")
	}
	return nil
}

func sd25Size(size string) (string, string, error) {
	switch strings.ToLower(strings.TrimSpace(size)) {
	case "854x480", "853x480":
		return "480p", "16:9", nil
	case "480x854", "480x853":
		return "480p", "9:16", nil
	case "480x480":
		return "480p", "1:1", nil
	case "1280x720":
		return "720p", "16:9", nil
	case "720x1280":
		return "720p", "9:16", nil
	case "720x720":
		return "720p", "1:1", nil
	case "1920x1080":
		return "1080p", "16:9", nil
	case "1080x1920":
		return "1080p", "9:16", nil
	case "1080x1080":
		return "1080p", "1:1", nil
	default:
		return "", "", errors.New("invalid SD2.5 size, use resolution and aspect_ratio")
	}
}
