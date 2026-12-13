package config

import (
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestStoreUpgradeURLForOS(t *testing.T) {
	assert.Equal(t, MacAppStoreURL, StoreUpgradeURLForOS("darwin"))
	assert.Equal(t, MicrosoftStoreURL, StoreUpgradeURLForOS("windows"))
	assert.Equal(t, WebsiteUpgradeURL, StoreUpgradeURLForOS("linux"))
	assert.Equal(t, WebsiteUpgradeURL, StoreUpgradeURLForOS(""))
	assert.Equal(t, StoreUpgradeURLForOS(runtime.GOOS), StoreUpgradeURL())
}
