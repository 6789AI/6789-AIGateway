package relay

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVideoQualityPriceAppliesSecondsOnceAndSaturatesSafely(t *testing.T) {
	for _, tc := range []struct {
		name     string
		multiply bool
		want     int
	}{{"per request", false, 100000}, {"per second", true, 1000000}} {
		t.Run(tc.name, func(t *testing.T) {
			prices := hosttypes.PriceData{UsePrice: true, ModelPrice: 0.2, GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1}}
			ratios := billing_setting.FilterTaskBillingRatios(map[string]float64{"seconds": 10, "resolution": 2, "size": 1.6, "resolution-1080P": 3}, tc.multiply, true)
			prices.ReplaceOtherRatios(ratios)
			quota, clamp := taskQuotaFromPriceData(prices, 0)
			assert.Nil(t, clamp)
			assert.Equal(t, tc.want, quota)
			prices.ModelPrice = 1e30
			quota, clamp = taskQuotaFromPriceData(prices, 0)
			require.NotNil(t, clamp)
			assert.Positive(t, quota)
			assert.Equal(t, common.QuotaFromFloat(1e30), quota)
		})
	}
}
