package router

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestPromptHubsPublicVideoBillingFacts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		setup   func(*testing.T, http.HandlerFunc) fluxVideoFixture
		request string
		facts   string
		tier    string
		quota   int
	}{
		{
			"S20 with reference", setupPromptHubsS20,
			`{"model":"s20-alias","resolution":"4k","duration_seconds":5,"prompt":"lake","reference_videos":["https://private.example/ref"],"referenceVideoDurations":[1]}`,
			`{"seconds":5,"clips":1,"resolution":"4k","has_video":true}`, "4k-video", 300,
		},
		{
			"S25 without reference", setupPromptHubsS25,
			`{"model":"s25-alias","resolution":"4k","duration_seconds":5,"prompt":"lake"}`,
			`{"seconds":5,"clips":1,"resolution":"4k","has_video":false}`, "4k", 250,
		},
		{
			"Fast without reference pricing", setupPromptHubsS20,
			`{"model":"s20-fast","resolution":"720p","duration_seconds":5,"prompt":"lake","reference_videos":["https://private.example/ref"],"referenceVideoDurations":[1]}`,
			`{"seconds":5,"clips":1,"resolution":"720p"}`, "720p", 75,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.setup(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{"id":"private-job","status":"completed","duration_seconds":5,"charged_amount":99}`)
			})
			old := common.LogConsumeEnabled
			t.Cleanup(func() { common.LogConsumeEnabled = old })
			common.LogConsumeEnabled = true
			f.request(t, "/v1/videos", "receipt", tc.request, http.StatusOK)
			logs, _, err := model.GetUserLogs(f.userID, model.LogFilter{Type: model.LogTypeConsume}, 0, 10)
			require.NoError(t, err)
			require.Len(t, logs, 1)
			log := logs[0]
			assert.JSONEq(t, tc.facts, gjson.Get(log.Other, "usage_facts").Raw)
			assert.Equal(t, tc.tier, gjson.Get(log.Other, "matched_tier").String())
			assert.NotContains(t, log.Other, "private")
			assert.NotContains(t, log.Other, "charged_amount")
			assert.NotContains(t, log.Other, "prompthubs_video")
			assert.Equal(t, tc.quota, log.Quota)
			f.balance(t, 10000-tc.quota)
		})
	}
}
