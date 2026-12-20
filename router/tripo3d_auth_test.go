package router

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestTripo3DExhaustedTokenQuery(t *testing.T) {
	require.NoError(t, i18n.Init())
	t.Setenv("SQL_DSN", "")
	t.Setenv("LOG_SQL_DSN", "")
	oldDB, oldPath, redis := model.DB, common.SQLitePath, common.RedisEnabled
	mainType, logType := common.MainDatabaseType(), common.LogDatabaseType()
	t.Cleanup(func() {
		model.DB, common.SQLitePath, common.RedisEnabled = oldDB, oldPath, redis
		common.SetDatabaseTypes(mainType, logType)
	})
	common.SQLitePath, common.RedisEnabled = ":memory:", false
	require.NoError(t, model.InitDBForMaintenance())
	db := model.DB
	conn, err := db.DB()
	require.NoError(t, err)
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { assert.NoError(t, conn.Close()) })
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.Task{}))

	user := model.User{Username: "tripoquery", Status: common.UserStatusEnabled, Group: "default"}
	require.NoError(t, db.Create(&user).Error)
	owner := model.Token{UserId: user.Id, Key: "exhaustedowner", Status: common.TokenStatusEnabled, RemainQuota: 0, UsedQuota: 500}
	other := model.Token{UserId: user.Id, Key: "otherkey", Status: common.TokenStatusExhausted}
	require.NoError(t, db.Create(&owner).Error)
	require.NoError(t, db.Create(&other).Error)
	for id, action := range map[string]string{"task_gen": constant.TaskActionTripo3DGenerate, "task_mesh": constant.TaskActionTripo3DSegment} {
		task := model.Task{
			TaskID: id, Platform: constant.TaskPlatformTripo3D, Action: action,
			UserId: user.Id, Quota: 250, Status: model.TaskStatusSuccess,
			PrivateData: model.TaskPrivateData{TokenId: owner.Id},
		}
		task.SetData(gin.H{"files": gin.H{"glb": "https://assets.example/model.glb"}})
		require.NoError(t, db.Create(&task).Error)
	}
	engine := gin.New()
	SetRelayRouter(engine)
	request := func(t *testing.T, method, path, key string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer sk-"+key)
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		require.Equal(t, want, rec.Code, "%s %s: %s", method, path, rec.Body.String())
		return rec.Body.String()
	}
	const query = "/v1/tripo3d/query/task_gen"
	const works = "/v1/tripo3d/works/task_mesh"
	result := request(t, http.MethodGet, query, owner.Key, http.StatusOK)
	assert.Equal(t, "https://assets.example/model.glb", gjson.Get(result, "files.glb").String())
	var stored model.Token
	require.NoError(t, db.First(&stored, owner.Id).Error)
	assert.Equal(t, common.TokenStatusEnabled, stored.Status)
	assert.Zero(t, stored.RemainQuota)
	assert.Equal(t, 500, stored.UsedQuota)

	// A rejected paid request persists the exhausted status on SQLite.
	request(t, http.MethodPost, constant.Tripo3DGeneratePath, owner.Key, http.StatusUnauthorized)
	require.NoError(t, db.First(&stored, owner.Id).Error)
	assert.Equal(t, common.TokenStatusExhausted, stored.Status)
	request(t, http.MethodGet, works, owner.Key, http.StatusOK)
	request(t, http.MethodGet, query, other.Key, http.StatusNotFound)
	request(t, http.MethodGet, "/v1/images/generations/task_gen", owner.Key, http.StatusUnauthorized)
	request(t, http.MethodPost, constant.Tripo3DUploadPath, owner.Key, http.StatusUnauthorized)
	request(t, http.MethodGet, query, "unknownkey", http.StatusUnauthorized)

	for _, tt := range []struct {
		name    string
		status  int
		expires int64
		group   string
		ips     string
		want    int
	}{
		{name: "disabled token", status: common.TokenStatusDisabled, expires: -1, want: http.StatusUnauthorized},
		{name: "expired status", status: common.TokenStatusExpired, expires: -1, want: http.StatusUnauthorized},
		{name: "expired exhausted token", status: common.TokenStatusExhausted, expires: 1, want: http.StatusUnauthorized},
		{name: "restricted group", status: common.TokenStatusExhausted, expires: -1, group: "unavailable", want: http.StatusForbidden},
		{name: "restricted IP", status: common.TokenStatusExhausted, expires: -1, ips: "127.0.0.1", want: http.StatusForbidden},
	} {
		t.Run(tt.name, func(t *testing.T) {
			token := owner
			token.Status, token.ExpiredTime, token.Group, token.AllowIps = tt.status, tt.expires, tt.group, &tt.ips
			require.NoError(t, token.Update())
			request(t, http.MethodGet, query, token.Key, tt.want)
		})
	}
	require.NoError(t, owner.Update())
	require.NoError(t, db.Model(&user).Update("status", common.UserStatusDisabled).Error)
	request(t, http.MethodGet, works, owner.Key, http.StatusForbidden)
}
