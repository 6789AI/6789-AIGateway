package router

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestGeminiImageRoutes(t *testing.T) {
	const modelName = model_setting.GeminiNanoBanana3Model
	const gatewayKey = "nano3routertestkey"
	const upstreamKey = "mock-google-key"
	const nativePath = "/v1beta/models/" + modelName + ":generateContent"
	otherModels := []struct {
		id   string
		size string
	}{
		{model_setting.GeminiNanoBananaModel, ""},
		{model_setting.GeminiNanoBanana2Model, "4K"},
		{model_setting.GeminiNanoBanana2LiteModel, ""},
		{model_setting.GeminiNanoBanana21Model, "2K"},
		{model_setting.GeminiNanoBananaProModel, "4K"},
	}

	require.NoError(t, i18n.Init())
	t.Setenv("SQL_DSN", "")
	t.Setenv("LOG_SQL_DSN", "")
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
	previousPath, previousRedis := common.SQLitePath, common.RedisEnabled
	common.SQLitePath, common.RedisEnabled = ":memory:", false
	t.Cleanup(func() {
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.SQLitePath, common.RedisEnabled = previousPath, previousRedis
		common.SetDatabaseTypes(previousMainType, previousLogType)
	})
	require.NoError(t, model.InitDBForMaintenance())
	db := model.DB
	model.LOG_DB = db
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { assert.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.Channel{}, &model.Ability{}, &model.Log{}))
	user := model.User{Username: "nano3-router", Status: common.UserStatusEnabled, Group: "default", Quota: 1000}
	user.SetSetting(dto.UserSetting{BillingPreference: "wallet_only"})
	require.NoError(t, db.Create(&user).Error)
	require.NoError(t, db.Create(&model.Token{UserId: user.Id, Key: gatewayKey, UnlimitedQuota: true}).Error)
	prices := ratio_setting.GetModelPriceCopy()
	oldPrices := ratio_setting.ModelPrice2JSONString()
	t.Cleanup(func() { assert.NoError(t, ratio_setting.UpdateModelPriceByJSONString(oldPrices)) })
	prices[modelName] = 0
	configuredModels := []string{modelName}
	for _, selected := range otherModels {
		configuredModels = append(configuredModels, selected.id)
		prices[selected.id] = 0
	}
	channel := model.Channel{Type: constant.ChannelTypeGemini, Key: upstreamKey, Name: "mock-google", Models: strings.Join(configuredModels, ","), Group: "default"}
	require.NoError(t, channel.Insert())
	testPrices, err := common.Marshal(prices)
	require.NoError(t, err)
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(string(testPrices)))

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	SetRelayRouter(engine)
	SetTaskPluginProtocolRouter(engine)
	base := image.NewRGBA(image.Rect(0, 0, 512, 512))
	draw.Draw(base, base.Bounds(), image.White, image.Point{}, draw.Src)
	mask := image.NewGray(base.Bounds())
	mask.SetGray(0, 0, color.Gray{Y: 255})
	transparent := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	transparent.SetNRGBA(0, 0, color.NRGBA{R: 255, A: 64})

	var basePNG, maskPNG, transparentPNG bytes.Buffer
	require.NoError(t, png.Encode(&basePNG, base))
	require.NoError(t, png.Encode(&maskPNG, mask))
	require.NoError(t, png.Encode(&transparentPNG, transparent))
	pngData := base64.StdEncoding.EncodeToString(transparentPNG.Bytes())
	svgData := base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><g id="foreground"/></svg>`))
	const upstreamResponseFormat = `{"candidates":[{"content":{"role":"model","parts":[%s]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":20,"totalTokenCount":30}}`
	pngPart := fmt.Sprintf(`{"inlineData":{"mimeType":"image/png","data":%q}}`, pngData)
	svgPart := fmt.Sprintf(`{"inlineData":{"mimeType":"image/svg+xml","data":%q}}`, svgData)

	type imageRouteTest struct {
		name             string
		upstreamModel    string
		path             string
		contentType      string
		body             io.Reader
		upstreamResponse string
		checkRequest     func(*testing.T, string)
		checkResponse    func(*testing.T, string)
		wantError        string
	}
	tests := []imageRouteTest{
		{
			name:        "native hard mask",
			path:        nativePath,
			contentType: "application/json",
			body: strings.NewReader(fmt.Sprintf(`{
				"contents":[{"role":"user","parts":[
					{"text":"Replace the masked object"},
					{"inlineData":{"mimeType":"image/png","data":%q},"imageMetadata":{"referenceType":"BASE_IMAGE"}},
					{"inlineData":{"mimeType":"image/png","data":%q},"imageMetadata":{"referenceType":"MASK"}}
				]}],"generationConfig":{"responseModalities":["IMAGE"],"responseFormat":{"image":{"mimeType":"IMAGE_PNG"}}}
			}`, base64.StdEncoding.EncodeToString(basePNG.Bytes()), base64.StdEncoding.EncodeToString(maskPNG.Bytes()))),
			upstreamResponse: fmt.Sprintf(upstreamResponseFormat, pngPart),
			checkRequest: func(t *testing.T, body string) {
				assert.Equal(t, "BASE_IMAGE", gjson.Get(body, "contents.0.parts.1.imageMetadata.referenceType").String())
				assert.Equal(t, "MASK", gjson.Get(body, "contents.0.parts.2.imageMetadata.referenceType").String())
				assert.Equal(t, "IMAGE_PNG", gjson.Get(body, "generationConfig.responseFormat.image.mimeType").String())
			},
			checkResponse: func(t *testing.T, body string) {
				assert.Equal(t, fmt.Sprintf(upstreamResponseFormat, pngPart), body)
			},
		},
		{
			name:             "OpenAI transparent cutout",
			path:             "/v1/images/generations",
			contentType:      "application/json",
			body:             strings.NewReader(`{"model":"` + modelName + `","prompt":"A transparent cutout","background":"transparent","output_format":"png","size":"8K"}`),
			upstreamResponse: fmt.Sprintf(upstreamResponseFormat, pngPart),
			checkRequest: func(t *testing.T, body string) {
				assert.Equal(t, "TRANSPARENT", gjson.Get(body, "generationConfig.imageConfig.background").String())
				assert.Equal(t, "8K", gjson.Get(body, "generationConfig.imageConfig.imageSize").String())
				assert.Equal(t, "IMAGE_PNG", gjson.Get(body, "generationConfig.responseFormat.image.mimeType").String())
			},
			checkResponse: func(t *testing.T, body string) {
				assert.Equal(t, "image/png", gjson.Get(body, "data.0.mime_type").String())
				assert.Equal(t, pngData, gjson.Get(body, "data.0.b64_json").String())
			},
		},
		{
			name:             "OpenAI layered SVG and PNG",
			path:             "/v1/images/generations",
			contentType:      "application/json",
			body:             strings.NewReader(`{"model":"` + modelName + `","prompt":"Make each text block editable","extra_body":{"google":{"image_config":{"task":"SVG_LAYERING","image_size":"2K"}}}}`),
			upstreamResponse: fmt.Sprintf(upstreamResponseFormat, svgPart+","+pngPart),
			checkRequest: func(t *testing.T, body string) {
				assert.Equal(t, "SVG_LAYERING", gjson.Get(body, "generationConfig.imageConfig.task").String())
				assert.Equal(t, "2K", gjson.Get(body, "generationConfig.imageConfig.imageSize").String())
			},
			checkResponse: func(t *testing.T, body string) {
				require.Len(t, gjson.Get(body, "data").Array(), 2)
				assert.Equal(t, "image/svg+xml", gjson.Get(body, "data.0.mime_type").String())
				assert.Equal(t, svgData, gjson.Get(body, "data.0.b64_json").String())
				assert.Equal(t, "image/png", gjson.Get(body, "data.1.mime_type").String())
				assert.Equal(t, pngData, gjson.Get(body, "data.1.b64_json").String())
			},
		},
	}
	var editBody bytes.Buffer
	multipartWriter := multipart.NewWriter(&editBody)
	require.NoError(t, multipartWriter.WriteField("model", modelName))
	require.NoError(t, multipartWriter.WriteField("prompt", "Replace the masked object"))
	baseFile, err := multipartWriter.CreateFormFile("image[]", "base.png")
	require.NoError(t, err)
	_, err = baseFile.Write(basePNG.Bytes())
	require.NoError(t, err)
	maskFile, err := multipartWriter.CreateFormFile("mask", "mask.png")
	require.NoError(t, err)
	_, err = maskFile.Write(maskPNG.Bytes())
	require.NoError(t, err)
	require.NoError(t, multipartWriter.Close())
	tests = append(tests, imageRouteTest{
		name:             "OpenAI multipart hard mask",
		path:             "/v1/images/edits",
		contentType:      multipartWriter.FormDataContentType(),
		body:             &editBody,
		upstreamResponse: fmt.Sprintf(upstreamResponseFormat, pngPart),
		checkRequest: func(t *testing.T, body string) {
			parts := gjson.Get(body, "contents.0.parts").Array()
			require.Len(t, parts, 3)
			images := map[string]gjson.Result{}
			for _, part := range parts {
				if role := part.Get("imageMetadata.referenceType").String(); role != "" {
					images[role] = part.Get("inlineData")
				}
			}
			require.Contains(t, images, "BASE_IMAGE")
			require.Contains(t, images, "MASK")
			assert.Equal(t, "image/png", images["MASK"].Get("mimeType").String())
			maskBytes, err := base64.StdEncoding.DecodeString(images["MASK"].Get("data").String())
			require.NoError(t, err)
			convertedMask, err := png.Decode(bytes.NewReader(maskBytes))
			require.NoError(t, err)
			assert.Equal(t, mask.Bounds(), convertedMask.Bounds())
			assert.Equal(t, color.Gray{Y: 255}, color.GrayModel.Convert(convertedMask.At(0, 0)))
			assert.Equal(t, color.Gray{Y: 0}, color.GrayModel.Convert(convertedMask.At(1, 0)))
		},
		checkResponse: func(t *testing.T, body string) {
			assert.Equal(t, "image/png", gjson.Get(body, "data.0.mime_type").String())
			assert.Equal(t, pngData, gjson.Get(body, "data.0.b64_json").String())
		},
	})
	baseData := base64.StdEncoding.EncodeToString(basePNG.Bytes())
	opaquePart := fmt.Sprintf(`{"inlineData":{"mimeType":"image/png","data":%q}}`, baseData)
	for _, selected := range otherModels {
		for _, operation := range []string{"generations", "edits"} {
			const prompt = "Paint the vase blue"
			body := map[string]any{"model": selected.id, "prompt": prompt, "aspect_ratio": "16:9"}
			if selected.size != "" {
				body["size"] = selected.size
			}
			if operation == "edits" {
				body["images"] = []map[string]string{{"image_url": "data:image/png;base64," + baseData}}
			}
			bodyJSON, err := common.Marshal(body)
			require.NoError(t, err)
			tests = append(tests, imageRouteTest{
				name:             selected.id + "/" + operation,
				upstreamModel:    selected.id,
				path:             "/v1/images/" + operation,
				contentType:      "application/json",
				body:             bytes.NewReader(bodyJSON),
				upstreamResponse: fmt.Sprintf(upstreamResponseFormat, opaquePart),
				checkRequest: func(t *testing.T, body string) {
					assert.Equal(t, "16:9", gjson.Get(body, "generationConfig.imageConfig.aspectRatio").String())
					if selected.size != "" {
						assert.Equal(t, selected.size, gjson.Get(body, "generationConfig.imageConfig.imageSize").String())
					}
					assert.Equal(t, []any{prompt}, gjson.Get(body, "contents.0.parts.#.text").Value())
					if operation == "edits" {
						assert.Equal(t, []any{baseData}, gjson.Get(body, "contents.0.parts.#.inlineData.data").Value())
					}
				},
				checkResponse: func(t *testing.T, body string) {
					assert.Equal(t, "image/png", gjson.Get(body, "data.0.mime_type").String())
					assert.Equal(t, baseData, gjson.Get(body, "data.0.b64_json").String())
				},
			})
		}
	}
	tests = append(tests, imageRouteTest{
		name:          "Lite rejects 4K before upstream",
		upstreamModel: model_setting.GeminiNanoBanana2LiteModel,
		path:          "/v1/images/generations",
		contentType:   "application/json",
		body:          strings.NewReader(`{"model":"` + model_setting.GeminiNanoBanana2LiteModel + `","prompt":"A city at dusk","size":"4K"}`),
		wantError:     "4K",
	})
	maskEditBody, err := common.Marshal(map[string]any{
		"model":  model_setting.GeminiNanoBanana21Model,
		"prompt": "Change only the marked pixels",
		"image":  "data:image/png;base64," + baseData,
		"mask":   "data:image/png;base64," + base64.StdEncoding.EncodeToString(maskPNG.Bytes()),
	})
	require.NoError(t, err)
	tests = append(tests, imageRouteTest{
		name:          "2.1 rejects hard masks before upstream",
		upstreamModel: model_setting.GeminiNanoBanana21Model,
		path:          "/v1/images/edits",
		contentType:   "application/json",
		body:          bytes.NewReader(maskEditBody),
		wantError:     "mask",
	})

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			upstreamModel := test.upstreamModel
			if upstreamModel == "" {
				upstreamModel = modelName
			}
			capturedBody := make(chan string, 1)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "/v1beta/models/"+upstreamModel+":generateContent", r.URL.Path)
				assert.Equal(t, upstreamKey, r.Header.Get("x-goog-api-key"))
				assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
				body, err := io.ReadAll(r.Body)
				if !assert.NoError(t, err) {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				select {
				case capturedBody <- string(body):
				default:
					t.Error("request was forwarded more than once")
				}
				w.Header().Set("Content-Type", "application/json")
				_, err = io.WriteString(w, test.upstreamResponse)
				assert.NoError(t, err)
			}))
			t.Cleanup(upstream.Close)
			require.NoError(t, db.Model(&channel).UpdateColumn("base_url", upstream.URL).Error)

			req := httptest.NewRequest(http.MethodPost, test.path, test.body)
			req.Header.Set("Authorization", "Bearer sk-"+gatewayKey)
			req.Header.Set("Content-Type", test.contentType)
			recorder := httptest.NewRecorder()
			engine.ServeHTTP(recorder, req)
			if test.wantError != "" {
				assert.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
				assert.Contains(t, gjson.Get(recorder.Body.String(), "error.message").String(), test.wantError)
				assert.Empty(t, capturedBody, "invalid options must be rejected before upstream")
				return
			}
			require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
			select {
			case sent := <-capturedBody:
				test.checkRequest(t, sent)
			default:
				t.Fatal("no request reached the upstream")
			}
			test.checkResponse(t, recorder.Body.String())
		})
	}
}
