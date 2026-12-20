package service

import (
	"net/http"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type isolatedPollingAdaptor struct {
	batchPollingAdaptor
	batches []string
}

func (a *isolatedPollingAdaptor) FetchBatchTasks(baseURL, key string, tasks []*model.Task, proxy string) (*http.Response, error) {
	a.results = map[string]*BatchTaskResult{}
	for _, task := range tasks {
		// Each upstream knows only its own job. One channel returns no
		// result for its job even though another channel completed its own.
		source := key
		if account := task.PrivateData.CredentialAccount; account != "" {
			source = tasks[0].PrivateData.CredentialAccount
		}
		a.batches = append(a.batches, source+"/"+task.TaskID)
		if a.initChannelMeta().ChannelId == 42 {
			continue
		}
		id := task.GetUpstreamTaskID()
		a.results[id] = &BatchTaskResult{TaskInfo: relaycommon.TaskInfo{
			TaskID: id, Status: model.TaskStatusSuccess, Url: "https://fixture.invalid/" + source + ".mp3",
		}}
	}
	return a.batchPollingAdaptor.FetchBatchTasks(baseURL, key, tasks, proxy)
}

func TestBatchPollingKeepsProviderIDsWithinSubmittingChannelAndCredential(t *testing.T) {
	truncate(t)
	seedTaskPollingChannel(t, 41, true)
	seedTaskPollingChannel(t, 42, true)
	previousFactory, previousLimit := GetTaskAdaptorFunc, constant.TaskQueryLimit
	adaptor := &isolatedPollingAdaptor{}
	GetTaskAdaptorFunc = func(constant.TaskPlatform) TaskPollingAdaptor { return adaptor }
	constant.TaskQueryLimit = 100
	t.Cleanup(func() { GetTaskAdaptorFunc, constant.TaskQueryLimit = previousFactory, previousLimit })
	cases := []struct {
		channel                                    int
		publicID, providerID, account, key, result string
	}{
		{41, "channel-first", "42", "acct-a", "", "acct-a"},
		{42, "channel-second", "42", "acct-a", "", ""},
		{41, "other-account", "42", "acct-b", "", "acct-b"},
		{41, "static-first", "42", "", "key-a", "key-a"},
		{41, "static-second", "42", "", "key-b", "key-b"},
		{41, "ambiguous-first", "43", "acct-a", "", ""},
		{41, "ambiguous-second", "43", "acct-a", "", ""},
	}
	for i, tc := range cases {
		task := seedPollingTask(t, tc.channel, tc.publicID, tc.providerID)
		task.Platform = "sunoapi"
		task.Action = "MUSIC"
		task.UserId = i + 1
		task.SubmitTime = time.Now().Unix()
		task.PrivateData.CredentialAccount = tc.account
		task.PrivateData.Key = tc.key
		require.NoError(t, model.DB.Save(task).Error)
	}

	require.Equal(t, len(cases), RunTaskPollingOnce(t.Context(), nil).UnfinishedTasks)
	assert.ElementsMatch(t, []string{"acct-a/channel-first", "acct-a/channel-second", "acct-b/other-account", "key-a/static-first", "key-b/static-second"}, adaptor.batches)
	for _, tc := range cases {
		var task model.Task
		require.NoError(t, model.DB.Where("task_id = ?", tc.publicID).First(&task).Error)
		if tc.result == "" {
			assert.EqualValues(t, model.TaskStatusInProgress, task.Status, tc.publicID)
			assert.Empty(t, task.GetResultURL(), tc.publicID)
			continue
		}
		assert.EqualValues(t, model.TaskStatusSuccess, task.Status, tc.publicID)
		assert.Equal(t, "https://fixture.invalid/"+tc.result+".mp3", task.GetResultURL(), tc.publicID)
	}
}

func TestVideoPollingProcessesEveryAccountWithSameProviderID(t *testing.T) {
	truncate(t)
	seedTaskPollingChannel(t, 41, true)
	previousFactory, previousLimit := GetTaskAdaptorFunc, constant.TaskQueryLimit
	GetTaskAdaptorFunc = func(constant.TaskPlatform) TaskPollingAdaptor {
		return &scriptedPollingAdaptor{parse: &relaycommon.TaskInfo{Status: model.TaskStatusSuccess}}
	}
	constant.TaskQueryLimit = 100
	t.Cleanup(func() { GetTaskAdaptorFunc, constant.TaskQueryLimit = previousFactory, previousLimit })
	for _, name := range []string{"first", "second"} {
		task := seedPollingTask(t, 41, name, "42")
		task.SubmitTime = time.Now().Unix()
		task.PrivateData.CredentialAccount = name
		require.NoError(t, model.DB.Save(task).Error)
	}
	require.Equal(t, 2, RunTaskPollingOnce(t.Context(), nil).UnfinishedTasks)
	for _, name := range []string{"first", "second"} {
		var task model.Task
		require.NoError(t, model.DB.Where("task_id = ?", name).First(&task).Error)
		assert.EqualValues(t, model.TaskStatusSuccess, task.Status, name)
	}
}
