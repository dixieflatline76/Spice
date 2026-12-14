//go:build lite

package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsLite_LiteTag(t *testing.T) {
	assert.True(t, IsLite(), "Build with -tags lite must report IsLite() == true")
}
