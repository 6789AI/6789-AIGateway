package fluxport

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
)

// The four Tripo creation routes have separate allowlists. In particular,
// callers cannot select a different price by supplying a generation model
// alongside a mesh operation.
type tripoRequest struct {
	Model          *string  `json:"model,omitempty"`
	Prompt         *string  `json:"prompt,omitempty"`
	ImageURL       *string  `json:"imageUrl,omitempty"`
	ImageList      []string `json:"imageList,omitempty"`
	ImageTagList   []string `json:"imageTagList,omitempty"`
	FaceCount      *int     `json:"faceCount,omitempty"`
	EnableTexture  *bool    `json:"enableTexture,omitempty"`
	TextureOptions *struct {
		TexRes         *string `json:"texRes,omitempty"`
		RemoveLighting *bool   `json:"removeLighting,omitempty"`
	} `json:"textureOptions,omitempty"`

	GLBURL       *string `json:"glbUrl,omitempty"`
	FBXURL       *string `json:"fbxUrl,omitempty"`
	NumOfFaces   *int    `json:"numOfFaces,omitempty"`
	PolygonType  *string `json:"polygonType,omitempty"`
	ModelVersion *string `json:"modelVersion,omitempty"`
}

func tripoFields(raw map[string]json.RawMessage, allowed ...string) error {
	for k, v := range raw {
		if !slices.Contains(allowed, k) {
			return fmt.Errorf("unsupported Tripo3D field %q", k)
		}
		if common.GetJsonType(v) == "null" {
			return fmt.Errorf("Tripo3D field %q cannot be null", k)
		}
	}
	return nil
}

// ValidTripoURL checks the form of a provider-facing asset URL. The
// gateway passes the reference through without fetching it locally.
func ValidTripoURL(value string) bool {
	u, err := url.Parse(value)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil && !strings.ContainsAny(value, " \t\r\n\\")
}

func (r *tripoRequest) validate(path string, raw map[string]json.RawMessage) error {
	if path == constant.Tripo3DGeneratePath {
		if err := tripoFields(raw, "model", "prompt", "imageUrl", "imageList", "imageTagList", "faceCount", "enableTexture", "textureOptions"); err != nil {
			return err
		}
		if r.FaceCount != nil && (*r.FaceCount < 1 || *r.FaceCount > 2000000) {
			return errors.New("faceCount must be between 1 and 2000000")
		}
		if r.TextureOptions != nil {
			if r.EnableTexture != nil && !*r.EnableTexture {
				return errors.New("omit textureOptions when enableTexture is false")
			}
			var fields map[string]json.RawMessage
			if err := common.Unmarshal(raw["textureOptions"], &fields); err != nil {
				return err
			}
			if err := tripoFields(fields, "texRes", "removeLighting"); err != nil {
				return err
			}
		}
		return r.validateInput()
	}
	if r.Model != nil && *r.Model != constant.Tripo3DModel(path, "") {
		return errors.New("Tripo3D mesh model must match the requested operation")
	}
	r.Model = nil
	switch path {
	case constant.Tripo3DSegmentPath:
		if err := tripoFields(raw, "model", "glbUrl"); err != nil {
			return err
		}
		if r.GLBURL == nil || !ValidTripoURL(*r.GLBURL) {
			return errors.New("glbUrl must be an HTTP(S) URL")
		}
		return nil
	case constant.Tripo3DDecimatePath:
		if err := tripoFields(raw, "model", "fbxUrl", "numOfFaces", "polygonType", "modelVersion"); err != nil {
			return err
		}
		if r.FBXURL == nil || !ValidTripoURL(*r.FBXURL) {
			return errors.New("fbxUrl must be an HTTP(S) URL")
		}
	case constant.Tripo3DImage2DecimatePath:
		if err := tripoFields(raw, "model", "imageUrl", "numOfFaces", "polygonType", "modelVersion"); err != nil {
			return err
		}
		if r.ImageURL == nil || !ValidTripoURL(*r.ImageURL) {
			return errors.New("imageUrl must be an HTTP(S) URL")
		}
	default:
		return errors.New("unsupported Tripo3D operation")
	}
	if r.NumOfFaces == nil || *r.NumOfFaces < 100 || *r.NumOfFaces > 60000 {
		return errors.New("numOfFaces must be between 100 and 60000")
	}
	if r.PolygonType != nil && *r.PolygonType != "triangle" && *r.PolygonType != "quadrilateral" {
		return errors.New("polygonType must be triangle or quadrilateral")
	}
	if r.ModelVersion != nil && *r.ModelVersion != "v3.0" {
		return errors.New("modelVersion must be v3.0")
	}
	return nil
}

func (r *tripoRequest) validateInput() error {
	inputs := 0
	if r.Prompt != nil {
		inputs++
		if strings.TrimSpace(*r.Prompt) == "" || utf8.RuneCountInString(*r.Prompt) > 2000 {
			return errors.New("prompt must contain 1 to 2000 characters")
		}
	}
	if r.ImageURL != nil {
		inputs++
		if !ValidTripoURL(*r.ImageURL) {
			return errors.New("imageUrl must be an HTTP(S) URL")
		}
	}
	if r.ImageList != nil || r.ImageTagList != nil {
		inputs++
		if len(r.ImageList) < 2 || len(r.ImageList) > 8 || len(r.ImageList) != len(r.ImageTagList) {
			return errors.New("imageList and imageTagList must have equal lengths between 2 and 8")
		}
		seen := make(map[string]bool)
		for i, tag := range r.ImageTagList {
			switch tag {
			case "frontView", "rearView", "leftView", "rightView", "topView", "bottomView", "frontLeftView", "frontRightView":
			default:
				return errors.New("unsupported Tripo3D image tag")
			}
			if seen[tag] {
				return errors.New("imageTagList must contain unique tags")
			}
			seen[tag] = true
			if !ValidTripoURL(r.ImageList[i]) {
				return errors.New("imageList must contain HTTP(S) URLs")
			}
		}
		if !seen["frontView"] {
			return errors.New("imageTagList must include frontView")
		}
	}
	if inputs != 1 {
		return errors.New("provide exactly one of prompt, imageUrl or imageList")
	}
	return nil
}

func (r *tripoRequest) mapModel(path, model string) error {
	if path != constant.Tripo3DGeneratePath {
		if constant.Tripo3DModel(path, "") != model {
			return errors.New("mapped model does not match the Tripo3D mesh operation")
		}
		return nil
	}
	model = constant.Tripo3DModel(path, model)
	if model != constant.Tripo3DV31 && model != constant.Tripo3DV30 {
		return errors.New("unsupported Tripo3D generation model")
	}
	if opt := r.TextureOptions; opt != nil && opt.TexRes != nil {
		switch *opt.TexRes {
		case "2K", "4K":
		case "8K":
			if model != constant.Tripo3DV31 {
				return errors.New("8K textures require Tripo3D v3.1")
			}
		default:
			return errors.New("texRes must be 2K, 4K or 8K")
		}
	}
	r.Model = common.GetPointer(strings.TrimPrefix(model, "tripo3d-"))
	return nil
}
