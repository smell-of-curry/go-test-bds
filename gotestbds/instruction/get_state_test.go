package instruction

import (
	"encoding/json"
	"testing"

	"github.com/go-gl/mathgl/mgl32"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/smell-of-curry/go-test-bds/gotestbds/actor"
)

// TestCameraStateFollowsSetAndClear covers what a test reads to tell whether
// the server still holds the view: the last instruction decides, and the count
// tells a new instruction from an old one.
func TestCameraStateFollowsSetAndClear(t *testing.T) {
	var a actor.Actor
	a.ApplyCameraPresets([]protocol.CameraPreset{{Name: "minecraft:free"}})
	move := func(x float32) *packet.CameraInstruction {
		set := protocol.CameraInstructionSet{Preset: 0}
		set.Position = protocol.Option(mgl32.Vec3{x, 70, 12})
		return &packet.CameraInstruction{Set: protocol.Option(set)}
	}
	clearView := &packet.CameraInstruction{Clear: protocol.Option(true)}

	for _, step := range []struct {
		name string
		pk   *packet.CameraInstruction
		want string
	}{
		{"before any instruction", nil, `{"active":false,"seq":0}`},
		{"first move", move(10), `{"active":true,"seq":1,"preset":"minecraft:free","position":{"x":10,"y":70,"z":12}}`},
		{"second move", move(11), `{"active":true,"seq":2,"preset":"minecraft:free","position":{"x":11,"y":70,"z":12}}`},
		{"clear", clearView, `{"active":false,"seq":3}`},
		{"repeated clear", clearView, `{"active":false,"seq":4}`},
		{"move after the clear", move(12), `{"active":true,"seq":5,"preset":"minecraft:free","position":{"x":12,"y":70,"z":12}}`},
	} {
		if step.pk != nil {
			a.ApplyCameraInstruction(step.pk)
		}
		got, err := json.Marshal(cameraState(a.CameraOverride()))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != step.want {
			t.Fatalf("%s: got %s, want %s", step.name, got, step.want)
		}
	}
}
