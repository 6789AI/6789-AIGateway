package router

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestHJMVideoPriceSnapshot(t *testing.T) {
	for _, tc := range []struct {
		model, expression string
		want              int
	}{
		{"wan4.0", `u("resolution") == "1080p" ? tier("hd",u("seconds")*0.12) : tier("base",u("seconds")*0.05)`, 2700},
		{"wan4.0-clip", `u("resolution") == "1080p" ? tier("hd",u("clips")*1.2) : tier("base",u("clips")*0.5)`, 600},
	} {
		t.Run(tc.model, func(t *testing.T) {
			f := setupHJMVideo(t, constant.ChannelTypeTaskPlugin, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.Method + " " + r.URL.Path {
				case "POST /v1/videos":
					fmt.Fprint(w, `{"id":"private-job","status":"queued"}`)
				case "GET /v1/videos/private-job":
					// The price uses the requested quality and quantity. Untrusted
					// upstream completion fields must not change the billed units.
					fmt.Fprint(w, `{"id":"private-job","status":"completed","seconds":45000,"clips":20,"resolution":"480p"}`)
				default:
					assert.Fail(t, "unexpected request", "%s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			})
			require.NoError(t, model.DB.AutoMigrate(&model.PromotionReservation{}, &model.PromotionUsage{}))
			expr, err := common.Marshal(map[string]string{tc.model: tc.expression})
			require.NoError(t, err)
			require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
				"billing_setting.billing_mode":    fmt.Sprintf(`{"%s":"tiered_expr"}`, tc.model),
				"billing_setting.billing_expr":    string(expr),
				"billing_setting.price_schedules": fmt.Sprintf(`{"%s":[{"type":"absolute","adjustment_type":"discount","discount_rate":0.5,"start_at":1,"end_at":4102444800}]}`, tc.model),
			}))
			request := fmt.Sprintf(`{"model":"%s","prompt":"lake","seconds":45,"resolution":"1080p"}`, tc.model)
			created := f.request(t, "/v1/videos", "wan-price", request, http.StatusOK)
			id := gjson.Get(created.Body.String(), "id").String()
			require.NotEmpty(t, id)
			f.balance(t, 10000-tc.want)
			require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
				"billing_setting.price_schedules": `{}`,
				"billing_setting.billing_expr":    `{}`,
				"billing_setting.billing_mode":    `{}`,
			}))
			service.RunTaskPollingOnce(t.Context(), nil)
			task, found, err := model.GetByTaskId(f.userID, id)
			require.NoError(t, err)
			require.True(t, found)
			assert.EqualValues(t, model.TaskStatusSuccess, task.Status)
			assert.Equal(t, tc.want, task.Quota)
			f.balance(t, 10000-tc.want)
		})
	}
}
