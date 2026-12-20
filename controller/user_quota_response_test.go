package controller

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUserQuotaExactResponses(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupManageUserTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.PromotionUsage{}))
	// Each value rounds to a different integer when read as a JavaScript Number.
	user := model.User{
		Username: "exact-wallet", Password: "private-password-hash", Remark: "admin-only-note",
		Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default",
		Quota: 10_000_000_000_000_007, UsedQuota: 9_007_199_254_740_993,
		AffQuota: 9_007_199_254_740_995, AffHistoryQuota: 10_000_000_000_000_009,
	}
	require.NoError(t, db.Create(&user).Error)
	require.NoError(t, model.PublishUserAuthCache(user.Id))

	type wallet struct {
		Quota                int    `json:"quota"`
		UsedQuota            int    `json:"used_quota"`
		AffQuota             int    `json:"aff_quota"`
		AffHistoryQuota      int    `json:"aff_history_quota"`
		QuotaExact           string `json:"quota_exact"`
		UsedQuotaExact       string `json:"used_quota_exact"`
		AffQuotaExact        string `json:"aff_quota_exact"`
		AffHistoryQuotaExact string `json:"aff_history_quota_exact"`
	}
	want := wallet{
		Quota: user.Quota, UsedQuota: user.UsedQuota, AffQuota: user.AffQuota, AffHistoryQuota: user.AffHistoryQuota,
		QuotaExact: "10000000000000007", UsedQuotaExact: "9007199254740993",
		AffQuotaExact: "9007199254740995", AffHistoryQuotaExact: "10000000000000009",
	}

	login := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(login)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/user/login", nil)
	setupLoginAtAuthVersion(&user, user.AuthVersion, c)
	cookies := login.Result().Cookies()
	require.NotEmpty(t, cookies)

	refresh := httptest.NewRecorder()
	c, _ = gin.CreateTestContext(refresh)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/user/auth/refresh", nil)
	for _, cookie := range cookies {
		c.Request.AddCookie(cookie)
	}
	RefreshAuth(c)
	for name, recorder := range map[string]*httptest.ResponseRecorder{"login": login, "refresh": refresh} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, http.StatusOK, recorder.Code)
			var response struct {
				Success bool
				Data    struct{ User wallet }
			}
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
			require.True(t, response.Success)
			assert.Equal(t, want, response.Data.User)
			assert.NotContains(t, recorder.Body.String(), user.Password)
			assert.NotContains(t, recorder.Body.String(), user.Remark)
		})
	}

	id := strconv.Itoa(user.Id)
	for _, tc := range []struct {
		name, path string
		handler    gin.HandlerFunc
		role       int
		list       bool
	}{
		{"self", "/api/user/self", GetSelf, user.Role, false},
		{"detail", "/api/user/" + id, GetUser, common.RoleRootUser, false},
		{"list", "/api/user/", GetAllUsers, common.RoleRootUser, true},
		{"search", "/api/user/search?keyword=exact-wallet", SearchUsers, common.RoleRootUser, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodGet, tc.path, nil)
			ctx.Set("id", user.Id)
			ctx.Set("role", tc.role)
			ctx.Params = gin.Params{{Key: "id", Value: id}}
			tc.handler(ctx)
			require.Equal(t, http.StatusOK, recorder.Code)
			var response struct {
				Success bool
				Data    struct {
					wallet
					Items []wallet
				}
			}
			require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
			require.True(t, response.Success)
			assert.NotContains(t, recorder.Body.String(), user.Password)
			if tc.role == user.Role {
				assert.NotContains(t, recorder.Body.String(), user.Remark)
			}
			if tc.list {
				require.Len(t, response.Data.Items, 1)
				assert.Equal(t, want, response.Data.Items[0])
			} else {
				assert.Equal(t, want, response.Data.wallet)
			}
		})
	}
}
