package wire

import (
	"math"
	"time"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// BlockMiningDuration returns the base time to destroy a data-defined block
// from the StartGame definition. Bedrock's omitted mining component uses the
// zero-second default. Explicitly indestructible or unsupported definitions are
// declined rather than predicting a break that the client cannot model.
func BlockMiningDuration(entry protocol.BlockEntry) (time.Duration, bool) {
	components, ok := asMap(entry.Properties["components"])
	if entry.Properties["components"] != nil && !ok {
		return 0, false
	}
	// A permutation can override mining. Until the SDK can evaluate its
	// complete condition, don't silently use the base component for that block.
	if raw, exists := entry.Properties["permutations"]; exists {
		permutations, ok := valueSlice(raw)
		if !ok {
			return 0, false
		}
		for _, raw := range permutations {
			permutation, ok := asMap(raw)
			if !ok {
				return 0, false
			}
			overrides, ok := asMap(permutation["components"])
			if permutation["components"] != nil && !ok {
				return 0, false
			}
			if _, overridden := overrides["minecraft:destructible_by_mining"]; overridden {
				return 0, false
			}
			if _, overridden := overrides["minecraft:destroy_time"]; overridden {
				return 0, false
			}
		}
	}
	if value, exists := components["minecraft:destructible_by_mining"]; exists {
		return miningComponentDuration(value)
	}
	if value, exists := components["minecraft:destroy_time"]; exists {
		return miningComponentDuration(value)
	}
	return 0, true
}

func miningComponentDuration(value any) (time.Duration, bool) {
	if enabled, ok := value.(bool); ok {
		return 0, enabled
	}
	if enabled, ok := value.(uint8); ok {
		// NBT bools arrive as byte tags.
		return 0, enabled == 1
	}
	if component, ok := asMap(value); ok {
		if enabled, exists := component["enabled"]; exists {
			if enabled != true && enabled != uint8(1) {
				return 0, false
			}
		}
		if _, toolOverrides := component["item_specific_speeds"]; toolOverrides {
			return 0, false
		}
		if seconds, explicit := component["seconds_to_destroy"]; explicit {
			return miningSeconds(seconds)
		}
		if seconds, explicit := component["value"]; explicit {
			return miningSeconds(seconds)
		}
		if len(component) == 0 || (len(component) == 1 && component["enabled"] != nil) {
			return 0, true
		}
		return 0, false
	}
	return miningSeconds(value)
}

func miningSeconds(value any) (time.Duration, bool) {
	var seconds float64
	switch value := value.(type) {
	case float32:
		seconds = float64(value)
	case float64:
		seconds = value
	case int32:
		seconds = float64(value)
	case int64:
		seconds = float64(value)
	default:
		return 0, false
	}
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < 0 || seconds >= float64(math.MaxInt64)/float64(time.Second) {
		return 0, false
	}
	return time.Duration(math.Ceil(seconds * float64(time.Second))), true
}
