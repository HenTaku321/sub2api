package dto

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAccountFromService_ExposesRPMForAllPlatforms(t *testing.T) {
	acc := &service.Account{
		ID:       42,
		Name:     "openai-key",
		Platform: service.PlatformOpenAI,
		Type:     service.AccountTypeAPIKey,
		Extra: map[string]any{
			"base_rpm":          20,
			"rpm_strategy":      "tiered",
			"rpm_sticky_buffer": 4,
		},
	}

	got := AccountFromService(acc)
	require.NotNil(t, got)
	require.NotNil(t, got.BaseRPM)
	require.Equal(t, 20, *got.BaseRPM)
	require.NotNil(t, got.RPMStrategy)
	require.Equal(t, "tiered", *got.RPMStrategy)
	require.NotNil(t, got.RPMStickyBuffer)
	require.Equal(t, 4, *got.RPMStickyBuffer)
}
