package taskcommon

import (
	"context"
	"errors"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/pluginkit"
)

// PluginPoll carries the pinned driver for one query. The plugin interprets
// vendor status vocabulary. The host validates ownership, assets and billing
// against the original JSON, including IDs outside JS integer precision.
type PluginPoll struct {
	Plugin   *jsplugin.LoadedPlugin
	Response *http.Response
	Task     *model.Task
}

func (p PluginPoll) Status(body []byte, expired bool) (string, error) {
	var data map[string]any
	if err := common.Unmarshal(body, &data); err != nil {
		return "", err
	}
	query := map[string]any{"expired": expired}
	if p.Task != nil {
		query["taskId"] = p.Task.GetUpstreamTaskID()
		query["action"] = p.Task.Action
	}
	parsed, err := p.Plugin.CallParseTaskResult(context.Background(), query, data, pluginkit.HookHTTPResponse(p.Response))
	if err != nil {
		return "", err
	}
	switch parsed.Status {
	case model.TaskStatusQueued, model.TaskStatusInProgress, model.TaskStatusSuccess, model.TaskStatusFailure:
		return parsed.Status, nil
	default:
		return "", errors.New("unknown task plugin status")
	}
}
