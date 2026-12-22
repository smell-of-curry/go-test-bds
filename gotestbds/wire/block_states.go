package wire

import (
	"encoding/binary"
	"hash/fnv"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// BlockState is an exact network block permutation, reconstructed from the
// StartGame definition's state enums. It is not a physical block model.
type BlockState struct {
	Name       string
	Properties map[string]any
}

// BlockStateRegistry resolves hashed custom block IDs that are absent from the
// vanilla registry. It belongs to one connection; servers can define the same
// custom block name with different states.
type BlockStateRegistry struct {
	states    map[uint32]BlockState
	ambiguous map[uint32]struct{}
}

// The product of a definition's enums can be enormous on a malformed peer.
// Don't infer a state from an incomplete enumeration or allocate unbounded
// permutations; leave an unsupported definition unresolved.
const maxCustomBlockPermutations = 65_536
const maxCustomBlockStates = 1 << 20

// NewBlockStateRegistry enumerates only states described by the received
// custom block definitions. Hashed network IDs are canonical little-endian
// NBT block-state hashes, independent of the local runtime ID table.
func NewBlockStateRegistry(entries []protocol.BlockEntry) *BlockStateRegistry {
	r := &BlockStateRegistry{states: make(map[uint32]BlockState), ambiguous: make(map[uint32]struct{})}
	remaining := maxCustomBlockStates
	for _, entry := range entries {
		if remaining == 0 {
			break
		}
		if entry.Name == "" {
			continue
		}
		properties, valid, _, _ := decodeBlockStateProperties(entry.Properties)
		if !valid {
			continue
		}
		count := 1
		for _, property := range properties {
			if len(property.Enum) == 0 || count > maxCustomBlockPermutations/len(property.Enum) {
				count = 0
				break
			}
			count *= len(property.Enum)
		}
		if count == 0 || count > remaining {
			continue
		}
		remaining -= count
		state := make(map[string]any, len(properties))
		var expand func(int)
		expand = func(index int) {
			if index == len(properties) {
				hash, ok := blockStateNetworkHash(entry.Name, state)
				if !ok {
					return
				}
				if _, ambiguous := r.ambiguous[hash]; ambiguous {
					return
				}
				if old, exists := r.states[hash]; exists {
					if old.Name != entry.Name || !reflect.DeepEqual(old.Properties, state) {
						delete(r.states, hash)
						r.ambiguous[hash] = struct{}{}
					}
					return
				}
				r.states[hash] = BlockState{Name: entry.Name, Properties: maps.Clone(state)}
				return
			}
			property := properties[index]
			for _, value := range property.Enum {
				state[property.Name] = value
				expand(index + 1)
			}
		}
		expand(0)
	}
	return r
}

// Lookup returns an exact state when the hash is unique among received custom
// permutations. ambiguous distinguishes a collision from an absent hash.
func (r *BlockStateRegistry) Lookup(hash uint32) (state BlockState, ok, ambiguous bool) {
	if r == nil {
		return BlockState{}, false, false
	}
	state, ok = r.states[hash]
	_, ambiguous = r.ambiguous[hash]
	return state, ok, ambiguous
}

// Count returns how many unique custom permutation hashes were observed from
// the server's definitions. Unknown IDs may be diagnosed without naming them.
func (r *BlockStateRegistry) Count() int {
	if r == nil {
		return 0
	}
	return len(r.states)
}

// decodeBlockStateProperties projects the enum declarations from the wire.
// Some engine-managed state traits are described separately from explicit
// properties. Use their standardized domains only when their state is
// explicitly named by a received trait or n-way geometry rotation reference.
func decodeBlockStateProperties(root map[string]any) (properties []BlockProperty, valid bool, fields, traitNames []string) {
	for key := range root {
		lower := strings.ToLower(key)
		if strings.Contains(lower, "state") || strings.Contains(lower, "propert") || strings.Contains(lower, "trait") || strings.Contains(lower, "permut") {
			fields = append(fields, key)
		}
	}
	slices.Sort(fields)
	props := map[string][]any{}
	if raw, exists := root["properties"]; exists {
		list, ok := valueSlice(raw)
		if !ok {
			return nil, false, fields, nil
		}
		for _, value := range list {
			property, ok := asMap(value)
			if !ok {
				return nil, false, fields, nil
			}
			name, ok := mapString(property, "name")
			values, hasValues := valueSlice(property["enum"])
			if !ok || name == "" || !hasValues || len(values) == 0 || props[name] != nil {
				return nil, false, fields, nil
			}
			for _, value := range values {
				if !validStateValue(value) {
					return nil, false, fields, nil
				}
			}
			props[name] = values
		}
	}
	traits := map[string]struct{}{}
	addTrait := func(name string) {
		if values := standardTraitValues(name); len(values) > 0 {
			traits[name] = struct{}{}
			if props[name] == nil {
				props[name] = values
			}
		}
	}
	// The definition may use a dedicated traits compound or the named trait
	// component. Never add a trait based on the block's identifier or geometry
	// filename: it must name the actual state on the wire.
	for _, container := range []map[string]any{root, nestedMap(root, "description"), nestedMap(root, "components")} {
		for _, candidate := range []map[string]any{container, nestedMap(container, "traits"), nestedMap(container, "minecraft:traits")} {
			for _, trait := range []string{"minecraft:placement_direction", "minecraft:placement_position"} {
				if definition, ok := asMap(candidate[trait]); ok {
					if names, ok := valueSlice(definition["enabled_states"]); ok {
						for _, name := range names {
							if state, ok := name.(string); ok {
								addTrait(state)
							}
						}
					}
				}
			}
		}
	}
	geometry := nestedMap(nestedMap(root, "components"), "minecraft:geometry")
	rotation := nestedMap(geometry, "n_way_visual_rotation")
	for _, axis := range []string{"x", "y", "z"} {
		if state, ok := rotation[axis].(string); ok {
			addTrait(state)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(props)) {
		properties = append(properties, BlockProperty{Name: name, Enum: props[name]})
	}
	traitNames = slices.Sorted(maps.Keys(traits))
	return properties, true, fields, traitNames
}

func nestedMap(root map[string]any, key string) map[string]any {
	result, _ := asMap(root[key])
	return result
}

// NBT lists decoded into maps may be typed slices instead of []any. Preserve
// each element's NBT primitive type (the network hash includes type tags).
func valueSlice(value any) ([]any, bool) {
	if values, ok := value.([]any); ok {
		return values, true
	}
	if value == nil {
		return nil, false
	}
	r := reflect.ValueOf(value)
	if r.Kind() != reflect.Slice && r.Kind() != reflect.Array {
		return nil, false
	}
	out := make([]any, r.Len())
	for i := range out {
		out[i] = r.Index(i).Interface()
	}
	return out, true
}

func standardTraitValues(name string) []any {
	switch name {
	case "minecraft:sixteen_way_rotation":
		values := make([]any, 16)
		for i := range values {
			values[i] = int32(i)
		}
		return values
	case "minecraft:cardinal_direction":
		return []any{"north", "south", "east", "west"}
	case "minecraft:facing_direction", "minecraft:block_face":
		return []any{"down", "up", "north", "south", "west", "east"}
	case "minecraft:vertical_half":
		return []any{"bottom", "top"}
	default:
		return nil
	}
}

func validStateValue(value any) bool {
	switch value.(type) {
	case string, bool, uint8, int8, uint16, int16, uint32, int32:
		return true
	default:
		return false
	}
}

// blockStateNetworkHash encodes the Bedrock wire state's canonical unnamed
// little-endian NBT compound (name, states sorted by property name) and hashes
// it with FNV-1a. Dragonfly's equivalent is unexported; a regression compares
// this encoding against its pinned registry's public RuntimeIDToHash.
func blockStateNetworkHash(name string, properties map[string]any) (uint32, bool) {
	if len(name) > 65535 {
		return 0, false
	}
	data := []byte{10, 0, 0, 8}
	writeString := func(value string) {
		data = binary.LittleEndian.AppendUint16(data, uint16(len(value)))
		data = append(data, value...)
	}
	writeString("name")
	writeString(name)
	data = append(data, 10)
	writeString("states")
	for _, name := range slices.Sorted(maps.Keys(properties)) {
		if len(name) > 65535 {
			return 0, false
		}
		value := properties[name]
		switch value := value.(type) {
		case string:
			if len(value) > 65535 {
				return 0, false
			}
			data = append(data, 8)
			writeString(name)
			writeString(value)
		case bool:
			data = append(data, 1)
			writeString(name)
			if value {
				data = append(data, 1)
			} else {
				data = append(data, 0)
			}
		case uint8:
			data = append(data, 1)
			writeString(name)
			data = append(data, value)
		case int8:
			data = append(data, 1)
			writeString(name)
			data = append(data, byte(value))
		case uint16:
			data = append(data, 2)
			writeString(name)
			data = binary.LittleEndian.AppendUint16(data, value)
		case int16:
			data = append(data, 2)
			writeString(name)
			data = binary.LittleEndian.AppendUint16(data, uint16(value))
		case uint32:
			data = append(data, 3)
			writeString(name)
			data = binary.LittleEndian.AppendUint32(data, value)
		case int32:
			data = append(data, 3)
			writeString(name)
			data = binary.LittleEndian.AppendUint32(data, uint32(value))
		default:
			return 0, false
		}
	}
	data = append(data, 0, 0)
	hash := fnv.New32a()
	_, _ = hash.Write(data)
	return hash.Sum32(), true
}
