package service

import (
	"bytes"
	"context"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/bytedance/gopkg/util/gopool"
)

func promptHubsCallbackRequest(task *model.Task) *http.Request {
	if task == nil || !task.IsPromptHubsSeedance() ||
		(task.Status != model.TaskStatusSuccess && task.Status != model.TaskStatusFailure) {
		return nil
	}
	var state struct {
		URL string `json:"callbackUrl"`
	}
	if common.Unmarshal(task.PrivateData.PluginState, &state) != nil || state.URL == "" || len(state.URL) > 2048 {
		return nil
	}
	body, err := common.Marshal(PublicVideoReceipt(task))
	if err != nil {
		return nil
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, state.URL, bytes.NewReader(body))
	if err != nil || req.URL.Scheme != "https" || req.URL.User != nil || req.URL.Fragment != "" ||
		req.URL.Hostname() == "" || (req.URL.Port() != "" && req.URL.Port() != "443") {
		return nil
	}
	policy, _, err := publicMediaProtection()
	if err != nil || policy.ValidateNetworkTarget(req.URL.Hostname(), 443) != nil {
		return nil
	}
	req.Header.Set("Content-Type", "application/json")
	return req
}

// NotifyPromptHubsVideo runs only for the writer of the terminal state.
// Snapshot the public reply before releasing the task to other goroutines.
func NotifyPromptHubsVideo(task *model.Task) {
	req := promptHubsCallbackRequest(task)
	if req == nil {
		return
	}
	id := task.TaskID
	client := *PublicMediaHTTPClient()
	client.Timeout = 8 * time.Second
	gopool.Go(func() {
		resp, err := client.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode/100 == 2 {
				return
			}
		}
		// The URL may contain a customer secret. Do not log it or the HTTP error.
		common.SysLog(common.LogText("video callback delivery failed for task %s", id))
	})
}
