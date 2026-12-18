package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMapUserErrorCategoryCyber(t *testing.T) {
	require.Equal(t, "cyber", MapUserErrorCategory("request", "cyber_policy"))
	phases, types := CategoryToFilter("cyber")
	require.Equal(t, []string{"request"}, phases)
	require.ElementsMatch(t, []string{"cyber_policy", cyberSessionBlocked, cyberWarning, "cyber_policy_session_blocked"}, types)
	for _, kind := range types {
		require.Equal(t, "cyber", MapUserErrorCategory("request", kind))
	}
}
