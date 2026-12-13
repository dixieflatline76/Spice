//go:build !lite

package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsLite_DefaultBuildIsFull(t *testing.T) {
	assert.False(t, IsLite(), "Default build must be Full edition (!lite)")
}
