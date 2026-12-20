package service

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/assert"
)

func TestPromotionFreeUsageIsIncludedInConsumptionLogMetadata(t *testing.T) {
	relayInfo := &relaycommon.RelayInfo{PromotionFreeUsage: true}

	other := GenerateMjOtherInfo(relayInfo, types.PriceData{})

	assert.Equal(t, true, other.Snapshot()["promotion_free_usage"])
}

func TestPromotionFreeUsageIsOmittedFromRegularConsumptionLogMetadata(t *testing.T) {
	relayInfo := &relaycommon.RelayInfo{}
	other := model.NewLogOther()

	appendBillingInfo(relayInfo, other)

	assert.NotContains(t, other.Snapshot(), "promotion_free_usage")
}
