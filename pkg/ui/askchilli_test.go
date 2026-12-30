package ui

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestAskChilliMood_String(t *testing.T) {
	assert.Equal(t, "idle", AskChilliMoodIdle.String())
	assert.Equal(t, "thinking", AskChilliMoodThinking.String())
	assert.Equal(t, "aha", AskChilliMoodAha.String())
	assert.Equal(t, "confused", AskChilliMoodConfused.String())
	assert.Equal(t, "idle", AskChilliMood(99).String())
}
