package types

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRegulationConfigValueScanAndIsEnabled(t *testing.T) {
	var nilCfg *RegulationConfig
	assert.False(t, nilCfg.IsEnabled())
	assert.False(t, (&RegulationConfig{}).IsEnabled())
	assert.True(t, (&RegulationConfig{Enabled: true}).IsEnabled())

	val, err := RegulationConfig{Enabled: true}.Value()
	require.NoError(t, err)
	assert.Equal(t, `{"enabled":true}`, val)

	var fromString RegulationConfig
	require.NoError(t, fromString.Scan(`{"enabled":true}`))
	assert.True(t, fromString.Enabled)

	var fromBytes RegulationConfig
	require.NoError(t, fromBytes.Scan([]byte(`{"enabled":false}`)))
	assert.False(t, fromBytes.Enabled)

	fromNil := RegulationConfig{Enabled: true}
	require.NoError(t, fromNil.Scan(nil))
	assert.False(t, fromNil.Enabled)

	fromNull := RegulationConfig{Enabled: true}
	require.NoError(t, fromNull.Scan("null"))
	assert.False(t, fromNull.Enabled)

	var bad RegulationConfig
	assert.Error(t, bad.Scan(12345))
}

func TestKnowledgeBaseRegulationModeHelpers(t *testing.T) {
	var nilKB *KnowledgeBase
	assert.False(t, nilKB.IsRegulationModeEnabled())

	docKB := &KnowledgeBase{
		Type:             KnowledgeBaseTypeDocument,
		RegulationConfig: &RegulationConfig{Enabled: true},
	}
	docKB.EnsureDefaults()
	assert.True(t, docKB.IsRegulationModeEnabled())

	for _, kbType := range []string{KnowledgeBaseTypeFAQ, KnowledgeBaseTypeWiki} {
		kb := &KnowledgeBase{
			Type:             kbType,
			RegulationConfig: &RegulationConfig{Enabled: true},
		}
		kb.EnsureDefaults()
		assert.Nil(t, kb.RegulationConfig, "non-document KB %s must clear RegulationConfig", kbType)
		assert.False(t, kb.IsRegulationModeEnabled())
	}
}

func TestEffectivenessAndSupersedeEnums(t *testing.T) {
	for _, s := range []EffectivenessStatus{
		EffectivenessEffective,
		EffectivenessPartiallyAmended,
		EffectivenessRepealed,
		EffectivenessNotYetEffective,
	} {
		assert.True(t, s.IsValid(), "expected valid status %q", s)
	}
	assert.False(t, EffectivenessStatus("").IsValid())
	assert.False(t, EffectivenessStatus("archived").IsValid())

	for _, s := range []EffectivenessSource{
		EffectivenessSourceDefault,
		EffectivenessSourceDateRule,
		EffectivenessSourceManual,
	} {
		assert.True(t, s.IsValid(), "expected valid source %q", s)
	}
	assert.False(t, EffectivenessSource("").IsValid())
	assert.False(t, EffectivenessSource("ai").IsValid())

	assert.True(t, SupersedeKindDuplicate.IsValid())
	assert.True(t, SupersedeKindNewVersion.IsValid())
	assert.False(t, SupersedeKind("conflict").IsValid())

	for _, st := range []SupersedeState{
		SupersedeStatePending,
		SupersedeStateMarkedRepealed,
		SupersedeStateMarkedPartial,
		SupersedeStateDismissed,
	} {
		assert.True(t, st.IsValid())
	}
	assert.False(t, SupersedeState("unknown").IsValid())

	st, ok := SupersedeActionMarkRepealed.TargetState()
	assert.True(t, ok)
	assert.Equal(t, SupersedeStateMarkedRepealed, st)
	eff, ok := SupersedeActionMarkRepealed.TargetEffectivenessStatus()
	assert.True(t, ok)
	assert.Equal(t, EffectivenessRepealed, eff)

	st, ok = SupersedeActionMarkPartial.TargetState()
	assert.True(t, ok)
	assert.Equal(t, SupersedeStateMarkedPartial, st)
	eff, ok = SupersedeActionMarkPartial.TargetEffectivenessStatus()
	assert.True(t, ok)
	assert.Equal(t, EffectivenessPartiallyAmended, eff)

	st, ok = SupersedeActionDismiss.TargetState()
	assert.True(t, ok)
	assert.Equal(t, SupersedeStateDismissed, st)
	_, ok = SupersedeActionDismiss.TargetEffectivenessStatus()
	assert.False(t, ok)

	assert.False(t, SupersedeAction("invalid").IsValid())
}

func TestStringSliceAndMapJSONHelpers(t *testing.T) {
	var nilSlice StringSliceJSON
	v, err := nilSlice.Value()
	require.NoError(t, err)
	assert.Equal(t, "[]", v)

	b, err := json.Marshal(nilSlice)
	require.NoError(t, err)
	assert.Equal(t, "[]", string(b))

	s := StringSliceJSON{"零售", "信贷"}
	v, err = s.Value()
	require.NoError(t, err)
	var scanned StringSliceJSON
	require.NoError(t, scanned.Scan(v))
	assert.Equal(t, s, scanned)

	require.NoError(t, scanned.Scan([]byte("null")))
	assert.Empty(t, scanned)
	require.NoError(t, scanned.Scan(nil))
	assert.Empty(t, scanned)
	assert.Error(t, scanned.Scan(42))

	var nilMap StringMapJSON
	mv, err := nilMap.Value()
	require.NoError(t, err)
	assert.Equal(t, "{}", mv)

	mb, err := json.Marshal(nilMap)
	require.NoError(t, err)
	assert.Equal(t, "{}", string(mb))

	m := StringMapJSON{"doc_number": RegulationMetaSourceManual, "effective_date": RegulationMetaSourceAI}
	mv, err = m.Value()
	require.NoError(t, err)
	var scannedMap StringMapJSON
	require.NoError(t, scannedMap.Scan(mv))
	assert.Equal(t, m, scannedMap)

	require.NoError(t, scannedMap.Scan("null"))
	assert.Empty(t, scannedMap)
	require.NoError(t, scannedMap.Scan(nil))
	assert.Empty(t, scannedMap)
	assert.Error(t, scannedMap.Scan(42))
}

func TestRegulationFilterHasExplicitFilters(t *testing.T) {
	var nilFilter *RegulationFilter
	assert.False(t, nilFilter.HasExplicitFilters())

	assert.False(t, (&RegulationFilter{
		IncludeRepealed:        true,
		IncludeNotYetEffective: true,
	}).HasExplicitFilters())

	assert.False(t, (&RegulationFilter{
		DocNumbers:    []string{"", "   "},
		EffectiveFrom: "  ",
		EffectiveTo:   "",
		BusinessLines: []string{" "},
	}).HasExplicitFilters())

	assert.True(t, (&RegulationFilter{DocNumbers: []string{"银发〔2021〕1号"}}).HasExplicitFilters())
	assert.True(t, (&RegulationFilter{EffectiveFrom: "2021-01-01"}).HasExplicitFilters())
	assert.True(t, (&RegulationFilter{EffectiveTo: "2025-12-31"}).HasExplicitFilters())
	assert.True(t, (&RegulationFilter{BusinessLines: []string{"信贷"}}).HasExplicitFilters())
}

func TestRegulationMetadataUpdateUnmarshalJSON(t *testing.T) {
	t.Run("omitted effective_date leaves EffectiveDateSet false", func(t *testing.T) {
		var u RegulationMetadataUpdate
		require.NoError(t, json.Unmarshal([]byte(`{"doc_number":"银发〔2024〕1号"}`), &u))
		require.NotNil(t, u.DocNumber)
		assert.Equal(t, "银发〔2024〕1号", *u.DocNumber)
		assert.Nil(t, u.EffectiveDate)
		assert.False(t, u.EffectiveDateSet)
	})

	t.Run("explicit JSON null sets EffectiveDateSet true and EffectiveDate nil", func(t *testing.T) {
		var u RegulationMetadataUpdate
		require.NoError(t, json.Unmarshal([]byte(`{"effective_date":null}`), &u))
		assert.Nil(t, u.EffectiveDate)
		assert.True(t, u.EffectiveDateSet)
	})

	t.Run("explicit date string populates both", func(t *testing.T) {
		var u RegulationMetadataUpdate
		require.NoError(t, json.Unmarshal([]byte(`{"effective_date":"2025-03-01","effectiveness_status":"effective","business_lines":["零售"]}`), &u))
		require.NotNil(t, u.EffectiveDate)
		assert.Equal(t, "2025-03-01", *u.EffectiveDate)
		assert.True(t, u.EffectiveDateSet)
		require.NotNil(t, u.EffectivenessStatus)
		assert.Equal(t, EffectivenessEffective, *u.EffectivenessStatus)
		require.NotNil(t, u.BusinessLines)
		assert.Equal(t, []string{"零售"}, *u.BusinessLines)
	})
}

func TestRegulationTaskTypesRegisteredInQueueDefinitions(t *testing.T) {
	for _, taskType := range []string{
		TypeRegulationBackfill,
		TypeRegulationMetadata,
		TypeRegulationSupersede,
	} {
		q, ok := QueueForTaskType(taskType)
		require.True(t, ok, "task type %q must have a declared queue", taskType)
		assert.Equal(t, QueueSummary, q)
	}
}
