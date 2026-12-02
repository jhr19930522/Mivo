package types

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAutoTagConfigNormalize(t *testing.T) {
	config := &AutoTagConfig{Enabled: true}
	config.Normalize()
	assert.Equal(t, DefaultAutoTagMaxTags, config.MaxTags)

	config.MaxTags = 99
	config.Normalize()
	assert.Equal(t, MaximumAutoTagMaxTags, config.MaxTags)
}

// Mivo Phase 1: AI Auto-Tagging always union-merges with existing manual tags
// and must never skip manually tagged documents by default.
func TestAutoTagConfigSkipIfTaggedDefaultsToFalseForUnionMerge(t *testing.T) {
	var legacy AutoTagConfig
	require.NoError(t, json.Unmarshal([]byte(`{"enabled":true,"max_tags":3}`), &legacy))
	assert.False(t, legacy.ShouldSkipIfTagged())

	legacy.Normalize()
	require.NotNil(t, legacy.SkipIfTagged)
	assert.False(t, *legacy.SkipIfTagged)

	var nilConfig *AutoTagConfig
	assert.False(t, nilConfig.ShouldSkipIfTagged())
}

func TestAutoTagConfigDefaultsOffForNewDocumentSpaces(t *testing.T) {
	for _, st := range []SpaceType{SpaceTypePersonalVault, SpaceTypePublicPlaza, SpaceTypeDepartmentProject} {
		kb := &KnowledgeBase{
			Type:      KnowledgeBaseTypeDocument,
			SpaceType: st,
		}
		kb.EnsureDefaults()
		require.NotNil(t, kb.AutoTagConfig, "document Space %s should initialize default AutoTagConfig", st)
		assert.False(t, kb.AutoTagConfig.Enabled, "AI Auto-Tagging must default OFF for %s", st)
		assert.False(t, kb.AutoTagConfig.ShouldSkipIfTagged())
		assert.Equal(t, DefaultAutoTagMaxTags, kb.AutoTagConfig.MaxTags)
	}
}

func TestSpaceAutoTagBackfillTaskRegisteredOnSummaryQueue(t *testing.T) {
	queue, ok := QueueForTaskType(TypeSpaceAutoTagBackfill)
	require.True(t, ok, "space:auto_tag_backfill must be registered in queueDefinitions")
	assert.Equal(t, QueueSummary, queue)
}

func TestEnsureDefaultsClearsAutoTagConfigForNonDocumentKnowledgeBases(t *testing.T) {
	for _, kbType := range []string{KnowledgeBaseTypeFAQ, KnowledgeBaseTypeWiki} {
		kb := &KnowledgeBase{
			Type:          kbType,
			AutoTagConfig: &AutoTagConfig{Enabled: true},
		}
		kb.EnsureDefaults()
		assert.Nil(t, kb.AutoTagConfig, "auto tags must only apply to document KBs (%s)", kbType)
	}
}

func TestEnsureDefaultsNormalizesAutoTagConfigForDocumentKnowledgeBases(t *testing.T) {
	kb := &KnowledgeBase{
		Type:          KnowledgeBaseTypeDocument,
		AutoTagConfig: &AutoTagConfig{Enabled: true},
	}
	kb.EnsureDefaults()
	assert.Equal(t, 3, kb.AutoTagConfig.MaxTags)
}
