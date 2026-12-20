package router

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type authEmailTransport func(*http.Request) (*http.Response, error)

func (f authEmailTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestEmailBindingProtectsOnlyCodeDeliveryWithEmailChallenge(t *testing.T) {
	previousDB, previousLogDB := model.DB, model.LOG_DB
	t.Cleanup(func() { model.DB, model.LOG_DB = previousDB, previousLogDB })
	setupRelayRouterTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.UserSession{}, &model.AuditLog{}))
	previousSession, previousRDB := common.SessionSecret, common.RDB
	previousMaster, previousScope := common.TurnstileCheckEnabled, common.BotProtectionEmailVerificationEnabled
	previousProvider, previousSecret := common.BotProtectionProvider, common.TurnstileSecretKey
	previousTransport := http.DefaultTransport
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() {
		common.SessionSecret, common.RDB = previousSession, previousRDB
		common.TurnstileCheckEnabled, common.BotProtectionEmailVerificationEnabled = previousMaster, previousScope
		common.BotProtectionProvider, common.TurnstileSecretKey = previousProvider, previousSecret
		http.DefaultTransport = previousTransport
		_ = client.Close()
	})
	common.SessionSecret = "email-binding-test-secret"
	common.RedisEnabled, common.RDB = true, client
	common.BotProtectionProvider, common.TurnstileSecretKey = common.BotProtectionProviderTurnstile, "test-secret"
	http.DefaultTransport = authEmailTransport(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, "challenges.cloudflare.com", req.URL.Host)
		body := `{"success":false}`
		if req.FormValue("response") == "fresh" {
			body = `{"success":true}`
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	user := model.User{Username: "email-binding", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, AuthVersion: 1}
	require.NoError(t, model.DB.Create(&user).Error)
	bundle, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "email-binding-test")
	require.NoError(t, err)
	engine := gin.New()
	SetApiRouter(engine)

	// Omit the step-up and flow credentials to check that passing the human
	// challenge still leaves both account checks in place.
	for _, tc := range []struct {
		path, proof      string
		master, scope    bool
		code, messageKey string
	}{
		{"/start", "", true, true, "", "Please complete the human verification"},
		{"/resend", "", true, true, "", "Please complete the human verification"},
		{"/start", "expired", true, true, "", "Verification failed. Please try again."},
		{"/resend", "expired", true, true, "", "Verification failed. Please try again."},
		{"/start", "fresh", true, true, "SECURITY_PROOF_REQUIRED", ""},
		{"/resend", "fresh", true, true, "AUTH_FLOW_INVALID", ""},
		{"/start", "", true, false, "SECURITY_PROOF_REQUIRED", ""},
		{"/resend", "", true, false, "AUTH_FLOW_INVALID", ""},
		{"/start", "", false, true, "SECURITY_PROOF_REQUIRED", ""},
		{"", "", true, true, "AUTH_FLOW_INVALID", ""},
	} {
		server.FlushAll()
		common.TurnstileCheckEnabled, common.BotProtectionEmailVerificationEnabled = tc.master, tc.scope
		req := httptest.NewRequest(http.MethodPost, "/api/oauth/email/bind"+tc.path, strings.NewReader(`{"email":"new@example.org"}`))
		req.Header.Set("Authorization", "Bearer "+bundle.AccessToken)
		req.Header.Set("X-Bot-Protection", tc.proof)
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		var result struct {
			Success    bool
			Code       string
			MessageKey string `json:"message_key"`
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &result))
		assert.False(t, result.Success)
		if tc.messageKey != "" {
			assert.Equal(t, tc.messageKey, result.MessageKey, "%+v", tc)
		}
		assert.Equal(t, tc.code, result.Code, "%+v", tc)
	}
}

func TestPublicEmailDeliveryRequiresEnabledFlowAndTurnstile(t *testing.T) {
	require.NoError(t, i18n.Init())
	previousDB, previousLogDB := model.DB, model.LOG_DB
	t.Cleanup(func() { model.DB, model.LOG_DB = previousDB, previousLogDB })
	setupRelayRouterTestDB(t)
	const newEmail, existingEmail = "new@example.org", "existing@example.org"
	require.NoError(t, model.DB.Create(&model.User{
		Username: "existing", Email: existingEmail, Status: common.UserStatusEnabled,
	}).Error)

	previousRegister, previousPasswordRegister := common.RegisterEnabled, common.PasswordRegisterEnabled
	previousEmail, previousLogin := common.EmailVerificationEnabled, common.PasswordLoginEnabled
	previousTurnstile, previousSecret := common.TurnstileCheckEnabled, common.TurnstileSecretKey
	previousOptions, previousTransport := common.OptionMap, http.DefaultTransport
	previousRedis, previousRDB := common.RedisEnabled, common.RDB
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() {
		common.RegisterEnabled, common.PasswordRegisterEnabled = previousRegister, previousPasswordRegister
		common.EmailVerificationEnabled, common.PasswordLoginEnabled = previousEmail, previousLogin
		common.TurnstileCheckEnabled, common.TurnstileSecretKey = previousTurnstile, previousSecret
		common.OptionMap, http.DefaultTransport = previousOptions, previousTransport
		common.RedisEnabled, common.RDB = previousRedis, previousRDB
		_ = client.Close()
	})
	common.RedisEnabled, common.RDB = true, client
	common.OptionMap = map[string]string{"EmailProvider": "resend", "ResendApiKey": "test-key", "ResendFrom": "sender@example.org"}
	engine := gin.New()
	SetApiRouter(engine)

	for _, tc := range []struct {
		name, path string
		disable    *bool
		turnstile  bool
		token      string
		send       bool
	}{
		{name: "registration disabled", path: "/api/verification", disable: &common.RegisterEnabled},
		{name: "password registration disabled", path: "/api/verification", disable: &common.PasswordRegisterEnabled},
		{name: "email verification disabled", path: "/api/verification", disable: &common.EmailVerificationEnabled},
		{name: "password login disabled", path: "/api/reset_password", disable: &common.PasswordLoginEnabled},
		{name: "registration without challenge", path: "/api/verification", turnstile: true},
		{name: "reset without challenge", path: "/api/reset_password", turnstile: true},
		{name: "expired challenge", path: "/api/verification", turnstile: true, token: "expired"},
		{name: "replayed challenge", path: "/api/reset_password", turnstile: true, token: "duplicate"},
		{name: "malformed verification", path: "/api/reset_password", turnstile: true, token: "malformed"},
		{name: "missing secret", path: "/api/verification", turnstile: true, token: "unconfigured"},
		{name: "verification service unavailable", path: "/api/verification", turnstile: true, token: "unavailable"},
		{name: "verified registration", path: "/api/verification", turnstile: true, token: "valid", send: true},
		{name: "verified reset", path: "/api/reset_password", turnstile: true, token: "valid", send: true},
		{name: "registration without password login", path: "/api/verification", disable: &common.PasswordLoginEnabled, send: true},
		{name: "reset with registration closed", path: "/api/reset_password", disable: &common.RegisterEnabled, send: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server.FlushAll()
			common.RegisterEnabled, common.PasswordRegisterEnabled = true, true
			common.EmailVerificationEnabled, common.PasswordLoginEnabled = true, true
			if tc.disable != nil {
				*tc.disable = false
			}
			common.TurnstileCheckEnabled = tc.turnstile
			common.TurnstileSecretKey = "test-secret"
			if tc.token == "unconfigured" {
				common.TurnstileSecretKey = ""
			}
			email, purpose := newEmail, common.EmailVerificationPurpose
			if tc.path == "/api/reset_password" {
				email, purpose = existingEmail, common.PasswordResetPurpose
			}
			common.RegisterVerificationCodeWithKey(email, "previous", purpose)
			t.Cleanup(func() { common.DeleteKey(email, purpose) })
			var recipients []string
			http.DefaultTransport = authEmailTransport(func(req *http.Request) (*http.Response, error) {
				status, body := http.StatusOK, `{"success":true}`
				switch req.URL.Host {
				case "challenges.cloudflare.com":
					require.True(t, tc.turnstile)
					require.NotEmpty(t, tc.token)
					require.NoError(t, req.ParseForm())
					assert.Equal(t, tc.token, req.PostForm.Get("response"))
					assert.Equal(t, "test-secret", req.PostForm.Get("secret"))
					switch tc.token {
					case "expired", "duplicate":
						body = `{"success":false,"error-codes":["timeout-or-duplicate"]}`
					case "unavailable":
						status = http.StatusServiceUnavailable
					case "malformed":
						body = `{"success":true}invalid`
					}
				case "api.resend.com":
					var mail struct{ To []string }
					if err := common.DecodeJson(req.Body, &mail); err != nil {
						return nil, err
					}
					recipients = append(recipients, mail.To...)
					body = `{"id":"test-email"}`
				default:
					t.Fatalf("unexpected request to %s", req.URL.Host)
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
			})

			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, tc.path+"?email="+email+"&turnstile="+tc.token, nil)
			engine.ServeHTTP(rec, req)
			require.NoError(t, controller.WaitForAccountEmails(t.Context()))
			require.Equal(t, http.StatusOK, rec.Code)
			assert.Contains(t, rec.Header().Get("Cache-Control"), "no-store")
			var result struct{ Success bool }
			require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &result))
			assert.Equal(t, tc.send, result.Success, rec.Body.String())
			if tc.send {
				assert.Equal(t, []string{email}, recipients)
			} else {
				assert.Empty(t, recipients)
				assert.True(t, common.VerifyCodeWithKey(email, "previous", purpose), "a rejected request must not replace an existing code")
			}
		})
	}

	t.Run("reset requests share the email cooldown even for unknown addresses", func(t *testing.T) {
		server.FlushAll()
		common.PasswordLoginEnabled, common.TurnstileCheckEnabled = true, false
		http.DefaultTransport = authEmailTransport(func(req *http.Request) (*http.Response, error) {
			t.Errorf("unexpected request to %s for unknown address", req.URL.Host)
			return nil, assert.AnError
		})
		for _, want := range []int{http.StatusOK, http.StatusOK, http.StatusTooManyRequests} {
			rec := httptest.NewRecorder()
			engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/reset_password?email="+newEmail, nil))
			require.NoError(t, controller.WaitForAccountEmails(t.Context()))
			require.Equal(t, want, rec.Code)
			if want == http.StatusOK {
				assert.JSONEq(t, `{"success":true,"message":""}`, rec.Body.String())
			}
		}
	})
}
