package middleware

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

const maxBotProtectionProofLength = 16 * 1024

var botProtectionHTTPClient = &http.Client{
	Timeout:       10 * time.Second,
	CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
}
var turnstileVerifyURL = "https://challenges.cloudflare.com/turnstile/v0/siteverify"
var reCaptchaVerifyURL = "https://www.recaptcha.net/recaptcha/api/siteverify"
var geeTestVerifyURL = "https://gcaptcha4.geetest.com/validate"

type botProtectionResponse struct {
	Success bool   `json:"success"`
	Result  string `json:"result"`
}

type geeTestProof struct {
	LotNumber     string `json:"lot_number"`
	CaptchaOutput string `json:"captcha_output"`
	PassToken     string `json:"pass_token"`
	GenTime       string `json:"gen_time"`
}

func BotProtectionCheck(scope string) gin.HandlerFunc {
	return func(c *gin.Context) {
		common.OptionMapRWMutex.RLock()
		enabled := common.IsBotProtectionEnabled(scope)
		// When an e-mail challenge is mandatory, registration consumes its
		// single-use code. Do not consume its bot proof a second time.
		checkedByEmail := scope == common.BotProtectionScopeRegister && common.EmailVerificationEnabled && common.BotProtectionEmailVerificationEnabled
		common.OptionMapRWMutex.RUnlock()
		if !enabled || checkedByEmail {
			c.Next()
			return
		}

		proof := strings.TrimSpace(c.GetHeader("X-Bot-Protection"))
		if proof == "" {
			proof = strings.TrimSpace(c.Query("bot_protection"))
		}
		if proof == "" {
			proof = strings.TrimSpace(c.Query("turnstile"))
		}
		if proof == "" {
			abortBotProtection(c, "Please complete the human verification")
			return
		}
		if len(proof) > maxBotProtectionProofLength {
			abortBotProtection(c, "Verification failed")
			return
		}

		verified, err := verifyBotProtection(c.Request.Context(), proof, c.ClientIP())
		if err != nil {
			common.SysError(common.LogText("Bot protection verification request failed"))
			abortBotProtection(c, "Verification failed. Please try again.")
			return
		}
		if !verified {
			abortBotProtection(c, "Verification failed. Please try again.")
			return
		}

		c.Next()
	}
}

func abortBotProtection(c *gin.Context, message string) {
	common.ApiErrorT(c, message)
	c.Abort()
}

func verifyBotProtection(ctx context.Context, proof string, remoteIP string) (bool, error) {
	common.OptionMapRWMutex.RLock()
	provider := common.BotProtectionProvider
	turnstileSecret, recaptchaSecret := common.TurnstileSecretKey, common.ReCaptchaSecretKey
	captchaID, geeTestSecret := common.GeeTestCaptchaId, common.GeeTestSecretKey
	capEndpoint, capSecret := common.GetCapAPIEndpoint(), common.CapSecretKey
	common.OptionMapRWMutex.RUnlock()
	switch provider {
	case common.BotProtectionProviderTurnstile:
		if len(proof) > 2048 {
			return false, nil
		}
		return verifyFormToken(ctx, turnstileVerifyURL, turnstileSecret, proof, remoteIP)
	case common.BotProtectionProviderReCaptcha:
		return verifyFormToken(ctx, reCaptchaVerifyURL, recaptchaSecret, proof, remoteIP)
	case common.BotProtectionProviderGeeTestV4:
		return verifyGeeTestV4(ctx, proof, captchaID, geeTestSecret)
	case common.BotProtectionProviderCap:
		return verifyCap(ctx, proof, capEndpoint, capSecret)
	default:
		return false, fmt.Errorf("unsupported bot protection provider: %s", provider)
	}
}

func verifyFormToken(ctx context.Context, endpoint string, secret string, proof string, remoteIP string) (bool, error) {
	if strings.TrimSpace(secret) == "" {
		return false, fmt.Errorf("bot protection secret is missing")
	}
	form := url.Values{
		"secret":   {secret},
		"response": {proof},
	}
	if remoteIP != "" {
		form.Set("remoteip", remoteIP)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return sendBotProtectionRequest(req, false)
}

func verifyGeeTestV4(ctx context.Context, proofJSON, captchaID, secret string) (bool, error) {
	if strings.TrimSpace(secret) == "" || strings.TrimSpace(captchaID) == "" {
		return false, fmt.Errorf("GeeTest configuration is missing")
	}
	var proof geeTestProof
	if err := common.UnmarshalJsonStr(proofJSON, &proof); err != nil {
		return false, nil
	}
	if proof.LotNumber == "" || proof.CaptchaOutput == "" || proof.PassToken == "" || proof.GenTime == "" {
		return false, nil
	}

	signature := hmac.New(sha256.New, []byte(secret))
	_, _ = signature.Write([]byte(proof.LotNumber))
	form := url.Values{
		"lot_number":     {proof.LotNumber},
		"captcha_output": {proof.CaptchaOutput},
		"pass_token":     {proof.PassToken},
		"gen_time":       {proof.GenTime},
		"sign_token":     {hex.EncodeToString(signature.Sum(nil))},
	}
	endpoint := geeTestVerifyURL + "?captcha_id=" + url.QueryEscape(captchaID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return sendBotProtectionRequest(req, true)
}

func verifyCap(ctx context.Context, proof, endpoint, secret string) (bool, error) {
	if endpoint == "" || strings.TrimSpace(secret) == "" {
		return false, fmt.Errorf("Cap endpoint or secret is not configured")
	}
	body, err := common.Marshal(map[string]string{
		"secret":   secret,
		"response": proof,
	})
	if err != nil {
		return false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"siteverify", bytes.NewReader(body))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	return sendBotProtectionRequest(req, false)
}

func sendBotProtectionRequest(req *http.Request, useResult bool) (bool, error) {
	response, err := botProtectionHTTPClient.Do(req)
	if err != nil {
		return false, err
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return false, fmt.Errorf("bot protection provider returned HTTP %d", response.StatusCode)
	}

	var result botProtectionResponse
	if err := common.DecodeJsonBody(io.LimitReader(response.Body, 64<<10), &result); err != nil {
		return false, err
	}
	if useResult {
		return result.Result == "success", nil
	}
	return result.Success, nil
}
