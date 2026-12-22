package instruction

import (
	"encoding/json"
	"fmt"

	"github.com/smell-of-curry/go-test-bds/gotestbds/viewer"
)

// Pull stores all instructions.
type Pull struct {
	pull        map[string]func() Instruction
	instruction Instruction
	Callbacker
}

// NewPull creates a new empty Pull with a no-op Callbacker.
func NewPull() *Pull {
	return &Pull{pull: make(map[string]func() Instruction), Callbacker: NopCallbacker{}}
}

// UnmarshalJSON decodes a message into a specific Instruction instance.
func (pull *Pull) UnmarshalJSON(data []byte) error {
	var definition struct {
		Action     string          `json:"action"`
		Parameters json.RawMessage `json:"parameters"`
	}

	if err := json.Unmarshal(data, &definition); err != nil {
		return err
	}

	instruction, ok := pull.Instruction(definition.Action)
	if !ok {
		return fmt.Errorf("unregistered instruction %v", definition.Action)
	}
	params := definition.Parameters
	if len(params) == 0 {
		params = json.RawMessage("{}")
	}
	err := json.Unmarshal(params, instruction)
	if err != nil {
		return err
	}

	pull.instruction = instruction

	return nil
}

// Instruction returns a new instance of an instruction by name.
func (pull *Pull) Instruction(name string) (Instruction, bool) {
	f, ok := pull.pull[name]
	if !ok {
		return nil, false
	}
	return f(), true
}

// Register registers Instructions.
func (pull *Pull) Register(f func() Instruction) {
	i := f()
	pull.pull[i.Name()] = f
}

// Decode parses a JSON message into an Instruction instance.
func (pull *Pull) Decode(msg string) (Instruction, error) {
	err := json.Unmarshal([]byte(msg), pull)
	if err != nil {
		return nil, err
	}
	return pull.instruction, nil
}

// DecodeAction builds an Instruction from an action name and raw parameters JSON.
// A nil or empty params value is treated as an empty object.
func (pull *Pull) DecodeAction(action string, params json.RawMessage) (Instruction, error) {
	instruction, ok := pull.Instruction(action)
	if !ok {
		return nil, fmt.Errorf("unregistered instruction %v", action)
	}
	if len(params) == 0 {
		params = json.RawMessage("{}")
	}
	if err := json.Unmarshal(params, instruction); err != nil {
		return nil, err
	}
	// Do not store the instance on Pull. Concurrent chat and control
	// dispatches each need their own value; the field is only for Decode.
	return instruction, nil
}

// DefaultPull returns new instance of default Pull.
func DefaultPull(callbacker Callbacker) *Pull {
	pull := NewPull()
	if callbacker == nil {
		callbacker = pull
	}
	pull.Register(create[Attack]())
	pull.Register(create[AttackEntity]())
	pull.Register(func() Instruction {
		return &BreakBlock{Callbacker: callbacker}
	})
	pull.Register(create[Chat]())
	pull.Register(create[Disconnect]())
	pull.Register(create[DropSelectedItem]())
	pull.Register(create[HoldInput]())
	pull.Register(create[Interact]())
	pull.Register(create[InteractWithBlock]())
	pull.Register(create[InteractWithEntity]())
	pull.Register(create[SetSneaking]())
	pull.Register(create[Jump]())
	pull.Register(create[LookAtBlock]())
	pull.Register(create[LookAtEntity]())
	pull.Register(create[LookAtLocation]())
	pull.Register(create[MoveRawInput]())
	pull.Register(func() Instruction {
		return &NavigateToBlock{Callbacker: callbacker}
	})
	pull.Register(create[PlaceBlock]())
	pull.Register(create[Respawn]())
	pull.Register(create[Rotate]())
	pull.Register(create[SetHeldSlot]())
	pull.Register(create[StopBreakingBlock]())
	pull.Register(create[StopNavigating]())
	pull.Register(create[StopUsingItem]())
	pull.Register(create[CustomFormRespond]())
	pull.Register(create[DismissForm]())
	pull.Register(create[MenuFormRespond]())
	pull.Register(create[ModalFormRespond]())
	pull.Register(create[RunCommand]())
	pull.Register(create[Command]())
	pull.Register(create[Emote]())
	pull.Register(create[SwingArm]())
	pull.Register(create[Rejoin]())
	pull.Register(create[EditSign]())
	pull.Register(create[ToggleCrafterSlot]())
	pull.Register(create[InventoryAction]())
	pull.Register(create[DialogueResponse]())
	pull.Register(create[GetState]())
	pull.Register(create[GetInventory]())
	pull.Register(create[GetInventoryReceipts]())
	pull.Register(create[GetForm]())
	pull.Register(create[GetBlock]())
	pull.Register(create[GetNearbyEntities]())
	pull.Register(create[GetMessages]())
	pull.Register(create[WaitForForm]())
	pull.Register(create[WaitForFormReceipt]())
	pull.Register(create[WaitForMessage]())
	pull.Register(create[ClickFormButton]())
	// Viewer bookkeeping is optional in ordinary addon runs. Register the
	// hubless implementations so marks succeed silently and artifact pulls
	// return an empty list. An explicit screenshot still reports that no
	// subscriber is attached, rather than being silently ignored.
	// RegisterViewer replaces these with hub-backed instructions when enabled.
	pull.Register(create[ViewerMark]())
	pull.Register(create[PullArtifacts]())
	pull.Register(create[Screenshot]())
	// Hovering is presentation-only: validate and no-op when no viewer exists.
	pull.Register(create[HoverFormButton]())
	return pull
}

// RegisterViewer registers the viewer instructions against hub.
//
// Call from Test.RunCtx when a Hub is configured. DefaultPull's signature stays
// unchanged for external consumers; these actions are optional extras.
func RegisterViewer(pull *Pull, hub *viewer.Hub) {
	if pull == nil || hub == nil {
		return
	}
	pull.Register(func() Instruction {
		return &Screenshot{hub: hub}
	})
	pull.Register(func() Instruction {
		return &ViewerMark{hub: hub}
	})
	pull.Register(func() Instruction {
		return &PullArtifacts{hub: hub}
	})
	pull.Register(func() Instruction {
		return &HoverFormButton{hub: hub}
	})
}

// create creates new instance of the Instruction.
func create[T any]() func() Instruction {
	return func() Instruction {
		return any(new(T)).(Instruction)
	}
}
