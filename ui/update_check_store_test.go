package ui

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestShouldAllowGitHubUpdateCheck(t *testing.T) {
	assert.False(t, shouldAllowGitHubUpdateCheck(true, true), "Store builds must never run out-of-Store GitHub update checks")
	assert.False(t, shouldAllowGitHubUpdateCheck(true, false), "Store builds must never run out-of-Store GitHub update checks")
	assert.True(t, shouldAllowGitHubUpdateCheck(false, true), "Non-Store builds must run update check when user pref is enabled")
	assert.False(t, shouldAllowGitHubUpdateCheck(false, false), "Non-Store builds must respect user disabling update check")
}
