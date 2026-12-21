package settings

import (
	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/jobwindow"
)

// ValidateChanges は、DB に触れる前に行う検証 (validateRetentionChanges と validateRuleChanges) をテストから使う。
func ValidateChanges(changes *Changes) error {
	if err := validateRetentionChanges(changes); err != nil {
		return err
	}

	return validateRuleChanges(changes.Rule)
}

// Merge は、merge をテストから使う。
func Merge(base, changes *domain.RecordingOverrides) *domain.RecordingOverrides {
	return merge(base, changes)
}

// ApplyRuleChanges は、何も変えていないルールの既定値に changes を順に重ね、既定値で補った値を返す。
func ApplyRuleChanges(changes ...*RuleChanges) *RuleDefaults {
	stored := new(ruleDefaultsJSON)
	for _, c := range changes {
		stored = mergeRule(stored, c)
	}

	return resolveRule(stored)
}

// EncodeDRCSReplacements は、encodeDRCSReplacements をテストから使う。
func EncodeDRCSReplacements(current map[string]string, changes map[string]*string) ([]byte, error) {
	return encodeDRCSReplacements(current, changes)
}

// EncodeJikkyoChannels は、encodeJikkyoChannels をテストから使う。
func EncodeJikkyoChannels(current map[string]string, changes map[string]*string) ([]byte, error) {
	return encodeJikkyoChannels(current, changes)
}

// EncodePostProcessingWindows は、encodePostProcessingWindows をテストから使う。
func EncodePostProcessingWindows(current map[jobwindow.Kind]jobwindow.Window, changes map[jobwindow.Kind]*jobwindow.Window) ([]byte, error) {
	return encodePostProcessingWindows(current, changes)
}
