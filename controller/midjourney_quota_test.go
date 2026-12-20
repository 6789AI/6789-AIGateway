package controller

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func midjourneyRequest(t *testing.T, handler gin.HandlerFunc, method, path, body, baseURL string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(method, path, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	defer common.CleanupBodyStorage(c)
	c.Set("id", 7)
	c.Set("channel_id", 8)
	c.Set("channel_type", constant.ChannelTypeMidjourneyPlus)
	c.Set("base_url", baseURL)
	c.Set("group", "default")
	c.Set("user_group", "default")
	c.Set("original_model", "mj_imagine")
	if path == "/mj/insight-face/swap" {
		c.Set("original_model", "swap_face")
	}
	if strings.HasPrefix(path, "/mj/task/") || strings.HasPrefix(path, "/mj/image/") {
		c.Params = gin.Params{{Key: "id", Value: strings.Split(path, "/")[3]}}
	}
	handler(c)
	return rec
}

func TestMidjourneySubmitQuotaVisibility(t *testing.T) {
	db := setupTaskBillingDatabase(t)
	require.NoError(t, db.AutoMigrate(&model.Midjourney{}))
	require.NoError(t, db.Create(&model.User{Id: 7, Username: "local", Quota: 1000000}).Error)
	service.InitHttpClient()
	oldNotify := setting.MjNotifyEnabled
	setting.MjNotifyEnabled = false
	t.Cleanup(func() { setting.MjNotifyEnabled = oldNotify })
	const imagine = `{"prompt":"a bird","notifyHook":"https://callback.invalid","NotifyHook":"https://callback.invalid"}`
	const swap = `{"sourceBase64":"a","targetBase64":"b"}`
	const quotaReply = `{"code":4,"description":"当前模型故障，请联系6789管理员","result":"","properties":null}`
	const ordinary = `{"code":24,"description":"prompt rejected","properties":{"bannedWord":"test"}}`
	for _, tc := range []struct {
		name, path, request, upstream, want string
		status                              int
	}{
		{"imagine", "/mj/submit/imagine?notify_hook=https%3A%2F%2Fcallback.invalid", imagine, `{"code":4,"description":"insufficient_quota private-account","result":"private-balance","properties":{"cost":0.06},"request_id":"private-id"}`, quotaReply, 200},
		{"nested", "/mj/submit/imagine", imagine, `{"error":{"code":"insufficient_user_quota","message":"private-balance"}}`, quotaReply, 403},
		{"escaped", "/mj/submit/imagine", imagine, `{"error":{"message":"\u4f59\u989d\u4e0d\u8db3"},"result":"private-escaped"}`, quotaReply, 403},
		{"failed duplicate", "/mj/submit/imagine", imagine, `{"code":21,"description":"existing task","result":"task-21","properties":{"status":"FAILURE","failReason":"insufficient_balance private-detail"}}`, quotaReply, 200},
		{"plain text", "/mj/submit/imagine", imagine, "余额不足 private-balance", quotaReply, 403},
		{"swap", "/mj/insight-face/swap", swap, `{"code":4,"description":"quota_not_enough private-swap"}`, quotaReply, 200},
		{"ordinary", "/mj/submit/imagine", imagine, ordinary, ordinary, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				assert.NoError(t, err)
				assert.NotContains(t, string(body), "callback.invalid")
				assert.NotContains(t, r.URL.RawQuery, "callback.invalid")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.upstream)
			}))
			defer upstream.Close()
			rec := midjourneyRequest(t, RelayMidjourney, http.MethodPost, tc.path, tc.request, upstream.URL)
			assert.Equal(t, tc.status, rec.Code)
			assert.JSONEq(t, tc.want, rec.Body.String())
		})
	}

	user := midjourneyRequest(t, GetUserMidjourney, http.MethodGet, "/api/mj/self", "", "")
	assert.NotContains(t, user.Body.String(), "private-")
	assert.Contains(t, user.Body.String(), common.UpstreamQuotaErrorMessage)
	assert.Contains(t, user.Body.String(), "prompt rejected")
	admin := midjourneyRequest(t, GetAllMidjourney, http.MethodGet, "/api/mj/", "", "")
	assert.Contains(t, admin.Body.String(), "insufficient_quota private-account")
	assert.Contains(t, admin.Body.String(), "quota_not_enough private-swap")
	for _, pending := range model.GetAllUnFinishTasks() {
		assert.Empty(t, pending.MjId)
	}
	quota, err := model.GetUserQuota(7, true)
	require.NoError(t, err)
	assert.Equal(t, 1000000, quota)

	require.NoError(t, db.Model(&model.User{}).Where("id = ?", 7).Update("quota", 0).Error)
	local := midjourneyRequest(t, RelayMidjourney, http.MethodPost, "/mj/submit/imagine", imagine, "")
	assert.Equal(t, http.StatusBadRequest, local.Code)
	assert.Contains(t, local.Body.String(), "quota_not_enough")
	assert.NotContains(t, local.Body.String(), common.UpstreamQuotaErrorMessage)
}

func TestMidjourneyPollAndNotificationQuotaVisibility(t *testing.T) {
	db := setupTaskBillingDatabase(t)
	require.NoError(t, db.AutoMigrate(&model.Midjourney{}))
	service.InitHttpClient()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mj/task/list-by-condition":
			_, _ = io.WriteString(w, `[{"id":"poll","progress":"100%","status":"FAILURE","failReason":"余额不足 private-poll","properties":{"finalPrompt":"private-diagnostic"}}]`)
		case "/mj/task/poll/image-seed":
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"code":4,"description":"insufficient_balance private-seed","properties":{"requestId":"private-seed"}}`)
		default:
			t.Errorf("unexpected upstream path %s", r.URL.Path)
		}
	}))
	defer upstream.Close()
	require.NoError(t, db.Create(&model.Channel{Id: 8, Status: common.ChannelStatusEnabled, BaseURL: &upstream.URL, Type: constant.ChannelTypeMidjourneyPlus}).Error)
	require.NoError(t, db.Create(&[]model.Midjourney{
		{UserId: 7, ChannelId: 8, Code: 1, MjId: "poll", Status: "IN_PROGRESS", Progress: "0%", SubmitTime: time.Now().UnixMilli()},
		{UserId: 7, ChannelId: 8, Code: 1, MjId: "notify", Status: "IN_PROGRESS", Progress: "0%"},
		{UserId: 7, ChannelId: 8, Code: 1, MjId: "ok", Status: "SUCCESS", Progress: "100%", Description: "余额不足 artwork", Prompt: "余额不足 artwork"},
		{UserId: 7, ChannelId: 8, Code: 4, MjId: "legacy", Status: "FAILURE", Progress: "100%", Description: "insufficient_quota private-legacy", FailReason: "private-detail"},
	}).Error)

	// Exercise the notification handler without registering an external callback.
	notify := midjourneyRequest(t, RelayMidjourney, http.MethodPost, "/mj/notify", `{"id":"notify","progress":"100%","status":"FAILURE","description":"insufficient_quota private-notify"}`, "")
	assert.Empty(t, notify.Body.String())
	runMidjourneyTaskUpdateOnce(t.Context(), nil)
	single := midjourneyRequest(t, RelayMidjourney, http.MethodGet, "/mj/task/poll/fetch", "", "")
	assert.NotContains(t, single.Body.String(), "private-")
	var item dto.MidjourneyDto
	require.NoError(t, common.Unmarshal(single.Body.Bytes(), &item))
	assert.Equal(t, "poll", item.MjId)
	assert.Equal(t, "FAILURE", item.Status)
	assert.Equal(t, common.UpstreamQuotaErrorMessage, item.FailReason)
	seed := midjourneyRequest(t, RelayMidjourney, http.MethodGet, "/mj/task/poll/image-seed", "", "")
	assert.Equal(t, http.StatusForbidden, seed.Code)
	assert.Contains(t, seed.Body.String(), common.UpstreamQuotaErrorMessage)
	assert.NotContains(t, seed.Body.String(), "private-")

	batch := midjourneyRequest(t, RelayMidjourney, http.MethodPost, "/mj/task/list-by-condition", `{"ids":["notify","legacy","ok"]}`, "")
	assert.NotContains(t, batch.Body.String(), "private-")
	var items []dto.MidjourneyDto
	require.NoError(t, common.Unmarshal(batch.Body.Bytes(), &items))
	require.Len(t, items, 3)
	for _, task := range items {
		if task.MjId == "ok" {
			assert.Equal(t, "余额不足 artwork", task.Description)
			assert.Equal(t, "余额不足 artwork", task.Prompt)
			assert.Empty(t, task.FailReason)
			continue
		}
		assert.Equal(t, common.UpstreamQuotaErrorMessage, task.Description)
		assert.Equal(t, common.UpstreamQuotaErrorMessage, task.FailReason)
	}
	user := midjourneyRequest(t, GetUserMidjourney, http.MethodGet, "/api/mj/self", "", "")
	assert.NotContains(t, user.Body.String(), "private-")
	assert.Contains(t, user.Body.String(), "余额不足 artwork")
	admin := midjourneyRequest(t, GetAllMidjourney, http.MethodGet, "/api/mj/", "", "")
	assert.Contains(t, admin.Body.String(), "余额不足 private-poll")
	assert.Contains(t, admin.Body.String(), "insufficient_quota private-notify")
	assert.Contains(t, admin.Body.String(), "insufficient_quota private-legacy")
}

func TestMidjourneyImageProxyDoesNotStreamQuotaErrors(t *testing.T) {
	db := setupTaskBillingDatabase(t)
	require.NoError(t, db.AutoMigrate(&model.Midjourney{}))
	service.InitHttpClient()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		if r.URL.Path == "/ok" {
			_, _ = io.WriteString(w, "\x89PNG\r\n\x1a\n")
			return
		}
		_, _ = io.WriteString(w, `{"error":"insufficient_quota private-balance"}`)
	}))
	defer upstream.Close()
	fetch := system_setting.GetFetchSetting()
	oldFetch := *fetch
	t.Cleanup(func() { *fetch = oldFetch })
	fetch.AllowPrivateIp = true
	serverURL, err := url.Parse(upstream.URL)
	require.NoError(t, err)
	fetch.AllowedPorts = []string{serverURL.Port()}
	require.NoError(t, db.Create(&model.Channel{Id: 8, Status: common.ChannelStatusEnabled, BaseURL: &upstream.URL}).Error)
	require.NoError(t, db.Create(&[]model.Midjourney{
		{UserId: 7, ChannelId: 8, MjId: "error", ImageUrl: upstream.URL + "/error"},
		{UserId: 7, ChannelId: 8, MjId: "ok", ImageUrl: upstream.URL + "/ok"},
	}).Error)
	rejected := midjourneyRequest(t, relay.RelayMidjourneyImage, http.MethodGet, "/mj/image/error", "", "")
	assert.Equal(t, http.StatusBadGateway, rejected.Code)
	assert.JSONEq(t, `{"error":"当前模型故障，请联系6789管理员"}`, rejected.Body.String())
	image := midjourneyRequest(t, relay.RelayMidjourneyImage, http.MethodGet, "/mj/image/ok", "", "")
	assert.Equal(t, http.StatusOK, image.Code)
	assert.Equal(t, "\x89PNG\r\n\x1a\n", image.Body.String())
}
