package router

import (
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestSD25DurationSettlement(t *testing.T) {
	const line1 = "SD2.5-301010-线路1"
	const line3 = "SD2.5-多尺寸-线路3"
	const request = `{"model":"video-alias","prompt":"scene","seconds":10,"reference_images":["https://example.com/a.jpg"]}`
	for _, tc := range []struct {
		name, model, pricing, receipt string
		reserved, charged             int
	}{
		{"invalid milliseconds", line3, "seconds", `"seconds":10000`, 800, 800},
		{"longer than requested", line3, "seconds", `"duration":11`, 800, 800},
		{"below minimum", line3, "seconds", `"seconds":4`, 800, 800},
		{"fraction", line3, "seconds", `"seconds":7.5`, 800, 800},
		{"boolean", line3, "seconds", `"duration":true`, 800, 800},
		{"array coerces to number", line3, "seconds", `"seconds":[8]`, 800, 800},
		{"conflicting aliases", line3, "seconds", `"seconds":8,"duration":9`, 800, 800},
		{"invalid preferred field", line3, "seconds", `"seconds":0,"duration":8`, 800, 800},
		{"shorter video", line3, "seconds", `"seconds":8,"duration":"8"`, 800, 640},
		{"flat price", line1, "flat", `"seconds":8`, 80, 80},
		{"line 1 explicit per second price", line1, "seconds", `"duration":31`, 800, 800},
		{"line 1 short result", line1, "seconds", `"duration":"5"`, 800, 400},
		{"discounted expression", line3, "expression", `"seconds":8`, 600, 480},
		{"invalid discounted expression usage", line3, "expression", `"seconds":"10000"`, 600, 600},
		{"unrelated model permits four seconds", "seedance2.5-C5", "seconds", `"seconds":4`, 800, 320},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var posts, polls atomic.Int32
			f := setupSoraSubmission(t, constant.ChannelTypeOpenAI, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.Method + " " + r.URL.Path {
				case "POST /v1/videos":
					posts.Add(1)
					fmt.Fprint(w, `{"id":"private-job","status":"queued"}`)
				case "GET /v1/videos/private-job":
					polls.Add(1)
					fmt.Fprintf(w, `{"id":"private-job","status":"completed",%s}`, tc.receipt)
				default:
					assert.Fail(t, "unexpected upstream request", "%s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			})
			require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", f.channelID).
				Update("model_mapping", `{"video-alias":"`+tc.model+`"}`).Error)
			options := map[string]string{
				"billing_setting.task_duration_multiplier": fmt.Sprintf(`{"video-alias":%t}`, tc.pricing == "seconds"),
				"billing_setting.video_resolution_prices":  `{"video-alias":{"720p":0.08}}`,
			}
			if tc.pricing == "expression" {
				require.NoError(t, model.DB.AutoMigrate(&model.PromotionReservation{}, &model.PromotionUsage{}))
				options["billing_setting.billing_mode"] = `{"video-alias":"tiered_expr"}`
				options["billing_setting.billing_expr"] = `{"video-alias":"tier(\"video\",u(\"seconds\") * 0.12)"}`
				options["billing_setting.price_schedules"] = `{"video-alias":[{"type":"absolute","adjustment_type":"discount","discount_rate":0.5,"start_at":1,"end_at":4102444800}]}`
			}
			require.NoError(t, config.GlobalConfig.LoadFromDB(options))
			first := f.request(t, "/v1/videos", "sd25-test-key", request, http.StatusOK)
			id := gjson.Get(first.Body.String(), "id").String()
			require.NotEmpty(t, id)
			f.balance(t, 10000-tc.reserved)
			// The public model's price can change while a video is rendering.
			require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
				"billing_setting.video_resolution_prices": `{"video-alias":{"720p":0.50}}`,
				"billing_setting.price_schedules":         `{}`,
			}))
			service.RunTaskPollingOnce(t.Context(), nil)
			task, found, err := model.GetByTaskId(f.userID, id)
			require.NoError(t, err)
			require.True(t, found)
			assert.EqualValues(t, model.TaskStatusSuccess, task.Status)
			assert.Equal(t, tc.charged, task.Quota)
			f.balance(t, 10000-tc.charged)
			assert.EqualValues(t, 1, posts.Load())
			assert.EqualValues(t, 1, polls.Load())
		})
	}
}
