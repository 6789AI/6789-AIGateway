package model

import (
	"fmt"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSidebarOptionAcceptsLegacyModulesAndCustomLinks(t *testing.T) {
	for _, value := range []string{
		"",
		`{"console":{"enabled":true,"log":false},"plugin":{"enabled":true}}`,
		`{"console":{"enabled":false},"customLinks":{
			"chat":[], "admin":[],
			"console":[{"key":"custom-help","label":"帮助中心","href":"/docs?q=api#keys"}],
			"personal":[{"key":"custom-help","label":"Support","href":"https://example.com:8080/help","enabled":false}]
		}}`,
	} {
		require.NoError(t, validateOptionValue("SidebarModulesAdmin", value))
	}
}

func TestSidebarLabelsAndLinksPersistAcrossRefreshAndInvalidUpdates(t *testing.T) {
	db := useFrontendOptionMigrationDB(t)
	previousOptions := common.OptionMap
	common.OptionMap = map[string]string{}
	t.Cleanup(func() { common.OptionMap = previousOptions })

	const key = "SidebarModulesAdmin"
	const value = `{
		"console":{"log":false},
		"moduleLabels":{
			"chat":{"title":"对话区","chat":"历史记录"},
			"console":{"title":"控制台","overview":"概览","detail":"看板","log":"用量记录"},
			"personal":{"topup":"账户余额"},
			"admin":{"systemInfo":"系统状态"}
		},
		"customLinks":{"console":[{"key":"custom-help","label":"帮助","href":"/docs?tab=api#keys"}]}
	}`
	require.NoError(t, UpdateOption(key, value))
	assert.Equal(t, value, common.OptionMap[key])
	require.Error(t, UpdateOption(key, "null"))
	require.Error(t, UpdateOption(key, `{"moduleLabels":{"console":{"log":false}}}`))
	require.Error(t, UpdateOptionsBulk(map[string]string{key: strings.Replace(value, "/docs", "javascript:alert(1)", 1)}))
	assert.Equal(t, value, common.OptionMap[key])
	assert.Equal(t, value, requireOptionValue(t, db, key))
	delete(common.OptionMap, key)
	require.NoError(t, LoadOptionsFromDatabase())
	assert.Equal(t, value, common.OptionMap[key])
}

func TestSidebarOptionAcceptsResetAndValidatesModuleNames(t *testing.T) {
	limit := strings.Repeat("🎨", 20)
	for _, tc := range []struct {
		name, labels string
		wantError    bool
	}{
		{"clear labels", `{}`, false},
		{"official modules", `{"console":{"audit":"登录日志"},"personal":{"security":"安全设置"}}`, false},
		{"blank restores default", `{"console":{"task":"","midjourney":"  "}}`, false},
		{"at limit after trimming", `{"personal":{"redemptionTopup":" ` + limit + ` "}}`, false},
		{"over browser length limit", `{"personal":{"redemptionTopup":"` + limit + `x"}}`, true},
		{"null labels", `null`, true},
		{"null section", `{"admin":null}`, true},
		{"null name", `{"chat":{"playground":null}}`, true},
		{"unknown section", `{"plugin":{"title":"Other"}}`, true},
		{"module in wrong section", `{"console":{"user":"Users"}}`, true},
		{"visibility flag is not a label", `{"admin":{"enabled":"Admin"}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateOptionValue("SidebarModulesAdmin", `{"moduleLabels":`+tc.labels+`}`)
			if tc.wantError {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestSidebarOptionRejectsInvalidCustomLinks(t *testing.T) {
	const link = `{"key":"custom-help","label":"Help","href":"/help"}`
	for _, tc := range []struct{ name, links string }{
		{"missing section keys", `[]`},
		{"null links", `null`},
		{"unknown section", `{"unknown":[]}`},
		{"null section", `{"console":null}`},
		{"duplicate keys", `{"console":[` + link + `,` + link + `]}`},
		{"invalid key", `{"chat":[{"key":"chat","label":"Help","href":"/help"}]}`},
		{"blank label", `{"chat":[{"key":"custom-test","label":"  ","href":"/help"}]}`},
		{"invalid switch", `{"personal":[{"key":"custom-test","label":"Help","href":"/help","enabled":null}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Error(t, validateOptionValue("SidebarModulesAdmin", `{"customLinks":`+tc.links+`}`))
		})
	}
}

func TestSidebarOptionRejectsUnsafeDestinations(t *testing.T) {
	for _, href := range []string{
		"", "//example.com", `/\example.com`, "javascript:alert(1)", "https://", "https://user:password@example.com",
		"https://@example.com", "https:///example.com", "https://example.com:65536/", "/help me", "/doc\x00s", "/doc\u007fs",
	} {
		t.Run(href, func(t *testing.T) {
			encoded, err := common.Marshal(href)
			require.NoError(t, err)
			value := `{"customLinks":{"console":[{"key":"custom-link","label":"Help","href":` + string(encoded) + `}]}}`
			assert.Error(t, validateOptionValue("SidebarModulesAdmin", value))
		})
	}
}

func TestSidebarOptionEnforcesSectionAndBrowserLengthLimits(t *testing.T) {
	label := strings.Repeat("🎨", 20)
	href := "/" + strings.Repeat("a", 2047)
	for _, tc := range []struct {
		name        string
		count       int
		label, href string
		wantError   bool
	}{
		{"at limits", 20, label, href, false},
		{"too many links", 21, label, href, true},
		{"long label", 1, label + "x", href, true},
		{"long href", 1, label, href + "x", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			links := make([]map[string]string, tc.count)
			for index := range links {
				links[index] = map[string]string{"key": fmt.Sprintf("custom-%d", index), "label": tc.label, "href": tc.href}
			}
			encoded, err := common.Marshal(links)
			require.NoError(t, err)
			err = validateOptionValue("SidebarModulesAdmin", `{"customLinks":{"console":`+string(encoded)+`}}`)
			if tc.wantError {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}
